package model

import "testing"

func TestFormatAppVersion(t *testing.T) {
	noVCS := func() (string, bool) { return "", false }
	cleanVCS := func() (string, bool) { return "f9d761234567890", false }
	dirtyVCS := func() (string, bool) { return "f9d761234567890", true }

	cases := []struct {
		name      string
		version   string
		commit    string
		buildTime string
		vcs       func() (string, bool)
		want      string
	}{
		{
			name:    "release without vcs",
			version: "0.1.0",
			vcs:     noVCS,
			want:    "0.1.0",
		},
		{
			name:    "clean vcs commit",
			version: "0.1.0",
			vcs:     cleanVCS,
			want:    "0.1.0 (f9d7612)",
		},
		{
			name:      "dirty vcs commit with build time",
			version:   "0.1.0",
			buildTime: "2026-12-27 18:50 UTC",
			vcs:       dirtyVCS,
			want:      "0.1.0 (f9d7612-dirty · 2026-12-27 18:50 UTC)",
		},
		{
			name:      "explicit ldflags override",
			version:   "1.2.3",
			commit:    "abcdef123456",
			buildTime: "2026-12-27 18:50 UTC",
			vcs:       dirtyVCS,
			want:      "1.2.3 (abcdef1 · 2026-12-27 18:50 UTC)",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatAppVersion(tc.version, tc.commit, tc.buildTime, tc.vcs); got != tc.want {
				t.Fatalf("formatAppVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}
