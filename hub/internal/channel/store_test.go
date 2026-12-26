package channel

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/revmcp/revmcp/proto"
)

const (
	testAgentKey = "test-agent-signing-key"
	testMCPKey   = "test-mcp-signing-key"
)

func TestPersistentCredentialLifecycle(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "channel-state.json")
	store, err := Open(statePath, testAgentKey, testMCPKey, false)
	if err != nil {
		t.Fatal(err)
	}
	policy := Policy{Target: "node-*", Mode: proto.ModeReadOnly, AgentTTL: time.Hour, MCPTTL: 2 * time.Hour, MCPScopes: []string{"read"}}
	issued, err := store.Issue("work", policy)
	if err != nil {
		t.Fatal(err)
	}
	stateFile, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(stateFile), issued.Enrollment) || strings.Contains(string(stateFile), issued.Bearer) {
		t.Fatal("bearer values were persisted")
	}
	check := func(value string, kind string, success bool) {
		t.Helper()
		_, _, err := store.Verify(value, kind)
		if (err == nil) != success {
			t.Fatalf("kind %s, want valid %v, got %v", kind, success, err)
		}
	}
	check(issued.Enrollment, Agent, true)
	check(issued.Bearer, MCP, true)
	check(issued.Bearer, Agent, false)
	check(issued.Enrollment, MCP, false)
	if second, err := Open(statePath, testAgentKey, testMCPKey, false); err == nil {
		_ = second.Close()
		t.Fatal("second writer opened the same state")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(statePath, testAgentKey, testMCPKey, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	list := store.List()
	if len(list) != 1 || list[0].Enrollment != "" || list[0].Bearer != "" {
		t.Fatal("metadata listing exposed credential values")
	}
	detail, err := store.Get("work", true, "")
	if err != nil || detail.Enrollment != issued.Enrollment || detail.Bearer != issued.Bearer {
		t.Fatal("reveal did not return the original values after reopening state")
	}
	rotated, err := store.Change("work", MCP, true)
	if err != nil || rotated.Bearer == "" || rotated.Bearer == issued.Bearer || rotated.Enrollment != "" {
		t.Fatal("rotation did not return only a fresh MCP Bearer")
	}
	check(issued.Bearer, MCP, false)
	check(rotated.Bearer, MCP, true)
	check(issued.Enrollment, Agent, true)
	if _, err := store.Change("work", Agent, false); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(statePath, testAgentKey, testMCPKey, false)
	if err != nil {
		t.Fatal(err)
	}
	check(issued.Enrollment, Agent, false)
	detail, err = store.Get("work", true, "")
	if err != nil || detail.Enrollment != "" || detail.Bearer != rotated.Bearer {
		t.Fatal("a revoked credential was revealed after restart")
	}
	oldID, _ := store.ID("work")
	if _, err := store.Delete("work", func(id string) {
		if id != oldID {
			t.Error("delete detached a different channel")
		}
	}); err != nil {
		t.Fatal(err)
	}
	recreated, err := store.Issue("work", policy)
	if err != nil {
		t.Fatal(err)
	}
	newID, _ := store.ID("work")
	if oldID == newID {
		t.Fatal("recreated channel reused its predecessor's identity")
	}
	check(rotated.Bearer, MCP, false)
	check(recreated.Bearer, MCP, true)
	store.now = func() time.Time { return recreated.MCPExpires.Add(time.Second) }
	check(recreated.Bearer, MCP, false)
	detail, err = store.Get("work", true, MCP)
	if err != nil || detail.Bearer != "" || detail.MCPActive {
		t.Fatal("expiry must hide credentials")
	}
}

func TestConcurrentIssueSameName(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "channels.json"), testAgentKey, testMCPKey, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	policy := Policy{Target: "one", Mode: proto.ModeReadOnly, MCPScopes: []string{"read"}, AgentTTL: time.Hour, MCPTTL: time.Hour}
	var group sync.WaitGroup
	results := make(chan error, 8)
	for range cap(results) {
		group.Go(func() {
			_, err := store.Issue("one", policy)
			results <- err
		})
	}
	group.Wait()
	close(results)
	successes := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrExists):
		default:
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("got %d successful creations", successes)
	}
}

func TestDeleteCoordinatesWithAdmission(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "channels.json"), testAgentKey, testMCPKey, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	policy := Policy{Target: "one", Mode: proto.ModeReadOnly, MCPScopes: []string{"read"}, AgentTTL: time.Hour, MCPTTL: time.Hour}
	issued, err := store.Issue("one", policy)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	finish := make(chan struct{})
	registered := make(chan struct{})
	admission := make(chan error, 1)
	go func() {
		_, err := store.AdmitAgent(issued.Enrollment, func(Record) error {
			close(started)
			<-finish
			close(registered)
			return nil
		})
		admission <- err
	}()
	select {
	case err := <-admission:
		t.Fatalf("admission failed before callback: %v", err)
	case <-started:
	}
	deleted := make(chan error, 1)
	go func() {
		_, err := store.Delete("one", func(string) {
			select {
			case <-registered:
			default:
				t.Error("channel deletion raced past registration")
			}
		})
		deleted <- err
	}()
	other := make(chan error, 1)
	go func() {
		_, err := store.Issue("other", policy)
		other <- err
	}()
	select {
	case err := <-other:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Error("an admission reply blocked updates to another channel")
	}
	close(finish)
	if err := <-admission; err != nil {
		t.Fatal(err)
	}
	if err := <-deleted; err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Verify(issued.Enrollment, Agent); !errors.Is(err, ErrDenied) {
		t.Fatalf("expected deleted credential to be rejected, got %v", err)
	}
}

func TestSigningKeyChangeCannotReviveCredential(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "channels.json")
	const replacementKey = "different-test-mcp-signing-key"
	open := func(key string, accept bool) *Store {
		t.Helper()
		store, err := Open(statePath, testAgentKey, key, accept)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return store
	}
	store := open(testMCPKey, false)
	policy := Policy{Target: "one", Mode: proto.ModeReadOnly, MCPScopes: []string{"read"}, AgentTTL: time.Hour, MCPTTL: time.Hour}
	first, err := store.Issue("one", policy)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if refused, err := Open(statePath, testAgentKey, replacementKey, false); err == nil {
		_ = refused.Close()
		t.Fatal("unexpected key change was accepted")
	}
	store = open(replacementKey, true)
	credentials, err := store.Get("one", true, "")
	if err != nil || credentials.Bearer != "" || credentials.Enrollment != first.Enrollment {
		t.Fatal("key change revealed an affected credential or changed the unaffected enrollment token")
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = open(testMCPKey, true)
	if _, _, err := store.Verify(first.Bearer, MCP); !errors.Is(err, ErrDenied) {
		t.Fatalf("restoring the old key revived a revoked credential: %v", err)
	}
	next, err := store.Change("one", MCP, true)
	if err != nil || next.Bearer == "" || next.Bearer == first.Bearer {
		t.Fatal("new credential was not generated after an approved key change")
	}
}

func TestRetiredUploadScopeInStoredChannels(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "channel-state.json")
	store, err := Open(statePath, testAgentKey, testMCPKey, false)
	if err != nil {
		t.Fatal(err)
	}
	original := Policy{
		Target: "node", Mode: proto.ModeFull, AgentTTL: time.Hour, MCPTTL: time.Hour,
		MCPScopes: []string{"read"},
	}
	if _, err := store.Issue("work", original); err != nil {
		t.Fatal(err)
	}

	// Write the policy in the shape persisted by v0.2.0.
	records := store.recordsCopy()
	old := records["work"]
	old.Policy.MCPScopes = []string{"read", "file:upload"}
	records["work"] = old
	if err := store.commit(records); err != nil {
		t.Fatal(err)
	}
	oldBearer := store.detail(old, true, "").Bearer
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = Open(statePath, testAgentKey, testMCPKey, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	record, _, err := store.Verify(oldBearer, MCP)
	if err != nil || strings.Join(record.Policy.MCPScopes, ",") != "read,file:upload" {
		t.Fatalf("existing credential changed during upgrade: %v", err)
	}
	if _, err := store.Issue("new", old.Policy); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new channel accepted retired scope: %v", err)
	}
}

func TestSuperKeyLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	open := func() *Store {
		s, err := Open(path, testAgentKey, testMCPKey, false)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	if s.VerifySuper("") != nil {
		t.Fatal("unexpected default access")
	}
	key, err := s.ChangeSuper(SuperChange{Action: "issue"})
	if err != nil {
		t.Fatal(err)
	}
	ops, err := s.Issue("ops", Policy{Target: "*", Mode: proto.ModeFull, MCPScopes: []string{"exec:full"}, AgentTTL: time.Hour, MCPTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	grant := func() {
		t.Helper()
		state, err := s.ChangeSuper(SuperChange{Action: "grant", Fingerprint: key.Fingerprint, Channel: ops.Name, MCPRevision: ops.MCPRevision})
		if err != nil || state.Channel != "ops" || state.Token != "" {
			t.Fatal("grant failed", err)
		}
	}
	grant()
	raw, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(raw), key.Token) {
		t.Fatal("invalid saved state", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer func() { _ = s.Close() }()
	access := s.VerifySuper(key.Token)
	if access == nil || s.SuperStatus().ExecutionGrant != nil {
		t.Fatal("restart should preserve only the key")
	}
	grant()
	now := time.Now().Add(11 * time.Minute)
	s.now = func() time.Time { return now }
	if s.SuperStatus().ExecutionGrant != nil {
		t.Fatal("grant survived expiry")
	}
	if d, err := access.Resolve("ops"); err != nil || len(d.MCPScopes) != 1 || d.MCPScopes[0] != "read" {
		t.Fatalf("expired grant retained execution scopes: %v, %v", d.MCPScopes, err)
	}
	grant()
	ops, err = s.Change("ops", MCP, true)
	if err != nil || s.SuperStatus().ExecutionGrant != nil {
		t.Fatal("grant survived credential rotation", err)
	}
	grant()
	next, err := s.ChangeSuper(SuperChange{Action: "rotate", Fingerprint: key.Fingerprint})
	if err != nil || s.VerifySuper(key.Token) != nil || s.VerifySuper(next.Token) == nil || next.ExecutionGrant != nil {
		t.Fatal("rotation failed", err)
	}
	if _, err := access.Resolve("ops"); err == nil {
		t.Fatal("old authorization survived rotation")
	}
	if _, err := s.ChangeSuper(SuperChange{Action: "disable", Fingerprint: key.Fingerprint}); !errors.Is(err, ErrSuperChanged) {
		t.Fatal("stale request accepted")
	}
	if _, err := s.ChangeSuper(SuperChange{Action: "disable", Fingerprint: next.Fingerprint}); err != nil || s.VerifySuper(next.Token) != nil {
		t.Fatal("disable failed", err)
	}
}

func TestSuperGrantRejectsStaleSelection(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.json"), testAgentKey, testMCPKey, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	key, err := s.ChangeSuper(SuperChange{Action: "issue"})
	if err != nil {
		t.Fatal(err)
	}
	issue := func(name string, mode proto.Mode, scope string) Detail {
		t.Helper()
		d, err := s.Issue(name, Policy{Target: "*", Mode: mode, MCPScopes: []string{scope}, AgentTTL: time.Hour, MCPTTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	grant := func(d Detail) (SuperStatus, error) {
		return s.ChangeSuper(SuperChange{Action: "grant", Fingerprint: key.Fingerprint, Channel: d.Name, MCPRevision: d.MCPRevision})
	}
	old := issue("ops", proto.ModeRestricted, "exec:restricted")
	if _, err := s.Delete("ops", func(string) {}); err != nil {
		t.Fatal(err)
	}
	ops := issue("ops", proto.ModeFull, "exec:full")
	if _, err := grant(old); !errors.Is(err, ErrSuperChanged) {
		t.Fatalf("recreated channel: %v", err)
	}
	current, err := s.Change("ops", MCP, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := grant(ops); !errors.Is(err, ErrSuperChanged) {
		t.Fatalf("rotated credential: %v", err)
	}
	first, err := grant(current)
	if err != nil {
		t.Fatal(err)
	}
	withdraw := SuperChange{Action: "withdraw", Fingerprint: key.Fingerprint, GrantID: first.GrantID}
	if _, err := s.ChangeSuper(withdraw); err != nil {
		t.Fatal(err)
	}
	second, err := grant(issue("dev", proto.ModeFull, "exec:full"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangeSuper(withdraw); !errors.Is(err, ErrSuperChanged) || s.SuperStatus().GrantID != second.GrantID {
		t.Fatalf("stale withdrawal changed the new grant: %v", err)
	}
}
