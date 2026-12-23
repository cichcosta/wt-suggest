package filter

import "testing"

func TestShouldTriggerNext(t *testing.T) {
	cases := []struct {
		name   string
		cmd    string
		exit   int
		screen string
		want   bool
	}{
		{"failed command always triggers", "git psh", 1, "git: 'psh' is not a git command", true},
		{"trivial ls with ok output skips", "ls -la", 0, "total 12\ndrwxr-xr-x 2 henry", false},
		{"trivial clear skips", "clear", 0, "", false},
		{"brew next steps triggers", "brew install foo", 0, "==> Next steps:\n  echo 'export PATH=\"/opt/foo/bin:$PATH\"' >> ~/.zshrc", true},
		{"git status untracked triggers", "git status", 0, "Untracked files:\n  main.go", true},
		{"ctrl-c exit 130 skips on trivial", "ls", 130, "^C", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ShouldTriggerNext(tc.cmd, tc.exit, tc.screen)
			if got != tc.want {
				t.Errorf("ShouldTriggerNext(%q, %d) = %v, want %v", tc.cmd, tc.exit, got, tc.want)
			}
		})
	}
}
