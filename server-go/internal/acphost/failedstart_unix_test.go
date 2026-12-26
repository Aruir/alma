//go:build !windows

package acphost

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yetone/alma/server-go/ai/acp"
)

// A throwaway agent that never answers initialize leaves nothing running.
func TestFailedProbeEndsTree(t *testing.T) {
	for name, run := range map[string]func(*Host, ProbeLaunch) error{
		"test": func(h *Host, l ProbeLaunch) error {
			ctx, cancel := context.WithTimeout(context.Background(), l.Timeout)
			defer cancel()
			_, err := h.ProbeSession(ctx, l)
			return err
		},
		"model discovery": func(h *Host, l ProbeLaunch) error {
			_, err := h.DiscoverSession(context.Background(), l)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			spawn, spawns := acp.SpawnFunc(acp.SpawnProcess), 0
			h := g442Host(t, &spawn, &spawns)
			file := filepath.Join(t.TempDir(), "pid")
			script := `/bin/sleep 60 >/dev/null 2>&1 & echo $! > "$1"; while :; do wait; done`
			err := run(h, ProbeLaunch{Command: "/bin/sh", Args: []string{"-c", script, "agent", file}, Cwd: t.TempDir(), Timeout: time.Second})
			if err == nil {
				t.Fatal("the agent answered")
			}
			b, _ := os.ReadFile(file)
			child, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatal(err)
			}
			for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
				if syscall.Kill(child, 0) == syscall.ESRCH {
					return
				}
			}
			_ = syscall.Kill(child, syscall.SIGKILL)
			t.Error("the agent's child is still running")
		})
	}
}
