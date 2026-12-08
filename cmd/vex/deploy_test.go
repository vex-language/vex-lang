package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// The environment variable naming the file where the fake ssh and scp
// record their arguments.
const fakeLogVar = "VEX_TEST_FAKE_SSH_LOG"

func TestMain(m *testing.M) {
	name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if log := os.Getenv(fakeLogVar); log != "" && (name == "ssh" || name == "scp") {
		os.Exit(fakeSSH(name, os.Args[1:], log))
	}
	if name == fakeExtensionName || name == "vex-hello" {
		os.Exit(fakeExtension(name, os.Args[1:]))
	}
	// A copy of the test binary named vex acts as vex, for tools that run
	// it, such as Xcode.
	if name == "vex" {
		os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// Acts as the ssh or scp [name] with [args], recording them in [log]. The
// board is this machine: scp copies to the path after the host, and ssh
// runs the command with the local sh.
func fakeSSH(name string, args []string, log string) int {
	f, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 255
	}
	fmt.Fprintf(f, "%s %q\n", name, args)
	f.Close()
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		args = args[1:]
	}
	if name == "scp" {
		if len(args) != 2 {
			return 1
		}
		_, dst, _ := strings.Cut(args[1], ":")
		data, err := os.ReadFile(args[0])
		if err == nil {
			err = os.WriteFile(dst, data, 0o755)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if len(args) < 2 {
		return 255
	}
	cmd := exec.Command("sh", "-c", strings.Join(args[1:], " "))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() < 0 {
			return 255
		}
		return exit.ExitCode()
	}
	if err != nil {
		return 255
	}
	return 0
}

// Puts a fake ssh and scp first on the PATH, and returns the file where
// they record their arguments.
func fakeBoard(t *testing.T) string {
	t.Helper()
	needCC(t)
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("the fake board needs sh")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	for _, name := range []string{"ssh", "scp"} {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		dst := filepath.Join(bin, name)
		if os.Link(self, dst) == nil {
			continue
		}
		data, err := os.ReadFile(self)
		if err == nil {
			err = os.WriteFile(dst, data, 0o755)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	log := filepath.Join(t.TempDir(), "log")
	t.Setenv(fakeLogVar, log)
	return log
}

// Returns what the fake ssh and scp recorded in [log].
func readLog(t *testing.T, log string) string {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

const deployProgram = `import "vex:os"

fn main() {
    println("args: {os.args()}")
    eprintln("to stderr")
    os.exit(3)
}
`

func TestDeployRuns(t *testing.T) {
	log := fakeBoard(t)
	path := writeFile(t, deployProgram)
	dir := filepath.ToSlash(t.TempDir())
	host := cc.Host().String()
	code, out, errOut := runCLI("deploy", "--target", host, path, "ann@board:"+dir, "--", "a b", "it's")
	if code != 3 || out != "args: [\"a b\", \"it's\"]\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	exe := cc.Host().Executable("main")
	for _, want := range []string{"Built " + exe + " for " + host + "\n", "Running " + dir + "/" + exe + " on ann@board\n", "to stderr\n"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr %q lacks %q", errOut, want)
		}
	}
	got := readLog(t, log)
	if !strings.Contains(got, `scp ["-q"`) || !strings.Contains(got, `"ann@board:`+dir+"/"+exe+`"]`) {
		t.Errorf("scp: %s", got)
	}
	if !strings.Contains(got, `ssh ["ann@board" "sh -c `) {
		t.Errorf("ssh: %s", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left on the board: %v", entries)
	}
}

func TestDeployKeepAndNoRun(t *testing.T) {
	log := fakeBoard(t)
	path := writeFile(t, "fn main() {\n    println(\"hi\")\n}\n")
	host := cc.Host().String()
	exe := cc.Host().Executable("main")

	dir := filepath.ToSlash(t.TempDir())
	code, out, errOut := runCLI("deploy", path, "board:"+dir, "--keep", "--target", host)
	if code != exitOK || out != "hi\n" {
		t.Fatalf("--keep: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, exe)); err != nil {
		t.Errorf("--keep removed the program: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, exe+".pid")); err == nil {
		t.Error("--keep left the process ID file")
	}

	os.Remove(log)
	dir = filepath.ToSlash(t.TempDir())
	code, out, errOut = runCLI("deploy", "--no-run", "--target", host, path, "board:"+dir)
	if code != exitOK || out != "" || !strings.Contains(errOut, "Copied "+exe+" to board:"+dir+"/"+exe+"\n") {
		t.Fatalf("--no-run: code %d, stdout %q, stderr %q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, exe)); err != nil {
		t.Errorf("--no-run didn't copy the program: %v", err)
	}
	if got := readLog(t, log); strings.Contains(got, "ssh ") {
		t.Errorf("--no-run ran ssh: %s", got)
	}
}

// Deploys a project whose package.toml names the board, folder and target.
func TestDeployProject(t *testing.T) {
	log := fakeBoard(t)
	proj := t.TempDir()
	dir := filepath.ToSlash(t.TempDir())
	toml := fmt.Sprintf("[package]\nname = \"blink\"\n\n[deploy]\nhost = \"pi@raspberrypi.local\"\ntarget = %q\ndir = %q\n", cc.Host(), dir)
	if err := os.WriteFile(filepath.Join(proj, "package.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "main.vx"), []byte("fn main() {\n    println(\"blink\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI("deploy", proj)
	if code != exitOK || out != "blink\n" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, out, errOut)
	}
	exe := cc.Host().Executable("blink")
	if got := readLog(t, log); !strings.Contains(got, `"pi@raspberrypi.local:`+dir+"/"+exe+`"`) || !strings.Contains(got, `ssh ["pi@raspberrypi.local"`) {
		t.Errorf("log: %s", got)
	}
}

func TestDeployErrors(t *testing.T) {
	path := writeFile(t, "fn main() {}\n")
	if code, _, errOut := runCLI("deploy", path); code != exitUsage || !strings.Contains(errOut, "name the board to deploy to") {
		t.Errorf("no board: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("deploy", path, "pi@board", "--target", "beos-x64"); code != exitUsage || !strings.Contains(errOut, `unknown target "beos-x64"`) {
		t.Errorf("bad target: code %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCLI("deploy", path, "pi@board", "extra"); code != exitUsage || !strings.Contains(errOut, "Usage: vex deploy") {
		t.Errorf("too many: code %d, stderr %q", code, errOut)
	}
	proj := t.TempDir()
	os.WriteFile(filepath.Join(proj, "package.toml"), []byte("[package]\nname = \"a\"\n[deploy]\nport = \"22\"\n"), 0o644)
	if code, _, errOut := runCLI("deploy", proj); code != exitError || !strings.Contains(errOut, "unknown key 'port' in [deploy]") {
		t.Errorf("bad project: code %d, stderr %q", code, errOut)
	}
}

func TestSplitRemote(t *testing.T) {
	tests := []struct{ in, host, dir, ssh, scp string }{
		{"pi@raspberrypi.local", "pi@raspberrypi.local", "", "pi@raspberrypi.local", "pi@raspberrypi.local"},
		{"board:/home/pi/apps", "board", "/home/pi/apps", "board", "board"},
		{"pi@10.0.0.2:apps", "pi@10.0.0.2", "apps", "pi@10.0.0.2", "pi@10.0.0.2"},
		{"pi@[fe80::1]:apps", "pi@[fe80::1]", "apps", "pi@fe80::1", "pi@[fe80::1]"},
		{"[::1]", "[::1]", "", "::1", "[::1]"},
	}
	for _, tt := range tests {
		host, dir := splitRemote(tt.in)
		if host != tt.host || dir != tt.dir || sshHost(host) != tt.ssh || scpHost(host) != tt.scp {
			t.Errorf("%q: got %q %q %q %q", tt.in, host, dir, sshHost(host), scpHost(host))
		}
	}
	for dir, want := range map[string]string{"/tmp": "/tmp/app", "~": "app", "~/apps/": "apps/app", `C:\x`: "C:/x/app"} {
		if got := remotePath(dir, "app"); got != want {
			t.Errorf("remotePath(%q) = %q, want %q", dir, got, want)
		}
	}
}

// A writer that reports its first write on a channel.
type firstWrite struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	ready chan struct{}
}

func (w *firstWrite) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf.Len() == 0 {
		close(w.ready)
	}
	return w.buf.Write(p)
}

func (w *firstWrite) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// Interrupts a program running on the board, which stops it there and
// removes it.
func TestDeployInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake board can't signal Windows programs")
	}
	fakeBoard(t)
	path := writeFile(t, `import "vex:os"
import "vex:time"

async fn main() {
    println("ready")
    os.stdout.flush()
    while true {
        await time.sleep(20)
    }
}
`)
	dir := t.TempDir()
	if code := runBuild([]string{path, "-o", dir}, io.Discard, io.Discard); code != exitOK {
		t.Fatal("build failed")
	}
	remote := filepath.ToSlash(filepath.Join(dir, "main"))
	cmd := exec.Command("ssh", "board", remoteRun(remote, nil, false))
	out := &firstWrite{ready: make(chan struct{})}
	cmd.Stdout = out
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	stop := make(chan os.Signal, 1)
	result := make(chan int)
	go func() {
		result <- runRemote(cmd, stop, func(sig os.Signal) *exec.Cmd {
			return exec.Command("ssh", "board", remoteKill(remote, sig))
		}, &errOut)
	}()
	select {
	case <-out.ready:
	case <-time.After(2 * time.Minute):
		t.Fatalf("the program didn't start: %q %q", out.String(), errOut.String())
	}
	stop <- os.Interrupt
	select {
	case code := <-result:
		if code != 130 {
			t.Errorf("code %d, stderr %q", code, errOut.String())
		}
	case <-time.After(2 * time.Minute):
		t.Fatal("the program didn't stop")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("left on the board: %v", entries)
	}
}
