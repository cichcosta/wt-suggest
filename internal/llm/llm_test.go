package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCleanCommand(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"```zsh\ngit push -u origin main\n```", "git push -u origin main"},
		{"`source ~/.zshrc`", "source ~/.zshrc"},
		{"$ echo hello", "echo hello"},
		{"NONE", ""},
		{"  none  ", ""},
	}
	for _, tc := range cases {
		if got := CleanCommand(tc.in); got != tc.want {
			t.Errorf("CleanCommand(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestClientQueryOpenAICompat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"source ~/.zshrc"}}]}`))
	}))
	defer srv.Close()

	client := NewClient(2 * time.Second)
	cmd, prov, err := client.Query(context.Background(), []ProviderConfig{
		{Name: "groq", APIKey: "test-key", BaseURL: srv.URL, Model: "llama-3.1-8b-instant"},
	}, "sys", "user")
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	if prov != "groq" || cmd != "source ~/.zshrc" {
		t.Fatalf("got (%q, %q), want (groq, source ~/.zshrc)", prov, cmd)
	}
}

func TestClientQueryGemini(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "gem-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"git add . && git commit -m \"init\""}]}}]}`))
	}))
	defer srv.Close()

	client := NewClient(2 * time.Second)
	cmd, prov, err := client.Query(context.Background(), []ProviderConfig{
		{Name: "gemini", APIKey: "gem-key", BaseURL: srv.URL, Model: "gemini-2.5-flash-lite"},
	}, "sys", "user")
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	if prov != "gemini" || cmd != `git add . && git commit -m "init"` {
		t.Fatalf("got (%q, %q)", prov, cmd)
	}
}
