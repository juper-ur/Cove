package update

import "testing"

func TestIsNewerVersion(t *testing.T) {
	t.Parallel()
	cases := []struct {
		latest  string
		current string
		want    bool
	}{
		{"v0.2.0", "0.1.0", true},
		{"0.1.1", "0.1.0", true},
		{"v1.0.0", "0.9.9", true},
		{"0.1.0", "0.1.0", false},
		{"0.0.9", "0.1.0", false},
		{"v0.1.0-beta.1", "0.1.0", false},
		{"0.1.0", "0.1.0-beta.1", true},
		{"0.1.0-beta.2", "0.1.0-beta.1", true},
		{"0.1.0-beta.1", "0.1.0-beta.2", false},
		{"0.1.0+build.5", "0.1.0", false},
		{"  v0.2.0  ", "0.1.0", true},
	}
	for _, tc := range cases {
		if got := IsNewerVersion(tc.latest, tc.current); got != tc.want {
			t.Errorf("IsNewerVersion(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestNormalizeVersion(t *testing.T) {
	t.Parallel()
	cases := []struct{ input, want string }{
		{"v1.2.3", "1.2.3"},
		{"V1.2.3", "1.2.3"},
		{"v1.2.3-rc.1", "1.2.3-rc.1"},
		{"1.2.3+build.9", "1.2.3"},
		{" 0.1.0 ", "0.1.0"},
	}
	for _, tc := range cases {
		if got := NormalizeVersion(tc.input); got != tc.want {
			t.Errorf("NormalizeVersion(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}
