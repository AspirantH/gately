//go:build !windows

package storage

import "testing"

func TestUnescapeMountPath(t *testing.T) {
	cases := map[string]string{
		`/mnt/x`:                `/mnt/x`,
		`/mnt/my\040drive`:      `/mnt/my drive`,
		`/mnt/a\011b\012c\134d`: "/mnt/a\tb\nc\\d",
	}
	for in, want := range cases {
		if got := unescapeMountPath(in); got != want {
			t.Errorf("unescapeMountPath(%q) = %q, want %q", in, got, want)
		}
	}
}
