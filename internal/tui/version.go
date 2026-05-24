package tui

import (
	"runtime/debug"
	"strings"
)

// Set via -ldflags by goreleaser; empty for `go install`/dev builds, which
// fall back to runtime/debug.ReadBuildInfo below.
var (
	release  string
	revision string
)

// buildVersion returns a short "<version> <commit>" string. goreleaser
// archives carry release+revision via ldflags; `go install` builds get the
// same data from runtime/debug.ReadBuildInfo; bare `go run`/stripped builds
// fall through to "dev" with missing fields dropped silently.
func buildVersion() string {
	if release != "" {
		version := release
		if !strings.HasPrefix(version, "v") {
			version = "v" + version
		}
		parts := []string{version}
		if revision != "" {
			parts = append(parts, revision)
		}
		return strings.Join(parts, " ")
	}

	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}

	version := info.Main.Version
	if version == "" || version == "(devel)" {
		version = "dev"
	}

	var commit string
	var dirty bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			commit = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if len(commit) > 7 {
		commit = commit[:7]
	}
	if dirty && commit != "" {
		commit += "-dirty"
	}

	parts := []string{version}
	if commit != "" {
		parts = append(parts, commit)
	}
	return strings.Join(parts, " ")
}
