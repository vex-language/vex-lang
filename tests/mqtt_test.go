package tests

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Answers one MQTT client on [c]: CONNECT, SUBSCRIBE, PUBLISH at each QoS,
// PUBREL, PINGREQ and DISCONNECT, sending each publish back at QoS 0 once
// the client has subscribed.
func serveMqtt(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	subscribed := false
	for {
		header, err := r.ReadByte()
		if err != nil {
			return
		}
		n, scale := 0, 1
		for {
			b, err := r.ReadByte()
			if err != nil {
				return
			}
			n += int(b&0x7f) * scale
			scale *= 128
			if b&0x80 == 0 {
				break
			}
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		switch header >> 4 {
		case 1:
			c.Write([]byte{0x20, 2, 0, 0})
		case 3:
			qos := header >> 1 & 3
			end := 2 + (int(body[0])<<8 | int(body[1]))
			topic, rest := body[2:end], body[end:]
			if qos > 0 {
				c.Write([]byte{0x30 + qos<<4, 2, rest[0], rest[1]})
				rest = rest[2:]
			}
			if subscribed {
				out := []byte{0x30, byte(2 + len(topic) + len(rest)), 0, byte(len(topic))}
				c.Write(append(append(out, topic...), rest...))
			}
		case 6:
			c.Write([]byte{0x70, 2, body[0], body[1]})
		case 8:
			subscribed = true
			c.Write([]byte{0x90, 3, body[0], body[1], body[len(body)-1]})
		case 12:
			c.Write([]byte{0xd0, 0})
		case 14:
			return
		}
	}
}

// Builds the program at [path] and runs it with [env], as it is and under
// GC stress, comparing its output with the .out file beside it.
func runWithEnv(t *testing.T, path string, env ...string) {
	src, opts, err := compileFor(path, cc.Host())
	if err != nil {
		t.Fatalf("compile errors:\n%v", err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, cc.Executable("program"))
	if err := cc.CompileWith(src, exe, opts); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(path[:len(path)-len(".vx")] + ".out")
	if err != nil {
		t.Fatal(err)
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
		got, err := cmd.Output()
		got = bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n"))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("stress %q: %v\n--- got\n%s--- want\n%s--- standard error\n%s", stress, err, got, want, stderr.Bytes())
		}
	}
}

// Runs mqtt/tls.vx against a small MQTT broker over TLS, with a
// certificate made for the test.
func TestNetMqttTls(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	cert, pemBytes := selfSigned(t)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pemBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	config := &tls.Config{Certificates: []tls.Certificate{cert}}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	port := ln.Addr().(*net.TCPAddr).Port
	serve := func(ln net.Listener) {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveMqtt(c)
		}
	}
	go serve(ln)
	// localhost may resolve to ::1 first.
	if ln6, err := tls.Listen("tcp", "[::1]:"+strconv.Itoa(port), config); err == nil {
		t.Cleanup(func() { ln6.Close() })
		go serve(ln6)
	}
	runWithEnv(t, filepath.Join("mqtt", "tls.vx"), "VEX_MQTT_PORT="+strconv.Itoa(port), "VEX_MQTT_CA="+ca)
}

// Runs mqtt/mosquitto.vx against a Mosquitto broker on loopback, when
// mosquitto is installed.
func TestNetMqttMosquitto(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	bin, err := exec.LookPath("mosquitto")
	if err != nil {
		for _, p := range []string{"/usr/sbin/mosquitto", "/opt/homebrew/sbin/mosquitto", "/usr/local/sbin/mosquitto"} {
			if _, err := os.Stat(p); err == nil {
				bin = p
			}
		}
	}
	if bin == "" {
		t.Skip("mosquitto isn't installed")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	conf := filepath.Join(t.TempDir(), "mosquitto.conf")
	if err := os.WriteFile(conf, []byte("listener "+strconv.Itoa(port)+" 127.0.0.1\nallow_anonymous true\npersistence false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	broker := exec.Command(bin, "-c", conf)
	var log bytes.Buffer
	broker.Stdout = &log
	broker.Stderr = &log
	if err := broker.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		broker.Process.Kill()
		broker.Wait()
	})
	for i := 0; ; i++ {
		c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err == nil {
			c.Close()
			break
		}
		if i == 100 {
			t.Fatalf("mosquitto didn't start: %v\n%s", err, log.Bytes())
		}
		time.Sleep(50 * time.Millisecond)
	}
	runWithEnv(t, filepath.Join("mqtt", "mosquitto.vx"), "VEX_MQTT_PORT="+strconv.Itoa(port))
}
