package tests

import (
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Returns the handler of the test servers, counting the connections
// they accept in [conns].
func httpHandler(conns *atomic.Int64, other *string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "hello from go")
	})
	mux.HandleFunc("/request", func(w http.ResponseWriter, r *http.Request) {
		enc := r.Header.Get("Accept-Encoding")
		if enc == "" {
			enc = "none"
		}
		fmt.Fprintf(w, "%s %s %s, query %q, user agent %s, accept-encoding %s, host is the server's: %v",
			r.Method, r.URL.Path, r.Proto, r.URL.Query().Get("q"), r.UserAgent(), enc, r.Host == r.Context().Value(http.LocalAddrContextKey).(net.Addr).String())
	})
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		sum := 0
		for _, b := range body {
			sum = (sum + int(b)) % 1000003
		}
		fmt.Fprintf(w, "%s got %d bytes (length %d), sum %d, type %s", r.Method, len(body), r.ContentLength, sum, r.Header.Get("Content-Type"))
	})
	mux.HandleFunc("/chunked", func(w http.ResponseWriter, r *http.Request) {
		for _, piece := range []string{"one ", "two ", "three"} {
			io.WriteString(w, piece)
			w.(http.Flusher).Flush()
		}
	})
	mux.HandleFunc("/gzip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		io.WriteString(z, strings.Repeat("compressed ", 100))
		z.Close()
	})
	mux.HandleFunc("/gzip-chunked", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		for i := range 50 {
			fmt.Fprintf(z, "piece %d. ", i)
			z.Flush()
			w.(http.Flusher).Flush()
		}
		z.Close()
	})
	mux.HandleFunc("/gzip-big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		data := make([]byte, 4<<20)
		for i := range data {
			data[i] = byte(i * 7)
		}
		z.Write(data)
		z.Close()
	})
	// 64 MiB of zeros in about 64 KiB, for the decompression limit.
	mux.HandleFunc("/gzip-bomb", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		z, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
		z.Write(make([]byte, 64<<20))
		z.Close()
	})
	mux.HandleFunc("/gzip-corrupt", func(w http.ResponseWriter, r *http.Request) {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		io.WriteString(z, strings.Repeat("damaged ", 100))
		z.Close()
		data := b.Bytes()
		data[len(data)-5] ^= 0xff
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(data)
	})
	mux.HandleFunc("/gzip-truncated", func(w http.ResponseWriter, r *http.Request) {
		var b bytes.Buffer
		z := gzip.NewWriter(&b)
		io.WriteString(z, strings.Repeat("cut short ", 100))
		z.Close()
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(b.Bytes()[:b.Len()/2])
	})
	mux.HandleFunc("/json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"name": "go", "count": 3, "tags": ["x", "y"]}`)
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		data := make([]byte, 4<<20)
		for i := range data {
			data[i] = byte(i * 7)
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Write(data)
	})
	mux.HandleFunc("/connections", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, conns.Load())
	})
	mux.HandleFunc("/to-https", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, *other+"/hello", http.StatusFound)
	})
	mux.HandleFunc("/to-http", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, *other+"/upload", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	})
	return mux
}

// Starts [s] counting the connections it accepts in [conns].
func countConnections(s *httptest.Server, conns *atomic.Int64) {
	s.Config.ConnState = func(c net.Conn, state http.ConnState) {
		if state == http.StateNew {
			conns.Add(1)
		}
	}
}

// Runs http/go_server.vx against HTTP and HTTPS servers made with Go's
// net/http on loopback, as it is and under GC stress.
func TestNetHttpGo(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	cert, pemBytes := selfSigned(t)
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pemBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	var plainConns, secureConns atomic.Int64
	var plainURL, secureURL string
	plain := httptest.NewUnstartedServer(httpHandler(&plainConns, &secureURL))
	countConnections(plain, &plainConns)
	plain.Start()
	t.Cleanup(plain.Close)
	secure := httptest.NewUnstartedServer(httpHandler(&secureConns, &plainURL))
	countConnections(secure, &secureConns)
	secure.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	// The request that doesn't trust the certificate fails its handshake.
	quiet := log.New(io.Discard, "", 0)
	secure.Config.ErrorLog = quiet
	secure.StartTLS()
	t.Cleanup(secure.Close)
	plainURL = plain.URL
	// The certificate is for localhost, so the name is checked too.
	secureURL = strings.Replace(secure.URL, "127.0.0.1", "localhost", 1)
	env := []string{"VEX_HTTP_URL=" + plainURL, "VEX_HTTPS_URL=" + secureURL, "VEX_HTTP_CA=" + ca}
	if ln, err := net.Listen("tcp", "[::1]:0"); err == nil {
		var conns atomic.Int64
		six := &httptest.Server{Listener: ln, Config: &http.Server{Handler: httpHandler(&conns, &plainURL)}}
		six.Start()
		t.Cleanup(six.Close)
		env = append(env, "VEX_HTTP6_URL="+six.URL)
	}
	// localhost may resolve to ::1 first.
	if ln6, err := tls.Listen("tcp", "[::1]:"+secure.URL[strings.LastIndex(secure.URL, ":")+1:], secure.TLS); err == nil {
		s6 := &http.Server{Handler: httpHandler(&secureConns, &plainURL), ConnState: secure.Config.ConnState, ErrorLog: quiet}
		go s6.Serve(ln6)
		t.Cleanup(func() { s6.Close() })
	}

	path := filepath.Join("http", "go_server.vx")
	src, opts, err := compileFor(path, cc.Host())
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(dir, cc.Executable("go_server"))
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("http", "go_server.out"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(env, " "), "VEX_HTTP6_URL") {
		t.Log("no IPv6 loopback: leaving out the IPv6 request")
		want = bytes.ReplaceAll(want, []byte("ipv6: hello from go true\n"), nil)
	}
	for _, stress := range []string{"", "50"} {
		cmd := exec.Command(exe)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), env...)
		if stress != "" {
			cmd.Env = append(cmd.Env, "VEX_GC_STRESS="+stress, "VEX_GC_VERIFY=1")
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		got, err := output(cmd)
		got = bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("stress %q: %v\n--- got\n%s--- want\n%s--- standard error\n%s", stress, err, got, want, stderr.Bytes())
		}
	}
}
