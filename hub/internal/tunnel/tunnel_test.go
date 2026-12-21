package tunnel

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"github.com/revmcp/revmcp/hub/internal/channel"
	"github.com/revmcp/revmcp/hub/internal/policy"
	"github.com/revmcp/revmcp/hub/internal/registry"
	"github.com/revmcp/revmcp/proto"
)

func dialTestAgent(t *testing.T, wsURL, token string, info proto.AgentInfo, handler func(context.Context, proto.Request) (any, *proto.RPCError)) (*yamux.Session, func()) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wsConn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}

	connCtx, connCancel := context.WithCancel(context.Background())
	netConn := websocket.NetConn(connCtx, wsConn, websocket.MessageBinary)
	// NetConn disables the WebSocket message limit. Restore it before any reads.
	wsConn.SetReadLimit(wsReadLimitBytes)
	yCfg := yamux.DefaultConfig()
	yCfg.LogOutput = io.Discard
	sess, err := yamux.Client(netConn, yCfg)
	if err != nil {
		connCancel()
		t.Fatalf("yamux.Client failed: %v", err)
	}

	// Perform agent.register handshake.
	st, err := sess.OpenStream()
	if err != nil {
		t.Fatalf("OpenStream register failed: %v", err)
	}
	rawParams, _ := json.Marshal(proto.RegisterRequest{
		Protocol: proto.VersionRange{Min: proto.MinProtocolVersion, Max: proto.ProtocolVersion + 1},
		Agent:    info,
	})
	if err := proto.WriteFrame(st, proto.Request{ID: "reg", Method: proto.MethodAgentRegister, Params: rawParams}); err != nil {
		t.Fatalf("WriteFrame register failed: %v", err)
	}
	var regResp proto.Response
	if err := proto.ReadFrame(st, &regResp); err != nil {
		t.Fatalf("ReadFrame register failed: %v", err)
	}
	_ = st.Close()
	if regResp.Error != nil {
		_ = sess.Close()
		connCancel()
		t.Fatalf("register rejected: %v", regResp.Error)
	}

	var accepted proto.RegisterResponse
	if err := json.Unmarshal(regResp.Result, &accepted); err != nil || !accepted.Accepted || accepted.Selected != proto.ProtocolVersion {
		t.Fatalf("registration negotiation: %+v %v", accepted, err)
	}
	go func() {
		for {
			s, err := sess.AcceptStream()
			if err != nil {
				return
			}
			go func(stream *yamux.Stream) {
				defer func() { _ = stream.Close() }()
				var req proto.Request
				if err := proto.ReadFrame(stream, &req); err != nil {
					return
				}
				rpcCtx, rpcCancel := context.WithCancel(context.Background())
				defer rpcCancel()
				go func() {
					var b [1]byte
					if _, err := stream.Read(b[:]); err != nil {
						rpcCancel()
					}
				}()
				res, rpcErr := handler(rpcCtx, req)
				resp := proto.Response{ID: req.ID, Error: rpcErr}
				if rpcErr == nil && res != nil {
					resp.Result, _ = json.Marshal(res)
				}
				_ = proto.WriteFrame(stream, resp)
			}(s)
		}
	}()

	return sess, func() {
		_ = sess.Close()
		connCancel()
		_ = wsConn.Close(websocket.StatusNormalClosure, "bye")
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestHubTunnelRoundTripTraceAndCancel(t *testing.T) {
	t.Parallel()

	store, err := channel.Open(filepath.Join(t.TempDir(), "channels.json"), "test-tunnel-agent-key", "test-tunnel-mcp-key", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	reg := registry.New()
	var auditBuf syncBuffer
	audit := policy.NewAuditLoggerWithWriter(&auditBuf)
	srv := NewServer(store, reg, audit, "test", 8, nil)

	ts := httptest.NewServer(srv)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http")

	// 1. Unauthorized dial must return 401.
	_, resp, err := websocket.Dial(context.Background(), wsURL, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err == nil || (resp == nil || resp.StatusCode != http.StatusUnauthorized) {
		t.Fatalf("expected 401 unauthorized on missing token, err=%v resp=%v", err, resp)
	}

	// 2. Valid token registration + TraceID propagation + cascade cancel.
	credentials, err := store.Issue("prod", channel.Policy{
		Target: "prod-01", Mode: proto.ModeRestricted, AgentTTL: time.Hour, MCPScopes: []string{"read"}, MCPTTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("Issue token: %v", err)
	}

	// A token outside the channel format and a channel token for MCP are both rejected.
	for _, token := range []string{"old-enrollment-format", credentials.Bearer} {
		_, resp, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
		})
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 for unsupported token, err=%v resp=%v", err, resp)
		}
	}

	gotTraceCh := make(chan string, 1)
	canceledCh := make(chan struct{}, 1)

	_, cleanup := dialTestAgent(t, wsURL, credentials.Enrollment, proto.AgentInfo{
		TargetID: "prod-01",
		Mode:     proto.ModeRestricted,
	}, func(ctx context.Context, req proto.Request) (any, *proto.RPCError) {
		if req.Method == proto.MethodSysInfo {
			gotTraceCh <- req.TraceID
			return &proto.SysInfoResult{Hostname: "prod-01", CPUCores: 2}, nil
		}
		if req.Method == "test.slow" {
			<-ctx.Done()
			canceledCh <- struct{}{}
			return nil, &proto.RPCError{Code: proto.ErrCodeCancelled, Message: "cancelled"}
		}
		return nil, nil
	})
	defer cleanup()

	// Wait until registry sees prod-01 online.
	var entry *registry.Entry
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if e, ok := reg.GetIn(credentials.ChannelID, "prod-01"); ok {
			entry = e
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if entry == nil {
		t.Fatal("prod-01 did not register in time")
	}

	if entry.Info.NegotiatedProtocol != proto.ProtocolVersion {
		t.Fatal("registry missing negotiated protocol")
	}
	var sysRes proto.SysInfoResult
	callCtx := policy.WithTraceID(context.Background(), "trace-xyz-999")
	if err := entry.Caller.Call(callCtx, proto.MethodSysInfo, nil, &sysRes); err != nil {
		t.Fatalf("Call(sys.info) failed: %v", err)
	}
	if sysRes.Hostname != "prod-01" {
		t.Fatalf("unexpected hostname: %+v", sysRes)
	}
	if trace := <-gotTraceCh; trace != "trace-xyz-999" {
		t.Fatalf("expected TraceID trace-xyz-999, got %q", trace)
	}

	// Test cascade cancellation from Hub context.
	cancelCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := entry.Caller.Call(cancelCtx, "test.slow", nil, nil); err == nil {
		t.Fatal("expected error from cancelled Call")
	}
	select {
	case <-canceledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected remote agent handler to cancel promptly")
	}

	if _, err := store.Change("prod", channel.Agent, false); err != nil {
		t.Fatal(err)
	}
	_, respRevoked, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + credentials.Enrollment}},
	})
	if respRevoked != nil && respRevoked.Body != nil {
		_ = respRevoked.Body.Close()
	}
	if err == nil || (respRevoked == nil || respRevoked.StatusCode != http.StatusUnauthorized) {
		t.Fatalf("expected 401 for revoked token, err=%v resp=%v", err, respRevoked)
	}
}

func TestUnsupportedProtocolCannotReserveTarget(t *testing.T) {
	store, err := channel.Open(filepath.Join(t.TempDir(), "state"), "agent-secret-for-test", "mcp-secret-for-test", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	creds, err := store.Issue("lab", channel.Policy{Target: "node", Mode: proto.ModeReadOnly, AgentTTL: time.Hour, MCPTTL: time.Hour, MCPScopes: []string{"read"}})
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New()
	server := NewServer(store, reg, nil, "new-hub", 8, nil)
	for _, offer := range []string{`"proto_version":1`, `"protocol":{"min":1,"max":1}`, `"protocol":{"min":4,"max":2}`, `"protocol":{"min":3,"max":5}`} {
		t.Run(offer, func(t *testing.T) {
			a, b := net.Pipe()
			client, err := yamux.Client(a, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			sess, err := yamux.Server(b, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = sess.Close() }()
			done := make(chan error, 1)
			go func() { _, _, err := server.handleRegister(sess, &sessionCaller{}, creds.Enrollment); done <- err }()
			st, err := client.OpenStream()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			_ = st.SetDeadline(time.Now().Add(3 * time.Second))
			params := json.RawMessage(`{"agent":{"target_id":"node","mode":"readonly"},` + offer + `}`)
			if err := proto.WriteFrame(st, proto.Request{ID: "reg", Method: proto.MethodAgentRegister, Params: params}); err != nil {
				t.Fatal(err)
			}
			var response proto.Response
			if err := proto.ReadFrame(st, &response); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err == nil || response.Error == nil || response.Error.Code != proto.ErrCodeUnsupported {
				t.Fatalf("expected unsupported, got %+v %v", response, err)
			}
			e, ok := reg.Reserve(creds.ChannelID, proto.AgentInfo{TargetID: "node"}, nil, time.Now())
			if !ok {
				t.Fatal("incompatible connection reserved a name")
			}
			reg.UnregisterIn(creds.ChannelID, "node", e.Generation)
		})
	}
}
