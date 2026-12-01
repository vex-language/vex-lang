// Command sumdb runs the reference checksum log server, or makes the key
// pair for a new log. See docs/design/checksum-log.md.
//
//	go run ./tools/sumdb -genkey sum.example.org
//	go run ./tools/sumdb -key signer.key -data /var/lib/vexsum -addr :8080
package main

import (
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vex-language/vex-lang/compiler/packages"
	"github.com/vex-language/vex-lang/compiler/sumdb"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sumdb", flag.ContinueOnError)
	fs.SetOutput(stderr)
	genkey := fs.String("genkey", "", "print a new signer and verifier key for the log `name`, and exit")
	keyFile := fs.String("key", "", "the `file` holding the signer key (default: $VEX_SUMDB_KEY)")
	data := fs.String("data", "", "the `folder` for the records and downloaded packages")
	addr := fs.String("addr", "localhost:8080", "the `address` to listen on")
	base := fs.String("git", "https://", "what goes in front of a package's repository to fetch it")
	hosts := fs.String("hosts", "github.com,gitlab.com,codeberg.org,bitbucket.org", "comma-separated `hosts` the log fetches from; empty allows any")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return 2
	}
	if *genkey != "" {
		skey, vkey, err := sumdb.GenerateKey(rand.Reader, *genkey)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintf(stdout, "signer key (keep it secret):\n%s\n\nverifier key (built into vex):\n%s\n", skey, vkey)
		return 0
	}
	skey := os.Getenv("VEX_SUMDB_KEY")
	if *keyFile != "" {
		b, err := os.ReadFile(*keyFile)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		skey = string(b)
	}
	if skey == "" || *data == "" {
		fmt.Fprintln(stderr, "sumdb needs -data and a signer key from -key or VEX_SUMDB_KEY; make one with -genkey")
		return 2
	}
	signer, err := sumdb.NewSigner(strings.TrimSpace(skey))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if err := os.MkdirAll(*data, 0o755); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	cache := filepath.Join(*data, "cache")
	srv, err := sumdb.NewServer(signer, func(key, version string) (string, error) {
		if !allowed(*hosts, key) {
			return "", fmt.Errorf("this log doesn't fetch from the host of %s", key)
		}
		return packages.LogHash(cache, *base, key, version)
	}, filepath.Join(*data, "records"))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	defer srv.Close()
	log.Printf("checksum log %s listening on %s", signer.Name, *addr)
	hs := &http.Server{Addr: *addr, Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	if err := hs.ListenAndServe(); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// Reports whether the repository of log key [key] is on one of [hosts].
func allowed(hosts, key string) bool {
	if strings.TrimSpace(hosts) == "" {
		return true
	}
	host, _, _ := strings.Cut(key, "/")
	for _, h := range strings.Split(hosts, ",") {
		if strings.EqualFold(strings.TrimSpace(h), host) {
			return true
		}
	}
	return false
}
