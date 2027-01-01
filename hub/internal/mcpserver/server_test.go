package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	hubauth "github.com/revmcp/revmcp/hub/internal/auth"
	"github.com/revmcp/revmcp/hub/internal/channel"
	"github.com/revmcp/revmcp/hub/internal/policy"
	"github.com/revmcp/revmcp/hub/internal/registry"
	"github.com/revmcp/revmcp/proto"
)

type fakeCaller struct{}

func (f *fakeCaller) Call(_ context.Context, method string, _ any, dst any) error {
	if method == proto.MethodSysInfo {
		raw, _ := json.Marshal(proto.SysInfoResult{Hostname: "prod-web-01", Arch: "amd64", CPUCores: 4})
		return json.Unmarshal(raw, dst)
	}
	return nil
}

func (f *fakeCaller) Close() error { return nil }

func TestMCPBearerAuthAndListTargets(t *testing.T) {
	t.Parallel()

	store, credentials := issueMCPTestChannel(t, []string{policy.ScopeRead})
	rawToken := credentials.Bearer
	reg := registry.New()
	addTestTarget(t, reg, credentials.ChannelID, proto.AgentInfo{TargetID: "prod-web-01", Hostname: "prod-web-01", Mode: proto.ModeReadOnly})
	addTestTarget(t, reg, credentials.ChannelID, proto.AgentInfo{TargetID: "dev-box-01", Hostname: "dev-box-01", Mode: proto.ModeFull})

	var auditBuf bytes.Buffer
	gw := NewGateway("test", reg, policy.NewAuditLoggerWithWriter(&auditBuf))

	mux := http.NewServeMux()
	gw.RegisterRoutes(mux, hubauth.NewChannelBearerVerifier(store))
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// 1. Unauthenticated request must return 401.
	resp, err := http.Post(ts.URL+"/mcp", "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatalf("unauthenticated request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", resp.StatusCode)
	}

	// 2. Authenticated tools/call for list_targets must return only allowed prod-* targets and log audit.
	callBody := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_targets","arguments":{}}}`
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(callBody))
	if err != nil {
		t.Fatalf("NewRequest failed: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+rawToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("authenticated tools/call failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	var respBuf bytes.Buffer
	_, _ = respBuf.ReadFrom(resp.Body)
	body := respBuf.String()
	if !strings.Contains(body, "prod-web-01") {
		t.Fatalf("expected prod-web-01 in list_targets response, got: %s", body)
	}
	if strings.Contains(body, "dev-box-01") {
		t.Fatalf("dev-box-01 must be filtered out by allowed_targets, got: %s", body)
	}
	if !strings.Contains(auditBuf.String(), `"tool":"list_targets"`) || !strings.Contains(auditBuf.String(), `"decision":"allow"`) {
		t.Fatalf("expected JSONL audit entry for list_targets, got: %s", auditBuf.String())
	}

	// 3. Isolated endpoint /mcp/prod-web-01 must work and wrap output in <remote_output>.
	isoBody := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"diagnose","arguments":{"view":"system"}}}`
	req2, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp/prod-web-01", strings.NewReader(isoBody))
	if err != nil {
		t.Fatalf("NewRequest failed: %v", err)
	}
	req2.Header.Set("Authorization", "Bearer "+rawToken)
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Accept", "application/json, text/event-stream")

	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("isolated tools/call failed: %v", err)
	}
	defer func() { _ = resp2.Body.Close() }()

	var resp2Buf bytes.Buffer
	_, _ = resp2Buf.ReadFrom(resp2.Body)
	if resp2.StatusCode != http.StatusOK || !strings.Contains(resp2Buf.String(), "remote_output") {
		t.Fatalf("expected wrapped remote_output from isolated endpoint, status=%d body=%s", resp2.StatusCode, resp2Buf.String())
	}
}

func postMCP(t *testing.T, url, token, payload string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(payload))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.String()
}

func TestMCPClientSessionRejectsCallsAfterBearerExpiry(t *testing.T) {
	t.Parallel()

	store, err := channel.Open(filepath.Join(t.TempDir(), "channels.json"), "test-mcpserver-agent-key", "test-mcpserver-mcp-key", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	credentials, err := store.Issue("expiry", channel.Policy{
		Target: "node-1", Mode: proto.ModeReadOnly, AgentTTL: time.Hour, MCPScopes: []string{policy.ScopeRead}, MCPTTL: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	audit := policy.NewAuditLoggerWithWriter(&bytes.Buffer{})
	NewGateway("test", registry.New(), audit).RegisterRoutes(mux, hubauth.NewChannelBearerVerifier(store))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+credentials.Bearer)
		mux.ServeHTTP(w, r)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "expiry-test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: server.URL + "/mcp", DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	params := &mcp.CallToolParams{Name: "list_targets"}
	if result, err := session.CallTool(ctx, params); err != nil || result.IsError {
		t.Fatalf("valid Bearer should permit calls, got %v, %v", result, err)
	}

	time.Sleep(time.Until(credentials.MCPExpires))
	if _, err := session.CallTool(ctx, params); err == nil || !strings.Contains(err.Error(), http.StatusText(http.StatusUnauthorized)) {
		t.Fatalf("existing MCP client must receive HTTP 401 after Bearer expiry, got %v", err)
	}
}

func TestIsolatedSchemaDefenseInDepthAndRateLimit(t *testing.T) {
	t.Parallel()

	store, credentials := issueMCPTestChannel(t, []string{policy.ScopeRead, policy.ScopeExecRestricted, policy.ScopeExecSession})
	restrictedTok := credentials.Bearer
	reg := registry.New()
	addTestTarget(t, reg, credentials.ChannelID, proto.AgentInfo{TargetID: "prod-ro", Mode: proto.ModeReadOnly})
	addTestTarget(t, reg, credentials.ChannelID, proto.AgentInfo{TargetID: "prod-full", Mode: proto.ModeFull})
	addTestTarget(t, reg, credentials.ChannelID, proto.AgentInfo{TargetID: "dev-other", Mode: proto.ModeFull})

	var auditBuf bytes.Buffer
	gw := NewGateway("test", reg, policy.NewAuditLoggerWithWriter(&auditBuf))

	mux := http.NewServeMux()
	gw.RegisterRoutes(mux, hubauth.NewChannelBearerVerifier(store))
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// 1. Isolated /mcp/prod-ro tools/list must omit target_id from tool input schemas.
	status, body := postMCP(t, ts.URL+"/mcp/prod-ro", restrictedTok, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if status != http.StatusOK {
		t.Fatalf("expected 200 on isolated tools/list, got %d: %s", status, body)
	}
	if strings.Contains(body, `"target_id"`) {
		t.Fatalf("isolated /mcp/{target_id} schema must hide target_id, got: %s", body)
	}

	// 2. Cross-target isolated call to dev-other must return tool error (isError:true) and deny audit.
	status, body = postMCP(t, ts.URL+"/mcp/dev-other", restrictedTok, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"diagnose","arguments":{"view":"system"}}}`)
	if status != http.StatusOK || !strings.Contains(body, `"isError":true`) || !strings.Contains(body, "allowed_targets") {
		t.Fatalf("expected MCP tool error for unauthorized target, status=%d body=%s", status, body)
	}

	// 3. exec_command on full-mode target without exec:full scope must be denied.
	status, body = postMCP(t, ts.URL+"/mcp", restrictedTok, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"exec_command","arguments":{"target_id":"prod-full","command":"ls"}}}`)
	if status != http.StatusOK || !strings.Contains(body, `"isError":true`) || !strings.Contains(body, "exec:full") {
		t.Fatalf("expected exec:full denial on full-mode target, status=%d body=%s", status, body)
	}

	// 4. shell_session on readonly target must be denied at Hub.
	status, body = postMCP(t, ts.URL+"/mcp", restrictedTok, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"shell_session","arguments":{"target_id":"prod-ro","action":"open"}}}`)
	if status != http.StatusOK || !strings.Contains(body, `"isError":true`) || !strings.Contains(body, "full mode") {
		t.Fatalf("expected full mode denial for shell_session on readonly target, status=%d body=%s", status, body)
	}

	// 5. Rate limiter blocks bursts above configured burst=1.
	gw.SetRateLimiter(policy.NewRateLimiter(0.1, 1))
	status, body = postMCP(t, ts.URL+"/mcp/prod-ro", restrictedTok, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"diagnose","arguments":{"view":"system"}}}`)
	if status != http.StatusOK || strings.Contains(body, `"isError":true`) {
		t.Fatalf("expected first call within burst to succeed, status=%d body=%s", status, body)
	}
	status, body = postMCP(t, ts.URL+"/mcp/prod-ro", restrictedTok, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"diagnose","arguments":{"view":"system"}}}`)
	if status != http.StatusOK || !strings.Contains(body, `"isError":true`) || !strings.Contains(body, "rate limit exceeded") {
		t.Fatalf("expected second burst call to be rate limited, status=%d body=%s", status, body)
	}
	if !strings.Contains(auditBuf.String(), `"reason":"rate limit exceeded`) {
		t.Fatalf("expected rate limit denial in audit log, got: %s", auditBuf.String())
	}
}

func issueMCPTestChannel(t *testing.T, scopes []string) (*channel.Store, channel.Detail) {
	t.Helper()
	store, err := channel.Open(filepath.Join(t.TempDir(), "channels.json"), "test-mcpserver-agent-key", "test-mcpserver-mcp-key", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	detail, err := store.Issue("ops", channel.Policy{
		Target: "prod-*", Mode: proto.ModeFull, AgentTTL: time.Hour, MCPScopes: scopes, MCPTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, detail
}

func addTestTarget(t *testing.T, reg *registry.Registry, channelID string, info proto.AgentInfo) {
	t.Helper()
	entry, ok := reg.Reserve(channelID, info, &fakeCaller{}, time.Now().Add(time.Hour))
	if !ok {
		t.Fatal("could not reserve test target")
	}
	reg.Activate(channelID, info.TargetID, entry.Generation)
}

func TestFileUploadRequiresFullAgentAndExecutionScope(t *testing.T) {
	for _, tc := range []struct {
		name     string
		scope    string
		mode     proto.Mode
		rejected string
	}{
		{"full scope", policy.ScopeExecFull, proto.ModeFull, ""},
		{"session scope", policy.ScopeExecSession, proto.ModeFull, ""},
		{"restricted scope", policy.ScopeExecRestricted, proto.ModeFull, "requires exec:full or exec:session"},
		{"readonly scope", policy.ScopeRead, proto.ModeFull, "requires exec:full or exec:session"},
		{"restricted mode", policy.ScopeExecFull, proto.ModeRestricted, "requires full Agent mode"},
		{"readonly mode", policy.ScopeExecSession, proto.ModeReadOnly, "requires full Agent mode"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, credentials := issueMCPTestChannel(t, []string{tc.scope})
			reg := registry.New()
			addTestTarget(t, reg, credentials.ChannelID, proto.AgentInfo{
				TargetID: "prod-node", Mode: tc.mode, FileTransferVersion: proto.FileTransferVersion,
			})
			mux := http.NewServeMux()
			NewGateway("test", reg, nil).RegisterRoutes(mux, hubauth.NewChannelBearerVerifier(store))
			server := httptest.NewServer(mux)
			defer server.Close()

			request := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"prepare_upload","arguments":{"path":"/tmp/demo","size":0,"sha256":"` +
				proto.FileSHA256(nil) + `"}}}`
			status, body := postMCP(t, server.URL+"/mcp/prod-node", credentials.Bearer, request)
			if status != http.StatusOK {
				t.Fatalf("unexpected HTTP status %d: %s", status, body)
			}
			failed := strings.Contains(body, `"isError":true`)
			if failed != (tc.rejected != "") || !strings.Contains(body, tc.rejected) {
				t.Fatalf("expected rejection %q, got %s", tc.rejected, body)
			}
		})
	}
}

type auditCaller struct{ fakeCaller }

func (*auditCaller) Call(_ context.Context, _ string, params any, dst any) error {
	if in, ok := params.(proto.SessionExecRequest); ok && (in.MaxBytes != 4096 || in.TimeoutSec != 7) {
		return errors.New("missing session limits")
	}
	switch v := dst.(type) {
	case *proto.FSReadResult:
		v.Truncated = true
	case *proto.CmdExecResult:
		v.Truncated = true
		v.ExitCode = 7
	default:
		return errors.New("private-marker")
	}
	return nil
}

func TestAuditTracksResultsAndOmitsSensitiveInput(t *testing.T) {
	store, c := issueMCPTestChannel(t, []string{policy.ScopeRead, policy.ScopeExecSession})
	reg := registry.New()
	entry, ok := reg.Reserve(c.ChannelID, proto.AgentInfo{TargetID: "prod-a", Mode: proto.ModeFull}, &auditCaller{}, time.Now().Add(time.Hour))
	if !ok {
		t.Fatal("reserve")
	}
	reg.Activate(c.ChannelID, "prod-a", entry.Generation)
	var buf bytes.Buffer
	mux := http.NewServeMux()
	NewGateway("test", reg, policy.NewAuditLoggerWithWriter(&buf)).RegisterRoutes(mux, hubauth.NewChannelBearerVerifier(store))
	ts := httptest.NewServer(mux)
	defer ts.Close()
	for _, tc := range []struct {
		tool, args, decision string
		truncated            bool
	}{
		{"exec_command", `{"command":"echo private-marker"}`, "deny", false},
		{"read_file", `{"path":"/private-marker"}`, "allow", true},
		{"grep_file", `{"path":"/log","pattern":"private-marker"}`, "deny", false},
		{"shell_session", `{"action":"run","session_id":"private-marker","max_bytes":4096,"timeout_sec":7,"command":"echo private-marker"}`, "allow", true},
	} {
		buf.Reset()
		postMCP(t, ts.URL+"/mcp/prod-a", c.Bearer, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tc.tool+`","arguments":`+tc.args+`}}`)
		var event policy.AuditEntry
		if err := json.Unmarshal(buf.Bytes(), &event); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(buf.String(), "private-marker") || event.Truncated != tc.truncated || event.Decision != tc.decision || tc.tool == "shell_session" && (event.ExitCode == nil || *event.ExitCode != 7) {
			t.Errorf("%s: incorrect audit", tc.tool)
		}
	}
}

func TestUnknownFileProtocolDegradesOnlyTransfer(t *testing.T) {
	store, c := issueMCPTestChannel(t, []string{policy.ScopeRead})
	reg := registry.New()
	addTestTarget(t, reg, c.ChannelID, proto.AgentInfo{
		TargetID: "prod-next", Mode: proto.ModeReadOnly, NegotiatedProtocol: proto.ProtocolVersion,
		Version: "future", FileTransferVersion: proto.FileTransferVersion + 1,
	})
	mux := http.NewServeMux()
	NewGateway("test", reg, nil).RegisterRoutes(mux, hubauth.NewChannelBearerVerifier(store))
	ts := httptest.NewServer(mux)
	defer ts.Close()
	for _, tc := range []struct{ endpoint, name, args, want string }{
		{"/mcp", "list_targets", `{}`, `"file_transfer":false`},
		{"/mcp/prod-next", "prepare_download", `{"path":"/test"}`, "needs an Agent with file transfer protocol"},
		{"/mcp/prod-next", "diagnose", `{"view":"system"}`, "remote_output"},
	} {
		status, body := postMCP(t, ts.URL+tc.endpoint, c.Bearer, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tc.name+`","arguments":`+tc.args+`}}`)
		if status != 200 || !strings.Contains(body, tc.want) {
			t.Errorf("unexpected %s response %d: %.400s", tc.name, status, body)
		}
	}
}

func TestToolCallsBoundToSelectedConnection(t *testing.T) {
	store, c := issueMCPTestChannel(t, []string{policy.ScopeRead, policy.ScopeExecFull})
	reg := registry.New()
	host := proto.AgentInfo{TargetID: "prod-a", Mode: proto.ModeFull, FileTransferVersion: proto.FileTransferVersion}
	addTestTarget(t, reg, c.ChannelID, host)
	original, _ := reg.GetIn(c.ChannelID, host.TargetID)
	var audit bytes.Buffer
	mux := http.NewServeMux()
	NewGateway("test", reg, policy.NewAuditLoggerWithWriter(&audit)).RegisterRoutes(mux, hubauth.NewChannelBearerVerifier(store))
	ts := httptest.NewServer(mux)
	defer ts.Close()
	call := func(tool, args, stamp string) string {
		audit.Reset()
		_, body := postMCP(t, ts.URL+"/mcp/prod-a", c.Bearer,
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+args+`,"_meta":{"revmcp/connectedAt":`+stamp+`}}}`)
		return body
	}
	stamp := `"` + original.ConnectedAt.Format(time.RFC3339Nano) + `"`
	if body := call("diagnose", `{"view":"system"}`, stamp); !strings.Contains(body, "remote_output") {
		t.Fatalf("current connection: %.240s", body)
	}
	reg.UnregisterIn(c.ChannelID, host.TargetID, original.Generation)
	addTestTarget(t, reg, c.ChannelID, host)
	for _, tc := range []struct{ tool, args, stamp string }{
		{"exec_command", `{"command":"echo private-marker"}`, stamp},
		{"diagnose", `{"view":"system"}`, stamp},
		{"prepare_download", `{"path":"/private-marker"}`, stamp},
		{"diagnose", `{"view":"system"}`, `null`},
		{"diagnose", `{"view":"system"}`, `{}`},
	} {
		body := call(tc.tool, tc.args, tc.stamp)
		if !strings.Contains(body, "target connection changed") || !strings.Contains(audit.String(), `"decision":"deny"`) || strings.Contains(audit.String(), "private-marker") {
			t.Errorf("%s on stale connection: %.240s", tc.tool, body)
		}
	}
}

func TestSuperMCP(t *testing.T) {
	store, ops := issueMCPTestChannel(t, []string{"read", "exec:full", "exec:session"})
	key, err := store.ChangeSuper(channel.SuperChange{Action: "issue"})
	if err != nil {
		t.Fatal(err)
	}
	dev, err := store.Issue("dev", channel.Policy{Target: "*", Mode: proto.ModeFull, AgentTTL: time.Hour, MCPTTL: time.Hour, MCPScopes: []string{"read"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Change("dev", channel.MCP, false); err != nil {
		t.Fatal(err)
	}
	reg := registry.New()
	for _, id := range []string{ops.ChannelID, dev.ChannelID} {
		addTestTarget(t, reg, id, proto.AgentInfo{TargetID: "prod-node", Mode: proto.ModeFull, FileTransferVersion: proto.FileTransferVersion})
	}
	addTestTarget(t, reg, ops.ChannelID, proto.AgentInfo{TargetID: "prod-ro", Mode: proto.ModeReadOnly, FileTransferVersion: proto.FileTransferVersion})
	addTestTarget(t, reg, ops.ChannelID, proto.AgentInfo{TargetID: "prod-limited", Mode: proto.ModeRestricted, FileTransferVersion: proto.FileTransferVersion})
	addTestTarget(t, reg, ops.ChannelID, proto.AgentInfo{TargetID: "outside", Mode: proto.ModeFull})
	var audit bytes.Buffer
	mux := http.NewServeMux()
	gateway := NewGateway("test", reg, policy.NewAuditLoggerWithWriter(&audit))
	gateway.RegisterRoutes(mux, hubauth.WithSuperBearer(store, hubauth.NewChannelBearerVerifier(store)))
	ts := httptest.NewServer(mux)
	defer ts.Close()
	url := ts.URL + "/mcp"
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_targets","arguments":{}}}`
	code, body := postMCP(t, url, key.Token, list)
	if code != 200 || !strings.Contains(body, "ops/prod-node") || !strings.Contains(body, "dev/prod-node") {
		t.Fatalf("listing: %d %s", code, body)
	}
	if code, _ := postMCP(t, url+"/prod-node", key.Token, list); code != 401 {
		t.Fatal("accepted isolated endpoint")
	}
	check := func(token, tool, id string, allow bool) {
		t.Helper()
		args := `"target_id":"` + id + `"`
		switch tool {
		case "diagnose":
			args += `,"view":"system"`
		case "prepare_upload":
			args += `,"path":"/tmp/demo","size":0,"sha256":"` + proto.FileSHA256(nil) + `"`
		case "shell_session":
			args += `,"action":"open"`
		case "exec_command":
			args += `,"command":"pwd"`
		}
		status, result := postMCP(t, url, token, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"`+tool+`","arguments":{`+args+`}}}`)
		if status != 200 || strings.Contains(result, `"isError":true`) == allow || !strings.Contains(result, `"result"`) {
			t.Fatalf("%s %s: %d %s", tool, id, status, result)
		}
	}
	check(key.Token, "diagnose", "ops/outside", false)
	check(key.Token, "diagnose", "ops/prod-ro", true)
	check(key.Token, "exec_command", "ops/prod-limited", true)
	check(key.Token, "prepare_upload", "ops/prod-limited", false)
	check(key.Token, "shell_session", "ops/prod-limited", false)
	check(key.Token, "diagnose", "dev/prod-node", true)
	check(key.Token, "diagnose", "prod-node", false)
	check(ops.Bearer, "diagnose", "dev/prod-node", false)
	for _, id := range []string{"ops/prod-node", "dev/prod-node"} {
		for _, tool := range []string{"exec_command", "prepare_upload", "shell_session"} {
			check(key.Token, tool, id, true)
		}
	}
	for _, tool := range []string{"exec_command", "prepare_upload", "shell_session"} {
		check(key.Token, tool, "ops/prod-ro", false)
	}
	if len(gateway.transfers.jobs) != 2 {
		t.Fatal("expected two authorized uploads")
	}
	if _, err := store.ChangeSuper(channel.SuperChange{Action: "disable", Fingerprint: key.Fingerprint}); err != nil {
		t.Fatal(err)
	}
	for _, job := range gateway.transfers.jobs {
		if job.current() {
			t.Fatal("disabled super key left upload active")
		}
	}
	if code, _ := postMCP(t, url, key.Token, list); code != 401 {
		t.Fatal("disabled key accepted")
	}
	if strings.Contains(audit.String(), key.Token) || !strings.Contains(audit.String(), "super:mcp") || !strings.Contains(audit.String(), dev.ChannelID) {
		t.Fatal("invalid audit")
	}
}

func TestToolCatalog(t *testing.T) {
	store, c := issueMCPTestChannel(t, []string{policy.ScopeRead})
	mux := http.NewServeMux()
	NewGateway("test", registry.New(), nil).RegisterRoutes(mux, hubauth.NewChannelBearerVerifier(store))
	ts := httptest.NewServer(mux)
	defer ts.Close()
	for _, endpoint := range []string{"/mcp", "/mcp/prod-a"} {
		_, body := postMCP(t, ts.URL+endpoint, c.Bearer, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		var catalog struct {
			Result struct {
				Tools []struct {
					Name        string
					InputSchema struct{ Properties map[string]json.RawMessage }
				}
			}
		}
		if err := json.Unmarshal([]byte(body), &catalog); err != nil {
			t.Fatal(err)
		}
		schemas := map[string]map[string]json.RawMessage{}
		for _, tool := range catalog.Result.Tools {
			schemas[tool.Name] = tool.InputSchema.Properties
		}
		want := 7
		args := `"path":"/log","overwrite":false`
		if endpoint == "/mcp" {
			want++
			args += `,"target_id":"prod-a"`
		}
		if len(schemas) != want || schemas["diagnose"]["view"] == nil || schemas["shell_session"]["timeout_sec"] == nil || schemas["shell_session"]["max_bytes"] == nil {
			t.Errorf("%s: unexpected tool schemas", endpoint)
		}
		for _, key := range []string{"size", "sha256", "overwrite"} {
			if schemas["prepare_download"][key] != nil || schemas["prepare_upload"][key] == nil {
				t.Errorf("%s: wrong schema for %s", endpoint, key)
			}
		}
		_, body = postMCP(t, ts.URL+endpoint, c.Bearer, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"prepare_download","arguments":{`+args+`}}}`)
		if !strings.Contains(body, "overwrite") {
			t.Errorf("unexpected download validation: %.250s", body)
		}
	}
}
