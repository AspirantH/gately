package storage

import "testing"

func TestRCloneExecutable(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"ELF", []byte{0x7f, 'E', 'L', 'F', 0, 0, 0}, true},
		{"PE", []byte{'M', 'Z', 0, 0}, true},
		{"MachO64", []byte{0xfe, 0xed, 0xfa, 0xcf}, true},
		{"MachO32", []byte{0xce, 0xfa, 0xed, 0xfe}, true},
		{"too short", []byte{0x7f, 'E', 'L'}, false},
		{"html", []byte("<htm"), false},
		{"empty", nil, false},
	}
	for _, c := range cases {
		if got := rcloneExecutable(c.data); got != c.want {
			t.Errorf("%s: rcloneExecutable = %v, want %v", c.name, got, c.want)
		}
	}
}
