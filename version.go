package main

import (
	"runtime/debug"
	"strings"
)

// release is the human-readable version number shown in the corner.
// Raise it with every release (major.minor.patch). It is compiled into the
// binary, so it also works with `go run`, `git archive` builds on the VPS
// and builds without a .git folder.
const release = "0.8.0"

// version optionally overrides release at build time:
//
//	go build -ldflags "-X main.version=1.0.0"
var version string

var buildVersion = appVersion()

// appVersion returns e.g. "v0.4.0" or "v0.4.0 · 6d6d536" when the Go
// toolchain stamped the Git commit into the binary.
func appVersion() string {
	v := release
	if version != "" {
		v = version
	}
	v = "v" + strings.TrimPrefix(v, "v")
	if rev := revision(); rev != "" {
		v += " · " + rev
	}
	return v
}

func revision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	var rev string
	dirty := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return ""
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if dirty {
		rev += "-dirty"
	}
	return rev
}
