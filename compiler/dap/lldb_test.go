package dap

import (
	"runtime"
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

func TestProgramEnvPutsTheLaunchOnTop(t *testing.T) {
	environ := []string{"HOME=/home/a", "MODE=run", "PATH=/usr/bin"}
	got := programEnv(environ, map[string]string{"MODE": "debug", "EXTRA": "1"})
	want := []string{"HOME=/home/a", "PATH=/usr/bin", "EXTRA=1", "MODE=debug"}
	if !slices.Equal(got, want) {
		t.Errorf("programEnv = %q, want %q", got, want)
	}
	if got := programEnv(environ, nil); !slices.Equal(got, environ) {
		t.Errorf("without a launch env: %q", got)
	}
}

func TestLLDBEnvIgnoresCaseOnWindows(t *testing.T) {
	env, removed := lldbEnv([]string{"debuginfod_urls=https://debuginfod.example", "A=1"}, false)
	if runtime.GOOS == "windows" {
		if !slices.Equal(env, []string{"A=1"}) || removed != "https://debuginfod.example" {
			t.Errorf("env = %q, removed = %q", env, removed)
		}
	} else if len(env) != 2 || removed != "" {
		t.Errorf("a lowercase name is another variable here: env = %q, removed = %q", env, removed)
	}
}
