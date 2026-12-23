package tests

import (
	"archive/zip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// tools/sdk/unpack.sh unpacks the Windows SDK .zip where unzip is
// missing, as it is in windows-latest's Git Bash, using bsdtar or 7z.
// Each case runs the script with a PATH made of links to the system's
// own tools minus the ones it hides.
func TestSDKUnpackWithoutUnzip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the script runs under Git Bash there; the release workflow's Windows test job covers it")
	}
	script, err := filepath.Abs("../tools/sdk/unpack.sh")
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "vex-sdk-test.zip")
	files := map[string]string{
		"vex-sdk/version":        "1.2.3\n",
		"vex-sdk/a folder/b.txt": "spaces\n",
	}
	writeZip(t, archive, files)

	tars := []string{"tar", "bsdtar"}
	sevens := []string{"7z", "7za", "7zz"}
	bsdtar := false
	for _, dir := range []string{"/usr/bin", "/bin"} {
		for _, name := range tars {
			out, _ := exec.Command(filepath.Join(dir, name), "--version").Output()
			bsdtar = bsdtar || strings.Contains(string(out), "bsdtar")
		}
	}
	seven := ""
	for _, name := range sevens {
		if p, err := exec.LookPath(name); err == nil {
			seven = p
			break
		}
	}

	noBsdtar, no7z := "", ""
	if !bsdtar {
		noBsdtar = "no bsdtar in /usr/bin or /bin"
	}
	if seven == "" {
		no7z = "no 7z on PATH"
	}
	for _, c := range []struct {
		name   string
		hide   []string
		extra  string
		skip   string
		failed bool
	}{
		{name: "bsdtar", hide: []string{"unzip"}, skip: noBsdtar},
		{name: "7z", hide: append([]string{"unzip"}, tars...), extra: seven, skip: no7z},
		{name: "none", hide: append(append([]string{"unzip"}, tars...), sevens...), failed: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.skip != "" {
				t.Skip(c.skip)
			}
			bin := shimPath(t, c.hide, c.extra)
			dir := filepath.Join(t.TempDir(), "Vex SDK test")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/sh", script, archive, dir)
			cmd.Env = append(os.Environ(), "PATH="+bin)
			out, err := cmd.CombinedOutput()
			if c.failed {
				if err == nil || !strings.Contains(string(out), "needs unzip, bsdtar or 7z") {
					t.Fatalf("want a failure naming the missing tools, got err %v:\n%s", err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			for name, want := range files {
				got, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

// Writes a .zip at path holding files, keyed by slash-separated name.
func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, body := range files {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// Returns a folder of links to every tool in /usr/bin and /bin except
// those named in hide, plus a link to the tool extra when it isn't empty.
func shimPath(t *testing.T, hide []string, extra string) string {
	t.Helper()
	bin := t.TempDir()
	hidden := map[string]bool{}
	for _, h := range hide {
		hidden[h] = true
	}
	for _, dir := range []string{"/usr/bin", "/bin"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			link := filepath.Join(bin, e.Name())
			if hidden[e.Name()] {
				continue
			}
			if _, err := os.Lstat(link); err == nil {
				continue
			}
			if err := os.Symlink(filepath.Join(dir, e.Name()), link); err != nil {
				t.Fatal(err)
			}
		}
	}
	if extra != "" {
		if err := os.Symlink(extra, filepath.Join(bin, filepath.Base(extra))); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
	}
	return bin
}
