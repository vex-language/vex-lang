// The C side of vex:spi: Linux's spidev device files (/dev/spidevB.C)
// through the ioctls of <linux/spi/spidev.h>. The kernel's struct is
// declared here under our own name, so the encoding compiles and can be
// tested on every system; only the system calls need Linux. Functions
// return -1 when they fail, with the reason in vxh_spi_error.

#ifdef __linux__
#define _DEFAULT_SOURCE
#endif

#include <errno.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

#ifdef __linux__
#include <fcntl.h>
#include <sys/ioctl.h>
#include <unistd.h>
#endif

// Linux's own ioctl encoding, or elsewhere the asm-generic one that arm,
// arm64, x86 and riscv use, so tests can check the numbers.
#if defined(__linux__) && defined(_IOC) && defined(_IOC_WRITE)
#define VXH_IOW(type, nr, size) _IOC(_IOC_WRITE, type, nr, size)
#else
#define VXH_IOW(type, nr, size) ((1u << 30) | ((uint32_t)(size) << 16) | ((uint32_t)(type) << 8) | (uint32_t)(nr))
#endif

// struct spi_ioc_transfer.
struct vxh_spi_transfer {
    _Alignas(8) uint64_t tx_buf;
    _Alignas(8) uint64_t rx_buf;
    uint32_t len;
    uint32_t speed_hz;
    uint16_t delay_usecs;
    uint8_t bits_per_word;
    uint8_t cs_change;
    uint8_t tx_nbits;
    uint8_t rx_nbits;
    uint8_t word_delay_usecs;
    uint8_t pad;
};

_Static_assert(sizeof(struct vxh_spi_transfer) == 32, "spi_ioc_transfer");

#define VXH_SPI_MESSAGE_1 VXH_IOW('k', 0, sizeof(struct vxh_spi_transfer))
#define VXH_SPI_WR_MODE VXH_IOW('k', 1, 1)
#define VXH_SPI_WR_LSB_FIRST VXH_IOW('k', 2, 1)
#define VXH_SPI_WR_BITS_PER_WORD VXH_IOW('k', 3, 1)
#define VXH_SPI_WR_MAX_SPEED_HZ VXH_IOW('k', 4, 4)

static _Thread_local char vxh_err[160];

// Returns why the last call failed.
const char *vxh_spi_error(void) { return vxh_err; }

static void vxh_fail(const char *msg) { snprintf(vxh_err, sizeof vxh_err, "%s", msg); }

// Fills [t] for a full-duplex transfer of [len] bytes: those at [tx] go
// out while as many come into [rx]. Either may be NULL, which sends zeros
// or drops what comes in.
void vxh_spi_fill(struct vxh_spi_transfer *t, const uint8_t *tx, uint8_t *rx, int64_t len, int64_t speed_hz, int64_t bits) {
    memset(t, 0, sizeof *t);
    t->tx_buf = (uint64_t)(uintptr_t)tx;
    t->rx_buf = (uint64_t)(uintptr_t)rx;
    t->len = (uint32_t)len;
    t->speed_hz = (uint32_t)speed_hz;
    t->bits_per_word = (uint8_t)bits;
}

#ifdef __linux__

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
    const char *hint = e == EACCES || e == EPERM ? " (add the user to the spi group, or run as root)" : "";
    snprintf(vxh_err, sizeof vxh_err, "%s%s", strerror(e), hint);
}

// Opens the spidev at [path] and sets its [mode] (0 to 3, with the
// SPI_CS_HIGH, SPI_3WIRE and other bits above), word size and speed.
int64_t vxh_spi_open(const char *path, int64_t mode, bool lsb_first, int64_t bits, int64_t speed_hz) {
    int fd = open(path, O_RDWR | O_CLOEXEC);
    if (fd < 0) {
        vxh_fail_errno();
        return -1;
    }
    uint8_t m = (uint8_t)mode, lsb = lsb_first ? 1 : 0, b = (uint8_t)bits;
    uint32_t speed = (uint32_t)speed_hz;
    const char *what = NULL;
    if (ioctl(fd, VXH_SPI_WR_MODE, &m) < 0) what = "mode";
    else if (ioctl(fd, VXH_SPI_WR_LSB_FIRST, &lsb) < 0 && lsb_first) what = "bit order";
    else if (ioctl(fd, VXH_SPI_WR_BITS_PER_WORD, &b) < 0) what = "word size";
    else if (ioctl(fd, VXH_SPI_WR_MAX_SPEED_HZ, &speed) < 0) what = "speed";
    if (what) {
        int e = errno;
        if (e == ENOTTY) vxh_fail("not an SPI device");
        else snprintf(vxh_err, sizeof vxh_err, "the device doesn't support this %s: %s", what, strerror(e));
        close(fd);
        return -1;
    }
    return fd;
}

int64_t vxh_spi_transfer(int64_t fd, const uint8_t *tx, int64_t txlen, uint8_t *rx, int64_t rxlen, int64_t speed_hz, int64_t bits) {
    struct vxh_spi_transfer t;
    vxh_spi_fill(&t, txlen > 0 ? tx : NULL, rxlen > 0 ? rx : NULL, txlen > rxlen ? txlen : rxlen, speed_hz, bits);
    if (t.len == 0) return 0;
    if (ioctl((int)fd, VXH_SPI_MESSAGE_1, &t) < 0) {
        vxh_fail_errno();
        return -1;
    }
    return 0;
}

void vxh_spi_close(int64_t fd) {
    if (fd >= 0) close((int)fd);
}

#else

static const char vxh_linux_only[] = "SPI needs Linux";

int64_t vxh_spi_open(const char *path, int64_t mode, bool lsb_first, int64_t bits, int64_t speed_hz) {
    (void)path, (void)mode, (void)lsb_first, (void)bits, (void)speed_hz;
    vxh_fail(vxh_linux_only);
    return -1;
}

int64_t vxh_spi_transfer(int64_t fd, const uint8_t *tx, int64_t txlen, uint8_t *rx, int64_t rxlen, int64_t speed_hz, int64_t bits) {
    (void)fd, (void)tx, (void)txlen, (void)rx, (void)rxlen, (void)speed_hz, (void)bits;
    vxh_fail(vxh_linux_only);
    return -1;
}

void vxh_spi_close(int64_t fd) { (void)fd; }

#endif
