package main

import (
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/sumdb"
)

func TestGenkey(t *testing.T) {
	var out, errOut strings.Builder
	if code := run([]string{"-genkey", "sum.example.org"}, &out, &errOut); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errOut.String())
	}
	lines := strings.Split(out.String(), "\n")
	if len(lines) < 5 {
		t.Fatalf("output %q", out.String())
	}
	if _, err := sumdb.NewSigner(lines[1]); err != nil {
		t.Errorf("signer key: %v", err)
	}
	if _, err := sumdb.NewVerifier(lines[4]); err != nil {
		t.Errorf("verifier key: %v", err)
	}
	if code := run(nil, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "needs -data") {
		t.Errorf("no key: code %d, stderr %q", code, errOut.String())
	}
}

func TestAllowed(t *testing.T) {
	hosts := "github.com, codeberg.org"
	for key, want := range map[string]bool{"github.com/ann/charts": true, "GitHub.com/a/b//camera": true, "localhost:8080/x": false, "evil.com/github.com/x": false} {
		if allowed(hosts, key) != want {
			t.Errorf("allowed(%q) = %v", key, !want)
		}
	}
	if !allowed("", "anything/x") {
		t.Error("an empty list refuses")
	}
}
