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

// An agent that refused in time is reported so, though reading the process
// list to end it goes past the try's time.
func TestDiscoverKeepsRefusalPastTimeout(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ps"), []byte("#!/bin/sh\nPATH=/usr/bin:/bin\nsleep 1.2\nexec ps \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for method, answers := range map[string]string{
		acp.MethodInitialize: `read l; echo '{"jsonrpc":"2.0","id":0,"error":{"code":-32000,"message":"invalid API key"}}'; read l`,
		acp.MethodAuthenticate: `read l; echo '{"jsonrpc":"2.0","id":0,"result":{"protocolVersion":1,"authMethods":[{"id":"key"}]}}'; ` +
			`read l; echo '{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"invalid API key"}}'; read l`,
	} {
		spawn, spawns := acp.SpawnFunc(acp.SpawnProcess), 0
		h := g442Host(t, &spawn, &spawns)
		_, err := h.DiscoverSession(context.Background(), ProbeLaunch{Command: "/bin/sh", Args: []string{"-c", answers}, Cwd: t.TempDir(),
			AuthMethodID: "key", Timeout: time.Second})
		if err == nil || err.Error() != "invalid API key" {
			t.Errorf("%s: %v", method, err)
		}
	}
}
