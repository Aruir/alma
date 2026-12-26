package providers

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/alma/server-go/internal/jsonx"
)

// acpAgent is a harness whose version and model list a test changes.
type acpAgent struct {
	stamp   string
	session string
	err     error
	runs    int
	// during runs while the agent is asked, as a user's edit would.
	during func()
}

func sessionOffering(ids ...string) string {
	opts := make([]string, len(ids))
	for i, id := range ids {
		opts[i] = `{"value":"` + id + `","name":"` + strings.ToUpper(id) + `"}`
	}
	return `{"sessionId":"s","configOptions":[{"id":"model","category":"model","type":"select","options":[` + strings.Join(opts, ",") + `]}]}`
}

func acpRig(t *testing.T) (*rig, *acpAgent) {
	t.Helper()
	t.Setenv("ALMA_NODE_ACP_FETCH", "")
	r, a := newRig(t), &acpAgent{stamp: "v1", session: sessionOffering("old")}
	r.svc.Caps = g442Caps{}
	r.svc.ACPStampsFile = filepath.Join(t.TempDir(), "acp-model-stamps.json")
	r.svc.ACPStamp = func(context.Context, *sql.DB, *jsonx.Object) string { return a.stamp }
	r.svc.ACPDiscover = func(context.Context, *sql.DB, *jsonx.Object) (func() ([]byte, error), bool) {
		return func() ([]byte, error) {
			a.runs++
			if a.during != nil {
				a.during()
			}
			return []byte(a.session), a.err
		}, true
	}
	return r, a
}

func wantStored(t *testing.T, r *rig, id string, has, lacks string) {
	t.Helper()
	s := r.stored(t, id)
	if has != "" && !strings.Contains(s, has) {
		t.Errorf("stored lacks %s: %s", has, s)
	}
	if lacks != "" && strings.Contains(s, lacks) {
		t.Errorf("stored still has %s: %s", lacks, s)
	}
}

// An upgraded harness gets its model list fetched again, across restarts of
// Alma; one that did not change is not started.
func TestACPModelsRefreshAfterUpgrade(t *testing.T) {
	r, a := acpRig(t)
	ctx := context.Background()
	r.insert(t, map[string]any{"id": "a", "type": "acp", "acpCommand": "claude-code-acp", "models": `["old"]`})
	if code, o := r.fetchModels(t, "a"); code != 200 {
		t.Fatalf("fetch: %d %s", code, jsonx.MarshalString(o))
	}

	(&ACPModels{Service: r.svc}).Refresh(ctx)
	if a.runs != 1 {
		t.Fatalf("same version: agent started %d times, want the user's fetch alone", a.runs)
	}

	a.stamp, a.session = "v2", sessionOffering("new")
	m := &ACPModels{Service: r.svc} // Alma restarted
	m.Refresh(ctx)
	wantStored(t, r, "a", `"id":"new","name":"NEW"`, `"old"`)
	var enabled string
	if err := r.db.QueryRow(`select models from providers where id = 'a'`).Scan(&enabled); err != nil || enabled != `["old"]` {
		t.Errorf("the user's enabled models changed: %s %v", enabled, err)
	}

	m.Refresh(ctx)
	(&ACPModels{Service: r.svc}).Refresh(ctx)
	if a.runs != 2 {
		t.Fatalf("after the refresh: agent started %d times, want 2", a.runs)
	}
}

// A list stored before versions were kept may be stale already.
func TestACPModelsRefreshUnknownVersion(t *testing.T) {
	r, a := acpRig(t)
	a.session = sessionOffering("new")
	r.insert(t, map[string]any{"id": "a", "type": "acp", "acpCommand": "x-acp", "availableModels": `[{"id":"old"}]`})
	(&ACPModels{Service: r.svc}).Refresh(context.Background())
	wantStored(t, r, "a", `"new"`, `"old"`)
}

// A harness that fails, or offers no models, leaves the list as it is and is
// not started again at every check.
func TestACPModelsRefreshKeepsListOnFailure(t *testing.T) {
	for name, set := range map[string]func(*acpAgent){
		"fails":          func(a *acpAgent) { a.err = errors.New("not signed in") },
		"offers nothing": func(a *acpAgent) { a.session = `{"sessionId":"s"}` },
	} {
		t.Run(name, func(t *testing.T) {
			r, a := acpRig(t)
			set(a)
			r.insert(t, map[string]any{"id": "a", "type": "acp", "acpCommand": "x-acp", "availableModels": `[{"id":"old"}]`})
			m := &ACPModels{Service: r.svc}
			m.Refresh(context.Background())
			m.Refresh(context.Background())
			if s := r.stored(t, "a"); s != `[{"id":"old"}]` || a.runs != 1 {
				t.Fatalf("stored %s after %d runs", s, a.runs)
			}
			a.err, a.session = nil, sessionOffering("new")
			(&ACPModels{Service: r.svc}).Refresh(context.Background())
			wantStored(t, r, "a", `"new"`, `"old"`)
		})
	}
}

// What the user changes while the agent is asked is kept.
func TestACPModelsRefreshKeepsEditsMadeMeanwhile(t *testing.T) {
	r, a := acpRig(t)
	a.session = sessionOffering("m")
	r.insert(t, map[string]any{"id": "a", "type": "acp", "acpCommand": "x-acp", "availableModels": `[{"id":"m"}]`})
	a.during = func() {
		if _, err := r.db.Exec(`update providers set available_models = '[{"id":"m","capabilityOverrides":{"vision":true}},{"id":"mine","isManual":true}]' where id = 'a'`); err != nil {
			t.Error(err)
		}
	}
	(&ACPModels{Service: r.svc}).Refresh(context.Background())
	wantStored(t, r, "a", `"capabilityOverrides":{"vision":true}`, "")
	wantStored(t, r, "a", `{"id":"mine","isManual":true}`, "")
}

// Only an enabled ACP provider with a list that came from its agent is asked.
func TestACPModelsRefreshSkips(t *testing.T) {
	r, a := acpRig(t)
	list := `[{"id":"old"}]`
	r.insert(t, map[string]any{"id": "off", "type": "acp", "acpCommand": "x-acp", "availableModels": list, "enabled": 0})
	r.insert(t, map[string]any{"id": "empty", "type": "acp", "acpCommand": "x-acp"})
	r.insert(t, map[string]any{"id": "api", "type": "openai", "availableModels": list})
	r.insert(t, map[string]any{"id": "linked", "type": "acp", "acpCommand": "claude-code-acp", "acpApiProviderId": "api", "availableModels": list})
	(&ACPModels{Service: r.svc}).Refresh(context.Background())
	if a.runs != 0 {
		t.Errorf("started %d agents", a.runs)
	}
	r.insert(t, map[string]any{"id": "a", "type": "acp", "acpCommand": "x-acp", "availableModels": list})
	a.stamp = "" // the version could not be read
	(&ACPModels{Service: r.svc}).Refresh(context.Background())
	if a.runs != 0 {
		t.Errorf("started %d agents of an unknown version", a.runs)
	}
}
