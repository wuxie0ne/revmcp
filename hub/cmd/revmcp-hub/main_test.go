package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckConfigDoesNotStartHub(t *testing.T) {
	dir := t.TempDir()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	t.Setenv("TEST_HUB_ADDR", ln.Addr().String())
	configPath := filepath.Join(dir, "test.yaml")
	const sample = `listen: "${TEST_HUB_ADDR}"
agent_signing_secret: "test-config-agent-key"
audit_log_path: "AUDIT"
management:
  console: true
  allow_insecure_http: true
  hub_url: "http://${TEST_HUB_ADDR}"
  admin_token_sha256: "0000000000000000000000000000000000000000000000000000000000000000"
tokens:
  state_path: channels.json
  mcp_signing_secret: "test-config-mcp-key"
`
	for _, tc := range []struct {
		name, extra string
		flags       []string
		wantError   string
	}{
		{"valid", "", nil, ""},
		{"split", "", []string{"--tunnel-listen", "127.0.0.1:9443"}, ""},
		{"invalid port", "", []string{"--listen", "127.0.0.1:65536"}, "invalid TCP port"},
		{"missing port", "", []string{"--tunnel-listen", "localhost"}, "expected host:port"},
		{"unknown field", "unexpected: false", nil, "field unexpected not found"},
		{"second document", "---\nlisten: 0.0.0.0:8443", nil, "single YAML document"},
		{"key changes", "", []string{"--accept-signing-key-change"}, "cannot be combined"},
		{"stray arguments", "", []string{"typo"}, "positional arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(configPath, []byte(strings.Replace(sample, "AUDIT", filepath.Join(dir, "audit.jsonl"), 1)+tc.extra), 0600); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"--config", configPath, "--check-config"}, tc.flags...)
			err := runServe(args)
			if (err == nil) != (tc.wantError == "") || err != nil && !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("got %v, want %q", err, tc.wantError)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatalf("config check affected state, lock or audit files: %v %v", entries, err)
			}
		})
	}
}
