package packages

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/vex-language/vex-lang/compiler/sumdb"
)

// The checksum log used when `VEX_SUMDB` isn't set, as its verifier key
// and optional URL. It stays empty, which turns the check off, until the
// public log is deployed; docs/design/checksum-log.md says how.
const defaultSumDB = ""

// Whether local repositories are checked against the log too; only tests
// turn it on, since a log can't fetch a folder on this machine.
var checkLocal = false

// Returns the name of the package in the checksum log: the repository
// without its scheme, then `//` and the folder for a package in one.
func (s source) logKey(root string) string {
	key := source{git: s.git}.id(root)
	if s.path != "" {
		key += "//" + s.path
	}
	return key
}

// Reports whether a comma-separated list of glob [patterns] matches the
// start of [target], a slash-separated path: `github.com/acme` matches
// `github.com/acme/charts`, and `*.corp.example` matches every repository
// on hosts under it.
func matchPatterns(patterns, target string) bool {
	for _, p := range strings.Split(patterns, ",") {
		p = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(p), "/"))
		if p == "" {
			continue
		}
		parts := strings.Split(target, "/")
		n := strings.Count(p, "/") + 1
		if n > len(parts) {
			continue
		}
		if ok, _ := path.Match(p, strings.Join(parts[:n], "/")); ok {
			return true
		}
	}
	return false
}

// Checks content hash [hash] of version [v] of [s], downloaded into [dir],
// against the checksum log. Local repositories, repositories matched by
// `VEX_PRIVATE` or `VEX_NOSUMCHECK`, and `VEX_SUMDB=off` skip the check.
func (r *resolver) checkLog(s source, v version, dir, hash string) error {
	config := strings.TrimSpace(os.Getenv("VEX_SUMDB"))
	if config == "" {
		config = defaultSumDB
	}
	if config == "" || config == "off" {
		return nil
	}
	repo := source{git: s.git}.id(r.root)
	if strings.HasPrefix(repo, "local/") && !checkLocal ||
		matchPatterns(os.Getenv("VEX_PRIVATE"), repo) || matchPatterns(os.Getenv("VEX_NOSUMCHECK"), repo) {
		return nil
	}
	if r.sums == nil {
		c, err := sumdb.NewClient(config, filepath.Join(r.cache, sumdbDir))
		if err != nil {
			return fmt.Errorf("VEX_SUMDB: %v", err)
		}
		r.sums = c
	}
	logged, err := r.sums.Lookup(s.logKey(r.root), v.String())
	var se *sumdb.SecurityError
	switch {
	case errors.As(err, &se):
		return fmt.Errorf("can't check %s %s: %v", s, v, err)
	case err != nil:
		return fmt.Errorf("can't check %s %s against the checksum log %s:\n%v\n"+
			"For a private repository, add it to VEX_PRIVATE, such as VEX_PRIVATE=%s; VEX_SUMDB=off turns the check off.",
			s, v, r.sums.Name(), err, repo)
	case logged != hash:
		os.Remove(dir + ".info")
		removeTree(dir)
		return fmt.Errorf("%s %s doesn't match the checksum log %s:\n  downloaded hash: %s\n  log hash:        %s\n"+
			"The repository now serves other code for this version than it did when the log first recorded it: tag %s was moved, or the download was tampered with. Check with the package's author before using it.",
			s, v, r.sums.Name(), hash, logged, s.tag(v))
	}
	return nil
}

// Downloads the version [ver] of the package that the checksum log names
// [key] into the cache folder [cache], and returns its content hash. The
// repository is [base] followed by the key's repository, such as
// `https://` and `github.com/ann/charts`. The log's server uses it to
// record versions it hasn't seen.
func LogHash(cache, base, key, ver string) (string, error) {
	repo, folder, _ := strings.Cut(key, "//")
	v, ok := parseVersion(ver)
	if !ok || v.Parts != 3 || repo == "" || strings.HasPrefix(repo, "local/") || strings.Contains(repo, "..") ||
		folder != "" && !validPath(folder) {
		return "", fmt.Errorf("%s %s isn't a public package version", key, ver)
	}
	s := source{git: base + repo, path: folder}
	_, info, err := cached(cache, s, v, cache, io.Discard)
	return info.hash, err
}
