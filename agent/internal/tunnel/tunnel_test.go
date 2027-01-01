package tunnel

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/hashicorp/yamux"
	"github.com/revmcp/revmcp/proto"
)

func acceptMockHubSession(t *testing.T, w http.ResponseWriter, r *http.Request) (*yamux.Session, context.CancelFunc, func()) {
	t.Helper()
	wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		t.Errorf("websocket.Accept failed: %v", err)
		return nil, nil, nil
	}
	connCtx, connCancel := context.WithCancel(context.Background())
	netConn := websocket.NetConn(connCtx, wsConn, websocket.MessageBinary)
	// NetConn disables the WebSocket message limit. Restore it before any reads.
	wsConn.SetReadLimit(wsReadLimitBytes)

	yCfg := yamux.DefaultConfig()
	yCfg.LogOutput = io.Discard
	sess, err := yamux.Server(netConn, yCfg)
	if err != nil {
		connCancel()
		t.Errorf("yamux.Server failed: %v", err)
		return nil, nil, nil
	}

	regStream, err := sess.AcceptStream()
	if err != nil {
		_ = sess.Close()
		connCancel()
		t.Errorf("AcceptStream(register) failed: %v", err)
		return nil, nil, nil
	}
	var regReq proto.Request
	if err := proto.ReadFrame(regStream, &regReq); err != nil {
		t.Errorf("ReadFrame(register) failed: %v", err)
	}
	raw, _ := json.Marshal(proto.RegisterResponse{Accepted: true, HubVersion: "test", Protocol: proto.SupportedVersions(), Selected: proto.ProtocolVersion})
	_ = proto.WriteFrame(regStream, proto.Response{ID: regReq.ID, Result: raw})
	_ = regStream.Close()

	cleanup := func() {
		_ = sess.Close()
		connCancel()
		_ = wsConn.Close(websocket.StatusNormalClosure, "done")
	}
	return sess, connCancel, cleanup
}

func TestClientReconnectAndCascadeCancel(t *testing.T) {
	t.Parallel()

	var connections atomic.Int32
	canceledCh := make(chan struct{}, 1)
	rpcDoneCh := make(chan string, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := connections.Add(1)
		sess, _, cleanup := acceptMockHubSession(t, w, r)
		if sess == nil {
			return
		}
		defer cleanup()

		if n == 1 {
			// Drop first connection immediately to verify automatic reconnect.
			return
		}

		// Second connection: send a ping RPC and verify round-trip, then test stream-close cancellation.
		st, err := sess.OpenStream()
		if err != nil {
			t.Errorf("OpenStream ping failed: %v", err)
			return
		}
		_ = proto.WriteFrame(st, proto.Request{ID: "r1", TraceID: "tr-1", Method: proto.MethodAgentPing})
		var resp proto.Response
		if err := proto.ReadFrame(st, &resp); err != nil {
			t.Errorf("ReadFrame ping failed: %v", err)
		}
		_ = st.Close()
		rpcDoneCh <- resp.ID

		// Open a blocking RPC and close the stream from Hub side to verify cascade cancel.
		st2, err := sess.OpenStream()
		if err != nil {
			t.Errorf("OpenStream block failed: %v", err)
			return
		}
		_ = proto.WriteFrame(st2, proto.Request{ID: "r2", Method: "test.block"})
		time.Sleep(80 * time.Millisecond)
		_ = st2.Close()

		<-sess.CloseChan()
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/agent/ws"
	client, err := NewClient(Config{
		HubURL:         wsURL,
		Token:          "tok",
		InitialBackoff: 30 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
		AgentInfo:      proto.AgentInfo{TargetID: "t1", Mode: proto.ModeReadOnly},
		Handler: func(ctx context.Context, req proto.Request) (any, *proto.RPCError) {
			if req.Method == "test.block" {
				<-ctx.Done()
				canceledCh <- struct{}{}
				return nil, &proto.RPCError{Code: proto.ErrCodeCancelled, Message: "cancelled"}
			}
			return &proto.PingResult{UptimeSeconds: 1}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = client.Run(ctx) }()

	select {
	case id := <-rpcDoneCh:
		if id != "r1" {
			t.Fatalf("unexpected ping response id %q", id)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for reconnect + ping RPC")
	}

	select {
	case <-canceledCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected handler context to be cancelled promptly when Hub closed stream")
	}

	if connections.Load() < 2 {
		t.Fatalf("expected at least 2 connections (reconnect), got %d", connections.Load())
	}
}

func TestClientCustomCACertWSS(t *testing.T) {
	t.Parallel()

	connected := make(chan struct{}, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, _, cleanup := acceptMockHubSession(t, w, r)
		if sess == nil {
			return
		}
		defer cleanup()
		connected <- struct{}{}
		<-sess.CloseChan()
	}))
	defer srv.Close()

	// Write the test server's self-signed certificate to a PEM file.
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(caPath, pemBytes, 0o600); err != nil {
		t.Fatalf("write ca.pem: %v", err)
	}

	wssURL := "wss" + strings.TrimPrefix(srv.URL, "https") + "/agent/ws"
	client, err := NewClient(Config{
		HubURL:         wssURL,
		Token:          "tok",
		CACertPath:     caPath,
		InitialBackoff: 50 * time.Millisecond,
		AgentInfo:      proto.AgentInfo{TargetID: "tls-node", Mode: proto.ModeReadOnly},
		Handler: func(_ context.Context, _ proto.Request) (any, *proto.RPCError) {
			return &proto.PingResult{}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewClient with CACertPath failed: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = client.Run(ctx) }()

	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out connecting over WSS with custom --ca-cert")
	}
}

// Reuse one parent context as Run does across reconnects. Successful sessions
// must release their cancellation watchers before that parent is cancelled.
func TestReconnectReleasesWatchers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, _, closeSession := acceptMockHubSession(t, w, r)
		if s == nil {
			return
		}
		defer closeSession()
		stream, err := s.OpenStream()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = stream.Close() }()
		if err := proto.WriteFrame(stream, proto.Request{ID: "ping", Method: proto.MethodAgentPing}); err != nil {
			t.Error(err)
			return
		}
		var reply proto.Response
		if err := proto.ReadFrame(stream, &reply); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	client, err := NewClient(Config{
		HubURL: "ws" + strings.TrimPrefix(srv.URL, "http"), Token: "demo",
		AgentInfo: proto.AgentInfo{TargetID: "test", Mode: proto.ModeReadOnly},
		Handler:   func(context.Context, proto.Request) (any, *proto.RPCError) { return proto.PingResult{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	baseline := runtime.NumGoroutine()
	for i := 0; i < 12; i++ {
		if ok, err := client.connectAndServe(ctx, ""); !ok {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseline+4 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > baseline+4 {
		t.Fatalf("goroutines after reconnect: %d, before: %d", got, baseline)
	}
}

func TestAgentValidatesHubProtocol(t *testing.T) {
	for _, tc := range []struct {
		name     string
		protocol proto.VersionRange
		selected int
		ok       bool
	}{
		{"legacy", proto.VersionRange{}, 0, false},
		{"future-overlap", proto.VersionRange{Min: 2, Max: 4}, 2, true},
		{"future-only", proto.VersionRange{Min: 3, Max: 4}, 3, false},
		{"outside-offer", proto.VersionRange{Min: 2, Max: 4}, 4, false},
		{"missing-selection", proto.SupportedVersions(), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := net.Pipe()
			client, err := yamux.Client(a, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = client.Close() }()
			server, err := yamux.Server(b, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = server.Close() }()
			done := make(chan error, 1)
			go func() {
				st, err := server.AcceptStream()
				if err != nil {
					done <- err
					return
				}
				defer func() { _ = st.Close() }()
				var request proto.Request
				if err := proto.ReadFrame(st, &request); err != nil {
					done <- err
					return
				}
				var params proto.RegisterRequest
				if err := json.Unmarshal(request.Params, &params); err != nil || params.Protocol != proto.SupportedVersions() {
					done <- errors.New("invalid offer")
					return
				}
				result, _ := json.Marshal(proto.RegisterResponse{HubVersion: "v9.0.0", Accepted: true, Protocol: tc.protocol, Selected: tc.selected})
				done <- proto.WriteFrame(st, proto.Response{ID: request.ID, Result: result})
			}()
			c := &Client{}
			v, _, err := c.register(client)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if (err == nil) != tc.ok || tc.ok && v != tc.selected {
				t.Fatalf("selection %d: %v", v, err)
			}
		})
	}
}
