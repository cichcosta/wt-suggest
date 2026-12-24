package localcomp

import (
	"context"
	"strings"
)

// Result contains the best local inline completion and which layer produced it.
type Result struct {
	Line       string
	Source     string
	Candidates []Candidate
}

// preferredTokens boosts frequently used everyday subcommands and flags when multiple
// candidates share the same prefix (e.g. `git st` -> `status`, `mise u` -> `use`).
var preferredTokens = map[string]int{
	"status": 100, "checkout": 95, "commit": 95, "push": 90, "pull": 90, "diff": 90,
	"log": 85, "branch": 85, "switch": 85, "merge": 80, "rebase": 80, "stash": 80,
	"install": 95, "use": 95, "upgrade": 90, "uninstall": 85, "list": 90, "ls": 85,
	"run": 95, "exec": 90, "build": 90, "test": 90, "logs": 90, "ps": 90,
	"start": 85, "stop": 85, "restart": 85, "enable": 80, "disable": 80,
	"create": 85, "delete": 80, "remove": 80, "update": 85, "search": 85,
	"global": 80, "tasks": 85, "doctor": 80, "config": 80, "completion": 75,
	"--global": 90, "--force": 80, "--verbose": 75, "--all": 85, "--json": 85,
	"--dry-run": 80, "--output": 80, "--format": 80, "--watch": 80,
}

// Complete attempts to complete a partial Zsh buffer locally using a 3-layer cascade:
//  1. Native dynamic CLI protocols (usage-argv / mise, Cobra __complete, Clap COMPLETE=zsh)
//  2. Optional homologated carapace-bin JSON backend (if installed and compatible)
//  3. Universal --help auto-introspector with per-binary disk cache
//
// All three layers run 100% locally (zero network calls) and therefore work even on VPN.
func Complete(ctx context.Context, buffer, cwd string) Result {
	pl, ok := ParseBuffer(buffer)
	if !ok {
		return Result{}
	}

	binPath, mtime, size, found := resolveBinary(pl.Command)
	var spec *BinarySpec
	if found {
		if cached, hit := loadBinarySpec(pl.Command, binPath, mtime, size); hit {
			spec = cached
		} else {
			spec = &BinarySpec{
				Command:     pl.Command,
				BinaryPath:  binPath,
				ModTimeUnix: mtime,
				Size:        size,
				Protocol:    detectProtocol(pl.Command, binPath),
			}
			saveBinarySpec(spec)
		}
	}

	// Layer 1: Native dynamic protocol (highest accuracy: reads mise.toml, kube contexts, etc.)
	if spec != nil && spec.Protocol != ProtoNone && spec.Protocol != ProtoUnknown {
		cands, src := queryNativeProtocol(ctx, spec.Protocol, spec.BinaryPath, pl, cwd)
		if best := pickBestCandidate(cands, pl.Current); best != "" {
			return Result{
				Line:       pl.PrefixBeforeCurrent + best,
				Source:     src,
				Candidates: cands,
			}
		}
	}

	// Layer 2: Optional homologated Carapace JSON backend (skipped gracefully if absent)
	caraInfo := DetectCarapace()
	if caraInfo.Installed && caraInfo.Compatible {
		cands := queryCarapace(ctx, caraInfo, pl, cwd)
		if best := pickBestCandidate(cands, pl.Current); best != "" {
			return Result{
				Line:       pl.PrefixBeforeCurrent + best,
				Source:     "carapace",
				Candidates: cands,
			}
		}
	}

	// Layer 3: Universal --help auto-introspector with disk cache
	if spec != nil {
		cands := queryHelpSpec(spec, pl)
		if best := pickBestCandidate(cands, pl.Current); best != "" {
			return Result{
				Line:       pl.PrefixBeforeCurrent + best,
				Source:     "help-cache",
				Candidates: cands,
			}
		}
	}

	return Result{}
}

// PromptHints returns a short grounded summary of cached subcommands/flags for a command
// so the cloud LLM fallback never hallucinates non-existent flags.
func PromptHints(buffer string) string {
	pl, ok := ParseBuffer(buffer)
	if !ok {
		return ""
	}
	binPath, mtime, size, found := resolveBinary(pl.Command)
	if !found {
		return ""
	}
	spec, hit := loadBinarySpec(pl.Command, binPath, mtime, size)
	if !hit || spec == nil || spec.Help == nil {
		return ""
	}

	var parts []string
	if len(spec.Help.Subcommands) > 0 {
		names := collectNames(spec.Help.Subcommands, 20)
		parts = append(parts, "subcommands: "+strings.Join(names, ", "))
	}
	if len(spec.Help.Flags) > 0 {
		flags := collectNames(spec.Help.Flags, 20)
		parts = append(parts, "flags: "+strings.Join(flags, ", "))
	}
	return strings.Join(parts, " | ")
}

func collectNames(cands []Candidate, limit int) []string {
	out := make([]string, 0, min(len(cands), limit))
	for _, c := range cands {
		out = append(out, c.Value)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// pickBestCandidate selects the single best inline ghost-text candidate for `current`.
// Every returned candidate is strictly longer than `current` and preserves `current` as its prefix.
func pickBestCandidate(cands []Candidate, current string) string {
	if len(cands) == 0 {
		return ""
	}

	wantFlag := strings.HasPrefix(current, "-")
	bestVal := ""
	bestScore := -100000

	for i, c := range cands {
		val := strings.TrimSpace(c.Value)
		if val == "" || len(val) <= len(current) {
			continue
		}
		if !strings.HasPrefix(val, current) {
			continue
		}
		// Never suggest internal/private completions unless the user explicitly typed "_".
		if strings.HasPrefix(val, "_") && !strings.HasPrefix(current, "_") {
			continue
		}
		// When user has not typed "-", avoid suggesting flags on a bare space unless nothing else exists.
		isFlag := strings.HasPrefix(val, "-")
		if !wantFlag && isFlag {
			continue
		}

		score := 0
		if boost, ok := preferredTokens[val]; ok {
			score += boost
		}
		// Deprioritize boilerplate flags like --help / --version when richer flags exist.
		if val == "--help" || val == "-h" || val == "--version" || val == "-V" || val == "help" {
			score -= 50
		}
		// Prefer full subcommands/long flags over terse 1-2 char aliases when typing a prefix.
		if len(val) >= 3 {
			score += 10
		}
		// Slight preference for earlier candidates returned by the CLI itself.
		score -= i

		if score > bestScore {
			bestScore = score
			bestVal = val
		}
	}

	return bestVal
}
