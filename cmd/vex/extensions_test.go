package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/extensions"
	"github.com/vex-language/vex-lang/compiler/modules"
)

// The name of the copy of the test binary that acts as an extension's
// executable.
const fakeExtensionName = "vex-fake"

// The variable that tells the fake extension how to answer doctor.
const fakeDoctorVar = "VEX_TEST_FAKE_DOCTOR"

// The variable that makes the fake extension clean as the ui extension
// does: it removes the project's build folder, then runs the built-in
// vex clean.
const fakeCleanVar = "VEX_TEST_FAKE_CLEAN"

// The variable that makes the fake extension's prepare fail.
const fakePrepareVar = "VEX_TEST_FAKE_PREPARE"

// Acts as an extension's executable, or as the program vex-hello on the
// PATH: prints its arguments and the variables vex sets, answers help and
// doctor, and exits with status 3 when an argument is "fail".
func fakeExtension(name string, args []string) int {
	if len(args) == 2 && args[0] == "help" {
		fmt.Printf("fake help for %s\n", args[1])
		return 0
	}
	if len(args) > 2 && args[0] == "doctor" && args[1] == "--json" {
		switch os.Getenv(fakeDoctorVar) {
		case "orphan":
			// A program left running with the output still open.
			sleep := exec.Command("sleep", "20")
			sleep.Stdout = os.Stdout
			sleep.Start()
			fmt.Println(`{"id":"xcode","status":"ok","summary":"Xcode 26.1"}`)
			fmt.Println(`{"id":"devices","status":"ok"}`)
		case "malformed":
			fmt.Println(`{"id":"xcode","status":"great"}`)
			fmt.Println(`{"id":"devices","status":"ok","summary":"2 phones"}`)
		default:
			fmt.Println(`{"id":"xcode","status":"ok","summary":"Xcode 26.1"}`)
			fmt.Println(`{"id":"devices","status":"warning","summary":"a phone is locked","fix":"unlock it"}`)
		}
		return 0
	}
	if len(args) == 1 && args[0] == "prepare" && os.Getenv(fakePrepareVar) == "fail" {
		fmt.Fprintln(os.Stderr, "prepare: can't write ios/Vex/Packages/Package.swift")
		return 4
	}
	if len(args) > 0 && args[0] == "clean" && os.Getenv(fakeCleanVar) != "" {
		os.RemoveAll("build")
		return runClean(args[1:], os.Stdout, os.Stderr)
	}
	wd, _ := os.Getwd()
	fmt.Printf("%s args=%s VEX_EXTENSION=%s VEX_SDK=%s VEX=%t cwd=%s", name, strings.Join(args, "|"),
		os.Getenv("VEX_EXTENSION"), os.Getenv("VEX_SDK"), os.Getenv("VEX") != "", filepath.Base(wd))
	if v := os.Getenv("VEX_VERBOSE"); v != "" {
		fmt.Printf(" VEX_VERBOSE=%s", v)
	}
	fmt.Println()
	for _, a := range args {
		switch a {
		case "fail":
			return 3
		case "sigterm":
			p, _ := os.FindProcess(os.Getpid())
			p.Signal(syscall.SIGTERM)
			time.Sleep(5 * time.Second)
		}
	}
	return 0
}

const fakeManifest = `[extension]
name = "%s"
version = "0.3.0"
vex = "%s"
description = "Native apps"
exec = "bin/vex-fake"

[[command]]
name = "%s"
summary = "List devices"

[project]
tables = ["app", "module"]
commands = ["run", "build", "test", "clean"]

[[template]]
name = "app"
summary = "An app for phones"
path = "templates/app"
flag = "app"

[[template.param]]
name = "id"
default = "com.example.{{name}}"
help = "the app id"

[[doctor]]
id = "xcode"
title = "Xcode"

[[doctor]]
id = "devices"
title = "Phones"

[packages]
ui = "package"
`

// Copies the test binary to [dst], which then acts as the fake extension
// or program its name says.
func linkSelf(t *testing.T, dst string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if os.Link(self, dst) == nil {
		return
	}
	data, err := os.ReadFile(self)
	if err == nil {
		err = os.WriteFile(dst, data, 0o755)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// Makes a new SDK folder the one vex uses for the rest of the test, with
// an extension named [name], made for vex [vex], that adds the command
// [cmd]. Returns the SDK folder.
func fakeSDK(t *testing.T, name, vex, cmd string) string {
	t.Helper()
	root := t.TempDir()
	addExtension(t, root, name, vex, cmd)
	old := sdkRoot
	sdkRoot = func() string { return root }
	t.Cleanup(func() { sdkRoot = old })
	return root
}

// Installs the fake extension [name] into the SDK in [root].
func addExtension(t *testing.T, root, name, vex, cmd string) {
	t.Helper()
	dir := filepath.Join(root, extensions.Folder, name)
	writeTree(t, dir, map[string]string{
		extensions.ManifestFile:            fmt.Sprintf(fakeManifest, name, vex, cmd),
		"templates/app/package.toml.tmpl":  "[package]\nname = \"{{name}}\"\nversion = \"1.0.0+1\"\n\n[dependencies]\nui = { sdk = \"ui\" }\n\n[app]\n",
		"templates/app/lib/main.vx.tmpl":   "import \"package:ui\"\n\nfn main() {\n    ui.show(\"{{Name}}\")\n}\n",
		"templates/app/ios/{{Name}}.plist": "<string>{{id}}</string>\n",
		"package/package.toml":             "[package]\nname = \"ui\"\nversion = \"0.3.0\"\n",
		"package/ui.vx":                    "/// Shows [title].\npub fn show(title: string) {\n    println(title)\n}\n",
	})
	linkSelf(t, filepath.Join(dir, "bin", fakeExtensionName+exeSuffix()))
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExtensionCommand(t *testing.T) {
	t.Setenv(extensionEnv, "")
	root := fakeSDK(t, "ui", modules.Version(), "devices")
	code, out, errOut := runCLI("devices", "--json", "a b")
	want := fmt.Sprintf("vex-fake args=devices|--json|a b VEX_EXTENSION=ui VEX_SDK=%s VEX=true", root)
	if code != exitOK || !strings.Contains(out, want) {
		t.Errorf("code %d, output %q, stderr %q, want %q", code, out, errOut, want)
	}
	if code, _, _ := runCLI("devices", "fail"); code != 3 {
		t.Errorf("exit status: %d, want 3", code)
	}
	if runtime.GOOS != "windows" {
		if code, _, _ := runCLI("devices", "sigterm"); code != 128+int(syscall.SIGTERM) {
			t.Errorf("stopped by SIGTERM: %d, want %d", code, 128+int(syscall.SIGTERM))
		}
	}
	if code, _, errOut := runCLI("nonesuch"); code != exitUsage || !strings.Contains(errOut, `unknown command "nonesuch"`) {
		t.Errorf("unknown: %d %q", code, errOut)
	}
}

func TestClaimedProjects(t *testing.T) {
	t.Setenv(extensionEnv, "")
	fakeSDK(t, "ui", modules.Version(), "devices")
	base := t.TempDir()
	writeTree(t, base, map[string]string{
		"app/package.toml":       "[package]\nname = \"app\"\n\n[app]\nios = \"26.0\"\n",
		"sub/package.toml":       "[package]\nname = \"sub\"\n\n[app.ios]\nteam = \"X\"\n",
		"module/package.toml":    "[package]\nname = \"module\"\n\n[module]\nid = \"m\"\n",
		"android/package.toml":   "[package]\nname = \"android\"\n\n[module.android]\nnamespace = \"m\"\n",
		"assets/package.toml":    "[package]\nname = \"assets\"\n\n[assets]\nicons = \"x\"\n",
		"plain/package.toml":     "[package]\nname = \"plain\"\n",
		"plain/main.vx":          "fn main() {}\n",
		"plain/ios/Info.plist":   "",
		"plain/android/a.gradle": "",
	})
	chdir(t, filepath.Join(base, "app"))
	for _, cmd := range []string{"run", "build", "test", "clean"} {
		code, out, errOut := runCLI(cmd, "--device", "x y", "--", "-v")
		if want := "args=" + cmd + "|--device|x y|--|-v VEX_EXTENSION=ui"; code != exitOK || !strings.Contains(out, want) {
			t.Errorf("%s: code %d, output %q, stderr %q", cmd, code, out, errOut)
		}
	}
	// Builds that Xcode and Gradle run stay with the built-in.
	if code, out, errOut := runCLI("build", "--print-app-info", "--json"); code != exitOK || !strings.Contains(out, `"ios":"26.0"`) {
		t.Errorf("print-app-info: %d %q %q", code, out, errOut)
	}
	for _, flag := range []string{"--xcode=true", "--shared", "-archive", "--xcode-info-plist"} {
		if _, out, _ := runCLI("build", flag, "--bogus"); strings.Contains(out, "vex-fake") {
			t.Errorf("%s was handed on: %q", flag, out)
		}
	}
	// So is a project's subfolder, and a file inside it.
	writeTree(t, base, map[string]string{"app/lib/main.vx": "fn main() {}\n"})
	chdir(t, filepath.Join(base, "app", "lib"))
	if _, out, _ := runCLI("test"); !strings.Contains(out, "args=test VEX_EXTENSION=ui") {
		t.Errorf("from lib: %q", out)
	}
	chdir(t, base)
	if _, out, _ := runCLI("run", filepath.Join("app", "lib", "main.vx")); !strings.Contains(out, "args=run|"+filepath.Join("app", "lib", "main.vx")+" ") {
		t.Errorf("file argument: %q", out)
	}
	chdir(t, filepath.Join(base, "app"))
	// A folder named on the command line is the project, here one with
	// only [app.ios].
	chdir(t, base)
	if code, out, _ := runCLI("build", "--target", "ios", "sub"); code != exitOK || !strings.Contains(out, "args=build|--target|ios|sub ") || !strings.Contains(out, "cwd="+filepath.Base(base)) {
		t.Errorf("project by argument: %d %q", code, out)
	}
	// Every table the extension claims marks a project, with its tables.
	for _, dir := range []string{"module", "android"} {
		if code, out, _ := runCLI("build", dir); code != exitOK || !strings.Contains(out, "args=build|"+dir+" VEX_EXTENSION=ui") {
			t.Errorf("claimed by [%s]: %d %q", dir, code, out)
		}
	}
	// A table no extension claims marks nothing.
	if code, out, _ := runCLI("clean", "--bogus", "assets"); code != exitUsage || out != "" {
		t.Errorf("[assets] was claimed: %d %q", code, out)
	}
	// Without [app] the built-ins run, even with ios/ and android/ folders.
	chdir(t, filepath.Join(base, "plain"))
	if code, out, errOut := runCLI("clean", "--bogus"); code != exitUsage || out != "" || !strings.Contains(errOut, "Usage: vex clean") {
		t.Errorf("unclaimed: %d %q %q", code, out, errOut)
	}
	chdir(t, base)
	if code, out, errOut := runCLI("check", "plain"); code != exitOK || strings.Contains(out, "vex-fake") {
		t.Errorf("check isn't claimed: %d %q %q", code, out, errOut)
	}
}

// With -v, vex prints the hand-off, which extension and executable get
// the command and the variables they get, passes --verbose, which every
// extension takes, and sets VEX_VERBOSE=1. A -v after -- is the
// program's and stays.
func TestClaimedProjectVerbose(t *testing.T) {
	t.Setenv(extensionEnv, "")
	fakeSDK(t, "ui", modules.Version(), "devices")
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"package.toml": "[package]\nname = \"app\"\n\n[app]\nios = \"26.0\"\n"})
	chdir(t, dir)
	for _, flag := range []string{"-v", "--verbose"} {
		code, out, errOut := runCLI("run", flag, "--", "-v")
		if code != exitOK || !strings.Contains(out, "args=run|--verbose|--|-v ") || !strings.Contains(out, "VEX_VERBOSE=1") {
			t.Errorf("%s: code %d, output %q", flag, code, out)
		}
		if !regexp.MustCompile(`(?m)^vex: handing vex run --verbose -- -v to the extension ui: \S+$`).MatchString(errOut) ||
			!regexp.MustCompile(`(?m)^vex: with VEX=\S+ VEX_SDK=\S+ VEX_EXTENSION=ui VEX_VERBOSE=1$`).MatchString(errOut) {
			t.Errorf("%s: stderr %q", flag, errOut)
		}
	}
	// Without it, no trace and no VEX_VERBOSE.
	if _, out, errOut := runCLI("run"); strings.Contains(out, "VEX_VERBOSE") || strings.Contains(errOut, "handing") {
		t.Errorf("without -v: output %q, stderr %q", out, errOut)
	}
}

func TestClaimedProjectWithoutExtension(t *testing.T) {
	t.Setenv(extensionEnv, "")
	root := t.TempDir()
	old := sdkRoot
	sdkRoot = func() string { return root }
	t.Cleanup(func() { sdkRoot = old })
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"package.toml": "[package]\nname = \"app\"\n\n[app]\n", "main.vx": "fn main() {}\n"})
	chdir(t, dir)
	code, out, errOut := runCLI("run")
	if code != exitError || out != "" || !strings.Contains(errOut, "has [app], which makes the project an app of the app framework") || !strings.Contains(errOut, "Install the Vex UI SDK") {
		t.Errorf("code %d, output %q, stderr %q", code, out, errOut)
	}
}

// With --json, which the tools that drive vex pass, a failure before the
// hand-off is also the error event of their JSON lines protocol, on
// standard output; the message stays on standard error.
func TestClaimedProjectWithoutExtensionJSON(t *testing.T) {
	t.Setenv(extensionEnv, "")
	root := t.TempDir()
	old := sdkRoot
	sdkRoot = func() string { return root }
	t.Cleanup(func() { sdkRoot = old })
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"package.toml": "[package]\nname = \"app\"\n\n[app]\n", "main.vx": "fn main() {}\n"})
	chdir(t, dir)
	code, out, errOut := runCLI("build", "--json")
	if code != exitError || !strings.Contains(errOut, "Install the Vex UI SDK") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	var event map[string]any
	if err := json.Unmarshal([]byte(out), &event); err != nil || strings.Count(out, "\n") != 1 {
		t.Fatalf("stdout %q isn't one JSON line: %v", out, err)
	}
	msg, _ := event["message"].(string)
	if event["event"] != "error" || event["source"] != "vex" || event["code"] != float64(exitError) || !strings.Contains(msg, "has [app]") || strings.HasPrefix(msg, "vex:") {
		t.Errorf("event %v", event)
	}
	if !strings.HasPrefix(out, `{"event":"error","message":`) {
		t.Errorf("fields out of the protocol's order: %s", out)
	}
	// Without --json, no JSON.
	if _, out, _ := runCLI("build"); out != "" {
		t.Errorf("stdout without --json: %q", out)
	}
}

func TestClaimedTableWithoutExtension(t *testing.T) {
	t.Setenv(extensionEnv, "")
	root := t.TempDir()
	old := sdkRoot
	sdkRoot = func() string { return root }
	t.Cleanup(func() { sdkRoot = old })
	// Only [app] needs an extension; another table no installed extension
	// claims leaves the project to the built-ins.
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"package.toml": "[package]\nname = \"m\"\n\n[module]\n"})
	chdir(t, dir)
	if code, out, errOut := runCLI("clean", "--bogus"); code != exitUsage || out != "" || !strings.Contains(errOut, "Usage: vex clean") {
		t.Errorf("code %d, output %q, stderr %q", code, out, errOut)
	}
	// Two extensions that claim one table stop every claimed command,
	// naming both.
	addExtension(t, root, "ui", modules.Version(), "devices")
	addExtension(t, root, "kit", modules.Version(), "kit")
	if err := os.WriteFile(filepath.Join(root, extensions.Folder, "kit", extensions.ManifestFile), []byte(fmt.Sprintf(fakeManifestTables, "kit", modules.Version())), 0o644); err != nil {
		t.Fatal(err)
	}
	want := "the extensions kit and ui both add the projects with [module] in package.toml"
	if code, out, errOut := runCLI("run"); code != exitError || out != "" || !strings.Contains(errOut, want) {
		t.Errorf("clash: code %d, output %q, stderr %q", code, out, errOut)
	}
}

// A manifest that only claims projects, those with [module].
const fakeManifestTables = `[extension]
name = "%s"
version = "1.0.0"
vex = "%s"
exec = "bin/vex-fake"

[project]
tables = ["module"]
commands = ["run"]
`

// `vex get` runs the claiming extension's prepare when its manifest asks
// for it, only in the projects it claims.
func TestAfterGetHook(t *testing.T) {
	t.Setenv(extensionEnv, "")
	t.Setenv(fakePrepareVar, "")
	root := fakeSDK(t, "ui", modules.Version(), "devices")
	file := filepath.Join(root, extensions.Folder, "ui", extensions.ManifestFile)
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	writeTree(t, base, map[string]string{
		"app/package.toml":   "[package]\nname = \"app\"\n\n[app]\n",
		"plain/package.toml": "[package]\nname = \"plain\"\n",
	})

	// Without the hook, nothing runs.
	chdir(t, filepath.Join(base, "app"))
	if code, out, errOut := runCLI("get"); code != exitOK || strings.Contains(out, "vex-fake") {
		t.Errorf("no hook: %d %q %q", code, out, errOut)
	}

	if err := os.WriteFile(file, append(src, "\n[hooks]\nafter-get = true\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCLI("get")
	if want := "vex-fake args=prepare VEX_EXTENSION=ui VEX_SDK=" + root + " VEX=true cwd=app"; code != exitOK || !strings.Contains(out, "Locked 0 packages") || !strings.Contains(out, want) {
		t.Errorf("claimed: %d %q %q", code, out, errOut)
	}
	// A failing prepare fails vex get, with the extension's output.
	t.Setenv(fakePrepareVar, "fail")
	code, _, errOut = runCLI("get")
	if code != 4 || !strings.Contains(errOut, "prepare: can't write ios/Vex/Packages/Package.swift") || !strings.Contains(errOut, "the extension ui failed to prepare the project after vex get (exit status 4)") {
		t.Errorf("failing prepare: %d %q", code, errOut)
	}
	t.Setenv(fakePrepareVar, "")
	// A vex the extension started doesn't come back to it.
	t.Setenv(extensionEnv, "ui")
	if code, out, errOut := runCLI("get"); code != exitOK || strings.Contains(out, "vex-fake") {
		t.Errorf("started by the extension: %d %q %q", code, out, errOut)
	}
	t.Setenv(extensionEnv, "")
	// A project no extension claims gets no prepare.
	chdir(t, filepath.Join(base, "plain"))
	if code, out, errOut := runCLI("get"); code != exitOK || strings.Contains(out, "vex-fake") {
		t.Errorf("unclaimed: %d %q %q", code, out, errOut)
	}
}

func TestLoopGuard(t *testing.T) {
	fakeSDK(t, "ui", modules.Version(), "devices")
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"package.toml": "[package]\nname = \"app\"\n\n[app]\n"})
	chdir(t, dir)
	t.Setenv(extensionEnv, "ui")
	// The built-in runs in a claimed project, and extension commands
	// aren't handed on.
	if code, out, errOut := runCLI("clean", "--bogus"); code != exitUsage || out != "" || !strings.Contains(errOut, "Usage: vex clean") {
		t.Errorf("claimed built-in: %d %q %q", code, out, errOut)
	}
	if code, out, errOut := runCLI("devices"); code != exitUsage || out != "" || !strings.Contains(errOut, "This vex was started by ui (VEX_EXTENSION is set), so it runs only built-in commands") {
		t.Errorf("extension command: %d %q %q", code, out, errOut)
	}
}

func TestExtensionVersionMismatch(t *testing.T) {
	t.Setenv(extensionEnv, "")
	fakeSDK(t, "ui", "0.0.1", "devices")
	want := fmt.Sprintf("the extension ui 0.3.0 was released with vex 0.0.1, but this is vex %s", modules.Version())
	if code, out, errOut := runCLI("devices"); code != exitError || out != "" || !strings.Contains(errOut, want) {
		t.Errorf("command: %d %q %q", code, out, errOut)
	}
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"package.toml": "[package]\nname = \"app\"\n\n[app]\n"})
	chdir(t, dir)
	if code, out, errOut := runCLI("run"); code != exitError || out != "" || !strings.Contains(errOut, want) {
		t.Errorf("claimed run: %d %q %q", code, out, errOut)
	}
	if code, out, _ := runCLI("version"); code != exitOK || !strings.HasSuffix(out, "\nui 0.3.0 (made for vex 0.0.1, so this vex can't use it)\n") {
		t.Errorf("version: %q", out)
	}
}

func TestExtensionDoctor(t *testing.T) {
	t.Setenv(extensionEnv, "")
	fakeSDK(t, "ui", modules.Version(), "devices")
	var b bytes.Buffer
	t.Setenv(fakeDoctorVar, "good")
	if !render(&b, extensionSections(), true, false) {
		t.Errorf("good checks fail the doctor:\n%s", b.String())
	}
	for _, want := range []string{"[✓] ui: Xcode\n    • Xcode 26.1\n", "[!] ui: Phones\n    ! a phone is locked\n      unlock it\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("good: missing %q in\n%s", want, b.String())
		}
	}
	b.Reset()
	t.Setenv(fakeDoctorVar, "malformed")
	if render(&b, extensionSections(), true, false) {
		t.Errorf("a malformed result passes the doctor:\n%s", b.String())
	}
	for _, want := range []string{`[✗] ui: Xcode`, `status "great" isn't one of ok, warning, error, skipped`, "[✓] ui: Phones\n    • 2 phones\n"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("malformed: missing %q in\n%s", want, b.String())
		}
	}
	// A program the extension leaves holding its output can't hang it.
	if _, err := exec.LookPath("sleep"); err == nil {
		old := extensionWaitDelay
		extensionWaitDelay = 500 * time.Millisecond
		defer func() { extensionWaitDelay = old }()
		t.Setenv(fakeDoctorVar, "orphan")
		start := time.Now()
		b.Reset()
		if !render(&b, extensionSections(), true, false) || time.Since(start) > 10*time.Second {
			t.Errorf("orphan: took %v\n%s", time.Since(start), b.String())
		}
	}
}

func TestExtensionTemplates(t *testing.T) {
	t.Setenv(extensionEnv, "")
	fakeSDK(t, "ui", modules.Version(), "devices")
	chdir(t, t.TempDir())
	code, out, errOut := runCLI("new", "--app", "my_notes")
	if code != exitOK || !strings.Contains(out, "Created my_notes in my_notes from the template 'app' of ui") {
		t.Fatalf("new --app: %d %q %q", code, out, errOut)
	}
	for name, want := range map[string]string{
		"my_notes/package.toml":       "name = \"my_notes\"",
		"my_notes/lib/main.vx":        `ui.show("My Notes")`,
		"my_notes/ios/My Notes.plist": "<string>com.example.my_notes</string>",
	} {
		data, err := os.ReadFile(filepath.FromSlash(name))
		if err != nil || !strings.Contains(string(data), want) {
			t.Errorf("%s: %q %v, want %q", name, data, err, want)
		}
	}
	if code, _, errOut := runCLI("new", "--template", "app", "--id", "com.acme.todo", "todo"); code != exitOK {
		t.Errorf("new --template: %d %q", code, errOut)
	} else if data, _ := os.ReadFile(filepath.Join("todo", "ios", "Todo.plist")); !strings.Contains(string(data), "com.acme.todo") {
		t.Errorf("param: %q", data)
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"new", "--id", "x", "plain"}, "--id belongs to an extension's template"},
		{[]string{"new", "--lib", "--app", "both"}, "choose one kind of project, not --app and --lib"},
		{[]string{"new", "--template", "web", "w"}, "no installed extension has the template 'web'"},
		{[]string{"new", "--app", "my_notes"}, "already exists and isn't empty"},
		{[]string{"new", "--app", "--id", "../../escaped", "esc"}, "it holds a folder separator"},
		{[]string{"new", "--app", "--id", `a"b`, "quote"}, "it holds a quote"},
		{[]string{"new", "--app", "--id", "a..b", "dots"}, "it holds .."},
	} {
		if code, _, errOut := runCLI(tt.args...); code == exitOK || !strings.Contains(errOut, tt.want) {
			t.Errorf("%v: %d %q, want %q", tt.args, code, errOut, tt.want)
		}
	}
	for _, name := range []string{"esc", "quote", "dots", "escaped", filepath.Join("..", "escaped")} {
		if _, err := os.Stat(name); err == nil {
			t.Errorf("%s was written", name)
		}
	}
}

func TestSymlinkedExtension(t *testing.T) {
	t.Setenv(extensionEnv, "")
	elsewhere := t.TempDir()
	addExtension(t, elsewhere, "ui", modules.Version(), "devices")
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, extensions.Folder), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(elsewhere, extensions.Folder, "ui"), filepath.Join(root, extensions.Folder, "ui")); err != nil {
		t.Skip("no symbolic links:", err)
	}
	old := sdkRoot
	sdkRoot = func() string { return root }
	t.Cleanup(func() { sdkRoot = old })
	if code, out, errOut := runCLI("devices"); code != exitOK || !strings.Contains(out, "vex-fake args=devices") {
		t.Errorf("code %d, output %q, stderr %q", code, out, errOut)
	}
}

func TestExtensionPackage(t *testing.T) {
	t.Setenv(extensionEnv, "")
	fakeSDK(t, "ui", modules.Version(), "devices")
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"package.toml": "[package]\nname = \"demo\"\n\n[dependencies]\nui = { sdk = \"ui\", version = \"0.3\" }\n",
		"main.vx":      "import \"package:ui\"\n\nfn main() {\n    ui.show(\"hi\")\n}\n",
	})
	if code, out, errOut := runCLI("check", dir); code != exitOK || !strings.Contains(out, "no errors") {
		t.Errorf("check: %d %q %q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(dir, "package.lock")); err == nil {
		t.Errorf("a package of the SDK needs no lock file")
	}
	writeTree(t, dir, map[string]string{"package.toml": "[package]\nname = \"demo\"\n\n[dependencies]\nui = { sdk = \"ui\", version = \"0.4\" }\n"})
	if code, _, errOut := runCLI("check", dir); code != exitError || !strings.Contains(errOut, "needs ui 0.4 or newer, but the installed extension ui is 0.3.0") {
		t.Errorf("too old: %d %q", code, errOut)
	}
}

func TestExtensionConflicts(t *testing.T) {
	t.Setenv(extensionEnv, "")
	root := fakeSDK(t, "ui", modules.Version(), "devices")
	addExtension(t, root, "web", modules.Version(), "devices")
	code, out, errOut := runCLI("devices")
	if code != exitError || out != "" || !strings.Contains(errOut, "the extensions ui and web both add the command 'devices'") || !strings.Contains(errOut, "the extensions ui and web both add package:ui") {
		t.Errorf("code %d, output %q, stderr %q", code, out, errOut)
	}
	// Built-ins keep working, and templates aren't offered.
	if code, _, errOut := runCLI("new", "--app", "x"); code != exitUsage || !strings.Contains(errOut, "the extensions ui and web both add the vex new flag --app") {
		t.Errorf("new: %d %q", code, errOut)
	}
}

func TestPathCommand(t *testing.T) {
	t.Setenv(extensionEnv, "")
	fakeSDK(t, "ui", modules.Version(), "devices")
	bin := t.TempDir()
	linkSelf(t, filepath.Join(bin, "vex-hello"+exeSuffix()))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if code, out, errOut := runCLI("hello", "a", "fail"); code != 3 || !strings.Contains(out, "vex-hello args=a|fail VEX_EXTENSION=vex-hello") {
		t.Errorf("code %d, output %q, stderr %q", code, out, errOut)
	}
	if code, out, _ := runCLI("help", "hello"); code != exitOK || !strings.Contains(out, "vex hello runs "+filepath.Join(bin, "vex-hello"+exeSuffix())) {
		t.Errorf("help: %d %q", code, out)
	}
	if runtime.GOOS != "windows" {
		// An extension's command comes before the PATH, and a built-in
		// before both.
		for _, name := range []string{"vex-devices", "vex-version"} {
			if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho from the PATH\n"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if _, out, _ := runCLI("devices"); !strings.Contains(out, "vex-fake args=devices") {
			t.Errorf("extension first: %q", out)
		}
		if _, out, _ := runCLI("version"); !strings.HasPrefix(out, "vex ") {
			t.Errorf("built-in first: %q", out)
		}
	}
}

func TestExtensionHelp(t *testing.T) {
	t.Setenv(extensionEnv, "")
	fakeSDK(t, "ui", modules.Version(), "devices")
	code, out, _ := runCLI("help")
	for _, want := range []string{"\nui 0.3.0: Native apps\n", "  devices                List devices\n", "in projects with [app] or [module] in package.toml", "new --app", "vex-<command> on the PATH"} {
		if code != exitOK || !strings.Contains(out, want) {
			t.Errorf("help lacks %q:\n%s", want, out)
		}
	}
	if code, out, _ := runCLI("help", "devices"); code != exitOK || out != "fake help for devices\n" {
		t.Errorf("help devices: %d %q", code, out)
	}
	if code, out, _ := runCLI("help", "run"); code != exitOK || !strings.HasPrefix(out, "Usage: vex run") || !strings.HasSuffix(out, "In a project with [app] or [module] in package.toml, vex run goes to the extension ui:\n\nfake help for run\n") {
		t.Errorf("help run: %d %q", code, out)
	}
	if code, out, _ := runCLI("help", "new"); code != exitOK || !strings.Contains(out, "--app") || !strings.Contains(out, `the app id (default "com.example.{{name}}")`) {
		t.Errorf("help new: %d %q", code, out)
	}
	if code, out, _ := runCLI("version"); code != exitOK || out != "vex "+modules.Version()+"\nui 0.3.0\n" {
		t.Errorf("version: %q", out)
	}
}
