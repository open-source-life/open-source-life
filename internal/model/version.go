package model

import (
	"runtime/debug"
	"strings"
)

// Version is the semantic release version, optionally overridden at build time via
// -ldflags "-X github.com/open-source-life/open-source-life/internal/model.Version=...".
var Version = "0.1.0"

// BuildCommit and BuildTime may optionally be injected via -ldflags.
// When BuildCommit is unset, VCS revision metadata embedded by Go is used.
var (
	BuildCommit = ""
	BuildTime   = ""
)

// AppVersion returns a concise, human-readable version string for display in the UI.
func AppVersion() string {
	return formatAppVersion(Version, BuildCommit, BuildTime, readBuildVCS)
}

func readBuildVCS() (revision string, modified bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			revision = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	return revision, modified
}

func formatAppVersion(version, commit, buildTime string, vcs func() (string, bool)) string {
	base := strings.TrimSpace(version)
	if base == "" {
		base = "0.1.0"
	}
	rev := strings.TrimSpace(commit)
	dirty := false
	if rev == "" && vcs != nil {
		rev, dirty = vcs()
		rev = strings.TrimSpace(rev)
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if rev != "" && dirty && !strings.HasSuffix(rev, "-dirty") {
		rev += "-dirty"
	}
	meta := make([]string, 0, 2)
	if rev != "" {
		meta = append(meta, rev)
	}
	if t := strings.TrimSpace(buildTime); t != "" {
		meta = append(meta, t)
	}
	if len(meta) == 0 {
		return base
	}
	return base + " (" + strings.Join(meta, " · ") + ")"
}
