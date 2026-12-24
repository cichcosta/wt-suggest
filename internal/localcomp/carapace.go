package localcomp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// HomologatedCarapaceVersion is the exact version tested and recommended by wt-suggest.
const HomologatedCarapaceVersion = "1.8.6"

// SupportedCarapaceMajor defines the compatible major version for Carapace's `export` JSON schema.
const SupportedCarapaceMajor = 1

// CarapaceInfo describes the detected optional carapace-bin installation.
type CarapaceInfo struct {
	Installed      bool
	Disabled       bool
	Path           string
	RawVersion     string
	Major          int
	Minor          int
	Patch          int
	Compatible     bool
	Warning        string
	CompleterCount int
}

type carapaceExportResponse struct {
	Version string `json:"version"`
	Values  []struct {
		Value       string `json:"value"`
		Display     string `json:"display"`
		Description string `json:"description"`
		Tag         string `json:"tag"`
	} `json:"values"`
}

type carapaceListCache struct {
	Version    string          `json:"version"`
	Completers map[string]bool `json:"completers"`
}

var semverRe = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// ParseCarapaceVersion parses a `carapace --version` string (e.g. "carapace-bin 1.8.6").
func ParseCarapaceVersion(raw string) (major, minor, patch int, ok bool) {
	m := semverRe.FindStringSubmatch(raw)
	if len(m) != 4 {
		return 0, 0, 0, false
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	pat, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return maj, min, pat, true
}

// DetectCarapace checks whether the optional `carapace` binary is installed and compatible.
// wt-suggest never requires carapace; if missing or incompatible, local completion continues cleanly.
func DetectCarapace() CarapaceInfo {
	if os.Getenv("WT_DISABLE_CARAPACE") == "1" {
		return CarapaceInfo{Disabled: true}
	}
	p, err := exec.LookPath("carapace")
	if err != nil {
		return CarapaceInfo{Installed: false}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	out, err := runSafeCmd(ctx, "", p, "--version")
	raw := strings.TrimSpace(out)
	if err != nil || raw == "" {
		return CarapaceInfo{
			Installed:  true,
			Path:       p,
			Compatible: false,
			Warning:    "could not read carapace --version; skipping optional backend",
		}
	}

	maj, min, pat, ok := ParseCarapaceVersion(raw)
	if !ok {
		return CarapaceInfo{
			Installed:  true,
			Path:       p,
			RawVersion: raw,
			Compatible: false,
			Warning:    fmt.Sprintf("unrecognized carapace version %q; expected %d.x", raw, SupportedCarapaceMajor),
		}
	}

	info := CarapaceInfo{
		Installed:  true,
		Path:       p,
		RawVersion: raw,
		Major:      maj,
		Minor:      min,
		Patch:      pat,
	}

	if maj == SupportedCarapaceMajor {
		info.Compatible = true
	} else if os.Getenv("WT_CARAPACE_ALLOW_UNVERIFIED") == "1" {
		info.Compatible = true
		info.Warning = fmt.Sprintf("unverified major version %d.%d.%d (forced via WT_CARAPACE_ALLOW_UNVERIFIED=1)", maj, min, pat)
	} else {
		info.Compatible = false
		info.Warning = fmt.Sprintf("version %d.%d.%d is outside tested %d.x range (homologated: %s); skipped for safety",
			maj, min, pat, SupportedCarapaceMajor, HomologatedCarapaceVersion)
	}

	if info.Compatible {
		if m := loadOrBuildCarapaceList(info); m != nil {
			info.CompleterCount = len(m)
		}
	}
	return info
}

func loadOrBuildCarapaceList(info CarapaceInfo) map[string]bool {
	dir, err := CacheDir()
	cachePath := ""
	if err == nil {
		cachePath = filepath.Join(dir, "carapace-completers.json")
		if b, rerr := os.ReadFile(cachePath); rerr == nil {
			var cached carapaceListCache
			if json.Unmarshal(b, &cached) == nil && cached.Version == info.RawVersion && len(cached.Completers) > 0 {
				return cached.Completers
			}
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := runSafeCmd(ctx, "", info.Path, "--list")
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}

	completers := ParseCarapaceList(out)
	if len(completers) == 0 {
		return nil
	}

	if cachePath != "" {
		data, err := json.Marshal(carapaceListCache{
			Version:    info.RawVersion,
			Completers: completers,
		})
		if err == nil {
			tmp := cachePath + ".tmp"
			if os.WriteFile(tmp, data, 0o600) == nil {
				_ = os.Rename(tmp, cachePath)
			}
		}
	}
	return completers
}

// ParseCarapaceList parses `carapace --list` output (JSON object in v1.x, or line-based fallback).
func ParseCarapaceList(raw string) map[string]bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}

	// Carapace v1.x emits a JSON object keyed by completer command name.
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && len(obj) > 0 {
			out := make(map[string]bool, len(obj))
			for k := range obj {
				if k != "" {
					out[k] = true
				}
			}
			return out
		}
	}

	// Fallback for plain text line-per-completer output.
	out := make(map[string]bool, 1024)
	for _, line := range strings.Split(trimmed, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] != "" {
			out[fields[0]] = true
		}
	}
	return out
}

// queryCarapace invokes `carapace <cmd> export <cmd> <args...> <current>` as a pure JSON backend.
// It never hooks into Zsh's Tab completion and fails silently if carapace is missing or incompatible.
func queryCarapace(ctx context.Context, info CarapaceInfo, pl ParsedLine, cwd string) []Candidate {
	if !info.Installed || !info.Compatible || info.Disabled {
		return nil
	}
	// Never query carapace for itself or unknown commands not present in its completer catalog.
	if pl.Command == "carapace" || pl.Command == "_carapace" {
		return nil
	}
	completers := loadOrBuildCarapaceList(info)
	if len(completers) > 0 && !completers[pl.Command] {
		return nil
	}

	qctx, cancel := context.WithTimeout(ctx, 450*time.Millisecond)
	defer cancel()

	cmdArgs := make([]string, 0, len(pl.Args)+4)
	cmdArgs = append(cmdArgs, pl.Command, "export", pl.Command)
	cmdArgs = append(cmdArgs, pl.Args...)
	cmdArgs = append(cmdArgs, pl.Current)

	out, err := runSafeCmd(qctx, cwd, info.Path, cmdArgs...)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}

	var resp carapaceExportResponse
	if err := json.Unmarshal([]byte(out), &resp); err != nil {
		return nil
	}

	var candidates []Candidate
	seen := make(map[string]bool)
	for _, item := range resp.Values {
		val := strings.TrimSpace(item.Value)
		if val == "" || seen[val] {
			continue
		}
		seen[val] = true
		candidates = append(candidates, Candidate{
			Value:       val,
			Description: strings.TrimSpace(item.Description),
		})
	}
	return candidates
}
