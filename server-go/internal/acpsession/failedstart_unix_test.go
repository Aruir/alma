//go:build !windows

package acpsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
)

// The parts of a shell agent. Its $1 is a file of the test's.
const (
	shInitialized = `read l; echo '{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{}}}'; `
	shOffersAuth  = `read l; echo '{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{},"authMethods":[{"id":"key"}]}}'; `
	shStubborn    = "trap '' TERM; "
	shHang        = "while :; do wait; done"
)

func shAgent(t *testing.T, script, file string) *ModelAgent {
	t.Helper()
	agent, err := ModelSpawn(ModelSpawnOptions{})(SpawnRequest{Command: "/bin/sh", Args: []string{"-c", script, "agent", file},
		Cwd: t.TempDir(), Config: SessionConfig{AuthMethodID: "key"}})
	if err != nil {
		t.Fatal(err)
	}
	return agent.(*ModelAgent)
}

// An agent that fails its start leaves nothing running, as one that got
// further does not. Nobody disposes the first: the thread keeps its session,
// and its next call starts another agent.
func TestFailedStartEndsTree(t *testing.T) {
	timedOut := func(err error) bool { return errors.Is(err, context.DeadlineExceeded) }
	refused := func(err error) bool {
		var re *acp.RequestError
		return errors.As(err, &re) && re.Code == -32000
	}
	exited := func(err error) bool {
		var ex *acp.ExitedError
		return errors.As(err, &ex) && ex.Code == 3
	}
	for _, c := range []struct {
		name, script string
		failed       func(error) bool
		dispose      bool
	}{
		{"agent ignores SIGTERM, hangs in session/new", shStubborn + shInitialized + shHang, timedOut, true},
		{"agent ignores SIGTERM, hangs in initialize", shStubborn + shHang, timedOut, false},
		{"agent ignores SIGTERM, refuses initialize",
			shStubborn + `read l; echo '{"jsonrpc":"2.0","id":0,"error":{"code":-32000,"message":"no"}}'; ` + shHang, refused, false},
		{"agent ignores SIGTERM, hangs in authenticate", shStubborn + shOffersAuth + shHang, timedOut, false},
		{"agent ignores SIGTERM, refuses authenticate",
			shStubborn + shOffersAuth + `read l; echo '{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"no"}}'; ` + shHang, refused, false},
		{"agent ends on SIGTERM, its child hangs, in session/new", shInitialized + shHang, timedOut, true},
		{"agent ends on SIGTERM, its child hangs, in initialize", shHang, timedOut, false},
		{"agent ends on SIGTERM, its child hangs, in authenticate", shOffersAuth + shHang, timedOut, false},
		{"agent exits before it answers, its child hangs", "read l; exit 3", exited, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			file := filepath.Join(t.TempDir(), "pids")
			agent := shAgent(t, `/bin/sleep 60 >/dev/null 2>&1 & echo $$ $! > "$1"; `+c.script, file)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, err := agent.Model().InitSession(ctx, nil)
			b, _ := os.ReadFile(file)
			tree := map[string]int{}
			for i, f := range strings.Fields(string(b)) {
				if pid, _ := strconv.Atoi(f); pid > 1 {
					tree[[]string{"the agent", "its child"}[i]] = pid
				}
			}
			defer func() {
				for _, pid := range tree {
					_ = syscall.Kill(pid, syscall.SIGKILL)
				}
			}()
			if len(tree) != 2 {
				t.Fatalf("pids %q", b)
			}
			if !c.failed(err) {
				t.Errorf("error %v", err)
			}
			if c.dispose {
				NewManager(ManagerDeps{}).DisposeLoose(agent)
			}
			for end := time.Now().Add(5 * time.Second); len(tree) > 0 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) { // the grace is 2 s
				for who, pid := range tree {
					if syscall.Kill(pid, 0) == syscall.ESRCH {
						delete(tree, who)
					}
				}
			}
			if len(tree) > 0 {
				t.Errorf("still running: %v", tree)
			}
		})
	}
}

// After a failed start the same model starts another agent.
func TestFailedStartConnectsAgain(t *testing.T) {
	script := `if [ ! -e "$1" ]; then : > "$1"; exec cat >/dev/null; fi; ` + shInitialized +
		`read l; echo '{"jsonrpc":"2.0","id":1,"result":{"sessionId":"second"}}'; exec cat >/dev/null`
	agent := shAgent(t, script, filepath.Join(t.TempDir(), "started"))
	defer NewManager(ManagerDeps{}).DisposeLoose(agent)
	for i, want := range []string{"", "second"} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, err := agent.Model().InitSession(ctx, nil)
		cancel()
		if got := agent.AgentSessionID(); (err == nil) != (want != "") || got != want {
			t.Fatalf("start %d: session %q, want %q: %v", i+1, got, want, err)
		}
	}
}
