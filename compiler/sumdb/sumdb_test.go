package sumdb

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func keys(t *testing.T, name string) (*Signer, string) {
	t.Helper()
	skey, vkey, err := GenerateKey(rand.Reader, name)
	if err != nil {
		t.Fatal(err)
	}
	s, err := NewSigner(skey)
	if err != nil {
		t.Fatal(err)
	}
	return s, vkey
}

func TestNotes(t *testing.T) {
	s, vkey := keys(t, "sum.example.org")
	v, err := NewVerifier(vkey)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.Sign("hello\nworld\n")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(msg, []byte("hello\nworld\n\n— sum.example.org ")) {
		t.Errorf("note %q", msg)
	}
	if text, err := v.Open(msg); err != nil || text != "hello\nworld\n" {
		t.Errorf("Open: %q, %v", text, err)
	}

	// A cosignature by an unknown key is ignored.
	other, _ := keys(t, "witness.example.org")
	co, _ := other.Sign("hello\nworld\n")
	both := append(append([]byte{}, msg...), co[bytes.LastIndex(co, []byte("\n\n"))+2:]...)
	if _, err := v.Open(both); err != nil {
		t.Errorf("cosigned: %v", err)
	}
	if _, err := v.Open(co); err == nil || !strings.Contains(err.Error(), "isn't signed by sum.example.org") {
		t.Errorf("other key: %v", err)
	}
	// Same name, other key.
	impostor, _ := keys(t, "sum.example.org")
	fake, _ := impostor.Sign("hello\nworld\n")
	if _, err := v.Open(fake); err == nil {
		t.Error("a note by another key with the same name passed")
	}
	tampered := bytes.Replace(msg, []byte("world"), []byte("w0rld"), 1)
	if _, err := v.Open(tampered); err == nil || !strings.Contains(err.Error(), "invalid signature") {
		t.Errorf("tampered: %v", err)
	}
	for _, bad := range []string{"", "no newline", "a\n\nb\n\n— x AAAA\n", "text\n\n— sum.example.org !!!\n"} {
		if _, err := v.Open([]byte(bad)); err == nil {
			t.Errorf("Open(%q) passed", bad)
		}
	}
	if _, err := s.Sign("no newline"); err == nil {
		t.Error("signed text without a final newline")
	}

	for _, bad := range []string{"", "a+b", "x+00000000+AAAA", vkey + "x", strings.Replace(vkey, "sum", "sun", 1)} {
		if _, err := NewVerifier(bad); err == nil {
			t.Errorf("NewVerifier(%q) passed", bad)
		}
	}
	if _, err := NewSigner(vkey); err == nil {
		t.Error("a verifier key passed as a signer key")
	}
	if _, _, err := GenerateKey(rand.Reader, "has space"); err == nil {
		t.Error("a name with a space passed")
	}
}

func leaves(n int) []Hash {
	var out []Hash
	for i := 0; i < n; i++ {
		out = append(out, RecordHash([]byte(fmt.Sprintf("rec %d\n", i))))
	}
	return out
}

func TestTreeHash(t *testing.T) {
	// RFC 6962's shape for 3 leaves: ((0, 1), 2).
	l := leaves(3)
	if got, want := TreeHash(l), NodeHash(NodeHash(l[0], l[1]), l[2]); got != want {
		t.Errorf("3 leaves: %s, want %s", got, want)
	}
	// The empty tree is the hash of nothing.
	if got := TreeHash(nil).String(); got != "47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=" {
		t.Errorf("empty tree %s", got)
	}
}

func TestProofs(t *testing.T) {
	all := leaves(40)
	for n := 1; n <= len(all); n++ {
		l := all[:n]
		root := TreeHash(l)
		for i := 0; i < n; i++ {
			p, err := InclusionProof(l, int64(i))
			if err != nil {
				t.Fatal(err)
			}
			if err := CheckInclusion(p, int64(n), int64(i), l[i], root); err != nil {
				t.Fatalf("inclusion of %d in %d: %v", i, n, err)
			}
			if CheckInclusion(p, int64(n), int64(i), RecordHash([]byte("other\n")), root) == nil {
				t.Fatalf("another record passed as %d of %d", i, n)
			}
			if n > 1 && CheckInclusion(p, int64(n), int64((i+1)%n), l[i], root) == nil {
				t.Fatalf("record %d passed at another index of %d", i, n)
			}
			if len(p) > 0 {
				p[0][0] ^= 1
				if CheckInclusion(p, int64(n), int64(i), l[i], root) == nil {
					t.Fatalf("changed proof of %d in %d passed", i, n)
				}
			}
		}
		for m := 0; m <= n; m++ {
			p, err := ConsistencyProof(l, int64(m))
			if err != nil {
				t.Fatal(err)
			}
			oldRoot := TreeHash(l[:m])
			if err := CheckConsistency(p, int64(m), oldRoot, int64(n), root); err != nil {
				t.Fatalf("consistency %d to %d: %v", m, n, err)
			}
			if m > 0 && m < n {
				if CheckConsistency(p, int64(m), oldRoot, int64(n), RecordHash(nil)) == nil {
					t.Fatalf("consistency %d to %d passed with another root", m, n)
				}
				// A tree that rewrote record 0 can't extend the old one.
				forked := append([]Hash{RecordHash([]byte("forged\n"))}, l[1:]...)
				fp, _ := ConsistencyProof(forked, int64(m))
				if CheckConsistency(fp, int64(m), oldRoot, int64(n), TreeHash(forked)) == nil {
					t.Fatalf("forked tree passed consistency %d to %d", m, n)
				}
			}
		}
	}
	if CheckInclusion(nil, 0, 0, Hash{}, Hash{}) == nil || CheckConsistency(nil, 3, Hash{}, 2, Hash{}) == nil {
		t.Error("impossible sizes passed")
	}
}

func TestParseTree(t *testing.T) {
	tr := Tree{Origin: "log", Size: 7, Root: RecordHash(nil)}
	if got, err := ParseTree(tr.Text()); err != nil || got != tr {
		t.Errorf("round trip: %v, %v", got, err)
	}
	for _, bad := range []string{"", "log\n7\n", "log\n-1\n" + tr.Root.String() + "\n", "log\n07\n" + tr.Root.String() + "\n", "log\n7\nAAAA\n"} {
		if _, err := ParseTree(bad); err == nil {
			t.Errorf("ParseTree(%q) passed", bad)
		}
	}
}

// A log on loopback with a fixed set of versions.
type testLog struct {
	*Server
	url string
}

func startLog(t *testing.T, s *Signer, wrap func(http.Handler) http.Handler, known map[string]string) *testLog {
	t.Helper()
	srv, err := NewServer(s, func(key, version string) (string, error) {
		if h, ok := known[key+"@"+version]; ok {
			return h, nil
		}
		return "", errors.New("can't download " + key)
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	var h http.Handler = srv
	if wrap != nil {
		h = wrap(srv)
	}
	hs := httptest.NewServer(h)
	t.Cleanup(hs.Close)
	return &testLog{srv, hs.URL}
}

func client(t *testing.T, vkey, url, dir string) *Client {
	t.Helper()
	c, err := NewClient(vkey+" "+url, dir)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const h1 = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
const h2 = "sha256:2222222222222222222222222222222222222222222222222222222222222222"

func TestClientLookup(t *testing.T) {
	s, vkey := keys(t, "sum.example.org")
	known := map[string]string{"example.com/a@1.0.0": h1, "example.com/b@0.2.0": h2}
	log := startLog(t, s, nil, known)
	log.Add("example.com/seed", "0.0.1", h2)
	dir := t.TempDir()
	c := client(t, vkey, log.url, dir)

	if got, err := c.Lookup("example.com/a", "1.0.0"); err != nil || got != h1 {
		t.Fatalf("Lookup a: %q, %v", got, err)
	}
	if got, err := c.Lookup("example.com/b", "0.2.0"); err != nil || got != h2 {
		t.Fatalf("Lookup b: %q, %v", got, err)
	}
	// Asking again reuses the record, and an older answer is still
	// consistent with the newest tree head kept.
	if got, err := c.Lookup("example.com/a", "1.0.0"); err != nil || got != h1 {
		t.Fatalf("Lookup a again: %q, %v", got, err)
	}
	if _, err := c.Lookup("example.com/private", "1.0.0"); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "can't download example.com/private") {
		t.Errorf("unknown: %v", err)
	}
	latest := filepath.Join(dir, "sum.example.org", "latest")
	if _, err := c.openTree(mustRead(t, latest)); err != nil {
		t.Errorf("kept tree head: %v", err)
	}
}

func TestClientRejectsTamperedLog(t *testing.T) {
	s, vkey := keys(t, "sum.example.org")
	known := map[string]string{"example.com/a@1.0.0": h1}
	rewrite := func(path, old, new string) func(http.Handler) http.Handler {
		return func(h http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, r)
				body := rec.Body.String()
				if r.URL.Path == path {
					body = strings.Replace(body, old, new, 1)
				}
				w.WriteHeader(rec.Code)
				w.Write([]byte(body))
			})
		}
	}
	cases := []struct {
		name string
		wrap func(http.Handler) http.Handler
		want string
	}{
		{"changed hash", rewrite("/lookup", h1, h2), "that its signed tree doesn't hold"},
		{"other record", rewrite("/lookup", "example.com/a 1.0.0", "example.com/z 1.0.0"), "answered example.com/a 1.0.0 with the record"},
		{"changed tree head", rewrite("/lookup", "\n2\n", "\n3\n"), "fails its signature check"},
		{"changed proof", flipProof, "doesn't hold"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			log := startLog(t, s, c.wrap, known)
			log.Add("example.com/seed", "0.0.1", h2)
			_, err := client(t, vkey, log.url, t.TempDir()).Lookup("example.com/a", "1.0.0")
			var se *SecurityError
			if !errors.As(err, &se) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want a security error with %q", err, c.want)
			}
		})
	}

	// A log signed by another key.
	other, _ := keys(t, "sum.example.org")
	log := startLog(t, other, nil, known)
	if _, err := client(t, vkey, log.url, t.TempDir()).Lookup("example.com/a", "1.0.0"); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Errorf("other key: %v", err)
	}
}

func TestClientDetectsFork(t *testing.T) {
	s, vkey := keys(t, "sum.example.org")
	known := map[string]string{"example.com/a@1.0.0": h1, "example.com/b@1.0.0": h1}
	honest := startLog(t, s, nil, known)
	honest.Add("example.com/seed", "0.0.1", h1)
	// The same key signs a second history in which the seed has another hash.
	evil := startLog(t, s, nil, known)
	evil.Add("example.com/seed", "0.0.1", h2)

	cases := []struct {
		name  string
		setup func(*testLog)
	}{
		{"same size", func(*testLog) {}},
		{"larger", func(l *testLog) { l.Add("example.com/x", "1.0.0", h1); l.Add("example.com/y", "1.0.0", h1) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if _, err := client(t, vkey, honest.url, dir).Lookup("example.com/a", "1.0.0"); err != nil {
				t.Fatal(err)
			}
			tc.setup(evil)
			_, err := client(t, vkey, evil.url, dir).Lookup("example.com/a", "1.0.0")
			var se *SecurityError
			if !errors.As(err, &se) || !strings.Contains(err.Error(), "has forked") || !strings.Contains(err.Error(), "Verified before:") {
				t.Errorf("got %v", err)
			}
		})
	}

	// A tree smaller than the one kept must be its start.
	dir := t.TempDir()
	oldHead := honest.head
	honest.Add("example.com/c", "1.0.0", h1)
	if _, err := client(t, vkey, honest.url, dir).Lookup("example.com/c", "1.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := client(t, vkey, serveHead(t, honest, oldHead), dir).Lookup("example.com/seed", "0.0.1"); err != nil {
		t.Errorf("older tree head: %v", err)
	}
	forked := startLog(t, s, nil, known)
	forked.Add("example.com/seed", "0.0.1", h2)
	forkedHead := forked.head
	forked.Add("example.com/x", "1.0.0", h1)
	forked.Add("example.com/y", "1.0.0", h1)
	if _, err := client(t, vkey, serveHead(t, forked, forkedHead), dir).Lookup("example.com/seed", "0.0.1"); err == nil || !strings.Contains(err.Error(), "has forked") {
		t.Errorf("older forked tree head: %v", err)
	}
}

// Changes the first hash of every inclusion proof.
func flipProof(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		body := rec.Body.Bytes()
		if r.URL.Path == "/proof/inclusion" && len(body) > 0 {
			if body[0] == 'A' {
				body[0] = 'B'
			} else {
				body[0] = 'A'
			}
		}
		w.WriteHeader(rec.Code)
		w.Write(body)
	})
}

// Starts a server that answers lookups from [log] with the tree head
// [head] in place of its newest, as a replica that lags behind would.
func serveHead(t *testing.T, log *testLog, head []byte) string {
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		log.ServeHTTP(rec, r)
		body := rec.Body.String()
		if r.URL.Path == "/lookup" {
			_, rest, _ := strings.Cut(body, "\n")
			_, rest, _ = strings.Cut(rest, "\n")
			body = body[:len(body)-len(rest)] + string(head)
		}
		w.WriteHeader(rec.Code)
		w.Write([]byte(body))
	}))
	t.Cleanup(hs.Close)
	return hs.URL
}

func TestServerFile(t *testing.T) {
	s, vkey := keys(t, "sum.example.org")
	file := filepath.Join(t.TempDir(), "records")
	srv, err := NewServer(s, nil, file)
	if err != nil {
		t.Fatal(err)
	}
	srv.Add("example.com/a", "1.0.0", h1)
	srv.Add("example.com/b", "1.0.0", h2)
	if i, _ := srv.Add("example.com/a", "1.0.0", h2); i != 0 {
		t.Errorf("a known version got index %d", i)
	}
	srv.Close()
	if got := string(mustRead(t, file)); got != "example.com/a 1.0.0 "+h1+"\nexample.com/b 1.0.0 "+h2+"\n" {
		t.Errorf("records file %q", got)
	}
	again, err := NewServer(s, nil, file)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	hs := httptest.NewServer(again)
	defer hs.Close()
	if got, err := client(t, vkey, hs.URL, t.TempDir()).Lookup("example.com/b", "1.0.0"); err != nil || got != h2 {
		t.Errorf("after reload: %q, %v", got, err)
	}
	if _, err := FormatRecord("a b", "1", "h"); err == nil {
		t.Error("a key with a space passed")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Every reply, a lookup with a name from the request included, is plain
// text that browsers mustn't sniff as HTML.
func TestServerRepliesArePlainText(t *testing.T) {
	s, _ := keys(t, "sum.example.org")
	log := startLog(t, s, nil, map[string]string{"example.com/a@1.0.0": h1})
	for _, c := range []struct {
		path string
		want int
	}{
		{"/latest", http.StatusOK},
		{"/lookup/example.com/a@1.0.0", http.StatusNotFound},
		{"/lookup/example.com/%3Cscript%3E@1.0.0", http.StatusNotFound},
		// The lookup's reply and its not-found error both echo the request.
		{"/lookup?key=example.com/a&version=1.0.0", http.StatusOK},
		{"/lookup?key=%3Cscript%3E&version=1.0.0", http.StatusNotFound},
	} {
		path := c.path
		resp, err := http.Get(log.url + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s: status %d, want %d", path, resp.StatusCode, c.want)
		}
		if got := resp.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
			t.Errorf("%s: Content-Type %q", path, got)
		}
		if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options %q, want nosniff", path, got)
		}
	}
}
