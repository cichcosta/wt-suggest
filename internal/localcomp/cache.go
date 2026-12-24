package localcomp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"time"
)

// ProtocolKind identifies which native completion mechanism a CLI binary supports.
type ProtocolKind string

const (
	ProtoUnknown   ProtocolKind = ""
	ProtoUsageArgv ProtocolKind = "usage-argv"
	ProtoCobra     ProtocolKind = "cobra"
	ProtoClap      ProtocolKind = "clap"
	ProtoNone      ProtocolKind = "none"
)

// HelpSpec stores parsed subcommands and flags extracted from a CLI's `--help` output.
type HelpSpec struct {
	Subcommands []Candidate            `json:"subcommands,omitempty"`
	Flags       []Candidate            `json:"flags,omitempty"`
	SubFlags    map[string][]Candidate `json:"sub_flags,omitempty"`
	SubCommands map[string][]Candidate `json:"sub_commands,omitempty"`
}

// BinarySpec is the persisted per-binary cache entry stored in ~/.cache/wt-suggest/specs/.
type BinarySpec struct {
	Command     string       `json:"command"`
	BinaryPath  string       `json:"binary_path"`
	ModTimeUnix int64        `json:"mtime_unix"`
	Size        int64        `json:"size"`
	Protocol    ProtocolKind `json:"protocol"`
	Help        *HelpSpec    `json:"help,omitempty"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

// SpecSummary is used by `wt-suggest specs list` and `wt-suggest status`.
type SpecSummary struct {
	Command    string
	Protocol   ProtocolKind
	SubCount   int
	FlagCount  int
	BinaryPath string
	UpdatedAt  time.Time
}

// CacheDir returns the persistent cache directory for wt-suggest CLI specs.
func CacheDir() (string, error) {
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".cache")
	}
	dir := filepath.Join(base, "wt-suggest", "specs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// resolveBinary finds the absolute path and file metadata of a command in PATH.
func resolveBinary(cmd string) (path string, mtime int64, size int64, ok bool) {
	p, err := exec.LookPath(cmd)
	if err != nil {
		return "", 0, 0, false
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return "", 0, 0, false
	}
	return p, st.ModTime().Unix(), st.Size(), true
}

func specFilePath(dir, cmd, binPath string) string {
	h := sha256.Sum256([]byte(cmd + "\x00" + binPath))
	safeCmd := sanitizeFilename(cmd)
	return filepath.Join(dir, safeCmd+"-"+hex.EncodeToString(h[:6])+".json")
}

func sanitizeFilename(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			out = append(out, c)
		} else {
			out = append(out, '_')
		}
	}
	if len(out) == 0 {
		return "cmd"
	}
	return string(out)
}

// loadBinarySpec loads a cached BinarySpec if it still matches the binary's mtime and size.
func loadBinarySpec(cmd, binPath string, mtime, size int64) (*BinarySpec, bool) {
	dir, err := CacheDir()
	if err != nil {
		return nil, false
	}
	b, err := os.ReadFile(specFilePath(dir, cmd, binPath))
	if err != nil {
		return nil, false
	}
	var spec BinarySpec
	if err := json.Unmarshal(b, &spec); err != nil {
		return nil, false
	}
	if spec.BinaryPath != binPath || spec.ModTimeUnix != mtime || spec.Size != size {
		return nil, false
	}
	return &spec, true
}

// saveBinarySpec atomically writes a BinarySpec to disk.
func saveBinarySpec(spec *BinarySpec) {
	if spec == nil || spec.BinaryPath == "" {
		return
	}
	dir, err := CacheDir()
	if err != nil {
		return
	}
	spec.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return
	}
	target := specFilePath(dir, spec.Command, spec.BinaryPath)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err == nil {
		_ = os.Rename(tmp, target)
	}
}

// ListCachedSpecs returns summaries for all cached CLI specs on disk.
func ListCachedSpecs() ([]SpecSummary, error) {
	dir, err := CacheDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []SpecSummary
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		if e.Name() == "carapace-completers.json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var spec BinarySpec
		if err := json.Unmarshal(b, &spec); err != nil || spec.Command == "" {
			continue
		}
		subCount := 0
		flagCount := 0
		if spec.Help != nil {
			subCount = len(spec.Help.Subcommands)
			flagCount = len(spec.Help.Flags)
		}
		out = append(out, SpecSummary{
			Command:    spec.Command,
			Protocol:   spec.Protocol,
			SubCount:   subCount,
			FlagCount:  flagCount,
			BinaryPath: spec.BinaryPath,
			UpdatedAt:  spec.UpdatedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Command < out[j].Command
	})
	return out, nil
}

// ClearCachedSpecs removes all cached CLI specs and the cached Carapace list.
func ClearCachedSpecs() (int, error) {
	dir, err := CacheDir()
	if err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err == nil {
			removed++
		}
	}
	return removed, nil
}

// InspectCommand loads or builds the cached BinarySpec for a given CLI name.
func InspectCommand(cmd string) (*BinarySpec, error) {
	binPath, mtime, size, ok := resolveBinary(cmd)
	if !ok {
		return nil, os.ErrNotExist
	}
	if spec, hit := loadBinarySpec(cmd, binPath, mtime, size); hit {
		return spec, nil
	}
	spec := &BinarySpec{
		Command:     cmd,
		BinaryPath:  binPath,
		ModTimeUnix: mtime,
		Size:        size,
		Protocol:    detectProtocol(cmd, binPath),
	}
	if hs := introspectHelp(binPath, cmd, nil); hs != nil {
		spec.Help = hs
	}
	saveBinarySpec(spec)
	return spec, nil
}
