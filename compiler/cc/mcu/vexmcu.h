// The C library of a microcontroller build, included before the runtime.
//
// There is no operating system: the runtime gets the pieces of the C
// library it needs from libc.c and the board's file, and every other
// system call it can make is declared here but defined nowhere, so a
// program that uses one fails to link, and vex names the feature.

#ifndef VEXMCU_H
#define VEXMCU_H

#include <float.h>
#include <limits.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

// --- Board ---

// Starts the clocks and the console. Called by the startup code before
// main.
void vx_board_init(void);

// Writes [n] bytes to the console, a UART or the debugger, for standard
// output ([fd] 1) or standard error (2).
void vx_board_write(int fd, const char *p, size_t n);

// Returns microseconds since the board started.
uint64_t vx_board_micros(void);

// Returns 64 bits to seed `vex:random`'s generator with.
uint64_t vx_board_random_seed(void);

// Sleeps until an interrupt, at most until the tick after [until_us].
void vx_board_wait(uint64_t until_us);

// Stops the program with [code]: under an emulator it exits, on a board
// it halts.
__attribute__((noreturn)) void vx_board_exit(int code);

// The peripheral interrupts that code may wait for, one bit per number.
extern const uint32_t vx_board_irqs;

// Acknowledges peripheral interrupt [irq] in the board's own way, such as
// by clearing a timer's flag, from the interrupt. Returns false when the
// interrupt must instead stay masked until code waits for it again.
bool vx_board_irq_ack(int irq);

// --- Interrupts (interrupts.c) ---

// The handler of every peripheral interrupt that the board's vector table
// doesn't give to the runtime.
void vx_irq(void);

// The bytes the collector and the C library share, set at build time.
#ifndef VX_HEAP_SIZE
#define VX_HEAP_SIZE (64 * 1024)
#endif

// Returns [n] bytes for a page of the collector, aligned to [align], or
// NULL when they don't fit.
char *vx_mcu_pages(size_t n, size_t align);

// Gives back the [n] bytes at [p] that [vx_mcu_pages] returned.
void vx_mcu_pages_free(char *p, size_t n);

// Called when a C allocation doesn't fit, to collect garbage first.
extern void (*vx_mcu_on_full)(void);

// Reports whether the canary at the bottom of the main stack is intact.
bool vx_mcu_stack_ok(void);

// The lowest address the running stack may reach, checked at the start of
// each function, and that of the main stack. Running out of stack calls
// [vx_mcu_on_overflow].
extern uintptr_t vx_mcu_sp_limit, vx_mcu_main_limit;
extern void (*vx_mcu_on_overflow)(void);

// The bytes left below [vx_mcu_sp_limit] for reporting an overflow.
#define VX_MCU_SP_ROOM 384

// --- Types ---

typedef int ssize_t;
typedef long off_t;
typedef int pid_t;
typedef int64_t time_t;
typedef unsigned int mode_t;
typedef int clockid_t;
typedef unsigned long nfds_t;
typedef unsigned long rlim_t;
typedef unsigned long sigset_t;
typedef unsigned long pthread_t;
typedef struct { int unused; } pthread_attr_t;
typedef struct { int unused; } pthread_mutex_t;
typedef struct { int unused; } pthread_cond_t;
typedef struct vx_file FILE;
typedef struct vx_dir DIR;

struct timespec {
    time_t tv_sec;
    long tv_nsec;
};

struct tm {
    int tm_sec, tm_min, tm_hour, tm_mday, tm_mon, tm_year, tm_wday, tm_yday, tm_isdst;
    long tm_gmtoff;
    const char *tm_zone;
};

struct stat {
    mode_t st_mode;
    off_t st_size;
};

struct dirent {
    char d_name[256];
};

struct pollfd {
    int fd;
    short events, revents;
};

struct rlimit {
    rlim_t rlim_cur, rlim_max;
};

typedef struct {
    void *ss_sp;
    int ss_flags;
    size_t ss_size;
} stack_t;

typedef struct {
    int si_signo;
    void *si_addr;
} siginfo_t;

typedef int sig_atomic_t;

struct sigaction {
    void (*sa_handler)(int);
    void (*sa_sigaction)(int, siginfo_t *, void *);
    sigset_t sa_mask;
    int sa_flags;
};

typedef uint32_t jmp_buf[10];

// --- Constants ---

#define EOF (-1)
#define BUFSIZ 256
#define EINTR 4
#define EAGAIN 11
#define ENOMEM 12
#define EEXIST 17
#define ENOTDIR 20
#define EINVAL 22
#define ERANGE 34
#define ENOSYS 38

#define CLOCK_REALTIME 0
#define CLOCK_MONOTONIC 1

#define PROT_NONE 0
#define PROT_READ 1
#define PROT_WRITE 2
#define MAP_SHARED 1
#define MAP_PRIVATE 2
#define MAP_ANON 0x20
#define MAP_FAILED ((void *)-1)
#define MADV_DONTNEED 4

#define POLLIN 1
#define POLLOUT 4

#define SIGKILL 9
#define SIGBUS 7
#define SIGSEGV 11
#define SIG_DFL ((void (*)(int))0)
#define SA_ONSTACK 0x08000000
#define SA_SIGINFO 4
#define RLIMIT_STACK 3
#define RLIM_INFINITY (~(rlim_t)0)

#define STDIN_FILENO 0
#define STDOUT_FILENO 1
#define STDERR_FILENO 2
#define _SC_NPROCESSORS_ONLN 84
#define PTHREAD_CREATE_DETACHED 1
#define LC_CTYPE 0

#define S_IFMT 0170000
#define S_IFDIR 0040000
#define S_ISDIR(m) (((m) & S_IFMT) == S_IFDIR)

#define WNOHANG 1
#define WIFEXITED(s) (((s) & 0x7f) == 0)
#define WEXITSTATUS(s) (((s) >> 8) & 0xff)
#define WIFSIGNALED(s) (((s) & 0x7f) != 0)
#define WTERMSIG(s) ((s) & 0x7f)

#define PRId64 "lld"
#define PRIu64 "llu"
#define PRIx64 "llx"
#define PRIX64 "llX"
#define PRIxPTR "x"

// --- Implemented in libc.c ---

extern int errno;
extern FILE *const stdin, *const stdout, *const stderr;

void *memcpy(void *restrict dst, const void *restrict src, size_t n);
void *memmove(void *dst, const void *src, size_t n);
void *memset(void *p, int c, size_t n);
int memcmp(const void *a, const void *b, size_t n);
void *memchr(const void *p, int c, size_t n);
size_t strlen(const char *s);
int strcmp(const char *a, const char *b);
int strncmp(const char *a, const char *b, size_t n);
char *strchr(const char *s, int c);
char *strstr(const char *s, const char *sub);
char *strpbrk(const char *s, const char *set);
char *strndup(const char *s, size_t n);
char *strerror(int err);

int isdigit(int c);
int isxdigit(int c);
int isalpha(int c);
int isalnum(int c);
int isspace(int c);

void *malloc(size_t n);
void *calloc(size_t n, size_t size);
void *realloc(void *p, size_t n);
void free(void *p);
void qsort(void *base, size_t n, size_t size, int (*cmp)(const void *, const void *));
void *bsearch(const void *key, const void *base, size_t n, size_t size, int (*cmp)(const void *, const void *));
double strtod(const char *s, char **end);
long long strtoll(const char *s, char **end, int base);
unsigned long long strtoull(const char *s, char **end, int base);
unsigned long strtoul(const char *s, char **end, int base);
int atoi(const char *s);
long long atoll(const char *s);
__attribute__((noreturn)) void abort(void);
__attribute__((noreturn)) void exit(int code);
__attribute__((noreturn)) void _exit(int code);
__attribute__((noreturn)) void _Exit(int code);
int atexit(void (*fn)(void));
char *getenv(const char *name);

int printf(const char *fmt, ...);
int fprintf(FILE *f, const char *fmt, ...);
int vfprintf(FILE *f, const char *fmt, va_list ap);
int snprintf(char *buf, size_t n, const char *fmt, ...);
int vsnprintf(char *buf, size_t n, const char *fmt, va_list ap);
int fputs(const char *s, FILE *f);
int fputc(int c, FILE *f);
size_t fwrite(const void *p, size_t size, size_t n, FILE *f);
int fflush(FILE *f);
int ferror(FILE *f);
void perror(const char *s);
ssize_t write(int fd, const void *p, size_t n);

int clock_gettime(clockid_t clock, struct timespec *ts);
time_t time(time_t *t);
int nanosleep(const struct timespec *req, struct timespec *rem);

// Waits for interrupts, whose numbers are the descriptors (interrupts.c).
int poll(struct pollfd *fds, nfds_t n, int ms);

double fabs(double x);
double floor(double x);
double ceil(double x);
double trunc(double x);
double round(double x);
double fmod(double x, double y);
double sqrt(double x);
double pow(double x, double y);
double exp(double x);
double log(double x);
double log2(double x);
double log10(double x);
double sin(double x);
double cos(double x);
double tan(double x);
double atan(double x);
double atan2(double y, double x);
double asin(double x);
double acos(double x);
double hypot(double x, double y);
double cbrt(double x);
double ldexp(double x, int e);
double frexp(double x, int *e);
double modf(double x, double *ip);
double copysign(double x, double y);
#define isnan(x) __builtin_isnan(x)
#define isinf(x) __builtin_isinf(x)
#define isfinite(x) __builtin_isfinite(x)
#define signbit(x) __builtin_signbit(x)
#define NAN __builtin_nan("")
#define INFINITY __builtin_inf()
#define HUGE_VAL __builtin_huge_val()

// --- Declared only ---
//
// The operating system: files, processes, threads, signals and sockets.
// Nothing defines these, so code that reaches them fails to link.

int setjmp(jmp_buf env);
__attribute__((noreturn)) void longjmp(jmp_buf env, int v);

FILE *fopen(const char *path, const char *mode);
FILE *popen(const char *cmd, const char *mode);
int fclose(FILE *f);
int pclose(FILE *f);
ssize_t getline(char **line, size_t *cap, FILE *f);
size_t fread(void *p, size_t size, size_t n, FILE *f);
int getc(FILE *f);
int remove(const char *path);
int read(int fd, void *p, size_t n);
int close(int fd);
int stat(const char *path, struct stat *st);
int mkdir(const char *path, mode_t mode);
char *getcwd(char *buf, size_t n);
DIR *opendir(const char *path);
struct dirent *readdir(DIR *d);
int closedir(DIR *d);
int setenv(const char *name, const char *value, int overwrite);
int system(const char *cmd);
pid_t fork(void);
pid_t waitpid(pid_t pid, int *status, int options);
int kill(pid_t pid, int sig);
long sysconf(int name);
int getpagesize(void);
char *setlocale(int category, const char *locale);
void tzset(void);
struct tm *localtime_r(const time_t *t, struct tm *tm);

void *mmap(void *addr, size_t n, int prot, int flags, int fd, off_t off);
int munmap(void *p, size_t n);
int mprotect(void *p, size_t n, int prot);
int madvise(void *p, size_t n, int advice);

int sigaction(int sig, const struct sigaction *sa, struct sigaction *old);
int sigemptyset(sigset_t *set);
int sigaltstack(const stack_t *ss, stack_t *old);
void (*signal(int sig, void (*fn)(int)))(int);
int getrlimit(int resource, struct rlimit *rl);

int pthread_create(pthread_t *t, const pthread_attr_t *attr, void *(*fn)(void *), void *arg);
int pthread_attr_init(pthread_attr_t *attr);
int pthread_attr_destroy(pthread_attr_t *attr);
int pthread_attr_setstacksize(pthread_attr_t *attr, size_t size);
int pthread_attr_setdetachstate(pthread_attr_t *attr, int state);
int pthread_mutex_init(pthread_mutex_t *m, const void *attr);
int pthread_mutex_destroy(pthread_mutex_t *m);
int pthread_mutex_lock(pthread_mutex_t *m);
int pthread_mutex_unlock(pthread_mutex_t *m);
int pthread_cond_init(pthread_cond_t *c, const void *attr);
int pthread_cond_destroy(pthread_cond_t *c);
int pthread_cond_wait(pthread_cond_t *c, pthread_mutex_t *m);
int pthread_cond_timedwait(pthread_cond_t *c, pthread_mutex_t *m, const struct timespec *ts);
int pthread_cond_signal(pthread_cond_t *c);
int pthread_cond_broadcast(pthread_cond_t *c);

#endif
