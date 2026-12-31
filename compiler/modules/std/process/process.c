// The C side of vex:process: child programs started with fork and exec on
// Linux and macOS, and with CreateProcessW on Windows, with their standard
// streams piped, inherited or sent to the null device, or all three on a
// pseudo-terminal on Linux and macOS.
//
// Pipes never block on this side; the Vex side waits for them with the
// runtime's loop. A thread of each child's own waits for it to exit,
// reaping only that child, and then closes a pipe whose other end the
// loop watches, so waiting for a child is waiting for a descriptor and
// leaves other children, isolates and os.run alone. The loop can wait
// only for sockets on Windows, so there this side's ends are loopback
// sockets, and a thread per piped stream copies between each and the
// child's pipe. Functions return -1 or NULL when they fail, with the
// reason in vxh_proc_error and its kind in vxh_proc_kind. On iOS, where
// apps can't start programs, every start fails.

#if defined(__linux__)
#define _GNU_SOURCE
#elif defined(__APPLE__)
#define _DARWIN_C_SOURCE
#elif defined(_WIN32)
#ifndef _WIN32_WINNT
#define _WIN32_WINNT 0x0A00
#endif
#define WIN32_LEAN_AND_MEAN
#endif

#include <errno.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#if defined(__APPLE__)
#include <TargetConditionals.h>
#endif
#if defined(__APPLE__) && TARGET_OS_IPHONE
#define VXH_NO_SPAWN "vex:process can't start programs on iOS"
#endif

#ifdef _WIN32
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#else
#include <fcntl.h>
#include <poll.h>
#include <pthread.h>
#include <signal.h>
#include <sys/ioctl.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <sys/wait.h>
#include <termios.h>
#include <unistd.h>
#endif

// The kinds of failure, the cases of the Vex ProcessError.
enum {
    VXH_P_OTHER,
    VXH_P_NOT_FOUND,
    VXH_P_DENIED,
    VXH_P_CLOSED,
};

static _Thread_local char vxh_err[256];
static _Thread_local int64_t vxh_kind;

// Returns why the last call failed.
const char *vxh_proc_error(void) { return vxh_err; }

// Returns the kind of the last failure.
int64_t vxh_proc_kind(void) { return vxh_kind; }

static void vxh_fail(int64_t kind, const char *msg) {
    vxh_kind = kind;
    snprintf(vxh_err, sizeof vxh_err, "%s", msg);
}

#ifdef _WIN32
// A started child. The Vex side owns the sockets in [fds] and [exit_fd];
// the threads that wait for the child and copy its stdin share the rest,
// which the last of them frees.
typedef struct vxh_proc {
    int64_t pid;
    SOCKET fds[3];  // this side's ends of stdin, stdout and stderr, or INVALID_SOCKET
    SOCKET exit_fd; // readable once the child has exited
    SOCKET exit_w;
    HANDLE proc;
    // The end of the child's stdin pipe that its relay writes to, until
    // the relay ends, which shows whether the child still reads it.
    HANDLE in_pipe;
    SRWLOCK mu;
    bool done;
    // The signal [vxh_proc_kill] stopped the child with, or 0.
    int64_t sent;
    int64_t code, signal;
    atomic_int refs;
} vxh_proc;
#else
// A started child. The Vex side owns its descriptors; the thread that
// waits for the child shares the rest, which the last of the two frees.
typedef struct vxh_proc {
    int64_t pid;
    int fds[3];  // this side's ends of stdin, stdout and stderr, or -1
    int exit_fd; // readable once the child has exited
    // Whether the child runs on a pseudo-terminal: fds[0] is then a
    // descriptor of its master side, fds[1] a socket that a relay thread
    // copies the terminal's output into, and fds[2] is -1.
    bool pty;
    // Whether the last byte written to a pseudo-terminal ended a line.
    bool at_line_start;
    int exit_w;
    // Another descriptor of a pseudo-terminal's master side, kept until
    // the child is reaped or this side closes stdout, since Linux hangs up
    // the terminal, and sends the session SIGHUP, once the master closes,
    // and the relay sees the end as soon as the child closes its streams,
    // which it may do before it exits.
    int hold;
    // The writing end of a pipe of a pseudo-terminal's relay thread, which
    // learns from its closing that this side closed stdin.
    int ctl;
    pthread_mutex_t mu;
    bool done;
    int64_t code, signal;
    atomic_int refs;
} vxh_proc;
#endif

#if !defined(_WIN32) && !defined(VXH_NO_SPAWN)

extern char **environ;

static void vxh_unref(vxh_proc *p) {
    if (atomic_fetch_sub(&p->refs, 1) != 1) return;
    pthread_mutex_destroy(&p->mu);
    free(p);
}

static void vxh_close(int *fd) {
    if (*fd >= 0) close(*fd);
    *fd = -1;
}

// Frees [p] once the collector is done with it. The child, if still
// running, keeps running.
void vxh_proc_free(vxh_proc *p) {
    if (!p) return;
    for (int i = 0; i < 3; i++) vxh_close(&p->fds[i]);
    vxh_close(&p->ctl);
    vxh_close(&p->exit_fd);
    pthread_mutex_lock(&p->mu);
    vxh_close(&p->hold);
    pthread_mutex_unlock(&p->mu);
    vxh_unref(p);
}

// The runtime's lock on starting programs, held from making a child's
// pipes until it has forked, so a program that another isolate starts,
// here or with os.run and os.output, never inherits a pipe before it is
// marked close-on-exec, which macOS can't do in one step.
void vx_spawn_lock(void);
void vx_spawn_unlock(void);

// Moves [fd] above the standard streams, which a program that closed
// them gets back first, so that setting up a child's streams never
// overwrites another of its descriptors.
static int vxh_high(int fd) {
    if (fd < 0 || fd > 2) return fd;
    int moved = fcntl(fd, F_DUPFD_CLOEXEC, 3);
    close(fd);
    return moved;
}

// Makes a pipe whose ends are both closed on exec.
static int vxh_pipe(int fds[2]) {
#ifdef __linux__
    if (pipe2(fds, O_CLOEXEC) < 0) return -1;
#else
    if (pipe(fds) < 0) return -1;
    fcntl(fds[0], F_SETFD, FD_CLOEXEC);
    fcntl(fds[1], F_SETFD, FD_CLOEXEC);
#endif
    fds[0] = vxh_high(fds[0]);
    fds[1] = vxh_high(fds[1]);
    return fds[0] < 0 || fds[1] < 0 ? -1 : 0;
}

// Makes a connected pair of sockets, both closed on exec. Unlike a pipe's
// writer, a socket learns from poll that its peer was closed, on macOS as
// well as Linux: it turns readable.
static int vxh_socketpair(int fds[2]) {
#ifdef SOCK_CLOEXEC
    if (socketpair(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0, fds) < 0) return -1;
#else
    if (socketpair(AF_UNIX, SOCK_STREAM, 0, fds) < 0) return -1;
#endif
    for (int i = 0; i < 2; i++) {
        fcntl(fds[i], F_SETFD, FD_CLOEXEC);
#ifdef SO_NOSIGPIPE
        int on = 1;
        setsockopt(fds[i], SOL_SOCKET, SO_NOSIGPIPE, &on, sizeof on);
#endif
    }
    fds[0] = vxh_high(fds[0]);
    fds[1] = vxh_high(fds[1]);
    return fds[0] < 0 || fds[1] < 0 ? -1 : 0;
}

static void vxh_nonblock(int fd) { fcntl(fd, F_SETFL, fcntl(fd, F_GETFL) | O_NONBLOCK); }

// Stops a write to a pipe the child has closed from killing the program
// with SIGPIPE, unless the program has a handler of its own. Children get
// the default back before exec.
static void vxh_init(void) {
    static atomic_int done;
    if (atomic_load(&done)) return;
    struct sigaction old;
    if (sigaction(SIGPIPE, NULL, &old) == 0 && old.sa_handler == SIG_DFL) signal(SIGPIPE, SIG_IGN);
    atomic_store(&done, 1);
}

// Returns whether [path] is a file this program may run.
static bool vxh_runnable(const char *path, bool *denied) {
    struct stat st;
    if (stat(path, &st) != 0 || S_ISDIR(st.st_mode)) return false;
    if (access(path, X_OK) == 0) return true;
    *denied = true;
    return false;
}

// Returns the path [name] runs from, searching the folders of [path]
// unless [name] holds a slash, as a malloc'd string; NULL when there is
// none, with the reason set.
static char *vxh_look_up(const char *name, const char *path) {
    if (strchr(name, '/')) return strdup(name);
    if (!path) path = "/usr/bin:/bin";
    bool denied = false;
    size_t nlen = strlen(name);
    for (const char *p = path;;) {
        const char *end = strchr(p, ':');
        size_t dlen = end ? (size_t)(end - p) : strlen(p);
        char *full = malloc(dlen + nlen + 3);
        if (!full) return NULL;
        // An empty entry means the current folder.
        if (dlen == 0) {
            memcpy(full, ".", 1);
            dlen = 1;
        } else {
            memcpy(full, p, dlen);
        }
        full[dlen] = '/';
        memcpy(full + dlen + 1, name, nlen + 1);
        if (vxh_runnable(full, &denied)) return full;
        free(full);
        if (!end) break;
        p = end + 1;
    }
    char msg[200];
    snprintf(msg, sizeof msg, denied ? "%s isn't executable" : "%s isn't on the PATH", name);
    vxh_fail(denied ? VXH_P_DENIED : VXH_P_NOT_FOUND, msg);
    return NULL;
}

// Returns whether the "NAME=value" entry [entry] names a variable that one
// of [env] sets.
static bool vxh_overridden(const char *entry, const char **env) {
    const char *eq = strchr(entry, '=');
    size_t n = eq ? (size_t)(eq - entry) : strlen(entry);
    for (const char **e = env; *e; e++) {
        if (strncmp(*e, entry, n) == 0 && (*e)[n] == '=') return true;
    }
    return false;
}

// Returns the environment of a child: this program's unless [clear] is
// set, with the "NAME=value" entries of [env] added or replacing.
static char **vxh_environment(const char **env, bool clear) {
    size_t n = 0, m = 0;
    if (!clear) {
        while (environ[n]) n++;
    }
    while (env[m]) m++;
    char **out = malloc((n + m + 1) * sizeof(char *));
    if (!out) return NULL;
    size_t k = 0;
    for (size_t i = 0; i < n; i++) {
        if (!vxh_overridden(environ[i], env)) out[k++] = environ[i];
    }
    for (size_t i = 0; i < m; i++) out[k++] = (char *)env[i];
    out[k] = NULL;
    return out;
}

// Returns the PATH that [envp] holds, or NULL.
static const char *vxh_path_of(char **envp) {
    for (char **e = envp; *e; e++) {
        if (strncmp(*e, "PATH=", 5) == 0) return *e + 5;
    }
    return NULL;
}

// Waits for the child of [arg] to exit and records how it ended. It peeks
// first and reaps only once the status is stored under the lock, so
// [vxh_proc_kill] never signals a process ID the system has given to
// another program.
static void *vxh_waiter(void *arg) {
    vxh_proc *p = arg;
    siginfo_t info;
    memset(&info, 0, sizeof info);
    while (waitid(P_PID, (id_t)p->pid, &info, WEXITED | WNOWAIT) < 0 && errno == EINTR) {}
    pthread_mutex_lock(&p->mu);
    int status = 0;
    pid_t r;
    while ((r = waitpid((pid_t)p->pid, &status, 0)) < 0 && errno == EINTR) {}
    if (r < 0) {
        p->code = -1;
    } else if (WIFEXITED(status)) {
        p->code = WEXITSTATUS(status);
    } else if (WIFSIGNALED(status)) {
        p->signal = WTERMSIG(status);
        p->code = 128 + p->signal;
    }
    p->done = true;
    vxh_close(&p->hold);
    pthread_mutex_unlock(&p->mu);
    vxh_close(&p->exit_w);
    vxh_unref(p);
    return NULL;
}

// The ways a child's stream can be set up, the cases of the Vex Stdio.
enum { VXH_INHERIT, VXH_PIPE, VXH_DISCARD };

// Opens [child] and [mine], the two ends of a child's stream [i] in
// [mode]: 0 is stdin.
static int vxh_stream(int i, int64_t mode, int *child, int *mine) {
    *child = *mine = -1;
    if (mode == VXH_INHERIT) return 0;
    if (mode == VXH_DISCARD) {
        *child = vxh_high(open("/dev/null", (i == 0 ? O_RDONLY : O_WRONLY) | O_CLOEXEC));
        return *child < 0 ? -1 : 0;
    }
    int fds[2];
    if (vxh_pipe(fds) < 0) return -1;
    *child = i == 0 ? fds[0] : fds[1];
    *mine = i == 0 ? fds[1] : fds[0];
    vxh_nonblock(*mine);
#ifdef F_SETNOSIGPIPE
    if (i == 0) fcntl(*mine, F_SETNOSIGPIPE, 1);
#endif
    return 0;
}

// Opens a pseudo-terminal: [*master] for this side, nonblocking, and
// [*slave] for the child's three streams, both closed on exec. Echo is
// off, so what this side writes doesn't come back as output, and so is
// turning `\n` into `\r\n`, so the output is the bytes the child wrote.
// The size is 80 columns by 24 rows. Called with the spawn lock held,
// since ptsname isn't thread-safe.
static int vxh_open_pty(int *master, int *slave) {
    *master = *slave = -1;
#ifdef __linux__
    int m = posix_openpt(O_RDWR | O_NOCTTY | O_CLOEXEC);
#else
    int m = posix_openpt(O_RDWR | O_NOCTTY);
#endif
    if (m < 0) return -1;
    fcntl(m, F_SETFD, FD_CLOEXEC);
    m = vxh_high(m);
    char *name = NULL;
    int s = -1;
    if (m < 0 || grantpt(m) < 0 || unlockpt(m) < 0 || !(name = ptsname(m))) goto fail;
    s = vxh_high(open(name, O_RDWR | O_NOCTTY | O_CLOEXEC));
    if (s < 0) goto fail;
    struct termios t;
    if (tcgetattr(s, &t) == 0) {
        t.c_lflag &= ~(tcflag_t)(ECHO | ECHOE | ECHOK | ECHONL);
        t.c_oflag &= ~(tcflag_t)ONLCR;
        tcsetattr(s, TCSANOW, &t);
    }
    struct winsize ws = {.ws_row = 24, .ws_col = 80};
    ioctl(s, TIOCSWINSZ, &ws);
    vxh_nonblock(m);
    *master = m;
    *slave = s;
    return 0;
fail:;
    int e = errno;
    if (m >= 0) close(m);
    errno = e;
    return -1;
}

// The ends a relay thread copies between, and the reading end of the
// pipe whose closing tells it that this side closed stdin.
typedef struct {
    int from, to, ctl;
} vxh_relay_fds;

// Copies what the child prints to its pseudo-terminal into the socket
// this side reads, until the terminal's last other user closes it or this
// side closes both stdout and stdin. Reading at once matters: macOS
// doesn't let a child leading its session finish exiting while its output
// is unread, and drops what is left once it does, and Linux fails reads
// with EIO rather than giving the end. Through the socket, the output
// reads and ends as a piped stream's does. Once this side closes stdout
// the output is read and dropped, so the child can still exit, until it
// closes stdin too, which hangs up the terminal.
static void *vxh_relay(void *arg) {
    vxh_relay_fds fds = *(vxh_relay_fds *)arg;
    free(arg);
    char buf[16384];
    bool out = true, in = true;
    for (;;) {
        // Nothing is ever sent the other way, so the socket and the pipe
        // turn readable only once this side has closed them.
        struct pollfd pf[3] = {{.fd = fds.from, .events = POLLIN}, {.fd = out ? fds.to : -1, .events = POLLIN},
                               {.fd = in ? fds.ctl : -1, .events = POLLIN}};
        if (poll(pf, 3, -1) < 0) {
            if (errno == EINTR) continue;
            break;
        }
        if (pf[1].revents) out = false;
        if (pf[2].revents) in = false;
        if (!out && !in) break;
        if (!pf[0].revents) continue;
        ssize_t n = read(fds.from, buf, sizeof buf);
        if (n < 0 && (errno == EINTR || errno == EAGAIN || errno == EWOULDBLOCK)) continue;
        if (n <= 0) break;
        ssize_t off = out ? 0 : n;
        while (off < n) {
#ifdef MSG_NOSIGNAL
            ssize_t w = send(fds.to, buf + off, (size_t)(n - off), MSG_NOSIGNAL);
#else
            ssize_t w = write(fds.to, buf + off, (size_t)(n - off));
#endif
            if (w < 0 && errno == EINTR) continue;
            if (w < 0) {
                out = false;
                break;
            }
            off += w;
        }
    }
    close(fds.from);
    close(fds.to);
    close(fds.ctl);
    return NULL;
}

// What a child writes to the parent when it can't start: the step that
// failed and its errno.
enum { VXH_STEP_DIR = 1, VXH_STEP_EXEC };

// Runs in the child after fork: only async-signal-safe calls from here.
__attribute__((noreturn))
static void vxh_child(int report, int child[3], int tty, const char *dir, const char *file, char **argv, char **envp) {
    struct sigaction dfl;
    memset(&dfl, 0, sizeof dfl);
    dfl.sa_handler = SIG_DFL;
    sigaction(SIGPIPE, &dfl, NULL);
    sigset_t none;
    sigemptyset(&none);
    sigprocmask(SIG_SETMASK, &none, NULL);
    // A new session whose controlling terminal is the pseudo-terminal.
    if (tty >= 0 && (setsid() < 0 || ioctl(tty, TIOCSCTTY, 0) < 0)) {
        int msg[2] = {VXH_STEP_EXEC, errno};
        (void)!write(report, msg, sizeof msg);
        _exit(127);
    }
    for (int i = 0; i < 3; i++) {
        if (child[i] >= 0 && dup2(child[i], i) < 0) {
            int msg[2] = {VXH_STEP_EXEC, errno};
            (void)!write(report, msg, sizeof msg);
            _exit(127);
        }
    }
    if (dir && chdir(dir) < 0) {
        int msg[2] = {VXH_STEP_DIR, errno};
        (void)!write(report, msg, sizeof msg);
        _exit(127);
    }
    execve(file, argv, envp);
    int msg[2] = {VXH_STEP_EXEC, errno};
    (void)!write(report, msg, sizeof msg);
    _exit(127);
}

// Starts the program [argv] with the extra environment entries [env],
// replacing this program's environment when [clear] is set, in the folder
// [dir] or this program's, and its stdin, stdout and stderr set up as
// [in], [out] and [err] say, or all three on a pseudo-terminal when [pty]
// is set.
vxh_proc *vxh_proc_start(const char **argv, const char **env, bool clear, const char *dir, int64_t in, int64_t out, int64_t err, bool pty) {
    vxh_init();
    char **envp = vxh_environment(env, clear);
    if (!envp) {
        vxh_fail(VXH_P_OTHER, "out of memory");
        return NULL;
    }
    const char *path = vxh_path_of(envp);
    if (!path) path = getenv("PATH");
    char *file = vxh_look_up(argv[0], path);
    if (!file) {
        free(envp);
        return NULL;
    }
    vxh_proc *p = calloc(1, sizeof(vxh_proc));
    if (!p) {
        free(file);
        free(envp);
        vxh_fail(VXH_P_OTHER, "out of memory");
        return NULL;
    }
    p->fds[0] = p->fds[1] = p->fds[2] = p->exit_fd = p->exit_w = p->hold = p->ctl = -1;
    pthread_mutex_init(&p->mu, NULL);
    atomic_init(&p->refs, 1);
    int child[3] = {-1, -1, -1}, report[2] = {-1, -1}, exits[2] = {-1, -1}, tty = -1, master = -1, relay[2] = {-1, -1}, ctl[2] = {-1, -1};
    int64_t modes[3] = {in, out, err};
    int e = 0;
    pid_t pid = -1;
    // Text this program printed goes out before the child's. Only stdout
    // and stderr: fflush(NULL) also locks stdin, which input() holds while
    // it waits for a line on another isolate.
    fflush(stdout);
    fflush(stderr);
    vx_spawn_lock();
    if (pty) {
        p->pty = p->at_line_start = true;
        if (vxh_open_pty(&master, &tty) < 0 || vxh_socketpair(relay) < 0 || vxh_pipe(ctl) < 0) {
            e = errno;
        } else {
            // A descriptor of its own for writing, so closing stdin leaves
            // the relay reading.
            p->fds[0] = vxh_high(fcntl(master, F_DUPFD_CLOEXEC, 3));
            p->hold = vxh_high(fcntl(master, F_DUPFD_CLOEXEC, 3));
            if (p->fds[0] < 0 || p->hold < 0) e = errno;
            p->fds[1] = relay[0];
            relay[0] = -1;
            p->ctl = ctl[1];
            ctl[1] = -1;
            vxh_nonblock(p->fds[1]);
            child[0] = child[1] = child[2] = tty;
        }
    }
    for (int i = 0; i < 3 && !e && !pty; i++) {
        if (vxh_stream(i, modes[i], &child[i], &p->fds[i]) < 0) e = errno;
    }
    if (!e && (vxh_pipe(report) < 0 || vxh_pipe(exits) < 0)) e = errno;
    if (!e) {
        pid = fork();
        if (pid == 0) vxh_child(report[1], child, tty, dir, file, (char **)argv, envp);
        if (pid < 0) e = errno;
    }
    vx_spawn_unlock();
    if (!pty) {
        for (int i = 0; i < 3; i++) vxh_close(&child[i]);
    }
    vxh_close(&tty);
    vxh_close(&report[1]);
    free(file);
    free(envp);
    if (!e) {
        // The report pipe closes on exec, so reading gives nothing once
        // the program runs, or why it couldn't start.
        int msg[2];
        ssize_t n;
        while ((n = read(report[0], msg, sizeof msg)) < 0 && errno == EINTR) {}
        if (n == (ssize_t)sizeof msg) {
            while (waitpid(pid, NULL, 0) < 0 && errno == EINTR) {}
            char text[300];
            if (msg[0] == VXH_STEP_DIR) {
                snprintf(text, sizeof text, "can't use the folder %s: %s", dir, strerror(msg[1]));
                vxh_fail(VXH_P_OTHER, text);
            } else {
                snprintf(text, sizeof text, "can't run %s: %s", argv[0], strerror(msg[1]));
                vxh_fail(msg[1] == ENOENT ? VXH_P_NOT_FOUND : msg[1] == EACCES ? VXH_P_DENIED : VXH_P_OTHER, text);
            }
            pid = -1;
            e = -1;
        }
    } else {
        char text[300];
        snprintf(text, sizeof text, "can't start %s: %s", argv[0], strerror(e));
        vxh_fail(VXH_P_OTHER, text);
    }
    vxh_close(&report[0]);
    if (!e && pty) {
        vxh_relay_fds *r = malloc(sizeof *r);
        pthread_t t;
        pthread_attr_t attr;
        pthread_attr_init(&attr);
        pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
        pthread_attr_setstacksize(&attr, 64 * 1024);
        if (r) *r = (vxh_relay_fds){master, relay[1], ctl[0]};
        if (!r || pthread_create(&t, &attr, vxh_relay, r) != 0) {
            free(r);
            kill(pid, SIGKILL);
            while (waitpid(pid, NULL, 0) < 0 && errno == EINTR) {}
            vxh_fail(VXH_P_OTHER, "can't start a thread for the terminal");
            e = -1;
        } else {
            master = relay[1] = ctl[0] = -1;
        }
        pthread_attr_destroy(&attr);
    }
    vxh_close(&master);
    vxh_close(&relay[1]);
    vxh_close(&ctl[0]);
    vxh_close(&ctl[1]);
    if (e) {
        vxh_close(&exits[0]);
        vxh_close(&exits[1]);
        vxh_proc_free(p);
        return NULL;
    }
    p->pid = pid;
    p->exit_fd = exits[0];
    p->exit_w = exits[1];
    pthread_attr_t attr;
    pthread_attr_init(&attr);
    pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
    pthread_attr_setstacksize(&attr, 64 * 1024);
    atomic_fetch_add(&p->refs, 1);
    pthread_t t;
#ifdef VXH_FAULT_NO_WAITER
    // Tests build with this to take the path below.
    int made = EAGAIN;
    (void)t;
    (void)vxh_waiter;
#else
    int made = pthread_create(&t, &attr, vxh_waiter, p);
#endif
    pthread_attr_destroy(&attr);
    if (made != 0) {
        // Waiting here instead would block this isolate on a child that
        // may itself wait for this side to read its output.
        atomic_fetch_sub(&p->refs, 1);
        kill(pid, SIGKILL);
        while (waitpid(pid, NULL, 0) < 0 && errno == EINTR) {}
        vxh_close(&p->exit_w);
        vxh_fail(VXH_P_OTHER, "can't start a thread to wait for the program");
        vxh_proc_free(p);
        return NULL;
    }
    return p;
}

// Returns the process ID of [p].
int64_t vxh_proc_pid(vxh_proc *p) { return p->pid; }

// Returns the descriptor of stream [i] of [p], 0 for stdin, or -1 when it
// isn't piped or was closed.
int64_t vxh_proc_fd(vxh_proc *p, int64_t i) { return p->fds[i]; }

// Closes stream [i] of [p]. Closing the input of a pseudo-terminal sends
// the end-of-file character, after another to end a line left open, as
// pressing Ctrl-D at a terminal does, since the child reads the end only
// once the whole terminal is closed otherwise. Closing its output leaves
// the relay dropping what the child prints, until stdin closes too.
void vxh_proc_close(vxh_proc *p, int64_t i) {
    if (p->pty && i == 0 && p->fds[0] >= 0) {
        struct termios t;
        char eof[2];
        eof[0] = eof[1] = tcgetattr(p->fds[0], &t) == 0 ? (char)t.c_cc[VEOF] : 4;
        (void)!write(p->fds[0], eof, p->at_line_start ? 1 : 2);
        vxh_close(&p->ctl);
    }
    if (p->pty && i == 1) {
        pthread_mutex_lock(&p->mu);
        vxh_close(&p->hold);
        pthread_mutex_unlock(&p->mu);
    }
    vxh_close(&p->fds[i]);
}

// Returns the descriptor that becomes readable once the child has exited.
int64_t vxh_proc_exit_fd(vxh_proc *p) { return p->exit_fd; }

// Returns whether the child has exited.
bool vxh_proc_done(vxh_proc *p) {
    pthread_mutex_lock(&p->mu);
    bool done = p->done;
    pthread_mutex_unlock(&p->mu);
    return done;
}

// Returns the exit code of the finished child, 128 plus the signal that
// stopped it.
int64_t vxh_proc_code(vxh_proc *p) { return p->code; }

// Returns the signal that stopped the finished child, or 0.
int64_t vxh_proc_signal(vxh_proc *p) { return p->signal; }

// The signals the Vex Signal enum names, in its order.
static const int vxh_signals[] = {SIGTERM, SIGKILL, SIGINT, SIGHUP, SIGQUIT, SIGUSR1, SIGUSR2};

// Sends signal [which], an index into the Vex Signal enum, to the child
// unless it has already exited.
void vxh_proc_kill(vxh_proc *p, int64_t which) {
    pthread_mutex_lock(&p->mu);
    if (!p->done) kill((pid_t)p->pid, vxh_signals[which]);
    pthread_mutex_unlock(&p->mu);
}

// Reads up to [len] bytes from stream [i] into [buf]: 0 when none are
// waiting, -1 when it failed, and -2 at the end.
int64_t vxh_proc_read(vxh_proc *p, int64_t i, uint8_t *buf, int64_t len) {
    if (p->fds[i] < 0) {
        vxh_fail(VXH_P_CLOSED, "closed");
        return -1;
    }
    ssize_t n = read(p->fds[i], buf, (size_t)len);
    if (n > 0) return n;
    if (n == 0) return -2;
    if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) return 0;
    vxh_fail(VXH_P_OTHER, strerror(errno));
    return -1;
}

// Writes as much of the [len] bytes at [buf] to the child's stdin as the
// pipe takes now, returning how many it took.
int64_t vxh_proc_write(vxh_proc *p, const uint8_t *buf, int64_t len) {
    if (p->fds[0] < 0) {
        vxh_fail(VXH_P_CLOSED, "closed");
        return -1;
    }
    // Once no other process has the pseudo-terminal open, Linux still
    // takes writes, and only poll tells it hung up.
    if (p->pty) {
        struct pollfd pf = {.fd = p->fds[0], .events = POLLOUT};
        if (poll(&pf, 1, 0) > 0 && (pf.revents & POLLHUP)) {
            vxh_fail(VXH_P_CLOSED, "the program closed its input");
            return -1;
        }
    }
    ssize_t n = write(p->fds[0], buf, (size_t)len);
    if (n > 0) p->at_line_start = buf[n - 1] == '\n';
    if (n >= 0) return n;
    // macOS fails them with EIO.
    if (p->pty && errno == EIO) {
        vxh_fail(VXH_P_CLOSED, "the program closed its input");
        return -1;
    }
    if (errno == EAGAIN || errno == EWOULDBLOCK || errno == EINTR) return 0;
    if (errno == EPIPE) {
        vxh_fail(VXH_P_CLOSED, "the program closed its input");
        return -1;
    }
    vxh_fail(VXH_P_OTHER, strerror(errno));
    return -1;
}

#elif defined(_WIN32)

#ifndef WSA_FLAG_NO_HANDLE_INHERIT
#define WSA_FLAG_NO_HANDLE_INHERIT 0x80
#endif

static void vxh_unref(vxh_proc *p) {
    if (atomic_fetch_sub(&p->refs, 1) != 1) return;
    if (p->proc) CloseHandle(p->proc);
    free(p);
}

// Closes [*s] at once, dropping what it holds, so neither end of the
// loopback connection waits out TIME_WAIT on a port.
static void vxh_abort(SOCKET *s) {
    if (*s == INVALID_SOCKET) return;
    struct linger l = {1, 0};
    setsockopt(*s, SOL_SOCKET, SO_LINGER, (const char *)&l, sizeof l);
    closesocket(*s);
    *s = INVALID_SOCKET;
}

// Closes this side's end of stream [i] of [p]. Data still on its way to
// the child's stdin is delivered first; the output streams drop the rest.
static void vxh_close_stream(vxh_proc *p, int64_t i) {
    if (p->fds[i] == INVALID_SOCKET) return;
    if (i == 0) {
        closesocket(p->fds[0]);
        p->fds[0] = INVALID_SOCKET;
    } else {
        vxh_abort(&p->fds[i]);
    }
}

// Frees [p] once the collector is done with it. The child, if still
// running, keeps running.
void vxh_proc_free(vxh_proc *p) {
    if (!p) return;
    for (int i = 0; i < 3; i++) vxh_close_stream(p, i);
    vxh_abort(&p->exit_fd);
    vxh_unref(p);
}

// Writes the system's message for [err] into [buf], without its final
// period and line break.
static void vxh_message(DWORD err, char *buf, size_t n) {
    wchar_t w[256];
    DWORD len = FormatMessageW(FORMAT_MESSAGE_FROM_SYSTEM | FORMAT_MESSAGE_IGNORE_INSERTS, NULL, err, 0, w, 256, NULL);
    while (len > 0 && (w[len - 1] == L'\r' || w[len - 1] == L'\n' || w[len - 1] == L'.' || w[len - 1] == L' ')) len--;
    int m = len ? WideCharToMultiByte(CP_UTF8, 0, w, (int)len, buf, (int)n - 1, NULL, NULL) : 0;
    if (m <= 0) m = snprintf(buf, n, "error %lu", (unsigned long)err);
    else buf[m] = 0;
}

// Returns [s] as a malloc'd UTF-16 string, or NULL.
static wchar_t *vxh_wide(const char *s) {
    int n = MultiByteToWideChar(CP_UTF8, 0, s, -1, NULL, 0);
    if (n <= 0) return NULL;
    wchar_t *w = malloc((size_t)n * sizeof(wchar_t));
    if (w) MultiByteToWideChar(CP_UTF8, 0, s, -1, w, n);
    return w;
}

// A growing UTF-16 string.
typedef struct {
    wchar_t *s;
    size_t len, cap;
    bool failed;
} vxh_wbuf;

static void vxh_put(vxh_wbuf *b, const wchar_t *s, size_t n) {
    if (b->failed) return;
    if (b->len + n + 1 > b->cap) {
        size_t cap = b->cap ? b->cap : 256;
        while (b->len + n + 1 > cap) cap *= 2;
        wchar_t *more = realloc(b->s, cap * sizeof(wchar_t));
        if (!more) {
            b->failed = true;
            return;
        }
        b->s = more;
        b->cap = cap;
    }
    memcpy(b->s + b->len, s, n * sizeof(wchar_t));
    b->len += n;
    b->s[b->len] = 0;
}

static void vxh_putc(vxh_wbuf *b, wchar_t c, size_t times) {
    while (times-- > 0) vxh_put(b, &c, 1);
}

// Adds [arg] to the command line in [b], quoted so that the child's
// CommandLineToArgvW, and the C library's own parsing, give it back as it
// is. The program's name is parsed by other rules, without backslash
// escapes, and can't hold a quote.
static void vxh_quote(vxh_wbuf *b, const wchar_t *arg, bool first) {
    if (b->len > 0) vxh_putc(b, L' ', 1);
    bool plain = *arg != 0 && !wcspbrk(arg, L" \t\n\v\"");
    if (plain) {
        vxh_put(b, arg, wcslen(arg));
        return;
    }
    vxh_putc(b, L'"', 1);
    if (first) {
        vxh_put(b, arg, wcslen(arg));
    } else {
        for (const wchar_t *c = arg;; c++) {
            size_t slashes = 0;
            while (*c == L'\\') {
                slashes++;
                c++;
            }
            if (*c == 0) {
                // Doubled, so the closing quote stays a quote.
                vxh_putc(b, L'\\', slashes * 2);
                break;
            }
            if (*c == L'"') {
                vxh_putc(b, L'\\', slashes * 2 + 1);
            } else {
                vxh_putc(b, L'\\', slashes);
            }
            vxh_putc(b, *c, 1);
        }
    }
    vxh_putc(b, L'"', 1);
}

// Returns the length of the name of the "NAME=value" entry [e]. A name
// may start with `=`, as the entries that hold each drive's folder do.
static size_t vxh_name_len(const wchar_t *e) {
    const wchar_t *eq = wcschr(e + 1, L'=');
    return eq ? (size_t)(eq - e) : wcslen(e);
}

// Reports whether the entries [a] and [b] name the same variable, which
// Windows compares without case.
static bool vxh_same_name(const wchar_t *a, const wchar_t *b) {
    size_t la = vxh_name_len(a), lb = vxh_name_len(b);
    return CompareStringOrdinal(a, (int)la, b, (int)lb, TRUE) == CSTR_EQUAL;
}

static int vxh_by_name(const void *x, const void *y) {
    const wchar_t *a = *(const wchar_t *const *)x, *b = *(const wchar_t *const *)y;
    return CompareStringOrdinal(a, (int)vxh_name_len(a), b, (int)vxh_name_len(b), TRUE) - CSTR_EQUAL;
}

// Returns the environment block of a child, sorted by name as Windows
// asks: this program's variables unless [clear] is set, with the entries
// of [env] added or replacing. A cleared environment keeps SystemRoot
// unless [env] sets it, since system libraries such as Winsock fail to
// load without it. Stores the PATH the block holds, or NULL, in [*path],
// pointing into the block.
static wchar_t *vxh_environment(const char **env, bool clear, const wchar_t **path) {
    size_t m = 0;
    while (env[m]) m++;
    wchar_t **mine = calloc(m + 1, sizeof(wchar_t *));
    wchar_t *own = GetEnvironmentStringsW();
    size_t n = 0;
    for (const wchar_t *e = own; e && *e; e += wcslen(e) + 1) n++;
    const wchar_t **all = calloc(n + m + 2, sizeof(wchar_t *));
    wchar_t *block = NULL;
    if (!mine || !all) goto done;
    for (size_t i = 0; i < m; i++) {
        if (!(mine[i] = vxh_wide(env[i]))) goto done;
    }
    size_t k = 0;
    for (const wchar_t *e = own; e && *e; e += wcslen(e) + 1) {
        bool keep = !clear || vxh_same_name(e, L"SystemRoot=");
        for (size_t i = 0; i < m && keep; i++) keep = !vxh_same_name(e, mine[i]);
        if (keep) all[k++] = e;
    }
    // Windows compares names without case: of two entries that differ
    // only in case, the later one is kept.
    for (size_t i = 0; i < m; i++) {
        bool later = false;
        for (size_t j = i + 1; j < m && !later; j++) later = vxh_same_name(mine[i], mine[j]);
        if (!later) all[k++] = mine[i];
    }
    qsort(all, k, sizeof(wchar_t *), vxh_by_name);
    vxh_wbuf b = {0};
    for (size_t i = 0; i < k; i++) vxh_put(&b, all[i], wcslen(all[i]) + 1);
    if (k == 0) vxh_putc(&b, 0, 1);
    vxh_putc(&b, 0, 1);
    if (b.failed) {
        free(b.s);
        goto done;
    }
    block = b.s;
    *path = NULL;
    for (const wchar_t *e = block; *e; e += wcslen(e) + 1) {
        if (vxh_same_name(e, L"PATH=")) *path = e + 5;
    }
done:
    if (mine) {
        for (size_t i = 0; i < m; i++) free(mine[i]);
    }
    free(mine);
    free(all);
    if (own) FreeEnvironmentStringsW(own);
    return block;
}

// Reports whether [path] is a file, not a folder.
static bool vxh_is_file(const wchar_t *path) {
    DWORD a = GetFileAttributesW(path);
    return a != INVALID_FILE_ATTRIBUTES && !(a & FILE_ATTRIBUTE_DIRECTORY);
}

// Returns the file [path] names, trying it with .exe added first when its
// name has no extension, as a malloc'd string, or NULL.
static wchar_t *vxh_try(const wchar_t *path, bool *oom) {
    size_t n = wcslen(path);
    const wchar_t *base = path;
    for (const wchar_t *c = path; *c; c++) {
        if (*c == L'\\' || *c == L'/') base = c + 1;
    }
    wchar_t *full = malloc((n + 5) * sizeof(wchar_t));
    if (!full) {
        *oom = true;
        return NULL;
    }
    memcpy(full, path, (n + 1) * sizeof(wchar_t));
    if (!wcschr(base, L'.')) {
        memcpy(full + n, L".exe", 5 * sizeof(wchar_t));
        if (vxh_is_file(full)) return full;
        full[n] = 0;
    }
    if (vxh_is_file(full)) return full;
    free(full);
    return NULL;
}

// Reports whether [name] is a path, not a name to look up in the PATH.
static bool vxh_is_path(const wchar_t *name) {
    return wcschr(name, L'/') || wcschr(name, L'\\') || (name[0] && name[1] == L':');
}

// Reports and returns true when [s], the [what] of a program to start,
// isn't valid UTF-8, which Windows can't be given.
static bool vxh_bad_text(const char *s, const char *what) {
    if (MultiByteToWideChar(CP_UTF8, MB_ERR_INVALID_CHARS, s, -1, NULL, 0) > 0) return false;
    char msg[200];
    snprintf(msg, sizeof msg, "can't start the program: its %s isn't valid UTF-8", what);
    vxh_fail(VXH_P_OTHER, msg);
    return true;
}

// Returns the program file [name] runs from, as a malloc'd string, or
// NULL with the reason set. A path is taken from the folder [dir] when it
// is relative and [dir] is given, as the child would see it; a name is
// looked up in the folders of [path].
static wchar_t *vxh_look_up(const char *utf8, const wchar_t *name, const wchar_t *path, const wchar_t *dir) {
    char msg[300];
    bool oom = false;
    if (vxh_is_path(name)) {
        wchar_t *joined = NULL;
        bool absolute = name[0] == L'\\' || name[0] == L'/' || (name[0] && name[1] == L':');
        if (dir && !absolute) {
            size_t dl = wcslen(dir), nl = wcslen(name);
            if (!(joined = malloc((dl + nl + 2) * sizeof(wchar_t)))) goto oom;
            memcpy(joined, dir, dl * sizeof(wchar_t));
            joined[dl] = L'\\';
            memcpy(joined + dl + 1, name, (nl + 1) * sizeof(wchar_t));
        }
        wchar_t *found = vxh_try(joined ? joined : name, &oom);
        free(joined);
        if (found) return found;
        if (oom) goto oom;
        snprintf(msg, sizeof msg, "can't run %s: %s", utf8, strerror(ENOENT));
        vxh_fail(VXH_P_NOT_FOUND, msg);
        return NULL;
    }
    wchar_t sys[MAX_PATH];
    if (!path) {
        UINT n = GetSystemDirectoryW(sys, MAX_PATH);
        path = n > 0 && n < MAX_PATH ? sys : L"";
    }
    size_t nlen = wcslen(name);
    for (const wchar_t *p = path; *p;) {
        const wchar_t *end = wcschr(p, L';');
        size_t dlen = end ? (size_t)(end - p) : wcslen(p);
        const wchar_t *d = p;
        // An entry may be quoted, and an empty one is skipped, as Windows
        // does.
        if (dlen >= 2 && d[0] == L'"' && d[dlen - 1] == L'"') {
            d++;
            dlen -= 2;
        }
        if (dlen > 0) {
            wchar_t *full = malloc((dlen + nlen + 2) * sizeof(wchar_t));
            if (!full) goto oom;
            memcpy(full, d, dlen * sizeof(wchar_t));
            size_t at = dlen;
            if (full[at - 1] != L'\\' && full[at - 1] != L'/') full[at++] = L'\\';
            memcpy(full + at, name, (nlen + 1) * sizeof(wchar_t));
            wchar_t *found = vxh_try(full, &oom);
            free(full);
            if (found) return found;
            if (oom) goto oom;
        }
        if (!end) break;
        p = end + 1;
    }
    snprintf(msg, sizeof msg, "%s isn't on the PATH", utf8);
    vxh_fail(VXH_P_NOT_FOUND, msg);
    return NULL;
oom:
    vxh_fail(VXH_P_OTHER, "out of memory");
    return NULL;
}

// Reports whether [path] ends in [ext], without case.
static bool vxh_has_ext(const wchar_t *path, const wchar_t *ext) {
    size_t n = wcslen(path), e = wcslen(ext);
    return n >= e && CompareStringOrdinal(path + n - e, (int)e, ext, (int)e, TRUE) == CSTR_EQUAL;
}

// Starts Winsock once.
static bool vxh_wsa(void) {
    static atomic_int state; // 0 not yet, 1 started, 2 failed
    int s = atomic_load(&state);
    if (s == 0) {
        WSADATA d;
        s = WSAStartup(MAKEWORD(2, 2), &d) == 0 ? 1 : 2;
        atomic_store(&state, s);
    }
    return s == 1;
}

static SOCKET vxh_socket(void) {
    return WSASocketW(AF_INET, SOCK_STREAM, IPPROTO_TCP, NULL, 0, WSA_FLAG_NO_HANDLE_INHERIT);
}

// Makes a connected pair of loopback sockets that children don't inherit.
// Of two connections to the listener, only the one from [s[0]] is taken.
static int vxh_socketpair(SOCKET s[2]) {
    s[0] = s[1] = INVALID_SOCKET;
    SOCKET l = vxh_socket();
    if (l == INVALID_SOCKET) return -1;
    struct sockaddr_in a, mine, peer;
    memset(&a, 0, sizeof a);
    a.sin_family = AF_INET;
    a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    int len = sizeof a;
    BOOL one = TRUE;
    setsockopt(l, SOL_SOCKET, SO_EXCLUSIVEADDRUSE, (const char *)&one, sizeof one);
    if (bind(l, (struct sockaddr *)&a, sizeof a) != 0 || getsockname(l, (struct sockaddr *)&a, &len) != 0 || listen(l, 4) != 0) goto fail;
    s[0] = vxh_socket();
    if (s[0] == INVALID_SOCKET || connect(s[0], (struct sockaddr *)&a, sizeof a) != 0) goto fail;
    len = sizeof mine;
    if (getsockname(s[0], (struct sockaddr *)&mine, &len) != 0) goto fail;
    for (;;) {
        len = sizeof peer;
        s[1] = accept(l, (struct sockaddr *)&peer, &len);
        if (s[1] == INVALID_SOCKET) goto fail;
        if (peer.sin_port == mine.sin_port && peer.sin_addr.s_addr == mine.sin_addr.s_addr) break;
        closesocket(s[1]);
    }
    SetHandleInformation((HANDLE)s[1], HANDLE_FLAG_INHERIT, 0);
    for (int i = 0; i < 2; i++) setsockopt(s[i], IPPROTO_TCP, TCP_NODELAY, (const char *)&one, sizeof one);
    closesocket(l);
    return 0;
fail:;
    int e = WSAGetLastError();
    closesocket(l);
    for (int i = 0; i < 2; i++) {
        if (s[i] != INVALID_SOCKET) closesocket(s[i]);
        s[i] = INVALID_SOCKET;
    }
    WSASetLastError(e);
    return -1;
}

static void vxh_nonblock(SOCKET s) {
    u_long on = 1;
    ioctlsocket(s, FIONBIO, &on);
}

static DWORD WINAPI vxh_waiter(void *arg);
static DWORD WINAPI vxh_out_relay(void *arg);

// Starts [fn] on a thread with a small stack; false when it can't. Tests
// build with VXH_FAULT_NO_WAITER or VXH_FAULT_NO_RELAY to make the waiter
// or the output relays fail to start.
static bool vxh_thread(LPTHREAD_START_ROUTINE fn, void *arg) {
#ifdef VXH_FAULT_NO_WAITER
    if (fn == vxh_waiter) return false;
#endif
#ifdef VXH_FAULT_NO_RELAY
    if (fn == vxh_out_relay) return false;
#endif
    HANDLE t = CreateThread(NULL, 64 * 1024, fn, arg, STACK_SIZE_PARAM_IS_A_RESERVATION, NULL);
    if (!t) return false;
    CloseHandle(t);
    return true;
}

// Returns the Linux number of the signal that stops a program on Linux
// for the fault Windows ended one with, as its exit code [code], or 0 when
// the code is an ordinary exit.
static int vxh_crash_signal(DWORD code) {
    switch (code) {
    case 0xC0000005: // access violation
    case 0xC00000FD: // stack overflow
        return 11;   // SIGSEGV
    case 0xC0000006: // in-page error: a mapped file couldn't be read
        return 7;    // SIGBUS
    case 0xC000001D: // illegal instruction
    case 0xC0000096: // privileged instruction
        return 4;    // SIGILL
    case 0xC000008C: // array bounds exceeded
    case 0xC000008D: // float denormal operand
    case 0xC000008E: // float divide by zero
    case 0xC000008F: // float inexact result
    case 0xC0000090: // float invalid operation
    case 0xC0000091: // float overflow
    case 0xC0000092: // float stack check
    case 0xC0000093: // float underflow
    case 0xC0000094: // integer divide by zero
    case 0xC0000095: // integer overflow
        return 8;    // SIGFPE
    case 0xC0000409: // fail fast, as abort() ends a program
        return 6;    // SIGABRT
    case 0x80000003: // breakpoint
        return 5;    // SIGTRAP
    case 0xC000013A: // ended by Ctrl-C
        return 2;    // SIGINT
    }
    return 0;
}

// Waits for the child of [arg] to exit and records how it ended. A child
// killed through [vxh_proc_kill] reads as stopped by the signal sent, and
// one that crashed as stopped by the signal of its fault, with code 128
// plus that signal's number, as on Linux.
static DWORD WINAPI vxh_waiter(void *arg) {
    vxh_proc *p = arg;
    WaitForSingleObject(p->proc, INFINITE);
    DWORD code = 0;
    bool known = GetExitCodeProcess(p->proc, &code);
    AcquireSRWLockExclusive(&p->mu);
    p->code = known ? (int64_t)code : -1;
    if (p->sent && p->code == 128 + p->sent) {
        p->signal = p->sent;
    } else if (known && vxh_crash_signal(code)) {
        p->signal = vxh_crash_signal(code);
        p->code = 128 + p->signal;
    }
    p->done = true;
    ReleaseSRWLockExclusive(&p->mu);
    vxh_abort(&p->exit_w);
    vxh_unref(p);
    return 0;
}

// The two ends a relay thread copies between, and for stdin its child.
typedef struct {
    HANDLE pipe;
    SOCKET sock;
    vxh_proc *p;
} vxh_relay;

// Copies what the child prints to one of its output pipes into the socket
// this side reads, until the child closes the pipe or this side closes
// the socket, after which the child's writes fail.
static DWORD WINAPI vxh_out_relay(void *arg) {
    vxh_relay r = *(vxh_relay *)arg;
    free(arg);
    char buf[16384];
    DWORD n;
    bool open = true;
    while (open && ReadFile(r.pipe, buf, sizeof buf, &n, NULL)) {
        for (DWORD off = 0; off < n;) {
            int w = send(r.sock, buf + off, (int)(n - off), 0);
            if (w <= 0) {
                open = false;
                break;
            }
            off += (DWORD)w;
        }
    }
    CloseHandle(r.pipe);
    if (open) {
        shutdown(r.sock, SD_SEND);
        closesocket(r.sock);
    } else {
        vxh_abort(&r.sock);
    }
    return 0;
}

// Writes the [n] bytes at [buf] to the overlapped pipe [h], waiting for
// them on the event [ev]; false once the child has closed it.
static bool vxh_write_pipe(HANDLE h, HANDLE ev, const char *buf, DWORD n) {
    while (n > 0) {
        OVERLAPPED ov;
        memset(&ov, 0, sizeof ov);
        ov.hEvent = ev;
        DWORD w = 0;
        if (!WriteFile(h, buf, n, NULL, &ov) && GetLastError() != ERROR_IO_PENDING) return false;
        if (!GetOverlappedResult(h, &ov, &w, TRUE)) return false;
        buf += w;
        n -= w;
    }
    return true;
}

// Copies what this side writes to the socket into the child's stdin pipe,
// until this side closes the socket, which closes the pipe, or the child
// closes it, which resets the socket so this side's writes fail.
static DWORD WINAPI vxh_in_relay(void *arg) {
    vxh_relay r = *(vxh_relay *)arg;
    free(arg);
    char buf[16384];
    HANDLE ev = CreateEventW(NULL, TRUE, FALSE, NULL);
    for (bool open = ev != NULL; open;) {
        int n = recv(r.sock, buf, sizeof buf, 0);
        open = n > 0 && vxh_write_pipe(r.pipe, ev, buf, (DWORD)n);
    }
    if (ev) CloseHandle(ev);
    AcquireSRWLockExclusive(&r.p->mu);
    r.p->in_pipe = NULL;
    ReleaseSRWLockExclusive(&r.p->mu);
    CloseHandle(r.pipe);
    vxh_abort(&r.sock);
    vxh_unref(r.p);
    return 0;
}

// Makes the pipe of a child's stdin: [*child], which the child inherits
// and reads, and [*mine], an overlapped handle, so that checking whether
// the child still reads it never waits behind a write in progress.
static bool vxh_in_pipe(HANDLE *child, HANDLE *mine) {
    static atomic_long count;
    wchar_t name[96];
    _snwprintf(name, 96, L"\\\\.\\pipe\\vex-process-%lu-%ld", (unsigned long)GetCurrentProcessId(), (long)atomic_fetch_add(&count, 1));
    *mine = CreateNamedPipeW(name, PIPE_ACCESS_DUPLEX | FILE_FLAG_OVERLAPPED | FILE_FLAG_FIRST_PIPE_INSTANCE,
                             PIPE_TYPE_BYTE | PIPE_READMODE_BYTE | PIPE_WAIT | PIPE_REJECT_REMOTE_CLIENTS, 1, 65536, 65536, 0, NULL);
    if (*mine == INVALID_HANDLE_VALUE) {
        *mine = NULL;
        return false;
    }
    SECURITY_ATTRIBUTES sa = {sizeof sa, NULL, TRUE};
    *child = CreateFileW(name, GENERIC_READ | FILE_WRITE_ATTRIBUTES, 0, &sa, OPEN_EXISTING, 0, NULL);
    if (*child == INVALID_HANDLE_VALUE) {
        DWORD e = GetLastError();
        CloseHandle(*mine);
        *child = *mine = NULL;
        SetLastError(e);
        return false;
    }
    return true;
}

// The ways a child's stream can be set up, the cases of the Vex Stdio.
enum { VXH_INHERIT, VXH_PIPE, VXH_DISCARD };

// Opens the handle the child inherits as its stream [i] in [mode], 0 for
// stdin, and for a pipe this side's end of it in [*mine]. NULL when it
// fails.
static HANDLE vxh_stream(int i, int64_t mode, HANDLE *mine) {
    *mine = NULL;
    HANDLE h = NULL, self = GetCurrentProcess();
    if (mode == VXH_INHERIT) {
        HANDLE std = GetStdHandle(i == 0 ? STD_INPUT_HANDLE : i == 1 ? STD_OUTPUT_HANDLE : STD_ERROR_HANDLE);
        if (std && std != INVALID_HANDLE_VALUE && DuplicateHandle(self, std, self, &h, 0, TRUE, DUPLICATE_SAME_ACCESS)) return h;
        // Without a stream of its own to share, the child gets the null
        // device.
        mode = VXH_DISCARD;
    }
    if (mode == VXH_DISCARD) {
        SECURITY_ATTRIBUTES sa = {sizeof sa, NULL, TRUE};
        h = CreateFileW(L"NUL", i == 0 ? GENERIC_READ : GENERIC_WRITE, FILE_SHARE_READ | FILE_SHARE_WRITE, &sa, OPEN_EXISTING, 0, NULL);
        return h == INVALID_HANDLE_VALUE ? NULL : h;
    }
    if (i == 0) return vxh_in_pipe(&h, mine) ? h : NULL;
    if (!CreatePipe(mine, &h, NULL, 65536)) {
        *mine = NULL;
        return NULL;
    }
    SetHandleInformation(h, HANDLE_FLAG_INHERIT, HANDLE_FLAG_INHERIT);
    return h;
}

// Ends the child of [p], started but not to be returned: terminates it,
// closes this side's sockets so the relay threads already running stop,
// and drops the reference start holds, so [p] is freed once the last relay
// lets go of it.
static void vxh_undo(vxh_proc *p) {
    TerminateProcess(p->proc, 1);
    WaitForSingleObject(p->proc, INFINITE);
    for (int i = 0; i < 3; i++) vxh_abort(&p->fds[i]);
    vxh_abort(&p->exit_fd);
    vxh_abort(&p->exit_w);
    vxh_unref(p);
}

// Starts the program [argv] with the extra environment entries [env],
// replacing this program's environment when [clear] is set, in the folder
// [dir] or this program's, and its stdin, stdout and stderr set up as
// [in], [out] and [err] say. The child inherits only those three handles.
vxh_proc *vxh_proc_start(const char **argv, const char **env, bool clear, const char *dir, int64_t in, int64_t out, int64_t err, bool pty) {
    if (pty) {
        vxh_fail(VXH_P_OTHER, "vex:process can't start programs on a pseudo-terminal on Windows");
        return NULL;
    }
    if (!vxh_wsa()) {
        vxh_fail(VXH_P_OTHER, "can't start Winsock");
        return NULL;
    }
    char msg[600];
    vxh_proc *p = NULL;
    wchar_t *wdir = NULL, *full_dir = NULL, *name = NULL, *file = NULL, *envp = NULL;
    vxh_wbuf cmd = {0};
    HANDLE child[3] = {NULL, NULL, NULL}, mine[3] = {NULL, NULL, NULL};
    SOCKET socks[3][2] = {{INVALID_SOCKET, INVALID_SOCKET}, {INVALID_SOCKET, INVALID_SOCKET}, {INVALID_SOCKET, INVALID_SOCKET}};
    SOCKET exits[2] = {INVALID_SOCKET, INVALID_SOCKET};
    LPPROC_THREAD_ATTRIBUTE_LIST attrs = NULL;
    PROCESS_INFORMATION pi = {0};
    bool started = false;
    if (dir && vxh_bad_text(dir, "folder")) goto fail;
    for (size_t i = 0; argv[i]; i++) {
        if (vxh_bad_text(argv[i], "argument list")) goto fail;
    }
    for (size_t i = 0; env[i]; i++) {
        if (vxh_bad_text(env[i], "environment")) goto fail;
    }
    if (dir) {
        if (!(wdir = vxh_wide(dir))) goto oom;
        DWORD a = GetFileAttributesW(wdir);
        if (a == INVALID_FILE_ATTRIBUTES || !(a & FILE_ATTRIBUTE_DIRECTORY)) {
            snprintf(msg, sizeof msg, "can't use the folder %s: %s", dir, strerror(a == INVALID_FILE_ATTRIBUTES ? ENOENT : ENOTDIR));
            vxh_fail(VXH_P_OTHER, msg);
            goto fail;
        }
        DWORD n = GetFullPathNameW(wdir, 0, NULL, NULL);
        if (!n || !(full_dir = malloc(n * sizeof(wchar_t))) || !GetFullPathNameW(wdir, n, full_dir, NULL)) goto oom;
    }
    const wchar_t *path = NULL;
    if (!(envp = vxh_environment(env, clear, &path))) goto oom;
    wchar_t *own_path = NULL;
    if (!path) {
        DWORD n = GetEnvironmentVariableW(L"PATH", NULL, 0);
        if (n && (own_path = malloc(n * sizeof(wchar_t))) && GetEnvironmentVariableW(L"PATH", own_path, n)) path = own_path;
    }
    if (!(name = vxh_wide(argv[0]))) {
        free(own_path);
        goto oom;
    }
    file = vxh_look_up(argv[0], name, path, full_dir);
    free(own_path);
    if (!file) goto fail;
    if (vxh_has_ext(file, L".bat") || vxh_has_ext(file, L".cmd")) {
        snprintf(msg, sizeof msg, "can't start the batch file %s directly; start cmd.exe with /c to run it", argv[0]);
        vxh_fail(VXH_P_OTHER, msg);
        goto fail;
    }
    for (size_t i = 0; argv[i]; i++) {
        wchar_t *w = vxh_wide(argv[i]);
        if (!w) goto oom;
        vxh_quote(&cmd, w, i == 0);
        free(w);
    }
    if (cmd.failed) goto oom;
    if (cmd.len >= 32767) {
        vxh_fail(VXH_P_OTHER, "the command line is longer than Windows allows, 32767 characters");
        goto fail;
    }
    if (!(p = calloc(1, sizeof(vxh_proc)))) goto oom;
    p->fds[0] = p->fds[1] = p->fds[2] = p->exit_fd = p->exit_w = INVALID_SOCKET;
    InitializeSRWLock(&p->mu);
    atomic_init(&p->refs, 1);
    int64_t modes[3] = {in, out, err};
    for (int i = 0; i < 3; i++) {
        if (!(child[i] = vxh_stream(i, modes[i], &mine[i]))) goto system;
        if (mine[i] && vxh_socketpair(socks[i]) < 0) goto sockets;
    }
    if (vxh_socketpair(exits) < 0) goto sockets;
    SIZE_T size = 0;
    InitializeProcThreadAttributeList(NULL, 1, 0, &size);
    if (!(attrs = malloc(size))) goto oom;
    if (!InitializeProcThreadAttributeList(attrs, 1, 0, &size)) {
        free(attrs);
        attrs = NULL;
        goto system;
    }
    if (!UpdateProcThreadAttribute(attrs, 0, PROC_THREAD_ATTRIBUTE_HANDLE_LIST, child, sizeof child, NULL, NULL)) goto system;
    STARTUPINFOEXW si;
    memset(&si, 0, sizeof si);
    si.StartupInfo.cb = sizeof si;
    si.StartupInfo.dwFlags = STARTF_USESTDHANDLES;
    si.StartupInfo.hStdInput = child[0];
    si.StartupInfo.hStdOutput = child[1];
    si.StartupInfo.hStdError = child[2];
    si.lpAttributeList = attrs;
    // Text this program printed goes out before the child's. Only stdout
    // and stderr: fflush(NULL) also locks stdin, which input() holds while
    // it waits for a line on another isolate.
    fflush(stdout);
    fflush(stderr);
    if (!CreateProcessW(file, cmd.s, NULL, NULL, TRUE, CREATE_UNICODE_ENVIRONMENT | EXTENDED_STARTUPINFO_PRESENT, envp, full_dir, &si.StartupInfo, &pi)) {
        DWORD e = GetLastError();
        char reason[256];
        vxh_message(e, reason, sizeof reason);
        snprintf(msg, sizeof msg, "can't run %s: %s", argv[0], reason);
        int64_t kind = e == ERROR_FILE_NOT_FOUND || e == ERROR_PATH_NOT_FOUND ? VXH_P_NOT_FOUND
                       : e == ERROR_ACCESS_DENIED || e == ERROR_BAD_EXE_FORMAT || e == ERROR_EXE_MACHINE_TYPE_MISMATCH ? VXH_P_DENIED
                                                                                                                         : VXH_P_OTHER;
        vxh_fail(kind, msg);
        goto fail;
    }
    started = true;
    CloseHandle(pi.hThread);
    p->proc = pi.hProcess;
    p->pid = pi.dwProcessId;
    for (int i = 0; i < 3; i++) {
        CloseHandle(child[i]);
        child[i] = NULL;
    }
    // The relays: each takes its pipe end and the far socket.
    for (int i = 0; i < 3; i++) {
        if (!mine[i]) continue;
        vxh_relay *r = malloc(sizeof *r);
        if (!r) goto threads;
        *r = (vxh_relay){mine[i], socks[i][1], p};
        if (i == 0) {
            p->in_pipe = mine[0];
            atomic_fetch_add(&p->refs, 1);
        }
        if (!vxh_thread(i == 0 ? vxh_in_relay : vxh_out_relay, r)) {
            free(r);
            if (i == 0) {
                p->in_pipe = NULL;
                atomic_fetch_sub(&p->refs, 1);
            }
            goto threads;
        }
        mine[i] = NULL;
        socks[i][1] = INVALID_SOCKET;
        p->fds[i] = socks[i][0];
        socks[i][0] = INVALID_SOCKET;
        vxh_nonblock(p->fds[i]);
    }
    p->exit_fd = exits[0];
    p->exit_w = exits[1];
    free(wdir);
    free(full_dir);
    free(name);
    free(file);
    free(envp);
    free(cmd.s);
    DeleteProcThreadAttributeList(attrs);
    free(attrs);
    atomic_fetch_add(&p->refs, 1);
    if (!vxh_thread(vxh_waiter, p)) {
        // Waiting here instead would block this isolate on a child that
        // may itself wait for this side to read its output.
        atomic_fetch_sub(&p->refs, 1);
        vxh_fail(VXH_P_OTHER, "can't start a thread to wait for the program");
        vxh_undo(p);
        return NULL;
    }
    return p;
threads:
    vxh_fail(VXH_P_OTHER, "can't start a thread for the program's streams");
    // A relay already running holds [p]; the child goes with it.
    vxh_undo(p);
    p = NULL;
    started = false;
    goto fail;
sockets:
    vxh_message((DWORD)WSAGetLastError(), msg, sizeof msg);
    {
        char text[600];
        snprintf(text, sizeof text, "can't start %s: %s", argv[0], msg);
        vxh_fail(VXH_P_OTHER, text);
    }
    goto fail;
system:
    vxh_message(GetLastError(), msg, sizeof msg);
    {
        char text[600];
        snprintf(text, sizeof text, "can't start %s: %s", argv[0], msg);
        vxh_fail(VXH_P_OTHER, text);
    }
    goto fail;
oom:
    vxh_fail(VXH_P_OTHER, "out of memory");
fail:
    if (started) {
        TerminateProcess(pi.hProcess, 1);
        WaitForSingleObject(pi.hProcess, INFINITE);
    }
    for (int i = 0; i < 3; i++) {
        if (child[i]) CloseHandle(child[i]);
        if (mine[i]) CloseHandle(mine[i]);
        vxh_abort(&socks[i][0]);
        vxh_abort(&socks[i][1]);
    }
    vxh_abort(&exits[0]);
    vxh_abort(&exits[1]);
    if (attrs) {
        DeleteProcThreadAttributeList(attrs);
        free(attrs);
    }
    free(wdir);
    free(full_dir);
    free(name);
    free(file);
    free(envp);
    free(cmd.s);
    if (p) vxh_proc_free(p);
    return NULL;
}

// Returns the process ID of [p].
int64_t vxh_proc_pid(vxh_proc *p) { return p->pid; }

// Returns the socket of stream [i] of [p], 0 for stdin, or -1 when it
// isn't piped or was closed.
int64_t vxh_proc_fd(vxh_proc *p, int64_t i) { return p->fds[i] == INVALID_SOCKET ? -1 : (int64_t)p->fds[i]; }

// Closes stream [i] of [p].
void vxh_proc_close(vxh_proc *p, int64_t i) { vxh_close_stream(p, i); }

// Returns the socket that becomes readable once the child has exited.
int64_t vxh_proc_exit_fd(vxh_proc *p) { return p->exit_fd == INVALID_SOCKET ? -1 : (int64_t)p->exit_fd; }

// Returns whether the child has exited.
bool vxh_proc_done(vxh_proc *p) {
    AcquireSRWLockShared(&p->mu);
    bool done = p->done;
    ReleaseSRWLockShared(&p->mu);
    return done;
}

// Returns the exit code of the finished child; one that [vxh_proc_kill]
// stopped has 128 plus the signal's number.
int64_t vxh_proc_code(vxh_proc *p) { return p->code; }

// Returns the signal that [vxh_proc_kill] stopped the finished child
// with, or 0.
int64_t vxh_proc_signal(vxh_proc *p) { return p->signal; }

// The numbers of the signals the Vex Signal enum names, in its order, as
// Linux numbers them.
static const int vxh_signals[] = {15, 9, 2, 1, 3, 10, 12};

// Stops the child at once unless it has already exited: Windows has no
// signals, so every one ends it, with the exit code 128 plus the signal's
// number, and the status shows that signal.
void vxh_proc_kill(vxh_proc *p, int64_t which) {
    AcquireSRWLockExclusive(&p->mu);
    int sig = vxh_signals[which];
    if (!p->done && TerminateProcess(p->proc, (UINT)(128 + sig)) && !p->sent) p->sent = sig;
    ReleaseSRWLockExclusive(&p->mu);
}

// Reads up to [len] bytes from stream [i] into [buf]: 0 when none are
// waiting, -1 when it failed, and -2 at the end.
int64_t vxh_proc_read(vxh_proc *p, int64_t i, uint8_t *buf, int64_t len) {
    if (p->fds[i] == INVALID_SOCKET) {
        vxh_fail(VXH_P_CLOSED, "closed");
        return -1;
    }
    int n = recv(p->fds[i], (char *)buf, len > INT32_MAX ? INT32_MAX : (int)len, 0);
    if (n > 0) return n;
    if (n == 0) return -2;
    int e = WSAGetLastError();
    if (e == WSAEWOULDBLOCK || e == WSAEINTR) return 0;
    if (e == WSAECONNRESET || e == WSAECONNABORTED) return -2;
    char reason[256];
    vxh_message((DWORD)e, reason, sizeof reason);
    vxh_fail(VXH_P_OTHER, reason);
    return -1;
}

// Writes as much of the [len] bytes at [buf] to the child's stdin as the
// socket takes now, returning how many it took. Once the child has closed
// its end of the pipe, as it does when it exits, writes fail.
int64_t vxh_proc_write(vxh_proc *p, const uint8_t *buf, int64_t len) {
    if (p->fds[0] == INVALID_SOCKET) {
        vxh_fail(VXH_P_CLOSED, "closed");
        return -1;
    }
    AcquireSRWLockShared(&p->mu);
    DWORD avail;
    bool gone = !p->in_pipe || (!PeekNamedPipe(p->in_pipe, NULL, 0, NULL, &avail, NULL) && GetLastError() == ERROR_BROKEN_PIPE);
    ReleaseSRWLockShared(&p->mu);
    if (gone) {
        vxh_fail(VXH_P_CLOSED, "the program closed its input");
        return -1;
    }
    int n = send(p->fds[0], (const char *)buf, len > INT32_MAX ? INT32_MAX : (int)len, 0);
    if (n >= 0) return n;
    int e = WSAGetLastError();
    if (e == WSAEWOULDBLOCK || e == WSAEINTR) return 0;
    if (e == WSAECONNRESET || e == WSAECONNABORTED || e == WSAESHUTDOWN) {
        vxh_fail(VXH_P_CLOSED, "the program closed its input");
        return -1;
    }
    char reason[256];
    vxh_message((DWORD)e, reason, sizeof reason);
    vxh_fail(VXH_P_OTHER, reason);
    return -1;
}

#else

static const char vxh_unsupported[] = VXH_NO_SPAWN;

void vxh_proc_free(vxh_proc *p) { free(p); }

vxh_proc *vxh_proc_start(const char **argv, const char **env, bool clear, const char *dir, int64_t in, int64_t out, int64_t err, bool pty) {
    (void)argv, (void)env, (void)clear, (void)dir, (void)in, (void)out, (void)err, (void)pty;
    vxh_fail(VXH_P_OTHER, vxh_unsupported);
    return NULL;
}

int64_t vxh_proc_pid(vxh_proc *p) { return p->pid; }
int64_t vxh_proc_fd(vxh_proc *p, int64_t i) { return p->fds[i]; }
void vxh_proc_close(vxh_proc *p, int64_t i) { (void)p, (void)i; }
int64_t vxh_proc_exit_fd(vxh_proc *p) { return p->exit_fd; }
bool vxh_proc_done(vxh_proc *p) { return p->done; }
int64_t vxh_proc_code(vxh_proc *p) { return p->code; }
int64_t vxh_proc_signal(vxh_proc *p) { return p->signal; }
void vxh_proc_kill(vxh_proc *p, int64_t which) { (void)p, (void)which; }

int64_t vxh_proc_read(vxh_proc *p, int64_t i, uint8_t *buf, int64_t len) {
    (void)p, (void)i, (void)buf, (void)len;
    vxh_fail(VXH_P_OTHER, vxh_unsupported);
    return -1;
}

int64_t vxh_proc_write(vxh_proc *p, const uint8_t *buf, int64_t len) {
    (void)p, (void)buf, (void)len;
    vxh_fail(VXH_P_OTHER, vxh_unsupported);
    return -1;
}

#endif
