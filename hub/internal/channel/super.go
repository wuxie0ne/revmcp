package channel

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
)

var ErrSuperChanged = errors.New("super MCP key changed, refresh before retrying")

var superMCPScopes = []string{"read", "exec:restricted", "exec:full", "exec:session"}

// SuperMCPScopes returns a copy of the highest MCP scopes granted to the super key.
func SuperMCPScopes() []string {
	return append([]string(nil), superMCPScopes...)
}

type SuperChange struct {
	Action      string `json:"action"`
	Fingerprint string `json:"fingerprint"`
}

type SuperStatus struct {
	Fingerprint string `json:"fingerprint"`
	Token       string `json:"token,omitempty"`
}

func (s *Store) superStatus() SuperStatus {
	var status SuperStatus
	if s.data.SuperDigest != "" {
		status.Fingerprint = s.data.SuperDigest[:16]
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
		if err := s.save(next); err != nil {
			return SuperStatus{}, err
		}
	default:
		return SuperStatus{}, ErrInvalid
	}
	status := s.superStatus()
	status.Token = token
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
	d.MCPScopes = SuperMCPScopes()
	return d, nil
}
