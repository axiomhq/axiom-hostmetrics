package tui

import (
	"runtime/debug"
	"strings"
)

// buildVersion returns a short "<version> <commit>" string assembled from
// runtime/debug.ReadBuildInfo. The Go toolchain embeds module version and
// VCS metadata when building from a git checkout; `go run` and stripped
// builds may omit one or both. Missing fields are dropped silently.
func buildVersion() string {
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
