package modules

import (
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersionFrom(t *testing.T) {
	rev := []debug.BuildSetting{{Key: "vcs.revision", Value: "d7be70271201d48688d4b3a57a637ba7521c5b8f"}}
	dirty := append(rev, debug.BuildSetting{Key: "vcs.modified", Value: "true"})
	tests := []struct {
		release  string
		settings []debug.BuildSetting
		want     string
	}{
		{"1.2.0", rev, "1.2.0"},
		{"0.1.0-dev", nil, "0.1.0-dev"},
		{"0.1.0-dev", rev, "0.1.0-dev+d7be702"},
		{"0.1.0-dev", dirty, "0.1.0-dev+d7be702-dirty"},
		{"0.1.0-dev+abc1234", rev, "0.1.0-dev+abc1234"},
	}
	for _, tt := range tests {
		if got := versionFrom(tt.release, tt.settings); got != tt.want {
			t.Errorf("versionFrom(%q) = %q, want %q", tt.release, got, tt.want)
		}
	}
}

func TestVersionSource(t *testing.T) {
	saved := release
	defer func() { release = saved }()
	release = `1.0 "a" {b}\`
	if src := versionSource(); !strings.Contains(src, `pub const version = "1.0 \"a\" \{b\}\\"`+"\n") {
		t.Errorf("source:\n%s", src)
	}
}
