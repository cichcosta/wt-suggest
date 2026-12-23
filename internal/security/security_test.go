package security

import (
	"strings"
	"testing"
)

func TestSanitizeRedactsSecretsAndANSI(t *testing.T) {
	in := "\x1b[32mcurl\x1b[0m -H 'Authorization: Bearer sk-supersecret123456' https://user:mypass@192.168.1.50/api --token ghp_abcdef1234567890 dev@company.com"
	out, blocked := Sanitize(in, 4500)
	if blocked {
		t.Fatalf("expected not blocked, got blocked")
	}
	for _, forbidden := range []string{"sk-supersecret", "mypass", "192.168.1.50", "ghp_abcdef", "dev@company.com", "\x1b["} {
		if strings.Contains(out, forbidden) {
			t.Errorf("sanitized output still contains %q: %s", forbidden, out)
		}
	}
	if !strings.Contains(out, "[PRIVATE_IP]") || !strings.Contains(out, "[EMAIL]") {
		t.Errorf("expected placeholders in output: %s", out)
	}
}

func TestSanitizeHardBlocksPrivateKey(t *testing.T) {
	in := "-----BEGIN OPENSSH PRIVATE KEY-----\nabc123\n-----END OPENSSH PRIVATE KEY-----"
	_, blocked := Sanitize(in, 4500)
	if !blocked {
		t.Fatalf("expected private key to be hard-blocked")
	}
}

func TestSanitizeHardBlocksEnvExport(t *testing.T) {
	_, blocked := Sanitize("export AWS_SECRET_KEY=supersecret", 4500)
	if !blocked {
		t.Fatalf("expected secret export to be hard-blocked")
	}
}
