// The C side of vex:i2c: Linux's I2C device files (/dev/i2c-N) through
// the I2C_RDWR and I2C_SMBUS ioctls of <linux/i2c-dev.h>. The kernel's
// structs are declared here under our own names, so the encoding compiles
// and can be tested on every system; only the system calls need Linux.
// Functions return -1 when they fail, with the reason in vxh_i2c_error.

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

// Ioctls of <linux/i2c-dev.h>, which are plain numbers.
#define VXH_I2C_SLAVE 0x0703
#define VXH_I2C_FUNCS 0x0705
#define VXH_I2C_RDWR 0x0707
#define VXH_I2C_SMBUS 0x0720

// I2C_M_RD, a message that reads.
#define VXH_I2C_READ 0x0001

// I2C_FUNC_I2C, an adapter that does plain I2C transfers.
#define VXH_FUNC_I2C 0x00000001

// I2C_SMBUS_READ and I2C_SMBUS_WRITE.
enum { VXH_SMBUS_WRITE = 0, VXH_SMBUS_READ = 1 };

// The transfer sizes of I2C_SMBUS.
enum { VXH_SMBUS_QUICK = 0, VXH_SMBUS_BYTE = 1, VXH_SMBUS_BYTE_DATA = 2, VXH_SMBUS_WORD_DATA = 3, VXH_SMBUS_I2C_BLOCK_DATA = 8 };

#define VXH_SMBUS_BLOCK_MAX 32

// struct i2c_msg.
struct vxh_i2c_msg {
    uint16_t addr;
    uint16_t flags;
    uint16_t len;
    uint8_t *buf;
};

// struct i2c_rdwr_ioctl_data.
struct vxh_i2c_rdwr {
    struct vxh_i2c_msg *msgs;
    uint32_t nmsgs;
};

// union i2c_smbus_data: block[0] holds the count of a block.
union vxh_smbus_data {
    uint8_t byte;
    uint16_t word;
    uint8_t block[VXH_SMBUS_BLOCK_MAX + 2];
};

// struct i2c_smbus_ioctl_data.
struct vxh_smbus_ioctl {
    uint8_t read_write;
    uint8_t command;
    uint32_t size;
    union vxh_smbus_data *data;
};

_Static_assert(sizeof(union vxh_smbus_data) == 34, "i2c_smbus_data");
_Static_assert(offsetof(struct vxh_i2c_msg, buf) == 8, "i2c_msg");
_Static_assert(offsetof(struct vxh_smbus_ioctl, size) == 4, "i2c_smbus_ioctl_data");

static _Thread_local char vxh_err[160];

// Returns why the last call failed.
const char *vxh_i2c_error(void) { return vxh_err; }

static void vxh_fail(const char *msg) { snprintf(vxh_err, sizeof vxh_err, "%s", msg); }

// Fills [msgs] and [rdwr] for a write of [wlen] bytes from [w] to device
// [addr], then a read of [rlen] bytes into [r] after a repeated start. A
// transfer of 0 bytes is left out. Returns the number of messages.
uint32_t vxh_i2c_fill(struct vxh_i2c_rdwr *rdwr, struct vxh_i2c_msg msgs[2], int64_t addr, uint8_t *w, int64_t wlen, uint8_t *r, int64_t rlen) {
    uint32_t n = 0;
    if (wlen > 0) msgs[n++] = (struct vxh_i2c_msg){(uint16_t)addr, 0, (uint16_t)wlen, w};
    if (rlen > 0) msgs[n++] = (struct vxh_i2c_msg){(uint16_t)addr, VXH_I2C_READ, (uint16_t)rlen, r};
    rdwr->msgs = msgs;
    rdwr->nmsgs = n;
    return n;
}

// Fills [io] for an SMBus transfer of [size] at register [command].
void vxh_smbus_fill(struct vxh_smbus_ioctl *io, union vxh_smbus_data *data, int read, int64_t command, uint32_t size) {
    io->read_write = (uint8_t)read;
    io->command = (uint8_t)command;
    io->size = size;
    io->data = data;
}

#ifdef __linux__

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
    if (e == EACCES || e == EPERM) hint = " (add the user to the i2c group, or run as root)";
    else if (e == EBUSY) hint = " (a kernel driver holds this address)";
    else if (e == ENXIO || e == ENODEV
#ifdef EREMOTEIO
             || e == EREMOTEIO
#endif
    ) hint = " (no device answered at this address)";
    snprintf(vxh_err, sizeof vxh_err, "%s%s", strerror(e), hint);
}

int64_t vxh_i2c_open(const char *path) {
    int fd = open(path, O_RDWR | O_CLOEXEC);
    if (fd < 0) {
        vxh_fail_errno();
        return -1;
    }
    unsigned long funcs;
    if (ioctl(fd, VXH_I2C_FUNCS, &funcs) < 0) {
        if (errno == ENOTTY || errno == EINVAL) vxh_fail("not an I2C bus");
        else vxh_fail_errno();
        close(fd);
        return -1;
    }
    return fd;
}

// Writes [wlen] bytes of [w] to device [addr], then reads [rlen] bytes
// into [r], as one transfer with a repeated start between.
int64_t vxh_i2c_transfer(int64_t fd, int64_t addr, uint8_t *w, int64_t wlen, uint8_t *r, int64_t rlen) {
    struct vxh_i2c_rdwr rdwr;
    struct vxh_i2c_msg msgs[2];
    if (vxh_i2c_fill(&rdwr, msgs, addr, w, wlen, r, rlen) == 0) return 0;
    if (ioctl((int)fd, VXH_I2C_RDWR, &rdwr) < 0) {
        if (errno == EOPNOTSUPP) {
            vxh_fail("the bus only does SMBus transfers; use the register functions");
        } else {
            vxh_fail_errno();
        }
        return -1;
    }
    return 0;
}

// Does an SMBus transfer of [size] with device [addr] at register [reg]:
// [value] is the byte or word written, and [block] the bytes of a block,
// read or written. Returns the byte or word read, or the count of a block.
int64_t vxh_smbus(int64_t fd, int64_t addr, bool read, int64_t size, int64_t reg, int64_t value, uint8_t *block, int64_t blen) {
    if (ioctl((int)fd, VXH_I2C_SLAVE, (unsigned long)addr) < 0) {
        vxh_fail_errno();
        return -1;
    }
    union vxh_smbus_data data;
    memset(&data, 0, sizeof data);
    if (size == VXH_SMBUS_WORD_DATA) data.word = (uint16_t)value;
    else data.byte = (uint8_t)value;
    if (size == VXH_SMBUS_I2C_BLOCK_DATA) {
        if (blen > VXH_SMBUS_BLOCK_MAX) blen = VXH_SMBUS_BLOCK_MAX;
        data.block[0] = (uint8_t)blen;
        if (!read) memcpy(data.block + 1, block, (size_t)blen);
    }
    struct vxh_smbus_ioctl io;
    // A quick or plain byte write sends its value as the command.
    vxh_smbus_fill(&io, &data, read ? VXH_SMBUS_READ : VXH_SMBUS_WRITE, size == VXH_SMBUS_BYTE && !read ? value : reg, (uint32_t)size);
    if (size == VXH_SMBUS_QUICK || (size == VXH_SMBUS_BYTE && !read)) io.data = NULL;
    if (ioctl((int)fd, VXH_I2C_SMBUS, &io) < 0) {
        vxh_fail_errno();
        return -1;
    }
    if (!read) return 0;
    if (size == VXH_SMBUS_WORD_DATA) return data.word;
    if (size == VXH_SMBUS_I2C_BLOCK_DATA) {
        int64_t n = data.block[0] < blen ? data.block[0] : blen;
        memcpy(block, data.block + 1, (size_t)n);
        return n;
    }
    return data.byte;
}

void vxh_i2c_close(int64_t fd) {
    if (fd >= 0) close((int)fd);
}

#else

static const char vxh_linux_only[] = "I2C needs Linux";

int64_t vxh_i2c_open(const char *path) {
    (void)path;
    vxh_fail(vxh_linux_only);
    return -1;
}

int64_t vxh_i2c_transfer(int64_t fd, int64_t addr, uint8_t *w, int64_t wlen, uint8_t *r, int64_t rlen) {
    (void)fd, (void)addr, (void)w, (void)wlen, (void)r, (void)rlen;
    vxh_fail(vxh_linux_only);
    return -1;
}

int64_t vxh_smbus(int64_t fd, int64_t addr, bool read, int64_t size, int64_t reg, int64_t value, uint8_t *block, int64_t blen) {
    (void)fd, (void)addr, (void)read, (void)size, (void)reg, (void)value, (void)block, (void)blen;
    vxh_fail(vxh_linux_only);
    return -1;
}

void vxh_i2c_close(int64_t fd) { (void)fd; }

#endif
