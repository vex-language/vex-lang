package dap

import (
	"slices"
	"testing"
)

func TestLLDBEnvLeavesOutDebuginfod(t *testing.T) {
	environ := []string{"HOME=/home/a", "DEBUGINFOD_URLS=https://debuginfod.example", "PATH=/usr/bin"}
	env, removed := lldbEnv(environ, false)
	if want := []string{"HOME=/home/a", "PATH=/usr/bin"}; !slices.Equal(env, want) {
		t.Errorf("env = %q, want %q", env, want)
	}
	if removed != "https://debuginfod.example" {
		t.Errorf("removed = %q", removed)
	}

	env, removed = lldbEnv(environ, true)
	if !slices.Equal(env, environ) || removed != "" {
		t.Errorf("kept: env = %q, removed = %q", env, removed)
	}

	// An empty value is left out too, with nothing to give back.
	env, removed = lldbEnv([]string{"DEBUGINFOD_URLS=", "A=1"}, false)
	if !slices.Equal(env, []string{"A=1"}) || removed != "" {
		t.Errorf("empty: env = %q, removed = %q", env, removed)
	}

	env, removed = lldbEnv([]string{"A=1"}, false)
	if !slices.Equal(env, []string{"A=1"}) || removed != "" {
		t.Errorf("unset: env = %q, removed = %q", env, removed)
	}
}
