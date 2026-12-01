package tests

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Compiles [src], C code that includes the standard library's C files by
// their paths, and runs it with [args], failing the test unless it
// prints "ok".
func runCCheck(t *testing.T, src string, args ...string) {
	t.Helper()
	command, err := cc.Command()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "check.c")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, cc.Executable("check"))
	std, _ := filepath.Abs("../compiler/modules/std")
	cargs := append(command[1:len(command):len(command)], "-std=c11", "-Wall", "-Werror", "-I", std, "-o", exe, file)
	if out, err := exec.Command(command[0], cargs...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(exe, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("%v\n%s%s", err, out, stderr.String())
	}
}

// The checks shared by the C tests: CHECK prints what failed and counts
// it.
const cCheckHeader = `
#include <stdio.h>
#include <stddef.h>
static int failures;
#define CHECK(c) do { if (!(c)) { printf("failed: %s (line %d)\n", #c, __LINE__); failures++; } } while (0)
#define EQ(a, b) do { long long x_ = (long long)(a), y_ = (long long)(b); if (x_ != y_) { printf("failed: %s == %s: %lld != %lld (line %d)\n", #a, #b, x_, y_, __LINE__); failures++; } } while (0)
`

// Checks how vex:gpio lays out the kernel's GPIO v2 structs, numbers its
// ioctls, encodes line settings and decodes edge events, and how it
// drives PWM channels, against a folder made to look like sysfs.
func TestGpioEncoding(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"pwmchip0/pwm1"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{"pwmchip0/export": "", "pwmchip0/unexport": "", "pwmchip0/pwm1/period": "0\n", "pwmchip0/pwm1/duty_cycle": "0\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runCCheck(t, `#include "gpio/gpio.c"`+cCheckHeader+`
int main(int argc, char **argv) {
    // The numbers <linux/gpio.h> gives on arm, arm64, x86 and riscv.
    EQ(VXH_GET_CHIPINFO, 0x8044B401u);
    EQ(VXH_GET_LINEINFO, 0xC100B405u);
    EQ(VXH_GET_LINE, 0xC250B407u);
    EQ(VXH_SET_CONFIG, 0xC110B40Du);
    EQ(VXH_GET_VALUES, 0xC010B40Eu);
    EQ(VXH_SET_VALUES, 0xC010B40Fu);

    EQ(offsetof(struct vxh_line_request, consumer), 256);
    EQ(offsetof(struct vxh_line_request, config), 288);
    EQ(offsetof(struct vxh_line_request, num_lines), 560);
    EQ(offsetof(struct vxh_line_request, event_buffer_size), 564);
    EQ(offsetof(struct vxh_line_request, fd), 588);
    EQ(offsetof(struct vxh_line_config, num_attrs), 8);
    EQ(offsetof(struct vxh_line_config, attrs), 32);
    EQ(offsetof(struct vxh_config_attr, mask), 16);
    EQ(offsetof(struct vxh_line_attr, values), 8);
    EQ(offsetof(struct vxh_line_info, offset), 64);
    EQ(offsetof(struct vxh_line_info, flags), 72);
    EQ(offsetof(struct vxh_line_info, attrs), 80);
    EQ(offsetof(struct vxh_line_event, id), 8);
    EQ(offsetof(struct vxh_line_event, line_seqno), 20);

    // An active-low open-drain output, and an input pulled up that
    // reports both edges.
    EQ(vxh_gpio_flags(1, 0, 1, true, 3), 0x08 | 0x40 | 0x02);
    EQ(vxh_gpio_flags(0, 2, 1, false, 3), 0x04 | 0x100 | 0x10 | 0x20);
    EQ(vxh_gpio_flags(0, 3, 0, false, 2), 0x04 | 0x200 | 0x20);
    EQ(vxh_gpio_flags(0, 1, 0, false, 0), 0x04 | 0x400);
    EQ(vxh_gpio_flags(1, 0, 2, false, 0), 0x08 | 0x80);

    struct vxh_line_request r;
    vxh_gpio_fill_request(&r, 17, vxh_gpio_flags(1, 0, 0, false, 0), true, 0, "blinker");
    EQ(r.offsets[0], 17);
    EQ(r.num_lines, 1);
    CHECK(strcmp(r.consumer, "blinker") == 0);
    EQ(r.config.flags, 0x08);
    EQ(r.config.num_attrs, 1);
    EQ(r.config.attrs[0].attr.id, 2);
    EQ(r.config.attrs[0].attr.values, 1);
    EQ(r.config.attrs[0].mask, 1);

    vxh_gpio_fill_request(&r, 4, vxh_gpio_flags(0, 2, 0, true, 2), false, 5000, "a consumer name longer than the kernel keeps");
    EQ(r.config.num_attrs, 1);
    EQ(r.config.attrs[0].attr.id, 3);
    EQ(r.config.attrs[0].attr.debounce_period_us, 5000);
    EQ(strlen(r.consumer), 31);

    struct vxh_line_event ev[2];
    memset(ev, 0, sizeof ev);
    ev[0] = (struct vxh_line_event){.timestamp_ns = 123456789012ull, .id = 1, .offset = 4, .seqno = 9, .line_seqno = 1};
    ev[1] = (struct vxh_line_event){.timestamp_ns = 123456799012ull, .id = 2, .offset = 4, .seqno = 10, .line_seqno = 2};
    const uint8_t *buf = (const uint8_t *)ev;
    EQ(vxh_gpio_event(buf, sizeof ev, 0, 0), 1);
    EQ(vxh_gpio_event(buf, sizeof ev, 0, 2), 123456789012ll);
    EQ(vxh_gpio_event(buf, sizeof ev, 1, 0), 2);
    EQ(vxh_gpio_event(buf, sizeof ev, 1, 1), 4);
    EQ(vxh_gpio_event(buf, sizeof ev, 1, 3), 2);
    EQ(vxh_gpio_event(buf, sizeof ev, 2, 0), -1);

    // PWM, in a folder laid out like /sys/class/pwm.
    const char *root = argv[1];
    EQ(vxh_pwm_open(root, 0, 1), 0);
    EQ(vxh_pwm_open(root, 1, 0), -1);
    EQ(vxh_pwm_write(root, 0, 1, "period", "20000000"), 0);
    CHECK(strcmp(vxh_pwm_read(root, 0, 1, "period"), "20000000") == 0);
    CHECK(vxh_pwm_read(root, 0, 1, "missing") == NULL);
    EQ(vxh_pwm_close(root, 0, 1), 0);
    char path[512];
    snprintf(path, sizeof path, "%s/pwmchip0/unexport", root);
    FILE *f = fopen(path, "r");
    char got[8] = {0};
    CHECK(f && fgets(got, sizeof got, f));
    if (f) fclose(f);
    CHECK(strcmp(got, "1") == 0);

    (void)argc;
    if (failures == 0) printf("ok\n");
    return failures != 0;
}
`, root)
}

// Runs the programs in devices/ against simulated hardware, which the
// devices job of CI sets up with tools/devsim.sh: each NAME.vx runs when
// the environment variable on its first line, `// needs: VAR`, is set,
// and must print NAME.out.
func TestDevices(t *testing.T) {
	if _, err := cc.Command(); err != nil {
		t.Skip(err)
	}
	paths, _ := filepath.Glob("devices/*.vx")
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".vx")
		t.Run(name, func(t *testing.T) {
			src, _ := os.ReadFile(path)
			var need string
			fmt.Sscanf(string(src), "// needs: %s", &need)
			if need == "" {
				t.Fatalf("%s must start with a // needs: VAR line", path)
			}
			if os.Getenv(need) == "" {
				t.Skipf("%s isn't set; tools/devsim.sh sets up simulated devices on Linux", need)
			}
			csrc, opts, err := compileProgram(path)
			if err != nil {
				t.Fatalf("compile errors:\n%v", err)
			}
			exe := filepath.Join(t.TempDir(), name)
			if err := cc.CompileWith(csrc, exe, opts); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd := exec.Command(exe)
			cmd.Stderr = &stderr
			got, err := cmd.Output()
			if err != nil {
				t.Fatalf("%v\n%s%s", err, got, stderr.String())
			}
			want, err := os.ReadFile(strings.TrimSuffix(path, ".vx") + ".out")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("output differs\n--- got\n%s--- want\n%s", got, want)
			}
		})
	}
}
