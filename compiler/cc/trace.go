package cc

import (
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
)

// Gets each command the build runs, such as the C compiler and the
// linker, as a `vex: <command>` line, when set, as `vex run -v` does.
// It is one setting for the whole process, which is enough while vex runs
// one command per process; builds at once in one process would share it.
var Trace io.Writer

var traceMu sync.Mutex

// Writes [format] to [Trace], if it is set, as a line after "vex: ".
func Tracef(format string, args ...any) {
	if Trace == nil {
		return
	}
	traceMu.Lock()
	defer traceMu.Unlock()
	fmt.Fprintf(Trace, "vex: "+format+"\n", args...)
}

// Returns the command that runs [name] with [args], after tracing it.
func traced(name string, args ...string) *exec.Cmd {
	traceCommand(name, args)
	return exec.Command(name, args...)
}

func traceCommand(name string, args []string) {
	if Trace == nil {
		return
	}
	Tracef("%s", ShellLine(name, args))
}

// Returns [name] and [args] as one line a POSIX shell runs as that
// command, each word quoted where it needs to be.
func ShellLine(name string, args []string) string {
	words := []string{shellWord(name)}
	for _, a := range args {
		words = append(words, shellWord(a))
	}
	return strings.Join(words, " ")
}

// Returns [s] quoted for a POSIX shell when it needs quoting, so a traced
// command can be pasted into one.
func shellWord(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,+@%", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
