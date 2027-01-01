package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	hubauth "github.com/revmcp/revmcp/hub/internal/auth"
	"github.com/revmcp/revmcp/hub/internal/channel"
	"github.com/revmcp/revmcp/hub/internal/policy"
	"github.com/revmcp/revmcp/hub/internal/registry"
	"github.com/revmcp/revmcp/proto"
)

func TestTransferExpiry(t *testing.T) {
	now := time.Now()
	for _, expiry := range []time.Time{{}, now.Add(time.Hour), now.Add(30 * time.Second), now.Add(-time.Second)} {
		want := now.Add(5 * time.Minute)
		if !expiry.IsZero() && expiry.Before(want) {
			want = expiry
		}
		if got := ticketExpiry(now, expiry); !got.Equal(want) {
			t.Fatal(got, want)
		}
	}
}

func TestTransferTicketAdmissionAndRevocation(t *testing.T) {
	store, credentials := issueMCPTestChannel(t, []string{policy.ScopeRead})
	reg := registry.New()
	addTestTarget(t, reg, credentials.ChannelID, proto.AgentInfo{TargetID: "prod-node", Mode: proto.ModeReadOnly, FileTransferVersion: proto.FileTransferVersion})
	mux := http.NewServeMux()
	g := NewGateway("test", reg, nil)
	g.RegisterRoutes(mux, hubauth.NewChannelBearerVerifier(store))
	srv := httptest.NewServer(mux)
	defer srv.Close()
	_, body := postMCP(t, srv.URL+"/mcp/prod-node", credentials.Bearer, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"prepare_download","arguments":{"path":"/tmp/a"}}}`)
	var reply struct {
		Result struct{ StructuredContent proto.Ticket }
	}
	if e := json.Unmarshal([]byte(body), &reply); e != nil {
		t.Fatal(e)
	}
	ticket := reply.Result.StructuredContent
	if ticket.Expires != 300 || ticket.URL != "/transfer/"+ticket.ID {
		t.Fatal("ticket missing or unexpected TTL")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	admit := func(token string, want int) operation {
		t.Helper()
		r := httptest.NewRequest("GET", ticket.URL, nil)
		r.SetPathValue("id", ticket.ID)
		r.Header.Set("Authorization", "Bearer "+token)
		o, code := g.admit(r, "req", cancel)
		if code != want {
			t.Fatalf("got %d want %d", code, want)
		}
		return o
	}
	admit(credentials.Bearer, 401)
	o := admit(ticket.Token, 0)
	admit(ticket.Token, 409)
	job := g.transfers.jobs[ticket.ID]
	job.expires = time.Now().Add(-time.Second)
	admit(ticket.Token, 401)
	if ctx.Err() != nil || !o.current() {
		t.Fatal("expiry canceled admitted transfer")
	}
	g.finish(o, "req", proto.FileResult{SHA256: proto.FileSHA256(nil)}, true)
	if job.stale(job.finished.Add(299*time.Second)) || !job.stale(job.finished.Add(300*time.Second)) {
		t.Fatal("wrong receipt lifetime")
	}
	job.expires = time.Now().Add(time.Minute)
	if _, err := store.Change(credentials.Name, channel.MCP, false); err != nil {
		t.Fatal(err)
	}
	if o.current() {
		t.Fatal("revocation did not invalidate stream")
	}
	admit(ticket.Token, 403)
}
