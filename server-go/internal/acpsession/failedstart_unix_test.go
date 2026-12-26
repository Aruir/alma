//go:build !windows

package acpsession

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
)

// An agent that fails its start leaves nothing running, as one that got
// further does not. Nobody disposes the first: the thread keeps its session,
// and its next call starts another agent.
func TestFailedStartEndsTree(t *testing.T) {
	const (
		initialized = `read l; echo '{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{}}}'; `
		offersAuth  = `read l; echo '{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"agentCapabilities":{},"authMethods":[{"id":"key"}]}}'; `
		refusesAuth = offersAuth + `read l; echo '{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"no key"}}'; `
		stubborn    = "trap '' TERM; "
		hang        = "while :; do wait; done"
	)
	for _, c := range []struct {
		name, script    string
		dispose, exited bool
	}{
		{name: "agent ignores SIGTERM, hangs in session/new", script: stubborn + initialized + hang, dispose: true},
		{name: "agent ignores SIGTERM, hangs in initialize", script: stubborn + hang},
		{name: "agent ignores SIGTERM, hangs in authenticate", script: stubborn + offersAuth + hang},
		{name: "agent ignores SIGTERM, refuses authenticate", script: stubborn + refusesAuth + hang},
		{name: "agent ends on SIGTERM, its child hangs, in session/new", script: initialized + hang, dispose: true},
		{name: "agent ends on SIGTERM, its child hangs, in initialize", script: hang},
		{name: "agent ends on SIGTERM, its child hangs, in authenticate", script: offersAuth + hang},
		{name: "agent exits before it answers, its child hangs", script: "exit 3", exited: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			pids := filepath.Join(t.TempDir(), "pids")
			read := func() (out []int) {
				b, _ := os.ReadFile(pids)
				for _, f := range strings.Fields(string(b)) {
					pid, _ := strconv.Atoi(f)
					out = append(out, pid)
				}
				return out
			}
			t.Cleanup(func() {
				for _, pid := range read() {
					_ = osSignal(pid, SIGKILL)
				}
			})
			script := "/bin/sleep 60 >/dev/null 2>&1 & echo $$ $! > " + pids + "; " + c.script
			agent, err := ModelSpawn(ModelSpawnOptions{})(SpawnRequest{Command: "/bin/sh", Args: []string{"-c", script},
				Cwd: t.TempDir(), Config: SessionConfig{AuthMethodID: "key"}})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, err = agent.(*ModelAgent).Model().InitSession(ctx, nil)
			if err == nil {
				t.Fatal("the agent answered")
			}
			if ex := (*acp.ExitedError)(nil); errors.As(err, &ex) != c.exited || c.exited && ex.Code != 3 {
				t.Errorf("error %v", err)
			}
			if c.dispose {
				NewManager(ManagerDeps{}).DisposeLoose(agent)
			}
			tree := read()
			if len(tree) != 2 {
				t.Fatalf("pids %v", tree)
			}
			var left []string
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) { // the grace is 2 s
				left = nil
				for _, pr := range ListProcessesDetailed() {
					if i := slices.Index(tree, pr.Pid); i >= 0 {
						left = append(left, []string{"the agent", "its child"}[i])
					}
				}
				if left == nil {
					return
				}
			}
			t.Errorf("still running: %v", left)
		})
	}
}
