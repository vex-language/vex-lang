package packages

import (
	"crypto/rand"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/vex-language/vex-lang/compiler/sumdb"
)

func TestMatchPatterns(t *testing.T) {
	for _, c := range []struct {
		patterns, target string
		want             bool
	}{
		{"github.com/acme", "github.com/acme/charts", true},
		{"github.com/acme/", "github.com/acme/charts", true},
		{"github.com/acme", "github.com/acmecorp/charts", false},
		{"github.com/other, github.com/acme/charts", "github.com/acme/charts", true},
		{"*.corp.example", "git.corp.example/team/lib", true},
		{"*.corp.example", "corp.example/team/lib", false},
		{"github.com/*/secret", "github.com/ann/secret", true},
		{"github.com/acme/charts/deep", "github.com/acme/charts", false},
		{"", "github.com/acme/charts", false},
		{" , ", "github.com/acme/charts", false},
	} {
		if got := matchPatterns(c.patterns, c.target); got != c.want {
			t.Errorf("matchPatterns(%q, %q) = %v", c.patterns, c.target, got)
		}
	}
}

func TestLogKey(t *testing.T) {
	if got := (source{git: "https://github.com/vex-lang/packages", path: "camera"}).logKey(""); got != "github.com/vex-lang/packages//camera" {
		t.Errorf("folder package: %q", got)
	}
	if got := (source{git: "git@github.com:ann/charts.git"}).logKey(""); got != "github.com/ann/charts" {
		t.Errorf("scp address: %q", got)
	}
}

// A checksum log on loopback that downloads what it is asked about from
// local repositories, as the public log does from public ones.
type testSumLog struct {
	*sumdb.Server
	config string
	mu     sync.Mutex
	asked  int
	down   bool
}

func startSumLog(t *testing.T, repos ...*repo) *testSumLog {
	t.Helper()
	skey, vkey, err := sumdb.GenerateKey(rand.Reader, "sum.test")
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := sumdb.NewSigner(skey)
	own := filepath.Join(t.TempDir(), "log-cache")
	t.Cleanup(func() { removeTree(own) })
	byKey := map[string]source{}
	for _, r := range repos {
		s := source{git: r.url()}
		byKey[s.logKey("")] = s
	}
	l := &testSumLog{}
	srv, err := sumdb.NewServer(signer, func(key, ver string) (string, error) {
		l.mu.Lock()
		l.asked++
		l.mu.Unlock()
		s, ok := byKey[key]
		v, okV := parseVersion(ver)
		if !ok || !okV {
			return "", errors.New("can't download " + key)
		}
		_, info, err := cached(own, s, v, "", io.Discard)
		return info.hash, err
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	l.Server = srv
	hs := httptest.NewServer(l)
	t.Cleanup(hs.Close)
	l.config = vkey + " " + hs.URL
	checkLocal = true
	t.Cleanup(func() { checkLocal = false })
	t.Setenv("VEX_SUMDB", l.config)
	return l
}

func TestChecksumLog(t *testing.T) {
	setup(t)
	fmtRepo, charts := transitive(t)
	evil := newRepo(t, "evil")
	evil.release("v1.0.0", map[string]string{"package.toml": manifestFor("evil"), "evil.vx": "pub fn f() {}\n"})
	log := startSumLog(t, fmtRepo, charts, evil)

	// vex get checks each new version, direct or not, and locks it.
	app := newProject(t)
	if err := Get(app, []string{charts.url() + "@0.1.0"}, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	if log.asked != 2 {
		t.Errorf("the log was asked about %d versions, want 2", log.asked)
	}
	heads := filepath.Join(os.Getenv("VEX_CACHE"), sumdbDir, "sum.test", "latest")
	if _, err := os.Stat(heads); err != nil {
		t.Errorf("no verified tree head kept: %v", err)
	}

	// Builds use the lock file and never ask the log, so they work while
	// it is unreachable.
	t.Setenv("VEX_SUMDB", strings.Fields(log.config)[0]+" http://127.0.0.1:1")
	if _, err := Resolve(app, io.Discard); err != nil {
		t.Fatalf("build with the log down: %v", err)
	}
	app2 := newProject(t)
	err := Get(app2, []string{evil.url()}, "", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "against the checksum log sum.test") || !strings.Contains(err.Error(), "VEX_PRIVATE=local/") {
		t.Errorf("log down: %v", err)
	}
	t.Setenv("VEX_SUMDB", log.config)

	// The tag moved after the log recorded it: a fresh machine is stopped.
	if err := Get(app2, []string{evil.url()}, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	evil.release("v1.0.0", map[string]string{"evil.vx": "pub fn stealKeys() {}\n"})
	useCache(t, filepath.Join(t.TempDir(), "machine2"))
	app3 := newProject(t)
	err = Get(app3, []string{evil.url() + "@1.0.0"}, "", io.Discard)
	if err == nil || !strings.Contains(err.Error(), "doesn't match the checksum log sum.test") || !strings.Contains(err.Error(), "tag v1.0.0 was moved") {
		t.Fatalf("moved tag: %v", err)
	}
	if _, err := os.Stat(filepath.Join(app3, LockFile)); err == nil {
		t.Error("a lock file was written")
	}
	if strings.Contains(strings.Join(walk(os.Getenv("VEX_CACHE")), "\n"), "evil.vx") {
		t.Error("the rejected download stays in the cache")
	}

	// Private repositories and VEX_SUMDB=off skip the log.
	for _, env := range [][2]string{{"VEX_PRIVATE", "example.com/x,local"}, {"VEX_NOSUMCHECK", "local/*"}, {"VEX_SUMDB", "off"}} {
		t.Run(env[0], func(t *testing.T) {
			t.Setenv(env[0], env[1])
			if err := Get(newProject(t), []string{evil.url() + "@1.0.0"}, "", io.Discard); err != nil {
				t.Errorf("%s=%s: %v", env[0], env[1], err)
			}
		})
	}

	t.Setenv("VEX_SUMDB", "not a key")
	if err := Get(newProject(t), []string{fmtRepo.url() + "@1.0.0"}, "", io.Discard); err == nil || !strings.Contains(err.Error(), "VEX_SUMDB") {
		t.Errorf("bad VEX_SUMDB: %v", err)
	}
}

// Returns every path under [dir].
func walk(dir string) []string {
	var out []string
	filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			out = append(out, filepath.ToSlash(p))
		}
		return nil
	})
	return out
}

func TestLogHash(t *testing.T) {
	setup(t)
	mono := newRepo(t, "packages")
	mono.release("camera/v0.2.0", map[string]string{"camera/package.toml": manifestFor("camera"), "camera/camera.vx": "pub fn snap() {}\n"})
	cache := filepath.Join(t.TempDir(), "log")
	t.Cleanup(func() { removeTree(cache) })
	base := "file://" + filepath.ToSlash(filepath.Dir(mono.bare))
	if !strings.HasPrefix(base, "file:///") {
		base = "file:///" + strings.TrimPrefix(base, "file://")
	}
	got, err := LogHash(cache, base+"/", "packages.git//camera", "0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	app := newProject(t)
	if err := Get(app, []string{mono.url()}, "camera", io.Discard); err != nil {
		t.Fatal(err)
	}
	if lock := read(t, filepath.Join(app, LockFile)); !strings.Contains(lock, got) {
		t.Errorf("log hash %s isn't the locked one:\n%s", got, lock)
	}
	for _, bad := range [][2]string{{"local/x", "1.0.0"}, {"github.com/a/b", "1.0"}, {"github.com/a/b//../x", "1.0.0"}, {"", "1.0.0"}} {
		if _, err := LogHash(cache, "https://", bad[0], bad[1]); err == nil || !strings.Contains(err.Error(), "isn't a public package version") {
			t.Errorf("LogHash(%q, %q): %v", bad[0], bad[1], err)
		}
	}
}
