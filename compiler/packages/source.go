package packages

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Where a package comes from: a git repository, and the folder inside it
// for repositories that hold several packages, a folder on disk, or an
// extension installed into the SDK.
type source struct {
	git  string
	path string

	// The absolute folder of a path dependency, whose [path] is the
	// folder as written; empty for packages from git.
	local string

	// The name of a package an extension of the SDK provides, as
	// [FromSDK] finds it; empty for other packages.
	sdk string
}

// Returns the repository and folder without the URL scheme, such as
// `github.com/ann/charts`, which names the package in the cache. Local
// repositories are named by their absolute path under `local/`.
func (s source) id(root string) string {
	if s.local != "" {
		return "path:" + filepath.ToSlash(s.local)
	}
	if s.sdk != "" {
		return "sdk:" + s.sdk
	}
	repo := strings.TrimSuffix(strings.TrimRight(s.git, "/"), ".git")
	if u, err := url.Parse(repo); err == nil && u.Scheme != "" && u.Scheme != "file" && u.Host != "" {
		repo = u.Host + u.Path
	} else if i := strings.Index(repo, "@"); i >= 0 && strings.Contains(repo[i:], ":") && !strings.Contains(repo, "://") {
		// An scp-like address such as git@github.com:ann/charts.
		repo = strings.Replace(repo[i+1:], ":", "/", 1)
	} else {
		repo = "local/" + strings.TrimPrefix(filepath.ToSlash(localPath(repo, root)), "/")
	}
	if s.path != "" {
		repo += "/" + s.path
	}
	return safePath.ReplaceAllString(repo, "_")
}

var safePath = regexp.MustCompile(`[^A-Za-z0-9._~+/-]|\.\.+`)

// Returns the folder of a local repository [repo], a `file://` URL or a
// path relative to [root].
func localPath(repo, root string) string {
	if strings.HasPrefix(repo, "file://") {
		if u, err := url.Parse(repo); err == nil {
			// On Windows both file:///C:/git and file://C:/git name C:\git.
			p := u.Path
			if filepath.VolumeName(u.Host) != "" {
				p = u.Host + p
			} else if len(p) > 1 && filepath.VolumeName(p[1:]) != "" {
				p = p[1:]
			}
			return filepath.FromSlash(p)
		}
	}
	if filepath.IsAbs(repo) {
		return repo
	}
	return filepath.Join(root, repo)
}

// Returns the address to give git for the repository.
func (s source) url(root string) string {
	if strings.Contains(s.git, "://") || strings.Contains(s.git, "@") {
		return s.git
	}
	p := filepath.ToSlash(localPath(s.git, root))
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return "file://" + p
}

// Returns the tag that marks version [v], such as `v0.3.1`, or
// `camera/v0.2.0` for a package in a folder.
func (s source) tag(v version) string {
	if s.path != "" {
		return s.path + "/v" + v.String()
	}
	return "v" + v.String()
}

// Returns the name of the package for messages.
func (s source) String() string {
	if s.local != "" {
		return s.local
	}
	if s.sdk != "" {
		return "the SDK's package " + s.sdk
	}
	if s.path != "" {
		return s.git + " (" + s.path + ")"
	}
	return s.git
}

// Runs git with [args] and returns what it printed.
func git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Env = gitEnv()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		var notFound *exec.Error
		if errors.As(err, &notFound) {
			return "", errors.New("vex get needs git; install it and try again")
		}
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return out.String(), nil
}

// Returns the environment git runs with: no password prompts, and only
// the usual protocols.
func gitEnv() []string {
	return append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https:http:ssh:git:file")
}

// Returns the versions tagged in the repository of [s], oldest first.
func listVersions(s source, root string) ([]version, error) {
	out, err := git("ls-remote", "--tags", "--refs", "--", s.url(root))
	if err != nil {
		return nil, fmt.Errorf("can't read the versions of %s:\n%s", s, err)
	}
	prefix := "refs/tags/" + s.tag(version{})
	prefix = prefix[:len(prefix)-len("0.0.0")]
	var vs []version
	for _, line := range strings.Split(out, "\n") {
		_, ref, ok := strings.Cut(line, "\t")
		if !ok || !strings.HasPrefix(ref, prefix) {
			continue
		}
		if v, ok := parseVersion(ref[len(prefix):]); ok && v.Parts == 3 {
			vs = append(vs, v)
		}
	}
	sort.Slice(vs, func(i, j int) bool { return vs[i].Less(vs[j]) })
	return vs, nil
}

// Returns the content hash of the files in folder [dir]: `sha256:` and
// the SHA-256 of a list with the SHA-256 and path of each file, sorted by
// path, one `<hex>  <path>` line each, with `/` between folders. File
// modes, times and empty folders aren't part of it, so a package hashes
// the same on every system.
func hashDir(dir string) (string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)
	sum := sha256.New()
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(sum, "%x  %s\n", sha256.Sum256(data), f)
	}
	return "sha256:" + hex.EncodeToString(sum.Sum(nil)), nil
}
