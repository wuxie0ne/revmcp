package proto

import "fmt"

// Protocol numbers describe wire contracts, independently of release versions.
// Only advertise contiguous versions implemented by this binary.
const (
	MinProtocolVersion = 2
	ProtocolVersion    = 2
)

type VersionRange struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

func SupportedVersions() VersionRange {
	return VersionRange{Min: MinProtocolVersion, Max: ProtocolVersion}
}

// Negotiate returns the highest common version. Zero is never a fallback.
func (v VersionRange) Negotiate(peer VersionRange) (int, error) {
	selected := min(v.Max, peer.Max)
	if v.Min < 1 || peer.Min < 1 || selected < max(v.Min, peer.Min) {
		return 0, fmt.Errorf("incompatible RPC protocol: local %d..%d, peer %d..%d", v.Min, v.Max, peer.Min, peer.Max)
	}
	return selected, nil
}

// CheckSelection verifies that the responder used the same negotiation rule.
func (r RegisterResponse) CheckSelection(offered VersionRange) error {
	selected, err := offered.Negotiate(r.Protocol)
	if err != nil {
		return err
	}
	if selected != r.Selected {
		return fmt.Errorf("invalid RPC protocol selection %d, expected %d", r.Selected, selected)
	}
	return nil
}
