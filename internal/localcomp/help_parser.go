package localcomp

import (
	"bytes"
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// helpDeniedCommands lists commands that should never be probed with `--help` automatically.
var helpDeniedCommands = map[string]bool{
	"rm": true, "rmdir": true, "dd": true, "mkfs": true, "fdisk": true, "parted": true,
	"kill": true, "killall": true, "pkill": true, "reboot": true, "poweroff": true,
	"shutdown": true, "halt": true, "su": true, "sudo": true, "doas": true, "passwd": true,
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true,
	"vim": true, "nvim": true, "vi": true, "nano": true, "less": true, "more": true,
	"top": true, "htop": true, "btop": true, "ssh": true, "scp": true, "sftp": true,
	"python": true, "python3": true, "node": true, "lua": true, "irb": true,
	"cat": true, "head": true, "tail": true, "tee": true, "yes": true, "sleep": true,
}

func isHelpDenied(cmd string) bool {
	return helpDeniedCommands[cmd] || strings.HasPrefix(cmd, "mkfs.")
}

var (
	// Matches indented flag lines like: "  -g, --global    Write to global config"
	// or "      --output=<FILE>   Output path"
	longFlagRe  = regexp.MustCompile(`(?:^|[\s,\[|])(--[a-zA-Z0-9][a-zA-Z0-9_-]*)`)
	shortFlagRe = regexp.MustCompile(`^\s+(-[a-zA-Z0-9])(?:[\s,=]|$)`)
	// Matches indented subcommand rows inside a Commands/Subcommands section:
	// "  install, i    Install a tool"
	subcmdLineRe = regexp.MustCompile(`^\s{1,8}([a-zA-Z][a-zA-Z0-9:_-]{1,31})(?:,\s*[a-zA-Z0-9_-]+)?(?:\s{2,}|\t+)(.+)$`)
	// Matches section headers like "Commands:", "Available Commands:", "Options:", "Flags:"
	sectionHeaderRe = regexp.MustCompile(`(?i)^\s*(?:available\s+|core\s+|additional\s+|management\s+|plumbing\s+|porcelain\s+)?(subcommands?|commands?|actions?|options?|flags?|arguments?)\s*:?\s*$`)
)

// ParseHelpText extracts subcommands and flags from standard CLI `--help` output
// (supporting GNU, Clap, Cobra, Python argparse/click, and Node commander formats).
func ParseHelpText(text string) *HelpSpec {
	if strings.TrimSpace(text) == "" {
		return nil
	}

	var subcommands []Candidate
	var flags []Candidate
	seenSub := make(map[string]bool)
	seenFlag := make(map[string]bool)

	section := ""
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		if m := sectionHeaderRe.FindStringSubmatch(line); len(m) == 2 {
			hdr := strings.ToLower(m[1])
			switch {
			case strings.Contains(hdr, "command") || strings.Contains(hdr, "action"):
				section = "commands"
			case strings.Contains(hdr, "option") || strings.Contains(hdr, "flag"):
				section = "flags"
			default:
				section = "other"
			}
			continue
		}

		// A new non-indented heading resets the current section.
		if len(line) > 0 && line[0] != ' ' && line[0] != '\t' && strings.HasSuffix(trimmed, ":") {
			section = "other"
			continue
		}

		// Extract long flags anywhere on indented lines (or option lines).
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || section == "flags" {
			// Only scan the left portion before wide description gaps to avoid matching prose.
			flagZone := line
			if idx := strings.Index(line, "   "); idx > 4 {
				// Look for description column after initial indentation.
				nonSpace := len(line) - len(strings.TrimLeft(line, " \t"))
				if gap := strings.Index(line[nonSpace:], "  "); gap > 0 {
					flagZone = line[:nonSpace+gap]
				}
			}
			if strings.Contains(flagZone, "--") {
				desc := extractDescription(line)
				for _, m := range longFlagRe.FindAllStringSubmatch(flagZone, -1) {
					f := m[1]
					if !seenFlag[f] {
						seenFlag[f] = true
						flags = append(flags, Candidate{Value: f, Description: desc})
					}
				}
			}
			if m := shortFlagRe.FindStringSubmatch(line); len(m) == 2 {
				sf := m[1]
				if !seenFlag[sf] {
					seenFlag[sf] = true
					flags = append(flags, Candidate{Value: sf, Description: extractDescription(line)})
				}
			}
		}

		// Extract subcommands when inside a Commands/Subcommands section.
		if section == "commands" && !strings.HasPrefix(trimmed, "-") {
			if m := subcmdLineRe.FindStringSubmatch(line); len(m) == 3 {
				name := m[1]
				desc := strings.TrimSpace(m[2])
				if !seenSub[name] && isValidSubcommandName(name) {
					seenSub[name] = true
					subcommands = append(subcommands, Candidate{Value: name, Description: desc})
				}
			}
		}
	}

	if len(subcommands) == 0 && len(flags) == 0 {
		return nil
	}
	return &HelpSpec{
		Subcommands: subcommands,
		Flags:       flags,
		SubFlags:    make(map[string][]Candidate),
		SubCommands: make(map[string][]Candidate),
	}
}

func extractDescription(line string) string {
	trimmed := strings.TrimLeft(line, " \t")
	if idx := strings.Index(trimmed, "  "); idx > 0 {
		return strings.TrimSpace(trimmed[idx:])
	}
	if idx := strings.IndexByte(trimmed, '\t'); idx > 0 {
		return strings.TrimSpace(trimmed[idx:])
	}
	return ""
}

func isValidSubcommandName(name string) bool {
	if len(name) < 2 || len(name) > 32 {
		return false
	}
	lower := strings.ToLower(name)
	switch lower {
	case "usage", "options", "flags", "commands", "arguments", "examples", "note", "default":
		return false
	}
	return true
}

// introspectHelp runs `<bin> [subcmd...] --help` safely and parses its output.
func introspectHelp(binPath, cmd string, subPath []string) *HelpSpec {
	if isHelpDenied(cmd) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
	defer cancel()

	args := make([]string, 0, len(subPath)+1)
	args = append(args, subPath...)
	args = append(args, "--help")

	c := exec.CommandContext(ctx, binPath, args...)
	c.Stdin = nil
	c.Env = safeBaseEnv()
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	_ = c.Run() // Many CLIs exit 0 or 2 on --help; inspect combined output either way.

	text := stdout.String()
	if len(strings.TrimSpace(text)) < 20 {
		text = stderr.String()
	}
	if len(text) > 128*1024 {
		text = text[:128*1024]
	}
	return ParseHelpText(text)
}

// queryHelpSpec serves completions from the disk-cached `--help` introspector.
func queryHelpSpec(spec *BinarySpec, pl ParsedLine) []Candidate {
	if spec == nil || isHelpDenied(pl.Command) {
		return nil
	}

	dirty := false
	if spec.Help == nil {
		if hs := introspectHelp(spec.BinaryPath, pl.Command, nil); hs != nil {
			spec.Help = hs
			dirty = true
		} else {
			spec.Help = &HelpSpec{}
			dirty = true
		}
	}

	// Determine whether a leading subcommand is active (e.g. `gh pr --...` -> sub="pr").
	activeSub := ""
	for _, a := range pl.Args {
		if !strings.HasPrefix(a, "-") {
			activeSub = a
			break
		}
	}

	wantFlag := strings.HasPrefix(pl.Current, "-")
	var pool []Candidate

	if activeSub != "" {
		// Ensure subcommand help is lazily cached once.
		if spec.Help.SubFlags == nil {
			spec.Help.SubFlags = make(map[string][]Candidate)
		}
		if spec.Help.SubCommands == nil {
			spec.Help.SubCommands = make(map[string][]Candidate)
		}
		_, hasFlags := spec.Help.SubFlags[activeSub]
		_, hasSubs := spec.Help.SubCommands[activeSub]
		if !hasFlags && !hasSubs && isSubcommandKnown(spec.Help.Subcommands, activeSub) {
			if subHelp := introspectHelp(spec.BinaryPath, pl.Command, []string{activeSub}); subHelp != nil {
				spec.Help.SubFlags[activeSub] = subHelp.Flags
				spec.Help.SubCommands[activeSub] = subHelp.Subcommands
			} else {
				spec.Help.SubFlags[activeSub] = []Candidate{}
				spec.Help.SubCommands[activeSub] = []Candidate{}
			}
			dirty = true
		}

		if wantFlag {
			pool = append(pool, spec.Help.SubFlags[activeSub]...)
			pool = append(pool, spec.Help.Flags...)
		} else {
			pool = append(pool, spec.Help.SubCommands[activeSub]...)
		}
	} else {
		if wantFlag {
			pool = spec.Help.Flags
		} else {
			pool = spec.Help.Subcommands
		}
	}

	if dirty {
		saveBinarySpec(spec)
	}
	return pool
}

func isSubcommandKnown(subs []Candidate, target string) bool {
	for _, s := range subs {
		if s.Value == target {
			return true
		}
	}
	return false
}
