package cc

import "testing"

// A traced command can be pasted into a shell: words that need it are
// quoted, and a quote inside one is kept.
func TestShellLine(t *testing.T) {
	got := ShellLine("/tmp/my app/main", []string{"--name=a b", "it's", "", "-x"})
	want := `'/tmp/my app/main' '--name=a b' 'it'\''s' '' -x`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}
