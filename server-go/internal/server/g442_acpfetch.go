package server

import (
	"context"
	"database/sql"
	"os"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
)

// G442: POST /api/providers/:id/models/fetch for an ACP provider, the
// agent's session run by the Go ACP host as the provider test's is.

// acpDiscoverGo is providers' ACPDiscover hook: false while Node owns the
// ACP agents or where the provider is not one Go reads the same way.
func (s *Server) acpDiscoverGo(ctx context.Context, db *sql.DB, row *jsonx.Object) (func() ([]byte, error), bool) {
	host := s.ACP
	if host == nil {
		return nil, false
	}
	byID := func(ctx context.Context, id string) (*jsonx.Object, error) { return providers.ByID(ctx, db, id) }
	l, ok := acpLaunch(ctx, row, byID, acpPrepHost(), os.Getwd, true)
	if !ok {
		return nil, false
	}
	return func() ([]byte, error) { return host.DiscoverSession(context.WithoutCancel(ctx), l) }, true
}

// acpStampGo is providers' ACPStamp hook: the stamp of the agent
// acpDiscoverGo would start.
func (s *Server) acpStampGo(ctx context.Context, db *sql.DB, row *jsonx.Object) string {
	byID := func(ctx context.Context, id string) (*jsonx.Object, error) { return providers.ByID(ctx, db, id) }
	host := acpPrepHost()
	l, ok := acpLaunch(ctx, row, byID, host, os.Getwd, true)
	if !ok {
		return ""
	}
	return host.HarnessStamp(l.Command, l.Args, l.APIEnv)
}

// codexCatalogFile is codexCatalogPath() as Node's process sees it.
func (s *Server) codexCatalogFile() string {
	return providers.CodexCatalogPath(s.nodeGetenv("CODEX_HOME"), s.nodeHome())
}
