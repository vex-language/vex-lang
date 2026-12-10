// The C side of vex:serial: serial ports and pseudo-terminals through
// termios on Linux and macOS. Descriptors never block; the Vex side waits
// for them with the runtime's loop. Functions return -1 or NULL when they
// fail, with the reason in vxh_serial_error. Windows has no termios, so
// there every open fails.

#if defined(__linux__)
#define _DEFAULT_SOURCE
#define _XOPEN_SOURCE 600
#elif defined(__APPLE__)
#define _DARWIN_C_SOURCE
#endif

#include <errno.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifndef _WIN32
#include <fcntl.h>
#include <poll.h>
#include <sys/ioctl.h>
#include <termios.h>
#include <unistd.h>
#endif

#ifdef __APPLE__
// IOSSIOSPEED of <IOKit/serial/ioss.h>, which sets any speed.
#define VXH_IOSSIOSPEED _IOW('T', 2, speed_t)
#endif

static _Thread_local char vxh_err[160];

// Returns why the last call failed.
const char *vxh_serial_error(void) { return vxh_err; }

static void vxh_fail(const char *msg) { snprintf(vxh_err, sizeof vxh_err, "%s", msg); }

#ifndef _WIN32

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
    if (e == EACCES || e == EPERM) hint = " (add the user to the dialout group, or run as root)";
    else if (e == EBUSY) hint = " (another program has the port open)";
    snprintf(vxh_err, sizeof vxh_err, "%s%s", strerror(e), hint);
}

// Returns the speed_t of [baud], or 0 when termios has no constant for it.
static speed_t vxh_speed(int64_t baud) {
    switch (baud) {
    case 50: return B50;
    case 75: return B75;
    case 110: return B110;
    case 134: return B134;
    case 150: return B150;
    case 200: return B200;
    case 300: return B300;
    case 600: return B600;
    case 1200: return B1200;
    case 1800: return B1800;
    case 2400: return B2400;
    case 4800: return B4800;
    case 9600: return B9600;
    case 19200: return B19200;
    case 38400: return B38400;
    case 57600: return B57600;
    case 115200: return B115200;
    case 230400: return B230400;
#ifdef B460800
    case 460800: return B460800;
#endif
#ifdef B500000
    case 500000: return B500000;
#endif
#ifdef B576000
    case 576000: return B576000;
#endif
#ifdef B921600
    case 921600: return B921600;
#endif
#ifdef B1000000
    case 1000000: return B1000000;
#endif
#ifdef B1500000
    case 1500000: return B1500000;
#endif
#ifdef B2000000
    case 2000000: return B2000000;
#endif
#ifdef B3000000
    case 3000000: return B3000000;
#endif
#ifdef B4000000
    case 4000000: return B4000000;
#endif
    default: return 0;
    }
}

// Sets [t] to raw mode with the given settings: [parity] 0 none, 1 even,
// 2 odd; [flow] 0 none, 1 hardware (RTS/CTS), 2 software (XON/XOFF).
// Returns false when [baud] has no termios constant.
bool vxh_serial_termios(struct termios *t, int64_t baud, int64_t data_bits, int64_t parity, int64_t stop_bits, int64_t flow) {
    cfmakeraw(t);
    t->c_cflag |= CLOCAL | CREAD;
    t->c_cflag &= ~(tcflag_t)(CSIZE | PARENB | PARODD | CSTOPB);
    switch (data_bits) {
    case 5: t->c_cflag |= CS5; break;
    case 6: t->c_cflag |= CS6; break;
    case 7: t->c_cflag |= CS7; break;
    default: t->c_cflag |= CS8; break;
    }
    if (parity == 1) t->c_cflag |= PARENB;
    if (parity == 2) t->c_cflag |= PARENB | PARODD;
    if (stop_bits == 2) t->c_cflag |= CSTOPB;
    t->c_cflag &= ~(tcflag_t)CRTSCTS;
    t->c_iflag &= ~(tcflag_t)(IXON | IXOFF | IXANY);
    if (flow == 1) t->c_cflag |= CRTSCTS;
    if (flow == 2) t->c_iflag |= IXON | IXOFF;
    // With O_NONBLOCK, a minimum of one byte makes a read with nothing
    // waiting fail with EAGAIN; a minimum of 0 would return 0, which looks
    // like the other end going.
    t->c_cc[VMIN] = 1;
    t->c_cc[VTIME] = 0;
    speed_t s = vxh_speed(baud);
    if (s == 0) return false;
    cfsetispeed(t, s);
    cfsetospeed(t, s);
    return true;
}

// Sets up the open descriptor [fd] of a port.
static int vxh_configure(int fd, int64_t baud, int64_t data_bits, int64_t parity, int64_t stop_bits, int64_t flow) {
    struct termios t;
    if (tcgetattr(fd, &t) < 0) {
        if (errno == ENOTTY || errno == ENODEV || errno == EINVAL) vxh_fail("not a serial port");
        else vxh_fail_errno();
        return -1;
    }
    bool standard = vxh_serial_termios(&t, baud, data_bits, parity, stop_bits, flow);
#ifdef __APPLE__
    // Speeds without a constant are set after the rest.
    if (!standard) {
        cfsetispeed(&t, B9600);
        cfsetospeed(&t, B9600);
    }
#else
    if (!standard) {
        snprintf(vxh_err, sizeof vxh_err, "%lld baud isn't a speed termios supports; use one such as 9600 or 115200", (long long)baud);
        return -1;
    }
#endif
    if (tcsetattr(fd, TCSANOW, &t) < 0) {
        vxh_fail_errno();
        return -1;
    }
#ifdef __APPLE__
    if (!standard) {
        speed_t s = (speed_t)baud;
        if (ioctl(fd, VXH_IOSSIOSPEED, &s) < 0) {
            snprintf(vxh_err, sizeof vxh_err, "the port doesn't support %lld baud: %s", (long long)baud, strerror(errno));
            return -1;
        }
    }
#endif
    int fl = fcntl(fd, F_GETFL);
    if (fl < 0 || fcntl(fd, F_SETFL, fl | O_NONBLOCK) < 0) {
        vxh_fail_errno();
        return -1;
    }
    return 0;
}

int64_t vxh_serial_open(const char *path, int64_t baud, int64_t data_bits, int64_t parity, int64_t stop_bits, int64_t flow) {
    int fd = open(path, O_RDWR | O_NOCTTY | O_NONBLOCK | O_CLOEXEC);
    if (fd < 0) {
        vxh_fail_errno();
        return -1;
    }
    if (vxh_configure(fd, baud, data_bits, parity, stop_bits, flow) < 0) {
        close(fd);
        return -1;
    }
    // Keep other programs from opening the port while this one has it.
    ioctl(fd, TIOCEXCL);
    tcflush(fd, TCIOFLUSH);
    return fd;
}

// Opens a new pseudo-terminal, returning the controlling side, set up as
// a raw port; vxh_serial_peer names the other side.
int64_t vxh_serial_open_pty(void) {
    int fd = posix_openpt(O_RDWR | O_NOCTTY);
    if (fd < 0 || grantpt(fd) < 0 || unlockpt(fd) < 0) {
        vxh_fail_errno();
        if (fd >= 0) close(fd);
        return -1;
    }
    fcntl(fd, F_SETFD, FD_CLOEXEC);
    // The other side starts raw, so bytes pass through it unchanged. macOS
    // only sets termios through that side.
    const char *peer = ptsname(fd);
    int other = peer ? open(peer, O_RDWR | O_NOCTTY | O_NONBLOCK) : -1;
    if (other < 0 || vxh_configure(other, 115200, 8, 0, 1, 0) < 0) {
        if (other < 0) vxh_fail_errno();
        if (other >= 0) close(other);
        close(fd);
        return -1;
    }
    close(other);
    int fl = fcntl(fd, F_GETFL);
    if (fl < 0 || fcntl(fd, F_SETFL, fl | O_NONBLOCK) < 0) {
        vxh_fail_errno();
        close(fd);
        return -1;
    }
    return fd;
}

// Returns the path of the other side of the pseudo-terminal [fd].
const char *vxh_serial_peer(int64_t fd) {
    const char *name = ptsname((int)fd);
    if (!name) vxh_fail_errno();
    return name;
}

// Reads up to [len] bytes into [buf]: 0 when none are waiting, -1 when the
// port failed, and -2 once the other end has gone.
int64_t vxh_serial_read(int64_t fd, uint8_t *buf, int64_t len) {
    ssize_t n = read((int)fd, buf, (size_t)len);
    if (n > 0) return n;
    if (n == 0) {
        // A terminal that another program set to a minimum of 0 bytes also
        // reads 0 when nothing is waiting; only a hang-up, or a descriptor
        // still readable after reading nothing, is the end.
        struct pollfd p = {(int)fd, POLLIN, 0};
        if (poll(&p, 1, 0) == 0) return 0;
        return -2;
    }
    if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) return 0;
    // A pseudo-terminal whose other side closed reads EIO on Linux.
    if (errno == EIO) return -2;
    vxh_fail_errno();
    return -1;
}

// Writes as much of the [len] bytes at [buf] as the port takes now,
// returning how many it took.
int64_t vxh_serial_write(int64_t fd, const uint8_t *buf, int64_t len) {
    ssize_t n = write((int)fd, buf, (size_t)len);
    if (n >= 0) return n;
    if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) return 0;
    vxh_fail_errno();
    return -1;
}

// Waits until everything written has gone out of the port.
int64_t vxh_serial_drain(int64_t fd) {
    if (tcdrain((int)fd) < 0) {
        vxh_fail_errno();
        return -1;
    }
    return 0;
}

void vxh_serial_close(int64_t fd) {
    if (fd >= 0) close((int)fd);
}

#else

static const char vxh_unsupported[] = "serial ports need Linux or macOS";

int64_t vxh_serial_open(const char *path, int64_t baud, int64_t data_bits, int64_t parity, int64_t stop_bits, int64_t flow) {
    (void)path, (void)baud, (void)data_bits, (void)parity, (void)stop_bits, (void)flow;
    vxh_fail(vxh_unsupported);
    return -1;
}

int64_t vxh_serial_open_pty(void) {
    vxh_fail(vxh_unsupported);
    return -1;
}

const char *vxh_serial_peer(int64_t fd) {
    (void)fd;
    vxh_fail(vxh_unsupported);
    return NULL;
}

int64_t vxh_serial_read(int64_t fd, uint8_t *buf, int64_t len) {
    (void)fd, (void)buf, (void)len;
    vxh_fail(vxh_unsupported);
    return -1;
}

int64_t vxh_serial_write(int64_t fd, const uint8_t *buf, int64_t len) {
    (void)fd, (void)buf, (void)len;
    vxh_fail(vxh_unsupported);
    return -1;
}

int64_t vxh_serial_drain(int64_t fd) {
    (void)fd;
    vxh_fail(vxh_unsupported);
    return -1;
}

void vxh_serial_close(int64_t fd) { (void)fd; }

#endif
