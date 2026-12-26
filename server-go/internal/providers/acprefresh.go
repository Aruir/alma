package providers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"os"
	"time"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

const (
	acpModelsFirst = 20 * time.Second
	acpModelsEvery = 30 * time.Minute
)

// ACPModels fetches an ACP provider's model list again when its harness was
// upgraded (alma#365: Claude Code went to a version with Opus 5.6 and the
// list kept 5.5 until the user fetched it). Listing starts a throwaway
// agent, so it goes by the harness's stamp, not by time.
type ACPModels struct {
	Service *Service
	// tried is the stamp each provider was last asked at: an agent that
	// can't answer is not started at every check.
	tried map[string]string
}

// Run checks soon after launch, then for upgrades made while Alma runs.
func (m *ACPModels) Run(ctx context.Context, ready func(ctx context.Context) error) {
	if ready(ctx) != nil {
		return
	}
	timer := time.NewTimer(acpModelsFirst)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		m.Refresh(ctx)
		timer.Reset(acpModelsEvery)
	}
}

// Refresh fetches the lists whose harness changed, one agent at a time. A
// provider with no list yet is the desktop app's to fetch; one linked to an
// API provider lists that provider's models, whatever the harness.
func (m *ACPModels) Refresh(ctx context.Context) {
	s := m.Service
	db, err := s.db()
	if err != nil || !s.acpFetchInGo() || s.ACPStamp == nil {
		return
	}
	rows, err := allProviders(ctx, db)
	if err != nil {
		log.Printf("[ACP] Could not check the model lists: %v", err)
		return
	}
	if m.tried == nil {
		m.tried = map[string]string{}
	}
	for _, p := range rows {
		if ctx.Err() != nil {
			return
		}
		stored, _ := p.Val("availableModels").([]any)
		if p.Val("type") != "acp" || p.Val("enabled") == false || len(stored) == 0 {
			continue
		}
		if lp, err := acpLinkedProvider(ctx, db, p); err != nil || lp != nil {
			continue
		}
		id, _ := p.Val("id").(string)
		stamp := s.ACPStamp(ctx, db, p)
		if stamp == "" || stamp == m.tried[id] || stamp == s.acpStampOf(id) {
			continue
		}
		m.tried[id] = stamp
		n, err := s.refreshACPModels(ctx, db, p, stamp)
		if err != nil {
			log.Printf("[ACP] Could not refresh the models of provider %s after its agent changed: %v", id, err)
			continue
		}
		log.Printf("[ACP] The agent of provider %s changed: %d models", id, n)
	}
}

// refreshACPModels is FetchModels' ACP half with nobody asking: an agent
// that offers no models keeps the list there is. It answers how many models
// are stored now.
func (s *Service) refreshACPModels(ctx context.Context, db *sql.DB, row *jsonx.Object, stamp string) (int, error) {
	list, er, err := s.fetchACP(ctx, db, row)
	if err != nil {
		return 0, err
	}
	if er != nil {
		return 0, errors.New(jsonx.ToString(er.body.Val("error")))
	}
	if len(list) == 1 && list[0].placeholder {
		return 0, errors.New("it offers no models")
	}
	id, _ := row.Val("id").(string)
	// Read again: the user may have edited the list while the agent started.
	if row, err = providerByID(ctx, db, id); err != nil {
		return 0, err
	}
	if row == nil {
		return 0, errors.New("it was deleted")
	}
	existing, err := existingModelMap(row.Val("availableModels"))
	if err != nil {
		return 0, err
	}
	merged := mergeFetched("acp", list, existing, row)
	all := make([]any, len(merged))
	for i, m := range merged {
		all[i] = m
	}
	cur, err := s.storeAvailable(ctx, db, id, validModels(all))
	if err != nil {
		return 0, err
	}
	if cur == nil {
		return 0, errors.New("it was deleted")
	}
	s.broadcast("provider_updated", cur)
	s.recordACPStamp(id, stamp)
	return len(all), nil
}

// acpStamps reads ACPStampsFile: provider id to the stamp of the harness its
// stored list came from.
func (s *Service) acpStamps() map[string]string {
	out := map[string]string{}
	if b, err := os.ReadFile(s.ACPStampsFile); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func (s *Service) acpStampOf(id string) string {
	s.stampMu.Lock()
	defer s.stampMu.Unlock()
	return s.acpStamps()[id]
}

func (s *Service) recordACPStamp(id, stamp string) {
	if s.ACPStampsFile == "" || stamp == "" {
		return
	}
	s.stampMu.Lock()
	defer s.stampMu.Unlock()
	stamps := s.acpStamps()
	if stamps[id] == stamp {
		return
	}
	stamps[id] = stamp
	b, err := json.MarshalIndent(stamps, "", "  ")
	if err == nil {
		err = os.WriteFile(s.ACPStampsFile, b, 0o644)
	}
	if err != nil {
		log.Printf("[ACP] Could not record which agent listed provider %s's models: %v", id, err)
	}
}
