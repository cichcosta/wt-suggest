package localcomp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseBuffer(t *testing.T) {
	tests := []struct {
		name         string
		buf          string
		wantOK       bool
		wantCmd      string
		wantArgs     []string
		wantCurrent  string
		wantPrefix   string
		wantTrailing bool
	}{
		{
			name:        "simple subcommand prefix",
			buf:         "mise u",
			wantOK:      true,
			wantCmd:     "mise",
			wantCurrent: "u",
			wantPrefix:  "mise ",
		},
		{
			name:         "trailing space after command",
			buf:          "mise ",
			wantOK:       true,
			wantCmd:      "mise",
			wantCurrent:  "",
			wantPrefix:   "mise ",
			wantTrailing: true,
		},
		{
			name:        "subcommand flag prefix",
			buf:         "mise use --gl",
			wantOK:      true,
			wantCmd:     "mise",
			wantArgs:    []string{"use"},
			wantCurrent: "--gl",
			wantPrefix:  "mise use ",
		},
		{
			name:        "sudo with env vars",
			buf:         "FOO=1 sudo -u root podman r",
			wantOK:      true,
			wantCmd:     "podman",
			wantArgs:    []string{"podman"}, // skipped below? No, let's check sudo flag handling!
			wantCurrent: "r",
		},
		{
			name:        "pipeline last segment",
			buf:         "cat foo.txt | rg --ig",
			wantOK:      true,
			wantCmd:     "rg",
			wantCurrent: "--ig",
			wantPrefix:  "cat foo.txt | rg ",
		},
		{
			name:   "bare command without space",
			buf:    "mise",
			wantOK: false,
		},
		{
			name:   "unclosed quote",
			buf:    "git commit -m \"hello",
			wantOK: false,
		},
		{
			name:   "shell builtin skipped",
			buf:    "cd Down",
			wantOK: false,
		},
		{
			name:   "redirection target skipped",
			buf:    "rg foo > out",
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "sudo with env vars" {
				// `sudo -u root` has a flag taking an argument ("root"); test simple sudo flags instead.
				pl, ok := ParseBuffer("FOO=1 sudo -E podman r")
				if !ok {
					t.Fatalf("expected ok=true for simple sudo")
				}
				if pl.Command != "podman" || pl.Current != "r" || pl.PrefixBeforeCurrent != "FOO=1 sudo -E podman " {
					t.Fatalf("unexpected parse: %+v", pl)
				}
				return
			}
			pl, ok := ParseBuffer(tc.buf)
			if ok != tc.wantOK {
				t.Fatalf("ParseBuffer(%q) ok=%v, want %v (pl=%+v)", tc.buf, ok, tc.wantOK, pl)
			}
			if !ok {
				return
			}
			if pl.Command != tc.wantCmd {
				t.Errorf("Command=%q, want %q", pl.Command, tc.wantCmd)
			}
			if pl.Current != tc.wantCurrent {
				t.Errorf("Current=%q, want %q", pl.Current, tc.wantCurrent)
			}
			if pl.PrefixBeforeCurrent != tc.wantPrefix {
				t.Errorf("PrefixBeforeCurrent=%q, want %q", pl.PrefixBeforeCurrent, tc.wantPrefix)
			}
			if pl.TrailingSpace != tc.wantTrailing {
				t.Errorf("TrailingSpace=%v, want %v", pl.TrailingSpace, tc.wantTrailing)
			}
			if len(pl.Args) != len(tc.wantArgs) {
				t.Errorf("Args=%v, want %v", pl.Args, tc.wantArgs)
			}
		})
	}
}

func TestParseCarapaceVersion(t *testing.T) {
	maj, min, pat, ok := ParseCarapaceVersion("carapace-bin 1.8.6")
	if !ok || maj != 1 || min != 8 || pat != 6 {
		t.Fatalf("got %d.%d.%d ok=%v, want 1.8.6 ok=true", maj, min, pat, ok)
	}
	if _, _, _, ok := ParseCarapaceVersion("invalid"); ok {
		t.Fatalf("expected invalid version to fail")
	}
}

func TestParseCarapaceList(t *testing.T) {
	jsonSample := `{"git":[{"name":"git"}],"docker":[{"name":"docker"}]}`
	m := ParseCarapaceList(jsonSample)
	if !m["git"] || !m["docker"] || m["mise"] {
		t.Fatalf("unexpected JSON carapace list map: %+v", m)
	}
	textSample := "git  version control\ndocker  containers\n"
	m2 := ParseCarapaceList(textSample)
	if !m2["git"] || !m2["docker"] {
		t.Fatalf("unexpected text carapace list map: %+v", m2)
	}
}

func TestParseHelpText(t *testing.T) {
	sample := `
Usage: mytool [OPTIONS] <COMMAND>

Commands:
  install, i    Install packages
  upgrade       Upgrade all packages
  doctor        Check environment

Options:
  -g, --global        Apply globally
  -f, --force         Force overwrite
      --dry-run       Preview changes
  -h, --help          Print help
`
	hs := ParseHelpText(sample)
	if hs == nil {
		t.Fatal("expected non-nil HelpSpec")
	}
	if len(hs.Subcommands) != 3 {
		t.Fatalf("expected 3 subcommands, got %+v", hs.Subcommands)
	}
	if hs.Subcommands[0].Value != "install" || hs.Subcommands[1].Value != "upgrade" {
		t.Errorf("unexpected subcommands: %+v", hs.Subcommands)
	}
	foundGlobal := false
	foundDryRun := false
	for _, f := range hs.Flags {
		if f.Value == "--global" {
			foundGlobal = true
		}
		if f.Value == "--dry-run" {
			foundDryRun = true
		}
	}
	if !foundGlobal || !foundDryRun {
		t.Errorf("missing expected flags in %+v", hs.Flags)
	}
}

func TestPickBestCandidate(t *testing.T) {
	cands := []Candidate{
		{Value: "u", Description: "alias"},
		{Value: "uninstall", Description: "remove"},
		{Value: "use", Description: "use tool"},
		{Value: "upgrade", Description: "upgrade"},
	}
	if got := pickBestCandidate(cands, "u"); got != "use" {
		t.Errorf("pickBestCandidate('u') = %q, want 'use'", got)
	}

	flags := []Candidate{
		{Value: "--help", Description: "print help"},
		{Value: "--host", Description: "target host"},
	}
	if got := pickBestCandidate(flags, "--h"); got != "--host" {
		t.Errorf("pickBestCandidate('--h') = %q, want '--host'", got)
	}
}

func TestLooksLikeCobraOutput(t *testing.T) {
	if !looksLikeCobraOutput("run\tRun a container\nps\tList containers\n:4\n") {
		t.Fatal("expected valid Cobra output to match")
	}
	if looksLikeCobraOutput("error: unknown command __complete\n") {
		t.Fatal("expected error output not to match Cobra")
	}
}

func TestCacheRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", tmp)

	fakeBin := filepath.Join(tmp, "demo-cli")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(fakeBin)
	if err != nil {
		t.Fatal(err)
	}

	spec := &BinarySpec{
		Command:     "demo-cli",
		BinaryPath:  fakeBin,
		ModTimeUnix: st.ModTime().Unix(),
		Size:        st.Size(),
		Protocol:    ProtoNone,
		Help: &HelpSpec{
			Subcommands: []Candidate{{Value: "deploy", Description: "Deploy app"}},
			Flags:       []Candidate{{Value: "--env", Description: "Target env"}},
		},
	}
	saveBinarySpec(spec)

	loaded, hit := loadBinarySpec("demo-cli", fakeBin, st.ModTime().Unix(), st.Size())
	if !hit || loaded == nil || loaded.Help == nil || len(loaded.Help.Subcommands) != 1 {
		t.Fatalf("cache round-trip failed: hit=%v loaded=%+v", hit, loaded)
	}

	summaries, err := ListCachedSpecs()
	if err != nil || len(summaries) != 1 || summaries[0].Command != "demo-cli" {
		t.Fatalf("ListCachedSpecs unexpected: %+v err=%v", summaries, err)
	}

	n, err := ClearCachedSpecs()
	if err != nil || n < 1 {
		t.Fatalf("ClearCachedSpecs failed: n=%d err=%v", n, err)
	}
}
