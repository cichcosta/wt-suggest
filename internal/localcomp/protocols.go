package localcomp

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Candidate represents a single completion option returned by any local layer.
type Candidate struct {
	Value       string `json:"value"`
	Description string `json:"description,omitempty"`
}

// knownUsageArgv lists CLIs known to implement the usage-argv `__complete_word__` protocol.
var knownUsageArgv = map[string]bool{
	"mise":  true,
	"usage": true,
}

// knownCobra lists popular Go Cobra CLIs that implement `__complete`.
var knownCobra = map[string]bool{
	"podman":  true,
	"gh":      true,
	"kubectl": true,
	"helm":    true,
	"hugo":    true,
	"docker":  true,
	"nerdctl": true,
	"k9s":     true,
	"kind":    true,
	"minikube": true,
	"skaffold": true,
	"stern":   true,
	"flux":    true,
	"argocd":  true,
	"cilium":  true,
	"cosign":  true,
	"goreleaser": true,
	"cobra-cli": true,
	"ollama":  true,
	"atuin":   false,
}

// knownClapDynamic lists modern Rust CLIs supporting `COMPLETE=zsh` dynamic completions.
var knownClapDynamic = map[string]bool{
	"rustup": false, // static by default; probed only if explicitly supported
}

// detectProtocol identifies the native dynamic completion protocol supported by a CLI.
// It uses fast known-CLI mappings first and falls back to safe binary/help probes.
func detectProtocol(cmd, binPath string) ProtocolKind {
	if knownUsageArgv[cmd] {
		return ProtoUsageArgv
	}
	if v, ok := knownCobra[cmd]; ok {
		if v {
			return ProtoCobra
		}
		return ProtoNone
	}
	if v, ok := knownClapDynamic[cmd]; ok {
		if v {
			return ProtoClap
		}
		return ProtoNone
	}

	// Fast binary signature check (read up to 4 MiB safely? No — avoid reading huge binaries;
	// instead only probe safe non-destructive commands with a tight timeout).
	if isHelpDenied(cmd) {
		return ProtoNone
	}

	// Probe Cobra `__complete ""` only if the command responds cleanly with a `:N` directive line.
	ctx, cancel := context.WithTimeout(context.Background(), 220*time.Millisecond)
	defer cancel()
	out, err := runSafeCmd(ctx, "", binPath, "__complete", "")
	if err == nil && looksLikeCobraOutput(out) {
		return ProtoCobra
	}

	return ProtoNone
}

func looksLikeCobraOutput(out string) bool {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return false
	}
	last := strings.TrimSpace(lines[len(lines)-1])
	if !strings.HasPrefix(last, ":") || len(last) < 2 {
		return false
	}
	_, err := strconv.Atoi(last[1:])
	return err == nil
}

// queryNativeProtocol queries a CLI's built-in dynamic completion engine.
func queryNativeProtocol(ctx context.Context, proto ProtocolKind, binPath string, pl ParsedLine, cwd string) ([]Candidate, string) {
	switch proto {
	case ProtoUsageArgv:
		return queryUsageArgv(ctx, binPath, pl, cwd), "native:usage-argv"
	case ProtoCobra:
		return queryCobra(ctx, binPath, pl, cwd), "native:cobra"
	case ProtoClap:
		return queryClap(ctx, binPath, pl, cwd), "native:clap"
	default:
		return nil, ""
	}
}

// queryUsageArgv invokes `<bin> __complete_word__ --shell zsh --line <segment>` (e.g. mise).
func queryUsageArgv(ctx context.Context, binPath string, pl ParsedLine, cwd string) []Candidate {
	qctx, cancel := context.WithTimeout(ctx, 450*time.Millisecond)
	defer cancel()

	out, err := runSafeCmd(qctx, cwd, binPath, "__complete_word__", "--shell", "zsh", "--line", pl.Segment)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}

	var candidates []Candidate
	seen := make(map[string]bool)
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" || strings.HasPrefix(line, "\x01") {
			// Skip empty lines and file/dir directive markers (\x01files, \x01dirs, etc.).
			continue
		}
		parts := strings.Split(line, "\t")
		val := strings.TrimSpace(parts[0])
		if val == "" {
			continue
		}
		desc := ""
		if len(parts) >= 2 {
			desc = strings.TrimSpace(parts[1])
		}
		if !seen[val] {
			seen[val] = true
			candidates = append(candidates, Candidate{Value: val, Description: desc})
		}
	}
	return candidates
}

// queryCobra invokes `<bin> __complete <args...> <current>` (Cobra Go CLIs).
func queryCobra(ctx context.Context, binPath string, pl ParsedLine, cwd string) []Candidate {
	qctx, cancel := context.WithTimeout(ctx, 450*time.Millisecond)
	defer cancel()

	cmdArgs := make([]string, 0, len(pl.Args)+2)
	cmdArgs = append(cmdArgs, "__complete")
	cmdArgs = append(cmdArgs, pl.Args...)
	cmdArgs = append(cmdArgs, pl.Current)

	out, err := runSafeCmd(qctx, cwd, binPath, cmdArgs...)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}

	lines := strings.Split(strings.TrimRight(out, "\r\n"), "\n")
	if len(lines) == 0 {
		return nil
	}
	// Cobra ends output with a directive line such as ":4" or ":0".
	last := strings.TrimSpace(lines[len(lines)-1])
	if strings.HasPrefix(last, ":") {
		if _, err := strconv.Atoi(last[1:]); err == nil {
			lines = lines[:len(lines)-1]
		}
	}

	var candidates []Candidate
	seen := make(map[string]bool)
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		val := line
		desc := ""
		if tab := strings.IndexByte(line, '\t'); tab >= 0 {
			val = strings.TrimSpace(line[:tab])
			desc = strings.TrimSpace(line[tab+1:])
		}
		if val == "" || seen[val] {
			continue
		}
		seen[val] = true
		candidates = append(candidates, Candidate{Value: val, Description: desc})
	}
	return candidates
}

// queryClap invokes `COMPLETE=zsh _CLAP_COMPLETE_INDEX=<idx> <bin> -- <cmd> <args...> <current>`.
func queryClap(ctx context.Context, binPath string, pl ParsedLine, cwd string) []Candidate {
	qctx, cancel := context.WithTimeout(ctx, 450*time.Millisecond)
	defer cancel()

	words := make([]string, 0, len(pl.Args)+3)
	words = append(words, "--", pl.Command)
	words = append(words, pl.Args...)
	words = append(words, pl.Current)
	compIdx := len(pl.Args) + 1

	cmd := exec.CommandContext(qctx, binPath, words...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Stdin = nil
	cmd.Env = append(safeBaseEnv(),
		"COMPLETE=zsh",
		"_CLAP_COMPLETE_INDEX="+strconv.Itoa(compIdx),
	)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil
	}

	var candidates []Candidate
	seen := make(map[string]bool)
	for _, rawLine := range strings.Split(stdout.String(), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		val := line
		desc := ""
		if sep := strings.IndexByte(line, ':'); sep > 0 {
			val = strings.TrimSpace(line[:sep])
			desc = strings.TrimSpace(line[sep+1:])
		}
		if val == "" || seen[val] {
			continue
		}
		seen[val] = true
		candidates = append(candidates, Candidate{Value: val, Description: desc})
	}
	return candidates
}

// runSafeCmd executes a read-only CLI completion/help probe with sanitized non-interactive env.
func runSafeCmd(ctx context.Context, cwd, binPath string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, binPath, args...)
	if cwd != "" {
		cmd.Dir = cwd
	}
	cmd.Stdin = nil
	cmd.Env = safeBaseEnv()
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	return stdout.String(), err
}

func safeBaseEnv() []string {
	env := os.Environ()
	return append(env, "NO_COLOR=1", "CLICOLOR=0", "PAGER=cat", "TERM=dumb")
}
