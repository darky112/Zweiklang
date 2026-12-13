package main

import (
	"strings"
	"testing"
)

func TestVersionIsNumbered(t *testing.T) {
	if !strings.HasPrefix(buildVersion, "v"+release) {
		t.Fatalf("version %q does not start with v%s", buildVersion, release)
	}
	version = "v1.2.3"
	defer func() { version = "" }()
	if v := appVersion(); !strings.HasPrefix(v, "v1.2.3") || strings.HasPrefix(v, "vv") {
		t.Fatalf("override ignored: %q", v)
	}
}
