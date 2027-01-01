package channel

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/revmcp/revmcp/proto"
)

var ErrSuperChanged = errors.New("super MCP key, channel or grant changed, refresh before retrying")

type SuperChange struct {
	Action      string `json:"action"`
	Fingerprint string `json:"fingerprint"`
	Channel     string `json:"channel"`
	MCPRevision string `json:"mcp_revision"`
	GrantID     string `json:"grant_id"`
}

type SuperStatus struct {
	Fingerprint string `json:"fingerprint"`
	Token       string `json:"token,omitempty"`
	*ExecutionGrant
	Ended *ExecutionGrant `json:"-"` // Audit the grant removed by this change.
}

// Grants are lost on restart and bound to both the channel and its MCP credential version.
type ExecutionGrant struct {
	GrantID   string    `json:"grant_id"`
	ChannelID string    `json:"-"`
	Channel   string    `json:"channel"`
	Scopes    []string  `json:"scopes"`
	Until     time.Time `json:"until"`
	revision  string
}

func (r Record) mcpRevision() string { return r.ID + "." + r.MCP.Version }

func (s *Store) granted(r Record) bool {
	now := s.now()
	return now.Before(s.grant.Until) && s.grant.revision == r.mcpRevision() && s.active(MCP, r.MCP, now.Unix())
}

func (s *Store) superStatus() SuperStatus {
	var status SuperStatus
	if s.data.SuperDigest != "" {
		status.Fingerprint = s.data.SuperDigest[:16]
	}
	if r, ok := s.data.Records[s.grant.Channel]; ok && s.granted(r) {
		grant := s.grant
		grant.Scopes = slices.Clone(grant.Scopes)
		status.ExecutionGrant = &grant
	}
	return status
}

func (s *Store) SuperStatus() SuperStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.superStatus()
}

func (s *Store) ChangeSuper(change SuperChange) (SuperStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.superStatus()
	if change.Fingerprint != current.Fingerprint || (change.Action == "issue") != (current.Fingerprint == "") {
		return SuperStatus{}, ErrSuperChanged
	}
	var token string
	switch change.Action {
	case "issue", "rotate", "disable":
		next := s.data
		next.SuperDigest = ""
		if change.Action != "disable" {
			token = "revmcp-super-v1." + randomID() + randomID()
			digest := sha256.Sum256([]byte(token))
			next.SuperDigest = hex.EncodeToString(digest[:])
		}
		s.grant = ExecutionGrant{}
		if err := s.save(next); err != nil {
			return SuperStatus{}, err
		}
	case "grant":
		r, ok := s.data.Records[change.Channel]
		if current.ExecutionGrant != nil || !ok || change.MCPRevision != r.mcpRevision() {
			return SuperStatus{}, ErrSuperChanged
		}
		var scopes []string
		for _, scope := range r.Policy.MCPScopes {
			if strings.HasPrefix(scope, "exec:") {
				scopes = append(scopes, scope)
			}
		}
		if len(scopes) == 0 || r.Policy.Mode == proto.ModeReadOnly || !s.active(MCP, r.MCP, s.now().Unix()) {
			return SuperStatus{}, ErrInvalid
		}
		until := s.now().Add(10 * time.Minute)
		if expiry := time.Unix(r.MCP.Expires, 0); expiry.Before(until) {
			until = expiry
		}
		s.grant = ExecutionGrant{
			GrantID: randomID(), ChannelID: r.ID, Channel: r.Name,
			revision: change.MCPRevision, Scopes: scopes, Until: until,
		}
	case "withdraw":
		if current.ExecutionGrant == nil || change.GrantID != current.GrantID {
			return SuperStatus{}, ErrSuperChanged
		}
		s.grant = ExecutionGrant{}
	default:
		return SuperStatus{}, ErrInvalid
	}
	status := s.superStatus()
	status.Token = token
	status.Ended = current.ExecutionGrant
	return status, nil
}

// SuperAccess is only constructed after verifying the independent aggregate bearer.
type SuperAccess struct {
	store  *Store
	digest string
}

func (s *Store) VerifySuper(token string) *SuperAccess {
	sum := sha256.Sum256([]byte(token))
	digest := hex.EncodeToString(sum[:])
	s.mu.RLock()
	defer s.mu.RUnlock()
	if token == "" || subtle.ConstantTimeCompare([]byte(s.data.SuperDigest), []byte(digest)) != 1 {
		return nil
	}
	return &SuperAccess{s, digest}
}

func (a *SuperAccess) Channels() []Detail { return a.store.List() }

func (a *SuperAccess) Resolve(name string) (Detail, error) {
	s := a.store
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.data.Records[name]
	if !ok || a.digest != s.data.SuperDigest {
		return Detail{}, ErrDenied
	}
	d := s.detail(r, false, "")
	d.MCPScopes = []string{"read"}
	if s.granted(r) {
		d.ExecutionGrantID = s.grant.GrantID
		d.MCPScopes = append(d.MCPScopes, s.grant.Scopes...)
	}
	return d, nil
}
