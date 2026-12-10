package tests

import (
	"bufio"
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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
	return selfSignedWith(t, key)
}

// Returns a certificate like [selfSigned] for [key].
func selfSignedWith(t *testing.T, key crypto.Signer) (tls.Certificate, []byte) {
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
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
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
		got, err := output(cmd)
		got = bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("stress %q: %v\n--- got\n%s--- want\n%s--- standard error\n%s", stress, err, got, want, stderr.Bytes())
		}
	}
}

// Runs net/tls_client.vx on an Android device with -target android-*,
// against the same echo server on this computer, which adb reverse makes
// the device's localhost. The system's certificates come from Android's
// store, so the test's own CA is untrusted without the CA file.
func TestNetTlsAndroid(t *testing.T) {
	system, err := cc.ParseTarget(*target)
	if err != nil || system.OS != "android" {
		t.Skip("runs on an Android device with -target android-*")
	}
	cert, pemBytes := selfSigned(t)
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pemBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	port := tlsEchoServer(t, cert)
	path := filepath.Join("net", "tls_client.vx")
	src, opts, err := compileFor(path, system)
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(dir, "tls_client")
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("net", "tls_client.out"))
	if err != nil {
		t.Fatal(err)
	}
	d := openDevice(t, system)
	s := d.session
	forward := "tcp:" + strconv.Itoa(port)
	if out, err := exec.Command(s.ADB, "-s", s.Serial, "reverse", forward, forward).CombinedOutput(); err != nil {
		t.Fatalf("adb reverse: %v\n%s", err, out)
	}
	t.Cleanup(func() { exec.Command(s.ADB, "-s", s.Serial, "reverse", "--remove", forward).Run() })
	if err := s.Push(ca, "ca.pem"); err != nil {
		t.Fatal(err)
	}
	for _, stress := range []string{"", "50"} {
		env := []string{"VEX_TLS_PORT=" + strconv.Itoa(port), "VEX_TLS_CA=" + s.Dir + "/ca.pem"}
		if stress != "" {
			env = append(env, "VEX_GC_STRESS="+stress, "VEX_GC_VERIFY=1")
		}
		got, stderr, err := d.run(exe, nil, env)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("stress %q: %v\n--- got\n%s--- want\n%s--- standard error\n%s", stress, err, got, want, stderr)
		}
	}
}

// Runs net/tls_server.vx, which serves TLS with an EC and an RSA
// certificate made for the test, as it is and under GC stress, and talks
// to its last listener with Go's TLS client.
func TestNetTlsServer(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	write := func(name string, blocks ...*pem.Block) string {
		var b []byte
		for _, block := range blocks {
			b = append(b, pem.EncodeToMemory(block)...)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, ecPem := selfSignedWith(t, ecKey)
	pkcs8, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	_, rsaPem := selfSignedWith(t, rsaKey)
	ecBlock, _ := pem.Decode(ecPem)
	rsaBlock, _ := pem.Decode(rsaPem)
	certFile := write("cert.pem", ecBlock)
	keyFile := write("key.pem", &pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	bothFile := write("both.pem", rsaBlock, &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)})
	caFile := write("ca.pem", ecBlock, rsaBlock)
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ecPem)

	src, opts, err := compileFor(filepath.Join("net", "tls_server.vx"), cc.Host())
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(dir, cc.Executable("tls_server"))
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("net", "tls_server.out"))
	if err != nil {
		t.Fatal(err)
	}
	for _, stress := range []string{"", "50"} {
		cmd := exec.Command(exe)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "VEX_TLS_CERT="+certFile, "VEX_TLS_KEY="+keyFile, "VEX_TLS_BOTH="+bothFile, "VEX_TLS_CA="+caFile)
		if stress != "" {
			cmd.Env = append(cmd.Env, "VEX_GC_STRESS="+stress, "VEX_GC_VERIFY=1")
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		timer := time.AfterFunc(2*time.Minute, func() { cmd.Process.Kill() })
		var got bytes.Buffer
		r := bufio.NewReader(stdout)
		for {
			line, err := r.ReadString('\n')
			if port, ok := strings.CutPrefix(strings.TrimSpace(line), "ready "); ok {
				if err := goClient(port, roots); err != nil {
					t.Errorf("stress %q: Go client: %v", stress, err)
				}
				continue
			}
			got.WriteString(strings.ReplaceAll(line, "\r\n", "\n"))
			if err != nil {
				break
			}
		}
		err = cmd.Wait()
		timer.Stop()
		if err != nil || !bytes.Equal(got.Bytes(), want) {
			t.Errorf("stress %q: %v\n--- got\n%s--- want\n%s--- standard error\n%s", stress, err, got.Bytes(), want, stderr.Bytes())
		}
	}
}

// Runs net/tls_slow_check.vx with a certificate that is only for TLS
// clients, so every system rejects it, and whose issuer, OCSP and CRL
// URLs point at a server that accepts connections and never answers,
// trusted through a CA file and not, so the system's certificate check
// may wait on them while the program's connect timeout must still hold.
func TestNetTlsSlowCheck(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	stall, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stall.Close() })
	go func() {
		var held []net.Conn
		for {
			c, err := stall.Accept()
			if err != nil {
				for _, c := range held {
					c.Close()
				}
				return
			}
			held = append(held, c)
		}
	}()
	src, opts, err := compileFor(filepath.Join("net", "tls_slow_check.vx"), cc.Host())
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, cc.Executable("tls_slow_check"))
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("net", "tls_slow_check.out"))
	if err != nil {
		t.Fatal(err)
	}
	for i, trusted := range []bool{true, false} {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		// Fresh URLs each run, so no answer the system cached is used.
		base := fmt.Sprintf("http://%s/%d/%d", stall.Addr(), time.Now().UnixNano(), i)
		tmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(time.Now().UnixNano()),
			Subject:               pkix.Name{CommonName: "localhost"},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(24 * time.Hour),
			KeyUsage:              x509.KeyUsageDigitalSignature,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
			BasicConstraintsValid: true,
			DNSNames:              []string{"localhost"},
			IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
			IssuingCertificateURL: []string{base + "/ca.crt"},
			OCSPServer:            []string{base + "/ocsp"},
			CRLDistributionPoints: []string{base + "/ca.crl"},
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
		if err != nil {
			t.Fatal(err)
		}
		pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		certFile := filepath.Join(dir, "cert.pem")
		keyFile := filepath.Join(dir, "key.pem")
		if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(exe)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "VEX_TLS_CERT="+certFile, "VEX_TLS_KEY="+keyFile)
		if trusted {
			cmd.Env = append(cmd.Env, "VEX_TLS_CA="+certFile)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		timer := time.AfterFunc(time.Minute, func() { cmd.Process.Kill() })
		err = cmd.Wait()
		timer.Stop()
		got := bytes.ReplaceAll(stdout.Bytes(), []byte("\r\n"), []byte("\n"))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("trusted %v: %v\n--- got\n%s--- want\n%s--- standard error\n%s", trusted, err, got, want, stderr.Bytes())
		}
	}
}

// Connects to the Vex TLS server on [port] with Go's TLS client, trusting
// [roots], and checks its answer to one line.
func goClient(port string, roots *x509.CertPool) error {
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", "127.0.0.1:"+port, &tls.Config{RootCAs: roots, ServerName: "localhost"})
	if err != nil {
		return err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.WriteString(c, "hello from go\n"); err != nil {
		return err
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return err
	}
	if line != "vex got: hello from go\n" {
		return fmt.Errorf("got %q", line)
	}
	return nil
}

// Checks that an error thrown out of an async main stops the program
// while a server task still waits on an open listener, with the same
// message and exit status as when nothing else is pending.
func TestNetMainThrowsWithPendingTask(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	src, opts, err := compileFor(filepath.Join("net", "main_throws.vx"), cc.Host())
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	exe := filepath.Join(t.TempDir(), cc.Executable("main_throws"))
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
	err = cmd.Wait()
	if !timer.Stop() {
		t.Fatalf("still running after 20s, killed\n--- standard output\n%s", stdout.Bytes())
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("got %v, want exit status 1\n%s", err, stderr.Bytes())
	}
	got := strings.ReplaceAll(stdout.String(), "\r\n", "\n")
	if got != "serving\n" {
		t.Errorf("stdout %q, want %q", got, "serving\n")
	}
	if want := "error: startup failed\n"; !strings.HasPrefix(stderr.String(), want) {
		t.Errorf("stderr %q, want it to start with %q", stderr.String(), want)
	}
}
