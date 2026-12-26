package acpsession

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"slices"
	"strings"
)

// HarnessStamp changes when the harness a resolved launch starts is
// upgraded: its file, the packages npx keeps for it, and the CLI an adapter
// runs in turn (Claude Code by its version, Antigravity by its file). ""
// when Claude Code's version can't be read. Hashed, as args may
// hold a key.
func (h Host) HarnessStamp(command string, args []string, apiEnv map[string]*string) string {
	parts := append([]string{command}, args...)
	program, rest := command, args
	if command == "cmd.exe" && len(args) > 4 { // cmdExe's wrapper
		program, rest = args[4], args[5:]
	}
	parts = append(parts, fileFingerprint(program))
	if len(rest) > 0 && jsScriptRE.MatchString(rest[0]) { // node <script>
		parts = append(parts, fileFingerprint(rest[0]))
	}
	if IsNpxCommand(program) && len(rest) > 1 && rest[0] == "-y" {
		parts = append(parts, h.npxCachedVersions(rest[1])...)
	}
	env := h.BuildAcpEnv(command, apiEnv, args)
	if bin := env["AGY_BIN"]; bin != "" {
		parts = append(parts, fileFingerprint(bin))
	}
	if ClaudeAdapterLaunch(command, args) != nil {
		_, pathValue := h.AugmentedAcpPath()
		cli := env["CLAUDE_CODE_EXECUTABLE"]
		if cli == "" {
			cli = h.getenv("CLAUDE_CODE_EXECUTABLE")
		}
		if cli == "" {
			cli = h.FindUserClaudeCli(pathValue)
		}
		if cli != "" {
			version := h.ProbeClaudeCliVersion(cli, pathValue)
			if version == "" {
				return ""
			}
			parts = append(parts, cli, version)
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// npxCachedVersions is the versions of spec's package in Alma's npx cache.
func (h Host) npxCachedVersions(spec string) []string {
	name := spec
	if i := strings.LastIndex(spec, "@"); i > 0 {
		name = spec[:i]
	}
	root := filepath.Join(h.AcpNpmCacheDir(), "_npx")
	dirs, _ := readDirNames(root)
	var out []string
	for _, d := range dirs {
		pkg := readJSONObject(filepath.Join(root, d, "node_modules", filepath.FromSlash(name), "package.json"))
		if v, _ := pkg["version"].(string); v != "" {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}
