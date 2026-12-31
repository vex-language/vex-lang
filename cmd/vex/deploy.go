package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
	"github.com/vex-language/vex-lang/compiler/diag"
	"github.com/vex-language/vex-lang/compiler/modules"
	"github.com/vex-language/vex-lang/compiler/panics"
)

// More about `vex deploy`, for `vex help deploy`.
const deployHelp = `Builds the program for a board, copies it there with scp and runs it with
ssh, showing its output here. Ctrl+C stops the program on the board, and vex
exits with the program's exit status. The system's ssh and scp do the work,
so ~/.ssh/config, keys and agents apply as they do for ssh itself.

Flags:
  --target os-arch  the system to build for (default: linux-arm64)
  --sysroot dir     the C library of a Linux target (see vex help build)
  --no-run          copy the program without running it
  --keep            leave the program on the board after it runs

The board is user@host or host, with an optional :dir naming the folder the
program goes into (default: /tmp). A project can name them in package.toml,
so that vex deploy alone deploys it:

  [deploy]
  host = "pi@raspberrypi.local"
  target = "linux-arm64"
  dir = "/home/pi/apps"

Arguments after -- go to the program. When this terminal is interactive, the
program gets one on the board too.
`

// The folder on the board a program is copied into when none is named.
const deployDir = "/tmp"

func runDeploy(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("deploy", flag.ContinueOnError)
	fs.SetOutput(stderr)
	targetName := fs.String("target", "", "the system to build for, such as linux-arm64")
	sysroot := fs.String("sysroot", "", "the folder with the C library of a Linux target")
	noRun := fs.Bool("no-run", false, "copy the program without running it")
	keep := fs.Bool("keep", false, "leave the program on the board after it runs")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: vex deploy [file or folder] [user@host[:dir]] [--target os-arch] [--sysroot dir] [--no-run] [--keep] [-- args]")
	}
	var progArgs []string
	for i, a := range args {
		if a == "--" {
			args, progArgs = args[:i], args[i+1:]
			break
		}
	}
	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return exitUsage
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
	program, host := ".", ""
	switch len(positional) {
	case 0:
	case 1:
		if isDeployProgram(positional[0]) {
			program = positional[0]
		} else {
			host = positional[0]
		}
	case 2:
		program, host = positional[0], positional[1]
	default:
		fs.Usage()
		return exitUsage
	}

	var conf modules.Deploy
	if info, err := os.Stat(program); err == nil && info.IsDir() {
		file := filepath.Join(program, modules.ProjectFile)
		if src, err := os.ReadFile(file); err == nil {
			proj, errs := modules.ParseProjectUnchecked(diag.NewFile(file, string(src)))
			if len(errs) > 0 {
				return report(nil, errs, stderr)
			}
			conf = proj.Deploy
		}
	}
	if host == "" {
		host = conf.Host
	}
	if host == "" {
		fmt.Fprintln(stderr, "vex: name the board to deploy to, such as: vex deploy pi@raspberrypi.local\nor set host in the [deploy] section of package.toml")
		return exitUsage
	}
	host, dir := splitRemote(host)
	if dir == "" {
		dir = conf.Dir
	}
	if dir == "" {
		_, dir = splitRemote(conf.Host)
	}
	if dir == "" {
		dir = deployDir
	}
	if host == "" {
		fmt.Fprintln(stderr, "vex: the board has no host name; write user@host or host")
		return exitUsage
	}
	sys := *targetName
	if sys == "" {
		sys = conf.Target
	}
	if sys == "" {
		sys = "linux-arm64"
	}
	t, err := cc.ParseTarget(sys)
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitUsage
	}
	for _, tool := range []string{"scp", "ssh"} {
		if _, err := exec.LookPath(tool); err != nil {
			fmt.Fprintf(stderr, "vex: deploying needs the system's %s, which wasn't found; install OpenSSH's client\n", tool)
			return exitError
		}
	}

	stop := catchStop()
	defer stop.release()
	tmp, err := os.MkdirTemp("", "vex-deploy-")
	if err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	defer os.RemoveAll(tmp)
	build := []string{program, "-o", tmp, "--target", t.String()}
	if *sysroot != "" {
		build = append(build, "--sysroot", *sysroot)
	}
	if code := runBuild(build, io.Discard, stderr); code != exitOK {
		return code
	}
	if code, ok := stop.stopped(); ok {
		return code
	}
	entries, err := os.ReadDir(tmp)
	if err != nil || len(entries) != 1 {
		fmt.Fprintf(stderr, "vex: the build left no program in %s\n", tmp)
		return exitError
	}
	name := entries[0].Name()
	exe := filepath.Join(tmp, name)
	fmt.Fprintf(stderr, "Built %s for %s\n", name, t)

	remote := remotePath(dir, name)
	scp := exec.Command("scp", "-q", exe, scpHost(host)+":"+remote)
	scp.Stdin, scp.Stdout, scp.Stderr = os.Stdin, stderr, stderr
	if err := scp.Run(); err != nil {
		if code, ok := stop.stopped(); ok {
			return code
		}
		fmt.Fprintf(stderr, "vex: copying %s to %s failed: %v\n", name, host, err)
		return exitError
	}
	if code, ok := stop.stopped(); ok {
		return code
	}
	if *noRun {
		fmt.Fprintf(stderr, "Copied %s to %s:%s\n", name, host, remote)
		return exitOK
	}
	fmt.Fprintf(stderr, "Running %s on %s\n", remote, host)

	var sshArgs []string
	if interactive(stdout) {
		// Without the note ssh adds when a terminal session closes.
		sshArgs = append(sshArgs, "-t", "-o", "LogLevel=ERROR")
	}
	sshArgs = append(sshArgs, sshHost(host), remoteRun(remote, progArgs, *keep))
	cmd := exec.Command("ssh", sshArgs...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	return runRemote(cmd, stop, func(sig os.Signal) *exec.Cmd {
		return exec.Command("ssh", sshHost(host), remoteKill(remote, sig))
	}, stderr)
}

// Reports whether the command line argument [arg] names the program to
// deploy rather than the board: a `.vx` file or an existing folder, and
// never something with an `@`.
func isDeployProgram(arg string) bool {
	if strings.Contains(arg, "@") {
		return false
	}
	if strings.HasSuffix(arg, ".vx") {
		return true
	}
	info, err := os.Stat(arg)
	return err == nil && info.IsDir()
}

// Splits a board written as `user@host:dir` into `user@host` and `dir`.
// An IPv6 address goes in brackets, as in `pi@[fe80::1]:apps`.
func splitRemote(s string) (host, dir string) {
	at := strings.LastIndex(s, "@") + 1
	rest := s[at:]
	if strings.HasPrefix(rest, "[") {
		if end := strings.Index(rest, "]"); end >= 0 {
			if after, ok := strings.CutPrefix(rest[end+1:], ":"); ok {
				return s[:at+end+1], after
			}
			return s, ""
		}
	}
	if colon := strings.Index(rest, ":"); colon >= 0 {
		return s[:at+colon], rest[colon+1:]
	}
	return s, ""
}

// Returns the board [host] as ssh takes it, without the brackets of an
// IPv6 address.
func sshHost(host string) string {
	at := strings.LastIndex(host, "@") + 1
	if rest := host[at:]; strings.HasPrefix(rest, "[") && strings.HasSuffix(rest, "]") {
		return host[:at] + rest[1:len(rest)-1]
	}
	return host
}

// Returns the board [host] as scp takes it, with an IPv6 address in
// brackets.
func scpHost(host string) string {
	at := strings.LastIndex(host, "@") + 1
	if rest := host[at:]; strings.Contains(rest, ":") && !strings.HasPrefix(rest, "[") {
		return host[:at] + "[" + rest + "]"
	}
	return host
}

// Returns the path on the board of the program [name] in the folder
// [dir]. A folder under `~` becomes relative, since ssh and scp start in
// the home folder and a quoted `~` isn't expanded.
func remotePath(dir, name string) string {
	dir = strings.ReplaceAll(dir, "\\", "/")
	if dir == "~" {
		dir = "."
	} else if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		dir = rest
	}
	return path.Join(dir, name)
}

// Returns [s] quoted for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Returns the command that runs the program at [remote] on the board
// with [args], and removes it afterwards unless [keep] is set. The
// command goes through `sh`, whatever the login shell. It writes the
// program's process ID next to it, for [remoteKill], and outlives an
// interrupt so that the cleanup runs and the program's status comes back.
func remoteRun(remote string, args []string, keep bool) string {
	script := `p=$1; shift; trap : INT TERM HUP; chmod +x "$p" && sh -c 'echo $$ > "$0.pid"; exec "$0" "$@"' "$p" "$@"; s=$?; rm -f "$p.pid"`
	if !keep {
		script += ` "$p"`
	}
	script += `; exit $s`
	words := []string{"sh", "-c", shellQuote(script), "sh", shellQuote(remote)}
	for _, a := range args {
		words = append(words, shellQuote(a))
	}
	return strings.Join(words, " ")
}

// Returns the command that sends the program at [remote] on the board
// the signal matching [sig]: an interrupt for an interrupt, and a request
// to stop for anything else.
func remoteKill(remote string, sig os.Signal) string {
	name := "TERM"
	if sig == os.Interrupt {
		name = "INT"
	}
	script := `kill -` + name + ` "$(cat "$1.pid")" 2>/dev/null`
	return "sh -c " + shellQuote(script) + " sh " + shellQuote(remote)
}

// Reports whether vex runs in an interactive terminal, where the program
// gets a terminal on the board too.
func interactive(stdout io.Writer) bool {
	out, ok := stdout.(*os.File)
	if !ok {
		return false
	}
	for _, f := range []*os.File{os.Stdin, out} {
		info, err := f.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return false
		}
	}
	return true
}

// Runs the ssh command [cmd] and returns the remote program's exit status.
// The first signal from [stop] runs the command [kill] makes, which stops
// the program on the board; a second one ends ssh itself.
func runRemote(cmd *exec.Cmd, stop <-chan os.Signal, kill func(os.Signal) *exec.Cmd, stderr io.Writer) int {
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "vex: %v\n", err)
		return exitError
	}
	done := make(chan error, 1)
	crash := make(chan *panics.Worker, 2)
	report := func(w *panics.Worker) { crash <- w }
	panics.Go(report, func() {
		panics.Plant("deploy-wait")
		done <- cmd.Wait()
	})
	var caught os.Signal
	var killed chan struct{}
	for {
		select {
		case w := <-crash:
			cmd.Process.Kill()
			panic(w)
		case err := <-done:
			if killed != nil {
				select {
				case <-killed:
				case w := <-crash:
					panic(w)
				case <-time.After(10 * time.Second):
				}
			}
			var exit *exec.ExitError
			switch {
			case err == nil:
				return exitOK
			case errors.As(err, &exit) && exit.ExitCode() >= 0 && (caught == nil || exit.ExitCode() != 255):
				return exit.ExitCode()
			case caught != nil:
				if n, ok := caught.(syscall.Signal); ok {
					return 128 + int(n)
				}
				return exitError
			}
			fmt.Fprintf(stderr, "vex: %v\n", err)
			return exitError
		case sig := <-stop:
			if killed != nil {
				cmd.Process.Kill()
				continue
			}
			caught = sig
			killed = make(chan struct{})
			over := killed
			panics.Go(report, func() {
				panics.Plant("deploy-kill")
				k := kill(sig)
				k.Stdout, k.Stderr = io.Discard, io.Discard
				k.Run()
				close(over)
			})
		}
	}
}
