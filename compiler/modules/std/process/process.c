// The C side of vex:process: child programs started with fork and exec on
// Linux and macOS, with their standard streams piped, inherited or sent to
// /dev/null, or all three on a pseudo-terminal.
//
// Pipes never block on this side; the Vex side waits for them with the
// runtime's loop. A thread of each child's own waits for it to exit,
// reaping only that child, and then closes a pipe whose other end the
// loop watches, so waiting for a child is waiting for a descriptor and
// leaves other children, isolates and os.run alone. Functions return -1
// or NULL when they fail, with the reason in vxh_proc_error and its kind
// in vxh_proc_kind. Windows support is still to come, so there every
// start fails, as it does on iOS, where apps can't start programs.

#if defined(__linux__)
#define _GNU_SOURCE
#elif defined(__APPLE__)
#define _DARWIN_C_SOURCE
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
#if defined(_WIN32)
#define VXH_NO_SPAWN "vex:process can't start programs on Windows yet"
#elif defined(__APPLE__) && TARGET_OS_IPHONE
#define VXH_NO_SPAWN "vex:process can't start programs on iOS"
#endif

#ifndef _WIN32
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
#ifndef _WIN32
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
#endif
    bool done;
    int64_t code, signal;
    atomic_int refs;
} vxh_proc;

#ifndef VXH_NO_SPAWN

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
    // Without a thread the child is waited for here, which blocks.
    if (pthread_create(&t, &attr, vxh_waiter, p) != 0) vxh_waiter(p);
    pthread_attr_destroy(&attr);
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
