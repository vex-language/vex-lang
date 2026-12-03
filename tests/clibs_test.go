package tests

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Skips a test whose C library isn't installed, unless
// $VEX_C_LIBS_REQUIRED is set, as on CI, where it fails instead.
func clibSkip(t *testing.T, format string, args ...any) {
	t.Helper()
	if os.Getenv("VEX_C_LIBS_REQUIRED") != "" {
		t.Fatalf(format, args...)
	}
	t.Skipf(format, args...)
}

// Reports why a C program including [header] and linked with [lib] can't
// be built here, or "" when it can.
func clibMissing(t *testing.T, header, lib string) string {
	command, err := cc.Command()
	if err != nil {
		return err.Error()
	}
	exe := filepath.Join(t.TempDir(), "probe")
	args := append(command[1:len(command):len(command)], "-x", "c", "-", "-o", exe, "-l"+lib)
	cmd := exec.Command(command[0], args...)
	cmd.Stdin = strings.NewReader(fmt.Sprintf("#include <%s>\nint main(void) { return 0; }\n", header))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Sprintf("%s and lib%s aren't installed: %s", header, lib, bytes.TrimSpace(out))
	}
	return ""
}

// Builds the project examples/c/[name], skipping the test when its C
// library is missing, and returns the program.
func buildCExample(t *testing.T, name, header, lib string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the C library examples use the system's SQLite and libcurl, which Windows doesn't provide")
	}
	if *target != "" {
		t.Skip("the C library examples are built for the host only")
	}
	if why := clibMissing(t, header, lib); why != "" {
		clibSkip(t, "%s", why)
	}
	path := filepath.Join("..", "examples", "c", name)
	src, opts, err := compileProgram(path)
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(t.TempDir(), name)
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	return exe
}

// Runs [exe] with [args], also under GC stress, and compares its output
// with examples/c/[name].out.
func checkCExample(t *testing.T, name, exe string, args ...string) {
	t.Helper()
	out := filepath.Join("..", "examples", "c", name+".out")
	want, err := os.ReadFile(out)
	if err != nil && !*update {
		t.Fatal(err)
	}
	for _, env := range [][]string{nil, {"VEX_GC_STRESS=1", "VEX_GC_VERIFY=1"}} {
		cmd := exec.Command(exe, args...)
		cmd.Env = append(os.Environ(), env...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		got, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v %v\n%s", env, err, stderr.String())
		}
		if *update && env == nil {
			if err := os.WriteFile(out, got, 0o644); err != nil {
				t.Fatal(err)
			}
			return
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%v output differs from %s.out\n--- got\n%s--- want\n%s", env, name, got, want)
		}
	}
}

// Runs the SQLite wrapper in examples/c/sqlite.
func TestCLibSQLite(t *testing.T) {
	exe := buildCExample(t, "sqlite", "sqlite3.h", "sqlite3")
	checkCExample(t, "sqlite", exe)
}

// Runs the libcurl wrapper in examples/c/curl against a local server.
func TestCLibCurl(t *testing.T) {
	exe := buildCExample(t, "curl", "curl/curl.h", "curl")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "hello, request %s", r.Header.Get("X-Request-Id"))
	})
	mux.HandleFunc("POST /echo", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s from %s: %s", r.Method, r.Header.Get("Content-Type"), r.Header.Get("User-Agent"), body)
	})
	mux.HandleFunc("GET /big", func(w http.ResponseWriter, r *http.Request) {
		w.Write(bytes.Repeat([]byte("x"), 64*1024))
	})
	mux.HandleFunc("GET /slow", func(w http.ResponseWriter, r *http.Request) {
		ms, err := strconv.Atoi(r.URL.Query().Get("ms"))
		if err != nil {
			ms = 2000
		}
		select {
		case <-time.After(time.Duration(ms) * time.Millisecond):
			fmt.Fprintf(w, "done after %d ms", ms)
		case <-r.Context().Done():
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	checkCExample(t, "curl", exe, server.URL)
}
