package console

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	hubauth "github.com/revmcp/revmcp/hub/internal/auth"
	"github.com/revmcp/revmcp/hub/internal/channel"
	"github.com/revmcp/revmcp/hub/internal/config"
	"github.com/revmcp/revmcp/hub/internal/registry"
	"github.com/revmcp/revmcp/proto"
)

func TestConsoleUsesSeparateCredentials(t *testing.T) {
	const admin = "test-console-administrator"
	digest := sha256.Sum256([]byte(admin))
	verify, err := hubauth.NewAdminBearerVerifier(hex.EncodeToString(digest[:]))
	if err != nil {
		t.Fatal(err)
	}
	store, err := channel.Open(filepath.Join(t.TempDir(), "channels.json"), "test-agent-signing-key", "test-mcp-signing-key", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	reg := registry.New()
	cfg := config.ChannelsConfig{SigningSecret: "never-send-this-secret", Profiles: map[string]config.IssuePolicy{"sample": {Target: "app-*"}}}
	p, err := cfg.Resolve("sample", config.IssuePolicy{})
	if err != nil {
		t.Fatal(err)
	}
	var first channel.Detail
	for _, name := range []string{"one", "two"} {
		d, err := store.Issue(name, p)
		if err != nil {
			t.Fatal(err)
		}
		if name == "one" {
			first = d
		}
		entry, ok := reg.Reserve(d.ChannelID, proto.AgentInfo{TargetID: "app-01", Version: "next", Mode: proto.ModeReadOnly, NegotiatedProtocol: 2, FileTransferVersion: 100}, nil, time.Now().Add(-time.Hour))
		if !ok {
			t.Fatal("cannot reserve")
		}
		reg.Activate(d.ChannelID, entry.Info.TargetID, entry.Generation)
		reg.Reserve(d.ChannelID, proto.AgentInfo{TargetID: "app-pending"}, nil, time.Now())
	}
	mux := http.NewServeMux()
	Register(mux, "hub-test", cfg, store, reg, verify, hubauth.NewChannelBearerVerifier(store), false)
	get := func(path, token string, want int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/console/"+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("path %s status %d, want %d", path, w.Code, want)
		}
		if w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Error("missing security headers")
		}
		for _, s := range []string{admin, first.Bearer, first.Enrollment, cfg.SigningSecret, "app-pending"} {
			if strings.Contains(w.Body.String(), s) {
				t.Fatal("unexpected credential or pending target")
			}
		}
		return w.Body.String()
	}
	if !strings.Contains(get("", "", 200), "/console/assets/") {
		t.Fatal("missing bundle")
	}
	get("assets/", "", 404)
	if strings.TrimSpace(get("api/settings", "", 200)) != `{"allow_insecure_http":false}` {
		t.Fatal("unexpected public console settings")
	}
	get("api/overview", "", 401)
	get("api/overview", first.Bearer, 401)
	get("api/overview", first.Enrollment, 401)
	get("api/access", admin, 401)
	get("api/access", first.Enrollment, 401)
	body := get("api/access", first.Bearer, 200)
	if strings.Contains(body, "two") || !strings.Contains(body, `"channel":"one"`) {
		t.Fatal("incorrect channel")
	}
	var overview overview
	if err := json.Unmarshal([]byte(get("api/overview", admin, 200)), &overview); err != nil {
		t.Fatal(err)
	}
	if len(overview.Channels) != 2 || len(overview.Targets) != 2 || overview.Profiles["sample"].Target != "app-*" || overview.Protocol != proto.SupportedVersions() {
		t.Fatal("incomplete overview")
	}
	for i, target := range overview.Targets {
		if target.ID != "app-01" || target.Channel != overview.Channels[i].Name || target.FileTransfer || target.Protocol != 2 || target.Expires.After(time.Now()) {
			t.Fatal("incorrect target metadata")
		}
	}
	if _, err := store.Change("one", channel.MCP, false); err != nil {
		t.Fatal(err)
	}
	get("api/access", first.Bearer, 401)
}
