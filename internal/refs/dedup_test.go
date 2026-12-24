package refs

import "testing"

func TestExtractSeasonVersion(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2.26.0.1.156318N", "2.26"},
		{"2.26.0.1.156318", "2.26"},
		{"2.27.1.0.160123N", "2.27"},
		{"3.0.0.1.200000", "3.0"},
		{"invalid", ""},
		{"", ""},
	}
	for _, tc := range cases {
		got := ExtractSeasonVersion(tc.in)
		if got != tc.want {
			t.Errorf("ExtractSeasonVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
