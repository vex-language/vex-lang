package tests

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Returns a TLS certificate for localhost, 127.0.0.1 and ::1 that signs
// itself, and its PEM encoding, for a CA file.
func selfSigned(t *testing.T) (tls.Certificate, []byte) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "localhost"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	return cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// Starts a TLS echo server on 127.0.0.1 and ::1 with [cert], returning
// its port.
func tlsEchoServer(t *testing.T, cert tls.Certificate) int {
	config := &tls.Config{Certificates: []tls.Certificate{cert}}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	t.Cleanup(func() { ln.Close() })
	serve := func(ln net.Listener) {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				io.Copy(c, r)
			}()
		}
	}
	go serve(ln)
	// localhost may resolve to ::1 first.
	if ln6, err := tls.Listen("tcp", "[::1]:"+strconv.Itoa(port), config); err == nil {
		t.Cleanup(func() { ln6.Close() })
		go serve(ln6)
	}
	return port
}

// Runs net/tls_client.vx against a TLS echo server with a certificate made
// for the test, as it is and under GC stress.
func TestNetTls(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	cert, pemBytes := selfSigned(t)
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pemBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	port := tlsEchoServer(t, cert)

	path := filepath.Join("net", "tls_client.vx")
	src, opts, err := compileFor(path, cc.Host())
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(dir, cc.Executable("tls_client"))
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("net", "tls_client.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stress := range []string{"", "50"} {
		cmd := exec.Command(exe)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "VEX_TLS_PORT="+strconv.Itoa(port), "VEX_TLS_CA="+ca)
		if stress != "" {
			cmd.Env = append(cmd.Env, "VEX_GC_STRESS="+stress, "VEX_GC_VERIFY=1")
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		got, err := cmd.Output()
		got = bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("stress %q: %v\n--- got\n%s--- want\n%s--- standard error\n%s", stress, err, got, want, stderr.Bytes())
		}
	}
}
