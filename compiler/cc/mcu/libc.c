// The parts of the C library the runtime uses on a microcontroller:
// memory from a fixed arena, strings, formatted output to the board's
// console, number parsing and the math functions of vex:math.

#include "vexmcu.h"

int errno;

struct vx_file {
    int fd;
};

static struct vx_file vx_files_std[3] = {{0}, {1}, {2}};
FILE *const stdin = &vx_files_std[0];
FILE *const stdout = &vx_files_std[1];
FILE *const stderr = &vx_files_std[2];

// --- Memory ---
//
// One arena holds everything. C allocations, task stacks and large
// objects grow up from its start, each block with a header; the
// collector's pages, aligned and without headers, grow down from its end.
// Freed blocks and pages go to one free list sorted by address, so a page
// the collector empties can hold a task's stack next, and the other way
// round.

static char vx_arena[VX_HEAP_SIZE] __attribute__((aligned(8)));
static char *vx_brk = vx_arena;                  // the end of the blocks
static char *vx_ptop = vx_arena + VX_HEAP_SIZE;  // the start of the pages
static size_t vx_in_use, vx_peak;                // bytes taken, now and at most

// A free run of memory, or the header of a block in use: its size with
// the header, a multiple of 8.
typedef struct vx_block {
    uint32_t size;
    uint32_t used;
    struct vx_block *next;   // in the free list, while free
} vx_block;

#define VX_HDR 8u
#define VX_MIN_BLOCK 16u

static vx_block *vx_free_list;

// Returns the bytes of the arena in use now.
int64_t vx_mcu_heap_used(void) { return (int64_t)vx_in_use; }

// Returns the most bytes of the arena in use at once.
int64_t vx_mcu_heap_peak(void) { return (int64_t)vx_peak; }

// Returns the size of the arena.
int64_t vx_mcu_heap_size(void) { return VX_HEAP_SIZE; }

void (*vx_mcu_on_full)(void);

static void vx_used(size_t add, size_t sub) {
    vx_in_use = vx_in_use + add - sub;
    if (vx_in_use > vx_peak) vx_peak = vx_in_use;
}

// Adds the [n] bytes at [p] to the free list, merging them with their
// neighbours, and gives back to the unused middle a run that borders it.
static void vx_release(char *p, size_t n) {
    vx_block *b = (vx_block *)p;
    b->size = (uint32_t)n;
    b->used = 0;
    vx_block **at = &vx_free_list, *prev = NULL;
    while (*at && *at < b) {
        prev = *at;
        at = &(*at)->next;
    }
    b->next = *at;
    *at = b;
    if (b->next && (char *)b + b->size == (char *)b->next) {
        b->size += b->next->size;
        b->next = b->next->next;
    }
    if (prev && (char *)prev + prev->size == (char *)b) {
        prev->size += b->size;
        prev->next = b->next;
        b = prev;
    }
    if ((char *)b + b->size == vx_brk || (char *)b == vx_ptop) {
        vx_block **q = &vx_free_list;
        while (*q != b) q = &(*q)->next;
        *q = b->next;
        if ((char *)b == vx_ptop) vx_ptop += b->size;
        else vx_brk = (char *)b;
    }
}

// Takes [n] bytes at [p], inside the free run at [*at], from the free
// list, keeping what is left on either side.
static void vx_carve(vx_block **at, char *p, size_t n) {
    vx_block *b = *at;
    char *start = (char *)b, *end = start + b->size;
    *at = b->next;
    if (p > start) vx_release(start, (size_t)(p - start));
    if (p + n < end) vx_release(p + n, (size_t)(end - (p + n)));
}

static void *vx_malloc(size_t n) {
    if (n > VX_HEAP_SIZE) return NULL;
    uint32_t need = (uint32_t)((n + 7) & ~(size_t)7) + VX_HDR;
    if (need < VX_MIN_BLOCK) need = VX_MIN_BLOCK;
    vx_block *b = NULL;
    for (vx_block **at = &vx_free_list; *at; at = &(*at)->next) {
        uint32_t size = (*at)->size;
        if (size < need) continue;
        b = *at;
        if (size - need < VX_MIN_BLOCK) {
            need = size;
            *at = b->next;
        } else {
            vx_carve(at, (char *)b, need);
        }
        break;
    }
    if (!b) {
        if ((size_t)(vx_ptop - vx_brk) < need) return NULL;
        b = (vx_block *)vx_brk;
        vx_brk += need;
    }
    b->size = need;
    b->used = 1;
    vx_used(need, 0);
    return (char *)b + VX_HDR;
}

// Collects garbage once when the arena is full, which may free pages.
void *malloc(size_t n) {
    void *p = vx_malloc(n);
    if (!p && vx_mcu_on_full) {
        vx_mcu_on_full();
        p = vx_malloc(n);
    }
    return p;
}

char *vx_mcu_pages(size_t n, size_t align) {
    for (vx_block **at = &vx_free_list; *at; at = &(*at)->next) {
        char *start = (char *)*at, *end = start + (*at)->size;
        uintptr_t p = ((uintptr_t)start + align - 1) & ~(uintptr_t)(align - 1);
        // What is left on either side must hold a free run, or nothing.
        while (p != (uintptr_t)start && p - (uintptr_t)start < VX_MIN_BLOCK) p += align;
        uintptr_t tail = (uintptr_t)end - (p + n);
        if (p + n > (uintptr_t)end || (tail != 0 && tail < VX_MIN_BLOCK)) continue;
        vx_carve(at, (char *)p, n);
        vx_used(n, 0);
        return (char *)p;
    }
    uintptr_t p = ((uintptr_t)vx_ptop - n) & ~(uintptr_t)(align - 1);
    if (n > (size_t)(vx_ptop - vx_arena) || p < (uintptr_t)vx_brk) return NULL;
    if ((char *)p + n < vx_ptop) vx_release((char *)p + n, (size_t)(vx_ptop - ((char *)p + n)));
    vx_ptop = (char *)p;
    vx_used(n, 0);
    return (char *)p;
}

void vx_mcu_pages_free(char *p, size_t n) {
    vx_used(0, n);
    vx_release(p, n);
}

void free(void *p) {
    if (!p) return;
    vx_block *b = (vx_block *)((char *)p - VX_HDR);
    vx_used(0, b->size);
    vx_release((char *)b, b->size);
}

void *calloc(size_t n, size_t size) {
    size_t total;
    if (__builtin_mul_overflow(n, size, &total)) return NULL;
    void *p = malloc(total);
    if (p) memset(p, 0, total);
    return p;
}

void *realloc(void *p, size_t n) {
    if (!p) return malloc(n);
    vx_block *b = (vx_block *)((char *)p - VX_HDR);
    size_t have = b->size - VX_HDR;
    if (n <= have) return p;
    uint32_t need = (uint32_t)((n + 7) & ~(size_t)7) + VX_HDR;
    if ((char *)b + b->size == vx_brk && (size_t)(vx_ptop - (char *)b) >= need) {
        vx_used(need, b->size);
        vx_brk = (char *)b + need;
        b->size = need;
        return p;
    }
    void *q = malloc(n);
    if (!q) return NULL;
    memcpy(q, p, have);
    free(p);
    return q;
}

// --- Stack ---

extern uint32_t __stack_limit[];

#define VX_STACK_CANARY 0x56584b43u

// Puts the canary at the bottom of the main stack. Called by the startup
// code.
void vx_mcu_stack_init(void) {
    __stack_limit[0] = VX_STACK_CANARY;
    vx_mcu_main_limit = vx_mcu_sp_limit = (uintptr_t)__stack_limit + VX_MCU_SP_ROOM;
}

bool vx_mcu_stack_ok(void) { return __stack_limit[0] == VX_STACK_CANARY; }

uintptr_t vx_mcu_sp_limit, vx_mcu_main_limit;
void (*vx_mcu_on_overflow)(void);

// Nothing guards the memory below a stack, so the compiler calls this at
// the start of each function (-finstrument-functions-after-inlining).
__attribute__((no_instrument_function)) void __cyg_profile_func_enter(void *fn, void *site) {
    (void)fn;
    (void)site;
    uintptr_t sp = (uintptr_t)__builtin_frame_address(0);
    if (sp < vx_mcu_sp_limit && vx_mcu_sp_limit) {
        vx_mcu_sp_limit = 0;
        if (vx_mcu_on_overflow) vx_mcu_on_overflow();
        static const char msg[] = "error: stack overflow\n";
        vx_board_write(2, msg, sizeof msg - 1);
        vx_board_exit(1);
    }
}

__attribute__((no_instrument_function)) void __cyg_profile_func_exit(void *fn, void *site) {
    (void)fn;
    (void)site;
}

// --- Strings ---
//
// The compiler would turn these loops into calls of themselves.

__attribute__((no_builtin)) void *memcpy(void *restrict dst, const void *restrict src, size_t n) {
    char *d = dst;
    const char *s = src;
    if ((((uintptr_t)d | (uintptr_t)s) & 3) == 0) {
        for (; n >= 4; n -= 4, d += 4, s += 4) *(uint32_t *)d = *(const uint32_t *)s;
    }
    while (n--) *d++ = *s++;
    return dst;
}

__attribute__((no_builtin)) void *memmove(void *dst, const void *src, size_t n) {
    char *d = dst;
    const char *s = src;
    if (d < s || d >= s + n) return memcpy(dst, src, n);
    while (n--) d[n] = s[n];
    return dst;
}

__attribute__((no_builtin)) void *memset(void *p, int c, size_t n) {
    unsigned char *d = p;
    if (((uintptr_t)d & 3) == 0) {
        uint32_t w = (unsigned char)c * 0x01010101u;
        for (; n >= 4; n -= 4, d += 4) *(uint32_t *)d = w;
    }
    while (n--) *d++ = (unsigned char)c;
    return p;
}

int memcmp(const void *a, const void *b, size_t n) {
    const unsigned char *x = a, *y = b;
    for (; n; n--, x++, y++) {
        if (*x != *y) return *x - *y;
    }
    return 0;
}

void *memchr(const void *p, int c, size_t n) {
    const unsigned char *s = p;
    for (; n; n--, s++) {
        if (*s == (unsigned char)c) return (void *)s;
    }
    return NULL;
}

__attribute__((no_builtin)) size_t strlen(const char *s) {
    const char *p = s;
    while (*p) p++;
    return (size_t)(p - s);
}

int strcmp(const char *a, const char *b) {
    while (*a && *a == *b) a++, b++;
    return (unsigned char)*a - (unsigned char)*b;
}

int strncmp(const char *a, const char *b, size_t n) {
    for (; n; n--, a++, b++) {
        if (*a != *b || !*a) return (unsigned char)*a - (unsigned char)*b;
    }
    return 0;
}

char *strchr(const char *s, int c) {
    for (;; s++) {
        if (*s == (char)c) return (char *)s;
        if (!*s) return NULL;
    }
}

char *strstr(const char *s, const char *sub) {
    size_t n = strlen(sub);
    for (; *s; s++) {
        if (strncmp(s, sub, n) == 0) return (char *)s;
    }
    return n == 0 ? (char *)s : NULL;
}

char *strpbrk(const char *s, const char *set) {
    for (; *s; s++) {
        if (strchr(set, *s)) return (char *)s;
    }
    return NULL;
}

char *strndup(const char *s, size_t n) {
    size_t len = 0;
    while (len < n && s[len]) len++;
    char *p = malloc(len + 1);
    if (!p) return NULL;
    memcpy(p, s, len);
    p[len] = 0;
    return p;
}

char *strerror(int err) {
    switch (err) {
    case ENOMEM: return "Out of memory";
    case EINVAL: return "Invalid argument";
    case ERANGE: return "Result out of range";
    case ENOSYS: return "Not available on this board";
    }
    return "Error";
}

int isdigit(int c) { return c >= '0' && c <= '9'; }
int isxdigit(int c) { return isdigit(c) || (c | 32) >= 'a' && (c | 32) <= 'f'; }
int isalpha(int c) { return (c | 32) >= 'a' && (c | 32) <= 'z'; }
int isalnum(int c) { return isalpha(c) || isdigit(c); }
int isspace(int c) { return c == ' ' || c >= '\t' && c <= '\r'; }

char *getenv(const char *name) {
    (void)name;
    return NULL;
}

// --- Sorting ---

static void vx_swap(char *a, char *b, size_t size) {
    while (size--) {
        char t = *a;
        *a++ = *b;
        *b++ = t;
    }
}

// A heap sort: no recursion and no extra memory.
void qsort(void *base, size_t n, size_t size, int (*cmp)(const void *, const void *)) {
    char *a = base;
    for (size_t start = n / 2; n > 1;) {
        size_t end = n;
        if (start > 0) {
            start--;
        } else {
            n--;
            end = n;
            vx_swap(a, a + n * size, size);
        }
        for (size_t root = start;;) {
            size_t child = 2 * root + 1;
            if (child >= end) break;
            if (child + 1 < end && cmp(a + child * size, a + (child + 1) * size) < 0) child++;
            if (cmp(a + root * size, a + child * size) >= 0) break;
            vx_swap(a + root * size, a + child * size, size);
            root = child;
        }
    }
}

void *bsearch(const void *key, const void *base, size_t n, size_t size, int (*cmp)(const void *, const void *)) {
    const char *a = base;
    while (n > 0) {
        const char *mid = a + (n / 2) * size;
        int c = cmp(key, mid);
        if (c == 0) return (void *)mid;
        if (c > 0) {
            a = mid + size;
            n -= n / 2 + 1;
        } else {
            n /= 2;
        }
    }
    return NULL;
}

// --- Exact decimal digits ---
//
// Doubles are printed and read exactly, as the runtime shows the shortest
// text that reads back as the same value. A value is the fraction R / D of
// two big integers, whose decimal digits come out one at a time.

#define VX_LIMBS 36

typedef struct {
    int n;
    uint32_t w[VX_LIMBS];
} vx_big;

static void vx_big_set(vx_big *b, uint64_t v) {
    b->n = 0;
    while (v) {
        b->w[b->n++] = (uint32_t)v;
        v >>= 32;
    }
}

static void vx_big_shl(vx_big *b, int bits) {
    int words = bits / 32, rest = bits % 32;
    if (b->n == 0) return;
    uint32_t carry = 0;
    if (rest) {
        for (int i = 0; i < b->n; i++) {
            uint32_t w = b->w[i];
            b->w[i] = w << rest | carry;
            carry = w >> (32 - rest);
        }
        if (carry) b->w[b->n++] = carry;
    }
    if (words) {
        for (int i = b->n - 1; i >= 0; i--) b->w[i + words] = b->w[i];
        for (int i = 0; i < words; i++) b->w[i] = 0;
        b->n += words;
    }
}

static void vx_big_mul_small(vx_big *b, uint32_t m) {
    uint64_t carry = 0;
    for (int i = 0; i < b->n; i++) {
        uint64_t t = (uint64_t)b->w[i] * m + carry;
        b->w[i] = (uint32_t)t;
        carry = t >> 32;
    }
    if (carry) b->w[b->n++] = (uint32_t)carry;
}

static int vx_big_cmp(const vx_big *a, const vx_big *b) {
    if (a->n != b->n) return a->n < b->n ? -1 : 1;
    for (int i = a->n - 1; i >= 0; i--) {
        if (a->w[i] != b->w[i]) return a->w[i] < b->w[i] ? -1 : 1;
    }
    return 0;
}

static void vx_big_sub(vx_big *a, const vx_big *b) {
    int64_t borrow = 0;
    for (int i = 0; i < a->n; i++) {
        int64_t t = (int64_t)a->w[i] - (i < b->n ? b->w[i] : 0) - borrow;
        borrow = t < 0;
        a->w[i] = (uint32_t)(t + (borrow << 32));
    }
    while (a->n > 0 && a->w[a->n - 1] == 0) a->n--;
}

// Sets [r] / [d] to m * 2^e and scales it to between 1 and 10, returning
// the power of ten taken out.
static int vx_frac(vx_big *r, vx_big *d, uint64_t m, int e) {
    vx_big_set(r, m);
    vx_big_set(d, 1);
    if (e >= 0) vx_big_shl(r, e);
    else vx_big_shl(d, -e);
    int k = 0;
    vx_big t = *d;
    vx_big_mul_small(&t, 10);
    while (vx_big_cmp(r, &t) >= 0) {
        vx_big_mul_small(d, 10);
        vx_big_mul_small(&t, 10);
        k++;
    }
    while (vx_big_cmp(r, d) < 0) {
        vx_big_mul_small(r, 10);
        k--;
    }
    return k;
}

// Returns the next decimal digit of [r] / [d], leaving the rest in [r].
static int vx_digit(vx_big *r, const vx_big *d) {
    int digit = 0;
    while (vx_big_cmp(r, d) >= 0) {
        vx_big_sub(r, d);
        digit++;
    }
    vx_big_mul_small(r, 10);
    return digit;
}

// Splits finite [v] > 0 into m * 2^e with m an integer.
static void vx_split(double v, uint64_t *m, int *e) {
    union { double d; uint64_t u; } x = {v};
    int be = (int)(x.u >> 52 & 0x7ff);
    *m = x.u & ((UINT64_C(1) << 52) - 1);
    if (be == 0) {
        *e = -1074;
    } else {
        *m |= UINT64_C(1) << 52;
        *e = be - 1075;
    }
}

// Writes the first [n] significant digits of finite [v] > 0 into [out],
// rounded half to even, and returns its decimal exponent. With [n] of 0
// the value is rounded to a single unit of the place above its first
// digit: [out] gets "1" or nothing.
static int vx_digits(double v, int n, char *out, int *len) {
    uint64_t m;
    int e;
    vx_split(v, &m, &e);
    vx_big r, d;
    int k = vx_frac(&r, &d, m, e);
    *len = 0;
    if (n < 0) return k;
    for (int i = 0; i < n; i++) out[i] = (char)('0' + vx_digit(&r, &d));
    // [r] is now ten times what is left; compare it with five units, or
    // with no digits, [r] / [d] with 5.
    vx_big_mul_small(&d, 5);
    int c = vx_big_cmp(&r, &d);
    if (n == 0) {
        if (c <= 0) return k;
        out[0] = '1';
        *len = 1;
        return k + 1;
    }
    if (c > 0 || (c == 0 && (out[n - 1] - '0') % 2 == 1)) {
        int i = n - 1;
        while (i >= 0 && out[i] == '9') out[i--] = '0';
        if (i < 0) {
            out[0] = '1';
            k++;
        } else {
            out[i]++;
        }
    }
    *len = n;
    return k;
}

// Returns the power of ten of the first digit of finite [v] > 0.
__attribute__((noinline))
static int vx_exp10(double v) {
    uint64_t m;
    int e;
    vx_split(v, &m, &e);
    vx_big r, d;
    return vx_frac(&r, &d, m, e);
}

// --- Formatted output ---

typedef struct {
    char *buf;
    size_t cap, len;
    FILE *f;
} vx_out;

static void vx_put(vx_out *o, const char *p, size_t n) {
    if (o->f) {
        fwrite(p, 1, n, o->f);
    } else {
        for (size_t i = 0; i < n; i++) {
            if (o->len + i + 1 < o->cap) o->buf[o->len + i] = p[i];
        }
    }
    o->len += n;
}

static void vx_pad(vx_out *o, char c, int n) {
    for (; n > 0; n--) vx_put(o, &c, 1);
}

// Writes [body] of [n] bytes after [prefix], padded to [width] on the
// left with spaces or zeros, or on the right.
static void vx_field(vx_out *o, const char *prefix, const char *body, int n, int width, bool left, bool zero) {
    int plen = (int)strlen(prefix), fill = width - plen - n;
    if (!left && !zero) vx_pad(o, ' ', fill);
    vx_put(o, prefix, (size_t)plen);
    if (!left && zero) vx_pad(o, '0', fill);
    vx_put(o, body, (size_t)n);
    if (left) vx_pad(o, ' ', fill);
}

// The most digits written before the point and after it, which keeps
// formatting within a task's stack; digits past them are written as 0.
#define VX_MAX_DIGITS 40
#define VX_MAX_PREC 40

// Formats finite [v] >= 0 as %e, %f or %g would, with [prec] digits and
// [alt] for '#', into [buf]. Returns its length.
static int vx_fmt_float(char *buf, double v, char conv, int prec, bool alt) {
    char dig[VX_MAX_DIGITS + VX_MAX_PREC + 8];
    int n = 0, k = 0, len = 0;
    bool upper = conv == 'E' || conv == 'G', strip = false;
    conv |= 32;
    if (conv == 'g') {
        // The style follows the exponent after rounding to [p] digits.
        int p = prec == 0 ? 1 : prec;
        int x = v != 0 ? vx_digits(v, p, dig, &len) : 0;
        if (p > x && x >= -4) {
            conv = 'f';
            prec = p - 1 - x;
        } else {
            conv = 'e';
            prec = p - 1;
        }
        strip = !alt;
    }
    if (conv == 'e') {
        if (v == 0) {
            memset(dig, '0', (size_t)prec + 1);
            len = prec + 1;
        } else {
            k = vx_digits(v, prec + 1, dig, &len);
        }
        buf[n++] = dig[0];
        if (prec > 0 || alt) buf[n++] = '.';
        for (int i = 1; i <= prec; i++) buf[n++] = dig[i];
    } else {
        if (v != 0) {
            int want = vx_exp10(v) + 1 + prec;
            if (want > (int)sizeof dig - 1) want = (int)sizeof dig - 1;
            k = vx_digits(v, want, dig, &len);
        }
        // dig[i] is worth 10^(k - i).
        if (len == 0 || k < 0) {
            buf[n++] = '0';
        } else {
            for (int i = 0; i <= k; i++) buf[n++] = i < len ? dig[i] : '0';
        }
        if (prec > 0 || alt) buf[n++] = '.';
        for (int j = 1; j <= prec; j++) {
            int i = k + j;
            buf[n++] = len > 0 && i >= 0 && i < len ? dig[i] : '0';
        }
    }
    // Trailing zeros go for %g, and the point if nothing follows it.
    if (strip && memchr(buf, '.', (size_t)n)) {
        while (buf[n - 1] == '0') n--;
        if (buf[n - 1] == '.') n--;
    }
    if (conv == 'e') {
        buf[n++] = upper ? 'E' : 'e';
        buf[n++] = k < 0 ? '-' : '+';
        int ak = k < 0 ? -k : k;
        if (ak >= 100) buf[n++] = (char)('0' + ak / 100);
        buf[n++] = (char)('0' + ak / 10 % 10);
        buf[n++] = (char)('0' + ak % 10);
    }
    buf[n] = 0;
    return n;
}

// Writes [v] as a %e, %f or %g conversion. It has a function of its own,
// so formatting other values doesn't take its stack.
__attribute__((noinline))
static void vx_put_float(vx_out *o, double v, char conv, int width, int prec, bool left, bool zero, bool plus, bool space, bool alt) {
    bool neg = signbit(v);
    if (neg) v = -v;
    const char *prefix = neg ? "-" : plus ? "+" : space ? " " : "";
    if (isnan(v) || isinf(v)) {
        const char *t = isnan(v) ? "nan" : "inf";
        if (conv >= 'A' && conv <= 'Z') t = isnan(v) ? "NAN" : "INF";
        vx_field(o, prefix, t, 3, width, left, false);
        return;
    }
    if (prec < 0) prec = 6;
    if (prec > VX_MAX_PREC) prec = VX_MAX_PREC;
    // %f of a large value writes all of its digits before the point.
    int e2;
    frexp(v, &e2);
    char buf[(e2 > 0 ? e2 * 30103 / 100000 + 2 : 1) + VX_MAX_PREC + 16];
    int n = vx_fmt_float(buf, v, conv == 'F' ? 'f' : conv, prec, alt);
    vx_field(o, prefix, buf, n, width, left, zero);
}

static int vx_format(vx_out *o, const char *fmt, va_list ap) {
    for (const char *p = fmt; *p; p++) {
        if (*p != '%') {
            const char *q = p;
            while (*q && *q != '%') q++;
            vx_put(o, p, (size_t)(q - p));
            p = q - 1;
            continue;
        }
        p++;
        bool left = false, zero = false, plus = false, space = false, alt = false;
        for (;; p++) {
            if (*p == '-') left = true;
            else if (*p == '0') zero = true;
            else if (*p == '+') plus = true;
            else if (*p == ' ') space = true;
            else if (*p == '#') alt = true;
            else break;
        }
        int width = 0, prec = -1;
        if (*p == '*') {
            width = va_arg(ap, int);
            if (width < 0) {
                left = true;
                width = -width;
            }
            p++;
        } else {
            while (isdigit(*p)) width = width * 10 + (*p++ - '0');
        }
        if (*p == '.') {
            p++;
            prec = 0;
            if (*p == '*') {
                prec = va_arg(ap, int);
                p++;
            } else {
                while (isdigit(*p)) prec = prec * 10 + (*p++ - '0');
            }
        }
        int size = 0;   // 1 long, 2 long long, -1 short, -2 char, 3 size_t
        for (;; p++) {
            if (*p == 'l') size++;
            else if (*p == 'h') size--;
            else if (*p == 'z' || *p == 't') size = 3;
            else if (*p == 'j') size = 2;
            else break;
        }
        char conv = *p, num[40];
        const char *prefix = "";
        switch (conv) {
        case '%':
            vx_put(o, "%", 1);
            break;
        case 'c': {
            char c = (char)va_arg(ap, int);
            vx_field(o, "", &c, 1, width, left, false);
            break;
        }
        case 's': {
            const char *s = va_arg(ap, const char *);
            if (!s) s = "(null)";
            int n = 0;
            while ((prec < 0 || n < prec) && s[n]) n++;
            vx_field(o, "", s, n, width, left, false);
            break;
        }
        case 'd': case 'i': case 'u': case 'x': case 'X': case 'o': case 'p': {
            uint64_t u;
            bool neg = false;
            if (conv == 'p') {
                u = (uintptr_t)va_arg(ap, void *);
                prefix = "0x";
            } else if (conv == 'd' || conv == 'i') {
                int64_t v = size >= 2 ? va_arg(ap, long long) : size == 1 ? va_arg(ap, long) : size == 3 ? (int64_t)va_arg(ap, ssize_t) : va_arg(ap, int);
                if (size == -1) v = (short)v;
                if (size == -2) v = (signed char)v;
                neg = v < 0;
                u = neg ? -(uint64_t)v : (uint64_t)v;
                prefix = neg ? "-" : plus ? "+" : space ? " " : "";
            } else {
                u = size >= 2 ? va_arg(ap, unsigned long long) : size == 1 ? va_arg(ap, unsigned long) : size == 3 ? va_arg(ap, size_t) : va_arg(ap, unsigned);
                if (size == -1) u = (unsigned short)u;
                if (size == -2) u = (unsigned char)u;
                if (alt && u && conv == 'x') prefix = "0x";
                if (alt && u && conv == 'X') prefix = "0X";
            }
            unsigned base = conv == 'o' ? 8 : conv == 'x' || conv == 'X' || conv == 'p' ? 16 : 10;
            const char *digits = conv == 'X' ? "0123456789ABCDEF" : "0123456789abcdef";
            int n = 0;
            char *end = num + sizeof num;
            do {
                *--end = digits[u % base];
                u /= base;
                n++;
            } while (u);
            if (prec == 0 && n == 1 && *end == '0') n = 0;
            while (n < prec) {
                *--end = '0';
                n++;
            }
            vx_field(o, prefix, end, n, width, left, zero && prec < 0);
            break;
        }
        case 'e': case 'E': case 'f': case 'F': case 'g': case 'G':
            vx_put_float(o, va_arg(ap, double), conv, width, prec, left, zero, plus, space, alt);
            break;
        default:
            vx_put(o, p - 1, 2);
            if (!*p) return (int)o->len;
        }
    }
    return (int)o->len;
}

int vsnprintf(char *buf, size_t n, const char *fmt, va_list ap) {
    vx_out o = {buf, n, 0, NULL};
    int len = vx_format(&o, fmt, ap);
    if (n > 0) buf[o.len < n ? o.len : n - 1] = 0;
    return len;
}

int snprintf(char *buf, size_t n, const char *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    int len = vsnprintf(buf, n, fmt, ap);
    va_end(ap);
    return len;
}

int vfprintf(FILE *f, const char *fmt, va_list ap) {
    vx_out o = {NULL, 0, 0, f};
    return vx_format(&o, fmt, ap);
}

int fprintf(FILE *f, const char *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    int len = vfprintf(f, fmt, ap);
    va_end(ap);
    return len;
}

int printf(const char *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    int len = vfprintf(stdout, fmt, ap);
    va_end(ap);
    return len;
}

// Writes go straight to the console, which keeps output in order and
// leaves nothing to flush.
size_t fwrite(const void *p, size_t size, size_t n, FILE *f) {
    if (f->fd == 1 || f->fd == 2) vx_board_write(f->fd, p, size * n);
    return n;
}

int fputs(const char *s, FILE *f) {
    fwrite(s, 1, strlen(s), f);
    return 0;
}

int fputc(int c, FILE *f) {
    char ch = (char)c;
    fwrite(&ch, 1, 1, f);
    return c;
}

int fflush(FILE *f) {
    (void)f;
    return 0;
}

int ferror(FILE *f) {
    (void)f;
    return 0;
}

void perror(const char *s) {
    fprintf(stderr, "%s: %s\n", s, strerror(errno));
}

ssize_t write(int fd, const void *p, size_t n) {
    if (fd != 1 && fd != 2) {
        errno = EINVAL;
        return -1;
    }
    vx_board_write(fd, p, n);
    return (ssize_t)n;
}

// --- Parsing numbers ---

unsigned long long strtoull(const char *s, char **end, int base) {
    const char *p = s;
    while (isspace(*p)) p++;
    bool neg = *p == '-';
    if (*p == '-' || *p == '+') p++;
    if ((base == 0 || base == 16) && p[0] == '0' && (p[1] | 32) == 'x' && isxdigit(p[2])) {
        p += 2;
        base = 16;
    } else if (base == 0) {
        base = *p == '0' ? 8 : 10;
    }
    unsigned long long v = 0;
    bool any = false, over = false;
    for (;; p++) {
        int d = isdigit(*p) ? *p - '0' : isalpha(*p) ? (*p | 32) - 'a' + 10 : 99;
        if (d >= base) break;
        any = true;
        if (v > (ULLONG_MAX - (unsigned)d) / (unsigned)base) over = true;
        v = v * (unsigned)base + (unsigned)d;
    }
    if (end) *end = (char *)(any ? p : s);
    if (over) {
        errno = ERANGE;
        return ULLONG_MAX;
    }
    return neg ? -v : v;
}

long long strtoll(const char *s, char **end, int base) {
    const char *p = s;
    while (isspace(*p)) p++;
    bool neg = *p == '-';
    unsigned long long u = strtoull(neg || *p == '+' ? p + 1 : p, end, base);
    if (end && *end == p + (neg || *p == '+')) *end = (char *)s;
    if (!neg && u > (unsigned long long)LLONG_MAX) {
        errno = ERANGE;
        return LLONG_MAX;
    }
    if (neg && u > (unsigned long long)LLONG_MAX + 1) {
        errno = ERANGE;
        return LLONG_MIN;
    }
    return neg ? (long long)-u : (long long)u;
}

unsigned long strtoul(const char *s, char **end, int base) { return (unsigned long)strtoull(s, end, base); }
int atoi(const char *s) { return (int)strtoll(s, NULL, 10); }
long long atoll(const char *s) { return strtoll(s, NULL, 10); }

static double vx_pow10(int e) {
    double r = 1, b = 10;
    for (int n = e < 0 ? -e : e; n; n >>= 1, b *= b) {
        if (n & 1) r *= b;
    }
    return e < 0 ? 1 / r : r;
}

// Compares the decimal number of [n] digits [sig], whose first digit is
// worth 10^[k], with the value midway between finite [x] >= 0 and the next
// double up.
static int vx_cmp_mid(const char *sig, int n, int k, double x) {
    uint64_t m;
    int e;
    if (x == 0) {
        m = 0;
        e = -1074;
    } else {
        vx_split(x, &m, &e);
    }
    vx_big r, d;
    int hk = vx_frac(&r, &d, 2 * m + 1, e - 1);
    if (k != hk) return k < hk ? -1 : 1;
    for (int i = 0;; i++) {
        bool rest = r.n > 0;
        if (i >= n) return rest ? -1 : 0;
        if (!rest) {
            for (; i < n; i++) {
                if (sig[i] != '0') return 1;
            }
            return 0;
        }
        int digit = vx_digit(&r, &d);
        if (sig[i] - '0' != digit) return sig[i] - '0' < digit ? -1 : 1;
    }
}

static bool vx_odd(double x) {
    union { double d; uint64_t u; } v = {x};
    return v.u & 1;
}

static double vx_next(double x, bool up) {
    union { double d; uint64_t u; } v = {x};
    if (up) v.u++;
    else if (v.u > 0) v.u--;
    return v.d;
}

double strtod(const char *s, char **end) {
    const char *p = s;
    while (isspace(*p)) p++;
    bool neg = *p == '-';
    if (*p == '-' || *p == '+') p++;
    if (strncmp(p, "inf", 3) == 0 || strncmp(p, "INF", 3) == 0) {
        if (end) *end = (char *)(p + (strncmp(p, "infinity", 8) == 0 ? 8 : 3));
        return neg ? -HUGE_VAL : HUGE_VAL;
    }
    if (strncmp(p, "nan", 3) == 0 || strncmp(p, "NAN", 3) == 0) {
        if (end) *end = (char *)(p + 3);
        return NAN;
    }
    // The significant digits, without leading zeros, and the power of ten
    // of the first one.
    char sig[200];
    int n = 0, k = -1;
    bool any = false, point = false;
    for (;; p++) {
        if (*p == '.' && !point) {
            point = true;
            continue;
        }
        if (!isdigit(*p)) break;
        any = true;
        if (n == 0 && *p == '0') {
            if (point) k--;
            continue;
        }
        if (n < (int)sizeof sig) sig[n++] = *p;
        if (!point) k++;
    }
    if (!any) {
        if (end) *end = (char *)s;
        return 0;
    }
    if ((*p | 32) == 'e') {
        const char *q = p + 1;
        bool eneg = *q == '-';
        if (*q == '-' || *q == '+') q++;
        if (isdigit(*q)) {
            int x = 0;
            for (; isdigit(*q); q++) {
                if (x < 100000) x = x * 10 + (*q - '0');
            }
            k += eneg ? -x : x;
            p = q;
        }
    }
    if (end) *end = (char *)p;
    while (n > 0 && sig[n - 1] == '0') n--;
    if (n == 0) return neg ? -0.0 : 0.0;
    if (k > 309) {
        errno = ERANGE;
        return neg ? -HUGE_VAL : HUGE_VAL;
    }
    if (k < -325) {
        errno = ERANGE;
        return neg ? -0.0 : 0.0;
    }
    // An estimate from the first 18 digits, then corrected against the
    // exact midpoints of its neighbours.
    uint64_t mant = 0;
    int used = n < 18 ? n : 18;
    for (int i = 0; i < used; i++) mant = mant * 10 + (uint64_t)(sig[i] - '0');
    int scale = k - used + 1;
    double x;
    if (used <= 15 && scale >= -22 && scale <= 22) {
        x = scale < 0 ? (double)mant / vx_pow10(-scale) : (double)mant * vx_pow10(scale);
        if (n == used) return neg ? -x : x;
    } else {
        x = (double)mant * vx_pow10(scale / 2) * vx_pow10(scale - scale / 2);
    }
    if (isinf(x)) x = DBL_MAX;
    // A value midway between two doubles goes to the even one.
    for (int i = 0; i < 4; i++) {
        int c = vx_cmp_mid(sig, n, k, x);
        if (c > 0 || (c == 0 && vx_odd(x))) {
            x = vx_next(x, true);
            if (isinf(x)) break;
            continue;
        }
        if (x > 0) {
            double below = vx_next(x, false);
            c = vx_cmp_mid(sig, n, k, below);
            if (c < 0 || (c == 0 && !vx_odd(below))) {
                x = below;
                continue;
            }
        }
        break;
    }
    if (isinf(x) || x == 0) errno = ERANGE;
    return neg ? -x : x;
}

// --- Exiting ---

static void (*vx_at_exit[8])(void);
static int vx_at_exit_len;

int atexit(void (*fn)(void)) {
    if (vx_at_exit_len == 8) return -1;
    vx_at_exit[vx_at_exit_len++] = fn;
    return 0;
}

void exit(int code) {
    while (vx_at_exit_len > 0) vx_at_exit[--vx_at_exit_len]();
    vx_board_exit(code);
}

void _exit(int code) { vx_board_exit(code); }
void _Exit(int code) { vx_board_exit(code); }

void abort(void) {
    fputs("error: the program aborted\n", stderr);
    vx_board_exit(134);
}

// --- Time ---

int clock_gettime(clockid_t clock, struct timespec *ts) {
    (void)clock;
    uint64_t us = vx_board_micros();
    ts->tv_sec = (time_t)(us / 1000000);
    ts->tv_nsec = (long)(us % 1000000) * 1000;
    return 0;
}

// The board has no calendar clock, so the time counts from its start.
time_t time(time_t *t) {
    time_t now = (time_t)(vx_board_micros() / 1000000);
    if (t) *t = now;
    return now;
}

int nanosleep(const struct timespec *req, struct timespec *rem) {
    (void)rem;
    uint64_t until = vx_board_micros() + (uint64_t)req->tv_sec * 1000000 + (uint64_t)req->tv_nsec / 1000;
    while (vx_board_micros() < until) vx_board_wait(until);
    return 0;
}

// --- Atomics ---
//
// ARMv6-M has no exclusive loads and stores, so the compiler calls these
// for atomic read-modify-write; with one core, masking interrupts makes
// them atomic.

static inline uint32_t vx_irq_off(void) {
    uint32_t primask;
    __asm__ volatile("mrs %0, primask\n cpsid i" : "=r"(primask) : : "memory");
    return primask;
}

static inline void vx_irq_restore(uint32_t primask) {
    __asm__ volatile("msr primask, %0" : : "r"(primask) : "memory");
}

#define VX_ATOMIC(n, T) \
    T __atomic_load_##n(const volatile void *p, int order) { \
        (void)order; uint32_t s = vx_irq_off(); T v = *(const volatile T *)p; vx_irq_restore(s); return v; \
    } \
    void __atomic_store_##n(volatile void *p, T v, int order) { \
        (void)order; uint32_t s = vx_irq_off(); *(volatile T *)p = v; vx_irq_restore(s); \
    } \
    T __atomic_exchange_##n(volatile void *p, T v, int order) { \
        (void)order; uint32_t s = vx_irq_off(); T old = *(volatile T *)p; *(volatile T *)p = v; vx_irq_restore(s); return old; \
    } \
    bool __atomic_compare_exchange_##n(volatile void *p, void *expected, T desired, bool weak, int ok, int fail) { \
        (void)weak; (void)ok; (void)fail; uint32_t s = vx_irq_off(); T old = *(volatile T *)p; bool same = old == *(T *)expected; \
        if (same) *(volatile T *)p = desired; else *(T *)expected = old; vx_irq_restore(s); return same; \
    } \
    T __atomic_fetch_add_##n(volatile void *p, T v, int order) { \
        (void)order; uint32_t s = vx_irq_off(); T old = *(volatile T *)p; *(volatile T *)p = old + v; vx_irq_restore(s); return old; \
    } \
    T __atomic_fetch_sub_##n(volatile void *p, T v, int order) { \
        (void)order; uint32_t s = vx_irq_off(); T old = *(volatile T *)p; *(volatile T *)p = old - v; vx_irq_restore(s); return old; \
    } \
    T __atomic_fetch_or_##n(volatile void *p, T v, int order) { \
        (void)order; uint32_t s = vx_irq_off(); T old = *(volatile T *)p; *(volatile T *)p = old | v; vx_irq_restore(s); return old; \
    } \
    T __atomic_fetch_and_##n(volatile void *p, T v, int order) { \
        (void)order; uint32_t s = vx_irq_off(); T old = *(volatile T *)p; *(volatile T *)p = old & v; vx_irq_restore(s); return old; \
    }

VX_ATOMIC(1, uint8_t)
VX_ATOMIC(2, uint16_t)
VX_ATOMIC(4, uint32_t)
VX_ATOMIC(8, uint64_t)

// --- Math ---
//
// Small implementations of the functions of vex:math, accurate to a few
// units in the last place rather than correctly rounded.

#define VX_PI 3.14159265358979323846
#define VX_LN2 0.69314718055994530942

double fabs(double x) { return __builtin_fabs(x); }
double copysign(double x, double y) { return __builtin_copysign(x, y); }

double trunc(double x) {
    if (!isfinite(x) || fabs(x) >= 4503599627370496.0) return x;
    double t = (double)(int64_t)x;
    return t == 0 ? copysign(0, x) : t;
}

double floor(double x) {
    double t = trunc(x);
    return t > x ? t - 1 : t;
}

double ceil(double x) {
    double t = trunc(x);
    return t < x ? t + 1 : t;
}

double round(double x) {
    double t = trunc(x);
    if (fabs(x - t) >= 0.5) t += x > 0 ? 1 : -1;
    return t;
}

double fmod(double x, double y) {
    if (y == 0 || !isfinite(x) || isnan(y)) return NAN;
    if (isinf(y) || fabs(x) < fabs(y)) return x;
    double ay = fabs(y), r = fabs(x);
    while (r >= ay) {
        double d = ay;
        while (d * 2 <= r && isfinite(d * 2)) d *= 2;
        r -= d;
    }
    return copysign(r, x);
}

double frexp(double x, int *e) {
    *e = 0;
    if (x == 0 || !isfinite(x)) return x;
    union { double d; uint64_t u; } v = {x};
    int be = (int)(v.u >> 52 & 0x7ff);
    if (be == 0) {
        v.d *= 18014398509481984.0;   // 2^54
        be = (int)(v.u >> 52 & 0x7ff) - 54;
    }
    *e = be - 1022;
    v.u = (v.u & ~(UINT64_C(0x7ff) << 52)) | (UINT64_C(1022) << 52);
    return v.d;
}

double ldexp(double x, int e) {
    while (e > 1000) {
        x *= 0x1p1000;
        e -= 1000;
    }
    while (e < -1000) {
        x *= 0x1p-1000;
        e += 1000;
    }
    union { double d; uint64_t u; } s = {.u = (uint64_t)(e + 1023) << 52};
    return x * s.d;
}

double modf(double x, double *ip) {
    *ip = trunc(x);
    return isinf(x) ? copysign(0, x) : x - *ip;
}

double sqrt(double x) {
    if (x < 0) return NAN;
    if (x == 0 || !isfinite(x)) return x;
    int e;
    double m = frexp(x, &e);
    if (e & 1) {
        m *= 2;
        e--;
    }
    double y = ldexp(0.5 + 0.5 * m, e / 2);
    for (int i = 0; i < 6; i++) y = 0.5 * (y + x / y);
    return y;
}

double cbrt(double x) {
    if (x == 0 || !isfinite(x)) return x;
    double a = fabs(x);
    int e;
    frexp(a, &e);
    double y = ldexp(1, e / 3);
    for (int i = 0; i < 60; i++) {
        double next = y - (y * y * y - a) / (3 * y * y);
        if (next == y) break;
        y = next;
    }
    return copysign(y, x);
}

double exp(double x) {
    if (isnan(x)) return x;
    if (x > 709.8) return HUGE_VAL;
    if (x < -745.2) return 0;
    // x = k ln2 + r with |r| <= ln2 / 2.
    double k = round(x / VX_LN2);
    double r = x - k * 0.693145751953125 - k * 1.42860682030941723212e-06;
    double term = 1, sum = 1;
    for (int i = 1; i < 20; i++) {
        term *= r / i;
        sum += term;
    }
    return ldexp(sum, (int)k);
}

double log(double x) {
    if (isnan(x) || x < 0) return NAN;
    if (x == 0) return -HUGE_VAL;
    if (isinf(x)) return x;
    int e;
    double m = frexp(x, &e);   // [0.5, 1)
    if (m < 0.70710678118654752440) {
        m *= 2;
        e--;
    }
    // log(m) = 2 atanh(s), s = (m - 1) / (m + 1).
    double s = (m - 1) / (m + 1), s2 = s * s, term = s, sum = 0;
    for (int i = 1; i < 40; i += 2) {
        sum += term / i;
        term *= s2;
    }
    return 2 * sum + e * VX_LN2;
}

double log2(double x) { return log(x) / VX_LN2; }
double log10(double x) { return log(x) / 2.30258509299404568402; }

double pow(double x, double y) {
    if (y == 0) return 1;
    if (isnan(x) || isnan(y)) return NAN;
    if (y == trunc(y) && fabs(y) < 1e9) {
        double r = 1, b = x;
        for (int64_t n = (int64_t)fabs(y); n; n >>= 1, b *= b) {
            if (n & 1) r *= b;
        }
        return y < 0 ? 1 / r : r;
    }
    if (x < 0) return NAN;
    if (x == 0) return y > 0 ? 0 : HUGE_VAL;
    return exp(y * log(x));
}

// Reduces [x] to r in [-pi/4, pi/4] and returns the quadrant.
static int vx_reduce(double x, double *r) {
    double k = round(x / (VX_PI / 2));
    *r = x - k * 1.5707963267341256 - k * 6.077100506506192e-11;
    return (int)((int64_t)k & 3);
}

static double vx_sin_poly(double r) {
    double r2 = r * r, term = r, sum = r;
    for (int i = 1; i < 12; i++) {
        term *= -r2 / ((2 * i) * (2 * i + 1));
        sum += term;
    }
    return sum;
}

static double vx_cos_poly(double r) {
    double r2 = r * r, term = 1, sum = 1;
    for (int i = 1; i < 12; i++) {
        term *= -r2 / ((2 * i - 1) * (2 * i));
        sum += term;
    }
    return sum;
}

double sin(double x) {
    if (!isfinite(x)) return NAN;
    double r;
    switch (vx_reduce(x, &r)) {
    case 0: return vx_sin_poly(r);
    case 1: return vx_cos_poly(r);
    case 2: return -vx_sin_poly(r);
    }
    return -vx_cos_poly(r);
}

double cos(double x) {
    if (!isfinite(x)) return NAN;
    double r;
    switch (vx_reduce(x, &r)) {
    case 0: return vx_cos_poly(r);
    case 1: return -vx_sin_poly(r);
    case 2: return -vx_cos_poly(r);
    }
    return vx_sin_poly(r);
}

double tan(double x) { return sin(x) / cos(x); }

double atan(double x) {
    if (isnan(x)) return x;
    if (fabs(x) > 1) return copysign(VX_PI / 2, x) - atan(1 / x);
    // Halving the angle twice keeps the series short.
    double a = x / (1 + sqrt(1 + x * x));
    a = a / (1 + sqrt(1 + a * a));
    double a2 = a * a, term = a, sum = 0;
    for (int i = 1; i < 40; i += 2) {
        sum += term / i;
        term *= -a2;
    }
    return 4 * sum;
}

double atan2(double y, double x) {
    if (isnan(x) || isnan(y)) return NAN;
    if (x > 0) return atan(y / x);
    if (x < 0) return y >= 0 && !signbit(y) ? atan(y / x) + VX_PI : atan(y / x) - VX_PI;
    if (y == 0) return signbit(x) ? copysign(VX_PI, y) : y;
    return copysign(VX_PI / 2, y);
}

double asin(double x) {
    if (fabs(x) > 1) return NAN;
    return atan2(x, sqrt(1 - x * x));
}

double acos(double x) {
    if (fabs(x) > 1) return NAN;
    return atan2(sqrt(1 - x * x), x);
}

double hypot(double x, double y) {
    x = fabs(x);
    y = fabs(y);
    if (isinf(x) || isinf(y)) return HUGE_VAL;
    double m = x > y ? x : y;
    if (m == 0) return 0;
    x /= m;
    y /= m;
    return m * sqrt(x * x + y * y);
}
