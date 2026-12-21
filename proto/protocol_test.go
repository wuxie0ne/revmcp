package proto

import "testing"

func TestNegotiate(t *testing.T) {
	for _, tc := range []struct {
		a, b VersionRange
		want int
	}{
		{VersionRange{2, 2}, VersionRange{2, 2}, 2},
		{VersionRange{2, 4}, VersionRange{3, 5}, 4},
		{VersionRange{2, 4}, VersionRange{4, 6}, 4},
		{SupportedVersions(), VersionRange{1, 1}, 0},
		{SupportedVersions(), VersionRange{}, 0},
		{VersionRange{0, 4}, VersionRange{2, 3}, 0},
		{VersionRange{2, 4}, VersionRange{5, 6}, 0},
		{VersionRange{2, 4}, VersionRange{3, 2}, 0},
	} {
		for _, pair := range [][2]VersionRange{{tc.a, tc.b}, {tc.b, tc.a}} {
			got, err := pair[0].Negotiate(pair[1])
			if got != tc.want || (err != nil) != (tc.want == 0) {
				t.Errorf("%v: got %d, %v", pair, got, err)
			}
			for _, selected := range []int{0, 1, 2, 3, 4, 5, 6} {
				resp := RegisterResponse{Protocol: pair[1], Selected: selected}
				if (resp.CheckSelection(pair[0]) == nil) != (tc.want != 0 && selected == tc.want) {
					t.Errorf("%v: unexpected selection validation for %d", pair, selected)
				}
			}
		}
	}
}
