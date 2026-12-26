package acpsession

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// stampHost is a host whose PATH is one folder.
func stampHost(t *testing.T) (h Host, bin string) {
	t.Helper()
	ClearClaudeVersionCache()
	ClearAcpProbeCaches()
	t.Cleanup(ClearClaudeVersionCache)
	t.Cleanup(ClearAcpProbeCaches)
	bin = filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	return fakeHost(t, map[string]string{"PATH": bin}), bin
}

// The stamp follows an upgrade of the user's Claude Code, which the adapter
// runs, and stays the same without one.
func TestHarnessStampClaudeCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a shell script")
	}
	h, bin := stampHost(t)
	writeAdapter(t, filepath.Join(h.AcpNpmCacheDir(), "_npx", "aaa"), "2.1.197")
	npx := []string{"-y", "acp-extension-claude"}
	stamp := func() string { return h.HarnessStamp("npx", npx, nil) }

	none := stamp()
	writeClaude(t, bin, "2.1.345")
	old := stamp()
	if none == "" || old == "" || old == none || stamp() != old {
		t.Fatalf("stamps: none %q, 2.1.345 %q, again %q", none, old, stamp())
	}
	cli := writeClaude(t, bin, "2.1.358")
	upgraded := stamp()
	if upgraded == old || upgraded == "" {
		t.Fatalf("2.1.358 has the stamp of 2.1.345: %q", upgraded)
	}
	if err := os.Chtimes(cli, time.Unix(0, 0), time.Unix(0, 0)); err != nil { // installed again, same version
		t.Fatal(err)
	}
	if got := stamp(); got != upgraded {
		t.Errorf("the same version has a new stamp")
	}
	writeExe(t, cli, []byte("#!/bin/sh\nexit 1\n"))
	if got := stamp(); got != "" {
		t.Errorf("an unreadable version has a stamp: %q", got)
	}
}

// Other harnesses: the installed file, or the package npx keeps.
func TestHarnessStampOthers(t *testing.T) {
	h, bin := stampHost(t)
	exe := filepath.Join(bin, "x-acp")
	writeExe(t, exe, []byte("one"))
	old := h.HarnessStamp(exe, []string{"acp"}, nil)
	if got := h.HarnessStamp(exe, []string{"acp"}, nil); got != old || got == "" {
		t.Errorf("unchanged file: %q then %q", old, got)
	}
	writeExe(t, exe, []byte("three"))
	if h.HarnessStamp(exe, []string{"acp"}, nil) == old {
		t.Error("a replaced file kept its stamp")
	}

	pkg := filepath.Join(h.AcpNpmCacheDir(), "_npx", "bbb", "node_modules", "@scope", "x", "package.json")
	for _, launch := range []SpawnableCommand{
		{"npx", []string{"-y", "@scope/x@latest", "--acp"}},
		cmdExe(`C:\node\npx.cmd`, []string{"-y", "@scope/x@latest", "--acp"}),
	} {
		writeExe(t, pkg, []byte(`{"version":"1.0.1"}`))
		old = h.HarnessStamp(launch.Command, launch.Args, nil)
		writeExe(t, pkg, []byte(`{"version":"1.0.2"}`))
		if got := h.HarnessStamp(launch.Command, launch.Args, nil); got == old {
			t.Errorf("%s: a newer package kept its stamp", launch.Command)
		}
	}
}
