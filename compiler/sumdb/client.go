package sumdb

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vex-language/vex-lang/compiler/filelock"
)

// Reported when the log doesn't hold a version and can't fetch it, as for
// a private repository.
var ErrNotFound = errors.New("not found in the checksum log")

// An answer from the log that fails its checks: a bad signature or
// proof, a record for another version, or a tree head that contradicts
// one seen before. It means the log, or the network path to it, can't be
// trusted, so callers must stop rather than fall back.
type SecurityError struct {
	Log string
	Msg string
}

func (e *SecurityError) Error() string {
	return fmt.Sprintf("the checksum log %s %s", e.Log, e.Msg)
}

// Checks content hashes against one checksum log. It keeps the newest
// tree head it has verified in a folder, so that every later answer must
// extend the history it has already seen.
type Client struct {
	verifier *Verifier
	url      string
	dir      string

	// The client for requests; the default has a 30 second timeout.
	HTTP *http.Client
}

// Returns a client for the log named by [config]: its verifier key,
// optionally followed by a space and the URL to reach it at, which
// otherwise is `https://` and the log's name. Verified tree heads are
// kept in a folder for the log inside [dir].
func NewClient(config, dir string) (*Client, error) {
	fields := strings.Fields(config)
	if len(fields) == 0 || len(fields) > 2 {
		return nil, fmt.Errorf("malformed checksum log %q: write its verifier key, then optionally its URL", config)
	}
	v, err := NewVerifier(fields[0])
	if err != nil {
		return nil, err
	}
	u := "https://" + v.Name
	if len(fields) == 2 {
		p, err := url.Parse(fields[1])
		if err != nil || p.Scheme != "https" && p.Scheme != "http" || p.Host == "" {
			return nil, fmt.Errorf("malformed checksum log URL %q", fields[1])
		}
		u = fields[1]
	}
	return &Client{verifier: v, url: strings.TrimSuffix(u, "/"), dir: filepath.Join(dir, safeName(v.Name)),
		HTTP: &http.Client{Timeout: 30 * time.Second}}, nil
}

// Returns [name] with characters that can't be in a file name replaced.
func safeName(name string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
}

// Returns the name of the log.
func (c *Client) Name() string { return c.verifier.Name }

func (c *Client) security(format string, args ...any) error {
	return &SecurityError{Log: c.verifier.Name, Msg: fmt.Sprintf(format, args...)}
}

// Returns the body of the log's answer to [path].
func (c *Client) get(path string) ([]byte, error) {
	resp, err := c.HTTP.Get(c.url + path)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return nil, fmt.Errorf("%w: %s", ErrNotFound, strings.TrimSpace(string(body)))
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%s: %s %s", c.url, resp.Status, strings.TrimSpace(string(body)))
	}
	return body, nil
}

// Checks the signed tree head [note] and returns the tree it describes.
func (c *Client) openTree(note []byte) (Tree, error) {
	text, err := c.verifier.Open(note)
	if err != nil {
		return Tree{}, c.security("sent a tree head that fails its signature check: %v", err)
	}
	t, err := ParseTree(text)
	if err != nil || t.Origin != c.verifier.Name {
		return Tree{}, c.security("sent a malformed tree head")
	}
	return t, nil
}

// Returns the proof the log serves at [path].
func (c *Client) proof(path string) ([]Hash, error) {
	body, err := c.get(path)
	if err != nil {
		return nil, err
	}
	p, err := parseProof(string(body))
	if err != nil {
		return nil, c.security("sent a malformed proof")
	}
	return p, nil
}

// Returns the content hash the log records for version [version] of
// package [key], after checking the record is in the log's signed tree
// and that tree extends every tree head this client has verified before.
func (c *Client) Lookup(key, version string) (string, error) {
	body, err := c.get("/lookup?key=" + url.QueryEscape(key) + "&version=" + url.QueryEscape(version))
	if err != nil {
		return "", err
	}
	idLine, rest, ok1 := strings.Cut(string(body), "\n")
	rec, note, ok2 := strings.Cut(rest, "\n")
	index, err := strconv.ParseInt(idLine, 10, 64)
	if !ok1 || !ok2 || err != nil {
		return "", c.security("sent a malformed answer for %s %s", key, version)
	}
	rec += "\n"
	tree, err := c.openTree([]byte(note))
	if err != nil {
		return "", err
	}
	k, v, hash, err := parseRecord(rec)
	if err != nil || k != key || v != version {
		return "", c.security("answered %s %s with the record %q", key, version, strings.TrimSpace(rec))
	}
	p, err := c.proof(fmt.Sprintf("/proof/inclusion?index=%d&size=%d", index, tree.Size))
	if err != nil {
		return "", err
	}
	if CheckInclusion(p, tree.Size, index, RecordHash([]byte(rec)), tree.Root) != nil {
		return "", c.security("sent a record for %s %s that its signed tree doesn't hold", key, version)
	}
	if err := c.advance(tree, []byte(note)); err != nil {
		return "", err
	}
	return hash, nil
}

// Checks [tree], signed as [note], against the newest tree head this
// client has verified, and keeps it when it is newer. A log that shows
// two histories which can't both be true has forked: some clients are
// being shown records that others never see.
func (c *Client) advance(tree Tree, note []byte) error {
	latest := filepath.Join(c.dir, "latest")
	unlock, err := filelock.Lock(latest + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	old, err := os.ReadFile(latest)
	if os.IsNotExist(err) {
		return writeAtomic(latest, note)
	}
	if err != nil {
		return err
	}
	oldTree, err := c.openTree(old)
	if err != nil {
		return fmt.Errorf("the tree head kept in %s is damaged; delete it to start again: %v", latest, err)
	}
	forked := func() error {
		return c.security("has forked: it signed two histories that can't both be true.\n"+
			"Report it with both tree heads, and don't trust it until that is resolved.\n"+
			"Verified before:\n%s\nSent now:\n%s", indent(old), indent(note))
	}
	switch {
	case tree.Size == oldTree.Size:
		if tree.Root != oldTree.Root {
			return forked()
		}
		return nil
	case tree.Size > oldTree.Size:
		p, err := c.proof(fmt.Sprintf("/proof/consistency?old=%d&new=%d", oldTree.Size, tree.Size))
		if err != nil {
			return err
		}
		if CheckConsistency(p, oldTree.Size, oldTree.Root, tree.Size, tree.Root) != nil {
			return forked()
		}
		return writeAtomic(latest, note)
	default:
		p, err := c.proof(fmt.Sprintf("/proof/consistency?old=%d&new=%d", tree.Size, oldTree.Size))
		if err != nil {
			return err
		}
		if CheckConsistency(p, tree.Size, tree.Root, oldTree.Size, oldTree.Root) != nil {
			return forked()
		}
		return nil
	}
}

func indent(note []byte) string {
	return "    " + strings.ReplaceAll(strings.TrimSuffix(string(note), "\n"), "\n", "\n    ")
}

// Writes [data] to the file at [p] in one step, so readers see the old
// file or the new one.
func writeAtomic(p string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+"-")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if err2 := tmp.Close(); err == nil {
		err = err2
	}
	if err == nil {
		err = os.Rename(tmp.Name(), p)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
