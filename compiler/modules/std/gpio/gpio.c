// The C side of vex:gpio: Linux's GPIO character device (the v2 uAPI of
// <linux/gpio.h>) and PWM through sysfs. The kernel's structs are
// declared here under our own names, so the encoding compiles and can be
// tested on every system; only the system calls need Linux. Functions
// return -1 or NULL when they fail, with the reason in vxh_gpio_error.

#ifdef __linux__
#define _DEFAULT_SOURCE
#endif

#include <errno.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>

#ifdef _WIN32
#include <windows.h>
#else
#include <fcntl.h>
#include <sys/ioctl.h>
#include <time.h>
#include <unistd.h>
#endif

// Linux's own ioctl encoding, or elsewhere the asm-generic one that arm,
// arm64, x86 and riscv use, so tests can check the numbers.
#if defined(__linux__) && defined(_IOC) && defined(_IOC_READ)
#define VXH_IOR(type, nr, size) _IOC(_IOC_READ, type, nr, size)
#define VXH_IOWR(type, nr, size) _IOC(_IOC_READ | _IOC_WRITE, type, nr, size)
#else
#define VXH_IOC(dir, type, nr, size) (((uint32_t)(dir) << 30) | ((uint32_t)(size) << 16) | ((uint32_t)(type) << 8) | (uint32_t)(nr))
#define VXH_IOR(type, nr, size) VXH_IOC(2u, type, nr, size)
#define VXH_IOWR(type, nr, size) VXH_IOC(3u, type, nr, size)
#endif

#define VXH_NAME_SIZE 32
#define VXH_LINES_MAX 64
#define VXH_ATTRS_MAX 10

// GPIO_V2_LINE_FLAG_*.
enum {
    VXH_FLAG_USED = 1 << 0,
    VXH_FLAG_ACTIVE_LOW = 1 << 1,
    VXH_FLAG_INPUT = 1 << 2,
    VXH_FLAG_OUTPUT = 1 << 3,
    VXH_FLAG_EDGE_RISING = 1 << 4,
    VXH_FLAG_EDGE_FALLING = 1 << 5,
    VXH_FLAG_OPEN_DRAIN = 1 << 6,
    VXH_FLAG_OPEN_SOURCE = 1 << 7,
    VXH_FLAG_PULL_UP = 1 << 8,
    VXH_FLAG_PULL_DOWN = 1 << 9,
    VXH_FLAG_BIAS_DISABLED = 1 << 10,
};

// GPIO_V2_LINE_ATTR_ID_*.
enum { VXH_ATTR_FLAGS = 1, VXH_ATTR_OUTPUT_VALUES = 2, VXH_ATTR_DEBOUNCE = 3 };

// struct gpiochip_info.
struct vxh_chip_info {
    char name[VXH_NAME_SIZE];
    char label[VXH_NAME_SIZE];
    uint32_t lines;
};

// struct gpio_v2_line_attribute.
struct vxh_line_attr {
    uint32_t id;
    uint32_t padding;
    union {
        _Alignas(8) uint64_t flags;
        _Alignas(8) uint64_t values;
        uint32_t debounce_period_us;
    };
};

// struct gpio_v2_line_config_attribute.
struct vxh_config_attr {
    struct vxh_line_attr attr;
    _Alignas(8) uint64_t mask;
};

// struct gpio_v2_line_config.
struct vxh_line_config {
    _Alignas(8) uint64_t flags;
    uint32_t num_attrs;
    uint32_t padding[5];
    struct vxh_config_attr attrs[VXH_ATTRS_MAX];
};

// struct gpio_v2_line_request.
struct vxh_line_request {
    uint32_t offsets[VXH_LINES_MAX];
    char consumer[VXH_NAME_SIZE];
    struct vxh_line_config config;
    uint32_t num_lines;
    uint32_t event_buffer_size;
    uint32_t padding[5];
    int32_t fd;
};

// struct gpio_v2_line_info.
struct vxh_line_info {
    char name[VXH_NAME_SIZE];
    char consumer[VXH_NAME_SIZE];
    uint32_t offset;
    uint32_t num_attrs;
    _Alignas(8) uint64_t flags;
    struct vxh_line_attr attrs[VXH_ATTRS_MAX];
    uint32_t padding[4];
};

// struct gpio_v2_line_values.
struct vxh_line_values {
    _Alignas(8) uint64_t bits;
    _Alignas(8) uint64_t mask;
};

// struct gpio_v2_line_event.
struct vxh_line_event {
    _Alignas(8) uint64_t timestamp_ns;
    uint32_t id;
    uint32_t offset;
    uint32_t seqno;
    uint32_t line_seqno;
    uint32_t padding[6];
};

_Static_assert(sizeof(struct vxh_chip_info) == 68, "gpiochip_info");
_Static_assert(sizeof(struct vxh_line_attr) == 16, "gpio_v2_line_attribute");
_Static_assert(sizeof(struct vxh_line_config) == 272, "gpio_v2_line_config");
_Static_assert(sizeof(struct vxh_line_request) == 592, "gpio_v2_line_request");
_Static_assert(sizeof(struct vxh_line_info) == 256, "gpio_v2_line_info");
_Static_assert(sizeof(struct vxh_line_values) == 16, "gpio_v2_line_values");
_Static_assert(sizeof(struct vxh_line_event) == 48, "gpio_v2_line_event");

#define VXH_GET_CHIPINFO VXH_IOR(0xB4, 0x01, sizeof(struct vxh_chip_info))
#define VXH_GET_LINEINFO VXH_IOWR(0xB4, 0x05, sizeof(struct vxh_line_info))
#define VXH_GET_LINE VXH_IOWR(0xB4, 0x07, sizeof(struct vxh_line_request))
#define VXH_SET_CONFIG VXH_IOWR(0xB4, 0x0D, sizeof(struct vxh_line_config))
#define VXH_GET_VALUES VXH_IOWR(0xB4, 0x0E, sizeof(struct vxh_line_values))
#define VXH_SET_VALUES VXH_IOWR(0xB4, 0x0F, sizeof(struct vxh_line_values))

static _Thread_local char vxh_err[160];

// Returns why the last call failed.
const char *vxh_gpio_error(void) { return vxh_err; }

// Reports whether the system has GPIO character devices and PWM.
bool vxh_gpio_supported(void) {
#ifdef __linux__
    return true;
#else
    return false;
#endif
}

// Records the reason in errno, with a hint for the common causes.
static void vxh_fail_errno(void) {
    int e = errno;
#ifdef __ANDROID__
    // Phones give ordinary programs no access to these devices, and most
    // don't have them at all.
    if (e == ENOENT || e == EACCES || e == EPERM) {
        snprintf(vxh_err, sizeof vxh_err, "no access on this Android device: it's missing, or needs root");
        return;
    }
#endif
    const char *hint = "";
    if (e == EACCES || e == EPERM) hint = " (add the user to the gpio group, or run as root)";
    else if (e == EBUSY) hint = " (another program or driver holds the line)";
    snprintf(vxh_err, sizeof vxh_err, "%s%s", strerror(e), hint);
}

static void vxh_fail(const char *msg) { snprintf(vxh_err, sizeof vxh_err, "%s", msg); }

// Returns the flags of a line: [mode] 0 for input, 1 for output; [bias]
// 0 as is, 1 disabled, 2 pull-up, 3 pull-down; [drive] 0 push-pull,
// 1 open drain, 2 open source, for outputs; [edges] 0 none, 1 rising,
// 2 falling, 3 both, for inputs.
uint64_t vxh_gpio_flags(int64_t mode, int64_t bias, int64_t drive, bool active_low, int64_t edges) {
    uint64_t f = mode == 1 ? VXH_FLAG_OUTPUT : VXH_FLAG_INPUT;
    if (active_low) f |= VXH_FLAG_ACTIVE_LOW;
    if (bias == 1) f |= VXH_FLAG_BIAS_DISABLED;
    if (bias == 2) f |= VXH_FLAG_PULL_UP;
    if (bias == 3) f |= VXH_FLAG_PULL_DOWN;
    if (mode == 1) {
        if (drive == 1) f |= VXH_FLAG_OPEN_DRAIN;
        if (drive == 2) f |= VXH_FLAG_OPEN_SOURCE;
    } else {
        if (edges & 1) f |= VXH_FLAG_EDGE_RISING;
        if (edges & 2) f |= VXH_FLAG_EDGE_FALLING;
    }
    return f;
}

// Fills [c] for one line with [flags], the starting [value] of an output
// and, when above 0, a debounce period in microseconds.
void vxh_gpio_fill_config(struct vxh_line_config *c, uint64_t flags, bool value, int64_t debounce_us) {
    memset(c, 0, sizeof *c);
    c->flags = flags;
    if (flags & VXH_FLAG_OUTPUT) {
        struct vxh_config_attr *a = &c->attrs[c->num_attrs++];
        a->attr.id = VXH_ATTR_OUTPUT_VALUES;
        a->attr.values = value ? 1 : 0;
        a->mask = 1;
    }
    if (debounce_us > 0) {
        struct vxh_config_attr *a = &c->attrs[c->num_attrs++];
        a->attr.id = VXH_ATTR_DEBOUNCE;
        a->attr.debounce_period_us = (uint32_t)debounce_us;
        a->mask = 1;
    }
}

// Fills [r] to request line [offset] of a chip for [consumer].
void vxh_gpio_fill_request(struct vxh_line_request *r, int64_t offset, uint64_t flags, bool value, int64_t debounce_us, const char *consumer) {
    memset(r, 0, sizeof *r);
    r->offsets[0] = (uint32_t)offset;
    r->num_lines = 1;
    snprintf(r->consumer, sizeof r->consumer, "%s", consumer);
    vxh_gpio_fill_config(&r->config, flags, value, debounce_us);
}

// Returns field [field] of event [i] of the events read into [buf]: 0 its
// edge (1 rising, 2 falling), 1 the line, 2 the time in nanoseconds, 3 its
// sequence number among the line's events.
int64_t vxh_gpio_event(const uint8_t *buf, int64_t len, int64_t i, int64_t field) {
    if (i < 0 || (i + 1) * (int64_t)sizeof(struct vxh_line_event) > len) return -1;
    struct vxh_line_event e;
    memcpy(&e, buf + i * (int64_t)sizeof e, sizeof e);
    switch (field) {
    case 0: return e.id;
    case 1: return e.offset;
    case 2: return (int64_t)e.timestamp_ns;
    default: return e.line_seqno;
    }
}

// Returns the size of one event, for sizing a buffer.
int64_t vxh_gpio_event_size(void) { return (int64_t)sizeof(struct vxh_line_event); }

#ifdef __linux__

int64_t vxh_gpio_chip_open(const char *path) {
    int fd = open(path, O_RDWR | O_CLOEXEC);
    if (fd < 0) {
        vxh_fail_errno();
        return -1;
    }
    struct vxh_chip_info info;
    if (ioctl(fd, VXH_GET_CHIPINFO, &info) < 0) {
        if (errno == ENOTTY || errno == EINVAL) vxh_fail("not a GPIO chip");
        else vxh_fail_errno();
        close(fd);
        return -1;
    }
    return fd;
}

// Returns part [what] of the chip's description: 0 its name, 1 its label,
// 2 the number of its lines as text.
const char *vxh_gpio_chip_info(int64_t fd, int64_t what) {
    static _Thread_local char out[VXH_NAME_SIZE + 1];
    struct vxh_chip_info info;
    memset(&info, 0, sizeof info);
    if (ioctl((int)fd, VXH_GET_CHIPINFO, &info) < 0) {
        vxh_fail_errno();
        return NULL;
    }
    if (what == 0) snprintf(out, sizeof out, "%.*s", VXH_NAME_SIZE, info.name);
    else if (what == 1) snprintf(out, sizeof out, "%.*s", VXH_NAME_SIZE, info.label);
    else snprintf(out, sizeof out, "%u", info.lines);
    return out;
}

// Returns the name of line [offset], "" when it has none, or NULL.
const char *vxh_gpio_line_name(int64_t fd, int64_t offset) {
    static _Thread_local char out[VXH_NAME_SIZE + 1];
    struct vxh_line_info info;
    memset(&info, 0, sizeof info);
    info.offset = (uint32_t)offset;
    if (ioctl((int)fd, VXH_GET_LINEINFO, &info) < 0) {
        vxh_fail_errno();
        return NULL;
    }
    snprintf(out, sizeof out, "%.*s", VXH_NAME_SIZE, info.name);
    return out;
}

// Requests line [offset] of chip [fd], returning the line's own
// descriptor, which reads events without blocking.
int64_t vxh_gpio_request(int64_t fd, int64_t offset, int64_t mode, int64_t bias, int64_t drive, bool active_low,
                         int64_t edges, int64_t debounce_us, bool value, const char *consumer) {
    struct vxh_line_request r;
    vxh_gpio_fill_request(&r, offset, vxh_gpio_flags(mode, bias, drive, active_low, edges), value, debounce_us, consumer);
    if (ioctl((int)fd, VXH_GET_LINE, &r) < 0) {
        if (errno == EINVAL) vxh_fail("the chip has no such line, or doesn't support these settings");
        else vxh_fail_errno();
        return -1;
    }
    int fl = fcntl(r.fd, F_GETFL);
    if (fl >= 0) fcntl(r.fd, F_SETFL, fl | O_NONBLOCK);
    return r.fd;
}

// Changes the settings of the line held by [fd].
int64_t vxh_gpio_configure(int64_t fd, int64_t mode, int64_t bias, int64_t drive, bool active_low, int64_t edges,
                           int64_t debounce_us, bool value) {
    struct vxh_line_config c;
    vxh_gpio_fill_config(&c, vxh_gpio_flags(mode, bias, drive, active_low, edges), value, debounce_us);
    if (ioctl((int)fd, VXH_SET_CONFIG, &c) < 0) {
        vxh_fail_errno();
        return -1;
    }
    return 0;
}

// Returns the logical value of the line, 0 or 1.
int64_t vxh_gpio_get(int64_t fd) {
    struct vxh_line_values v = {0, 1};
    if (ioctl((int)fd, VXH_GET_VALUES, &v) < 0) {
        vxh_fail_errno();
        return -1;
    }
    return (int64_t)(v.bits & 1);
}

int64_t vxh_gpio_set(int64_t fd, bool value) {
    struct vxh_line_values v = {value ? 1 : 0, 1};
    if (ioctl((int)fd, VXH_SET_VALUES, &v) < 0) {
        vxh_fail_errno();
        return -1;
    }
    return 0;
}

// Reads the waiting edge events into [buf], returning how many there
// are: 0 when none is waiting, -1 when the line can't be read.
int64_t vxh_gpio_read_events(int64_t fd, uint8_t *buf, int64_t len) {
    ssize_t n = read((int)fd, buf, (size_t)len);
    if (n < 0) {
        if (errno == EAGAIN || errno == EINTR) return 0;
        vxh_fail_errno();
        return -1;
    }
    if (n == 0) {
        vxh_fail("the line was closed");
        return -1;
    }
    return (int64_t)n / (int64_t)sizeof(struct vxh_line_event);
}

#else

static const char vxh_linux_only[] = "GPIO needs Linux";

int64_t vxh_gpio_chip_open(const char *path) {
    (void)path;
    vxh_fail(vxh_linux_only);
    return -1;
}

const char *vxh_gpio_chip_info(int64_t fd, int64_t what) {
    (void)fd, (void)what;
    vxh_fail(vxh_linux_only);
    return NULL;
}

const char *vxh_gpio_line_name(int64_t fd, int64_t offset) {
    (void)fd, (void)offset;
    vxh_fail(vxh_linux_only);
    return NULL;
}

int64_t vxh_gpio_request(int64_t fd, int64_t offset, int64_t mode, int64_t bias, int64_t drive, bool active_low,
                         int64_t edges, int64_t debounce_us, bool value, const char *consumer) {
    (void)fd, (void)offset, (void)mode, (void)bias, (void)drive, (void)active_low, (void)edges, (void)debounce_us, (void)value, (void)consumer;
    vxh_fail(vxh_linux_only);
    return -1;
}

int64_t vxh_gpio_configure(int64_t fd, int64_t mode, int64_t bias, int64_t drive, bool active_low, int64_t edges,
                           int64_t debounce_us, bool value) {
    (void)fd, (void)mode, (void)bias, (void)drive, (void)active_low, (void)edges, (void)debounce_us, (void)value;
    vxh_fail(vxh_linux_only);
    return -1;
}

int64_t vxh_gpio_get(int64_t fd) {
    (void)fd;
    vxh_fail(vxh_linux_only);
    return -1;
}

int64_t vxh_gpio_set(int64_t fd, bool value) {
    (void)fd, (void)value;
    vxh_fail(vxh_linux_only);
    return -1;
}

int64_t vxh_gpio_read_events(int64_t fd, uint8_t *buf, int64_t len) {
    (void)fd, (void)buf, (void)len;
    vxh_fail(vxh_linux_only);
    return -1;
}

#endif

void vxh_gpio_close(int64_t fd) {
#ifndef _WIN32
    if (fd >= 0) close((int)fd);
#else
    (void)fd;
#endif
}

// --- PWM ---
//
// A channel of /sys/class/pwm/pwmchipN is exported to make its folder,
// pwmM, whose files set the period, duty cycle, polarity and whether it
// runs. [root] is the class folder, so tests can point it elsewhere.

static void vxh_pause_ms(int ms) {
#ifdef _WIN32
    Sleep((DWORD)ms);
#else
    struct timespec ts = {ms / 1000, (long)(ms % 1000) * 1000000};
    nanosleep(&ts, NULL);
#endif
}

// Writes [text] to the file at [path].
static int vxh_write_file(const char *path, const char *text) {
    FILE *f = fopen(path, "w");
    if (!f) {
        vxh_fail_errno();
        return -1;
    }
    size_t n = strlen(text);
    bool ok = fwrite(text, 1, n, f) == n;
    if (fclose(f) != 0) ok = false;
    if (!ok) {
        vxh_fail_errno();
        return -1;
    }
    return 0;
}

// Makes channel [channel] of chip [chip] ready, exporting it when its
// folder is missing and waiting up to a second for the system to let the
// program write its files.
int64_t vxh_pwm_open(const char *root, int64_t chip, int64_t channel) {
    char path[512];
    struct stat st;
    snprintf(path, sizeof path, "%s/pwmchip%lld", root, (long long)chip);
    if (stat(path, &st) != 0) {
        vxh_fail_errno();
        return -1;
    }
    snprintf(path, sizeof path, "%s/pwmchip%lld/pwm%lld", root, (long long)chip, (long long)channel);
    if (stat(path, &st) != 0) {
        char export[512], num[24];
        snprintf(export, sizeof export, "%s/pwmchip%lld/export", root, (long long)chip);
        snprintf(num, sizeof num, "%lld", (long long)channel);
        if (vxh_write_file(export, num) != 0) {
            if (errno == EINVAL || errno == ENODEV) vxh_fail("the chip has no such channel");
            return -1;
        }
    }
    snprintf(path, sizeof path, "%s/pwmchip%lld/pwm%lld/period", root, (long long)chip, (long long)channel);
    for (int i = 0;; i++) {
        FILE *f = fopen(path, "r+");
        if (f) {
            fclose(f);
            return 0;
        }
        if (i == 100) {
            vxh_fail_errno();
            return -1;
        }
        vxh_pause_ms(10);
    }
}

// Writes [value] to the file [attr] of the channel.
int64_t vxh_pwm_write(const char *root, int64_t chip, int64_t channel, const char *attr, const char *value) {
    char path[512];
    snprintf(path, sizeof path, "%s/pwmchip%lld/pwm%lld/%s", root, (long long)chip, (long long)channel, attr);
    return vxh_write_file(path, value);
}

// Returns the first line of the file [attr] of the channel, or NULL.
const char *vxh_pwm_read(const char *root, int64_t chip, int64_t channel, const char *attr) {
    static _Thread_local char out[64];
    char path[512];
    snprintf(path, sizeof path, "%s/pwmchip%lld/pwm%lld/%s", root, (long long)chip, (long long)channel, attr);
    FILE *f = fopen(path, "r");
    if (!f) {
        vxh_fail_errno();
        return NULL;
    }
    if (!fgets(out, sizeof out, f)) out[0] = 0;
    fclose(f);
    out[strcspn(out, "\r\n")] = 0;
    return out;
}

// Gives the channel back to the system.
int64_t vxh_pwm_close(const char *root, int64_t chip, int64_t channel) {
    char path[512], num[24];
    snprintf(path, sizeof path, "%s/pwmchip%lld/unexport", root, (long long)chip);
    snprintf(num, sizeof num, "%lld", (long long)channel);
    return vxh_write_file(path, num);
}
