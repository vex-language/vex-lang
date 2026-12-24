// The C side of vex:net: TCP and UDP sockets through BSD sockets and
// Winsock, host names resolved on a thread of their own, and TLS clients
// and servers through each system's own stack: OpenSSL's libssl on Linux,
// Secure Transport on Apple systems and SChannel on Windows. Android's NDK
// has no TLS library, so there TLS fails with an error for now.
//
// Sockets never block; the Vex side waits for them with the runtime's
// loop. Reads, writes and handshakes return a count or 0 when done, and
// otherwise one of the VXH_ codes below. A failed call leaves its reason in
// vxh_net_error and its kind in vxh_net_kind.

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

#ifdef _WIN32
#define SECURITY_WIN32
#include <winsock2.h>
#include <ws2tcpip.h>
#include <windows.h>
#include <wincrypt.h>
#include <security.h>
#include <schannel.h>
#include <ncrypt.h>
typedef SOCKET vxh_fd;
#define VXH_BAD INVALID_SOCKET
#else
#include <arpa/inet.h>
#include <fcntl.h>
#include <netdb.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <poll.h>
#include <pthread.h>
#include <signal.h>
#include <sys/socket.h>
#include <sys/types.h>
#include <unistd.h>
typedef int vxh_fd;
#define VXH_BAD (-1)
#endif

#if defined(__APPLE__) && !defined(VX_NET_OPENSSL)
#define VXH_SECURE_TRANSPORT 1
#include <CoreFoundation/CoreFoundation.h>
#include <Security/Security.h>
#include <Security/SecureTransport.h>
// Secure Transport is deprecated, but it is the system's TLS stack that
// works on a socket the program drives itself.
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
#elif !defined(_WIN32)
#define VXH_OPENSSL 1
#include <openssl/err.h>
#include <openssl/pem.h>
#include <openssl/ssl.h>
#include <openssl/x509v3.h>
#endif
#ifdef __ANDROID__
#include <dirent.h>
#endif

#ifndef MSG_NOSIGNAL
#define MSG_NOSIGNAL 0
#endif

// Results besides counts.
#define VXH_ERROR (-1)
#define VXH_EOF (-2)
#define VXH_WANT_READ (-3)
#define VXH_WANT_WRITE (-4)

// The kinds of failure, the cases of the Vex NetError.
enum {
    VXH_K_NONE,
    VXH_K_REFUSED,
    VXH_K_TIMEOUT,
    VXH_K_UNREACHABLE,
    VXH_K_RESET,
    VXH_K_IN_USE,
    VXH_K_DNS,
    VXH_K_TLS,
    VXH_K_CERTIFICATE,
    VXH_K_OTHER,
};

static _Thread_local char vxh_err[256];
static _Thread_local int64_t vxh_kind;

// Returns why the last call failed.
const char *vxh_net_error(void) { return vxh_err; }

// Returns the kind of the last failure, or 0 when the last call only
// had to wait.
int64_t vxh_net_kind(void) { return vxh_kind; }

static void vxh_fail(int64_t kind, const char *msg) {
    vxh_kind = kind;
    snprintf(vxh_err, sizeof vxh_err, "%s", msg);
}

static int vxh_errno(void) {
#ifdef _WIN32
    return WSAGetLastError();
#else
    return errno;
#endif
}

static bool vxh_would_block(int e) {
#ifdef _WIN32
    return e == WSAEWOULDBLOCK || e == WSAEINPROGRESS;
#else
    return e == EAGAIN || e == EWOULDBLOCK || e == EINPROGRESS;
#endif
}

// Records the socket error [e].
static void vxh_fail_code(int e) {
    int64_t kind = VXH_K_OTHER;
#ifdef _WIN32
    switch (e) {
    case WSAECONNREFUSED: kind = VXH_K_REFUSED; break;
    case WSAETIMEDOUT: kind = VXH_K_TIMEOUT; break;
    case WSAENETUNREACH: case WSAEHOSTUNREACH: case WSAENETDOWN: kind = VXH_K_UNREACHABLE; break;
    case WSAECONNRESET: case WSAECONNABORTED: case WSAENETRESET: case WSAESHUTDOWN: kind = VXH_K_RESET; break;
    case WSAEADDRINUSE: kind = VXH_K_IN_USE; break;
    }
    char msg[200];
    DWORD n = FormatMessageA(FORMAT_MESSAGE_FROM_SYSTEM | FORMAT_MESSAGE_IGNORE_INSERTS, NULL, (DWORD)e, MAKELANGID(LANG_ENGLISH, SUBLANG_ENGLISH_US), msg, sizeof msg, NULL);
    while (n > 0 && (msg[n - 1] == '\n' || msg[n - 1] == '\r' || msg[n - 1] == '.')) msg[--n] = 0;
    if (n == 0) snprintf(msg, sizeof msg, "socket error %d", e);
    vxh_fail(kind, msg);
#else
    switch (e) {
    case ECONNREFUSED: kind = VXH_K_REFUSED; break;
    case ETIMEDOUT: kind = VXH_K_TIMEOUT; break;
    case ENETUNREACH: case EHOSTUNREACH: case ENETDOWN: kind = VXH_K_UNREACHABLE; break;
    case ECONNRESET: case ECONNABORTED: case EPIPE: case ENETRESET: kind = VXH_K_RESET; break;
    case EADDRINUSE: kind = VXH_K_IN_USE; break;
    }
    vxh_fail(kind, strerror(e));
#endif
}

static void vxh_fail_last(void) { vxh_fail_code(vxh_errno()); }

// Starts Winsock once, and on other systems stops a write to a closed
// connection from killing the program with SIGPIPE, as OpenSSL writes
// without MSG_NOSIGNAL.
static void vxh_init(void) {
    static atomic_int done;
    if (atomic_load(&done)) return;
#ifdef _WIN32
    WSADATA data;
    WSAStartup(MAKEWORD(2, 2), &data);
#else
    struct sigaction old;
    if (sigaction(SIGPIPE, NULL, &old) == 0 && old.sa_handler == SIG_DFL) signal(SIGPIPE, SIG_IGN);
#endif
    atomic_store(&done, 1);
}

static void vxh_close_fd(vxh_fd fd) {
#ifdef _WIN32
    closesocket(fd);
#else
    close(fd);
#endif
}

static bool vxh_nonblocking(vxh_fd fd) {
#ifdef _WIN32
    u_long on = 1;
    return ioctlsocket(fd, FIONBIO, &on) == 0;
#else
    int flags = fcntl(fd, F_GETFL);
    fcntl(fd, F_SETFD, FD_CLOEXEC);
    return flags >= 0 && fcntl(fd, F_SETFL, flags | O_NONBLOCK) == 0;
#endif
}

// Returns a new non-blocking socket, or VXH_BAD.
static vxh_fd vxh_socket(int family, int type) {
    vxh_init();
    vxh_fd fd = socket(family, type, 0);
    if (fd == VXH_BAD) {
        vxh_fail_last();
        return VXH_BAD;
    }
    if (!vxh_nonblocking(fd)) {
        vxh_fail_last();
        vxh_close_fd(fd);
        return VXH_BAD;
    }
#ifdef SO_NOSIGPIPE
    int on = 1;
    setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &on, sizeof on);
#endif
    return fd;
}

// --- Host names ---

// A lookup of a host's addresses. Names that aren't numeric addresses are
// resolved on a thread, since getaddrinfo blocks, which wakes the Vex side
// through a pipe, or on Windows a loopback UDP socket. The thread and the
// Vex side each hold a reference.
typedef struct vxh_lookup {
    char *host;
    char port[8];
    int socktype;
    bool passive;
    struct addrinfo *res;
    struct sockaddr_storage *addrs;
    int64_t count;
    char msg[200];
    atomic_int done;
    atomic_int refs;
#ifdef _WIN32
    SOCKET wake;
    struct sockaddr_in wake_addr;
#else
    int pipe[2];
#endif
} vxh_lookup;

static void vxh_lookup_unref(vxh_lookup *l) {
    if (atomic_fetch_sub(&l->refs, 1) != 1) return;
    if (l->res) freeaddrinfo(l->res);
    free(l->addrs);
    free(l->host);
#ifdef _WIN32
    if (l->wake != INVALID_SOCKET) closesocket(l->wake);
#else
    if (l->pipe[0] >= 0) close(l->pipe[0]);
    if (l->pipe[1] >= 0) close(l->pipe[1]);
#endif
    free(l);
}

// Resolves the lookup's host, keeping the addresses in order with IPv6
// first for a passive lookup of every interface, which then takes IPv4
// too.
static void vxh_resolve(vxh_lookup *l, int flags) {
    struct addrinfo hints = {0};
    hints.ai_family = AF_UNSPEC;
    hints.ai_socktype = l->socktype;
    hints.ai_flags = flags | (l->passive ? AI_PASSIVE : 0);
#ifdef AI_ADDRCONFIG
    if (!l->passive && !(flags & AI_NUMERICHOST)) hints.ai_flags |= AI_ADDRCONFIG;
#endif
    const char *host = l->host[0] ? l->host : NULL;
    int rc = getaddrinfo(host, l->port, &hints, &l->res);
#ifdef AI_ADDRCONFIG
    // AI_ADDRCONFIG finds nothing on a machine with only loopback.
    if (rc != 0 && (hints.ai_flags & AI_ADDRCONFIG)) {
        hints.ai_flags &= ~AI_ADDRCONFIG;
        rc = getaddrinfo(host, l->port, &hints, &l->res);
    }
#endif
    if (rc != 0) {
        l->res = NULL;
        l->count = -1;
#ifdef _WIN32
        int e = rc;
        DWORD n = FormatMessageA(FORMAT_MESSAGE_FROM_SYSTEM | FORMAT_MESSAGE_IGNORE_INSERTS, NULL, (DWORD)e, MAKELANGID(LANG_ENGLISH, SUBLANG_ENGLISH_US), l->msg, sizeof l->msg, NULL);
        while (n > 0 && (l->msg[n - 1] == '\n' || l->msg[n - 1] == '\r' || l->msg[n - 1] == '.')) l->msg[--n] = 0;
        if (n == 0) snprintf(l->msg, sizeof l->msg, "error %d", e);
#else
        snprintf(l->msg, sizeof l->msg, "%s", rc == EAI_SYSTEM ? strerror(errno) : gai_strerror(rc));
#endif
        return;
    }
    int64_t n = 0;
    for (struct addrinfo *a = l->res; a; a = a->ai_next) {
        if (a->ai_family == AF_INET || a->ai_family == AF_INET6) n++;
    }
    l->addrs = calloc(n ? (size_t)n : 1, sizeof(struct sockaddr_storage));
    if (!l->addrs) {
        l->count = -1;
        snprintf(l->msg, sizeof l->msg, "out of memory");
        return;
    }
    int64_t i = 0;
    for (int pass = 0; pass < 2; pass++) {
        for (struct addrinfo *a = l->res; a; a = a->ai_next) {
            if (a->ai_family != AF_INET && a->ai_family != AF_INET6) continue;
            bool first = l->passive && !l->host[0] ? a->ai_family == AF_INET6 : true;
            if (first != (pass == 0)) continue;
            memcpy(&l->addrs[i++], a->ai_addr, a->ai_addrlen);
        }
    }
    l->count = n;
    if (n == 0) snprintf(l->msg, sizeof l->msg, "no IPv4 or IPv6 address");
}

#ifdef _WIN32
static DWORD WINAPI vxh_lookup_thread(void *arg) {
#else
static void *vxh_lookup_thread(void *arg) {
#endif
    vxh_lookup *l = arg;
    vxh_resolve(l, 0);
    atomic_store(&l->done, 1);
#ifdef _WIN32
    SOCKET s = socket(AF_INET, SOCK_DGRAM, 0);
    if (s != INVALID_SOCKET) {
        sendto(s, "", 1, 0, (struct sockaddr *)&l->wake_addr, sizeof l->wake_addr);
        closesocket(s);
    }
#else
    ssize_t w = write(l->pipe[1], "", 1);
    (void)w;
#endif
    vxh_lookup_unref(l);
    return 0;
}

// Releases the lookup [l]; the collector calls it too.
void vxh_lookup_release(vxh_lookup *l) {
    if (l) vxh_lookup_unref(l);
}

// Starts looking up [host] for [port]: an empty host is every interface
// when [passive], for listening, and the loopback interface otherwise.
// [udp] picks datagram sockets.
vxh_lookup *vxh_lookup_start(const char *host, int64_t port, bool passive, bool udp) {
    vxh_init();
    vxh_lookup *l = calloc(1, sizeof(vxh_lookup));
    if (!l) return NULL;
    l->host = strdup(host);
    snprintf(l->port, sizeof l->port, "%d", (int)port);
    l->socktype = udp ? SOCK_DGRAM : SOCK_STREAM;
    l->passive = passive;
    atomic_store(&l->refs, 1);
#ifdef _WIN32
    l->wake = INVALID_SOCKET;
#else
    l->pipe[0] = l->pipe[1] = -1;
#endif
    // Numeric addresses, and every interface, need no thread.
    if (!host[0]) {
        vxh_resolve(l, 0);
        atomic_store(&l->done, 1);
        return l;
    }
    vxh_resolve(l, AI_NUMERICHOST);
    if (l->count >= 0) {
        atomic_store(&l->done, 1);
        return l;
    }
    l->count = 0;
    l->msg[0] = 0;
    bool started = false;
#ifdef _WIN32
    l->wake = socket(AF_INET, SOCK_DGRAM, 0);
    int len = sizeof l->wake_addr;
    l->wake_addr.sin_family = AF_INET;
    l->wake_addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (l->wake != INVALID_SOCKET && vxh_nonblocking(l->wake) && bind(l->wake, (struct sockaddr *)&l->wake_addr, sizeof l->wake_addr) == 0 &&
        getsockname(l->wake, (struct sockaddr *)&l->wake_addr, &len) == 0) {
        atomic_store(&l->refs, 2);
        HANDLE t = CreateThread(NULL, 256 * 1024, vxh_lookup_thread, l, 0, NULL);
        if (t) {
            CloseHandle(t);
            started = true;
        } else {
            atomic_store(&l->refs, 1);
        }
    }
#else
    if (pipe(l->pipe) == 0) {
        fcntl(l->pipe[0], F_SETFD, FD_CLOEXEC);
        fcntl(l->pipe[1], F_SETFD, FD_CLOEXEC);
        fcntl(l->pipe[0], F_SETFL, O_NONBLOCK);
        atomic_store(&l->refs, 2);
        pthread_t t;
        pthread_attr_t attr;
        pthread_attr_init(&attr);
        pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
        if (pthread_create(&t, &attr, vxh_lookup_thread, l) == 0) {
            started = true;
        } else {
            atomic_store(&l->refs, 1);
        }
        pthread_attr_destroy(&attr);
    }
#endif
    if (!started) {
        // Without a thread the lookup blocks.
        vxh_resolve(l, 0);
        atomic_store(&l->done, 1);
    }
    return l;
}

// Reports whether the lookup has finished.
bool vxh_lookup_done(vxh_lookup *l) { return atomic_load(&l->done) != 0; }

// Returns the descriptor that becomes readable when the lookup finishes.
int64_t vxh_lookup_fd(vxh_lookup *l) {
#ifdef _WIN32
    return (int64_t)l->wake;
#else
    return l->pipe[0];
#endif
}

// Returns the number of addresses found, or -1 when the lookup failed.
int64_t vxh_lookup_count(vxh_lookup *l) { return l->count; }

// Returns why the lookup failed.
const char *vxh_lookup_error(vxh_lookup *l) { return l->msg; }

static socklen_t vxh_addr_len(const struct sockaddr_storage *a) {
    return a->ss_family == AF_INET6 ? sizeof(struct sockaddr_in6) : sizeof(struct sockaddr_in);
}

static _Thread_local char vxh_host_buf[INET6_ADDRSTRLEN + 16];

// Returns the numeric host of [a], without the brackets of IPv6.
static const char *vxh_addr_host(const struct sockaddr_storage *a) {
    vxh_host_buf[0] = 0;
    if (getnameinfo((const struct sockaddr *)a, vxh_addr_len(a), vxh_host_buf, sizeof vxh_host_buf, NULL, 0, NI_NUMERICHOST) != 0) return NULL;
    return vxh_host_buf;
}

static int64_t vxh_addr_port(const struct sockaddr_storage *a) {
    if (a->ss_family == AF_INET6) return ntohs(((const struct sockaddr_in6 *)a)->sin6_port);
    if (a->ss_family == AF_INET) return ntohs(((const struct sockaddr_in *)a)->sin_port);
    return 0;
}

// Returns the numeric host of the [i]th address of [l].
const char *vxh_lookup_host(vxh_lookup *l, int64_t i) { return vxh_addr_host(&l->addrs[i]); }

// --- Certificate checks ---

typedef struct vxh_check vxh_check;

#if !VXH_OPENSSL
// A check of a server's certificate that runs on a thread of its own: the
// system's check may fetch certificates or revocation data over the
// network and block meanwhile, which would stop every task, the
// connect timeout's too. It wakes the Vex side like a lookup does, and the
// thread and the socket each hold a reference. A check embeds it first.
struct vxh_check {
    // Checks the certificate, leaving the failure in vxh_net_error.
    bool (*run)(vxh_check *c);
    void (*free)(vxh_check *c);
    bool ok;
    char err[sizeof vxh_err];
    int64_t kind;
    atomic_int done;
    atomic_int refs;
#ifdef _WIN32
    SOCKET wake;
    struct sockaddr_in wake_addr;
#else
    int pipe[2];
#endif
};

static void vxh_check_unref(vxh_check *c) {
    if (atomic_fetch_sub(&c->refs, 1) != 1) return;
#ifdef _WIN32
    if (c->wake != INVALID_SOCKET) closesocket(c->wake);
#else
    if (c->pipe[0] >= 0) close(c->pipe[0]);
    if (c->pipe[1] >= 0) close(c->pipe[1]);
#endif
    c->free(c);
}

static void vxh_check_run(vxh_check *c) {
    c->ok = c->run(c);
    if (!c->ok) {
        memcpy(c->err, vxh_err, sizeof c->err);
        c->kind = vxh_kind;
    }
    atomic_store(&c->done, 1);
}

#ifdef _WIN32
static DWORD WINAPI vxh_check_thread(void *arg) {
#else
static void *vxh_check_thread(void *arg) {
#endif
    vxh_check *c = arg;
    vxh_check_run(c);
#ifdef _WIN32
    SOCKET s = socket(AF_INET, SOCK_DGRAM, 0);
    if (s != INVALID_SOCKET) {
        sendto(s, "", 1, 0, (struct sockaddr *)&c->wake_addr, sizeof c->wake_addr);
        closesocket(s);
    }
#else
    ssize_t w = write(c->pipe[1], "", 1);
    (void)w;
#endif
    vxh_check_unref(c);
    return 0;
}

// Starts the check [c] on a thread, or runs it now when no thread starts.
static void vxh_check_start(vxh_check *c) {
    atomic_store(&c->refs, 1);
    bool started = false;
#ifdef _WIN32
    c->wake = socket(AF_INET, SOCK_DGRAM, 0);
    int len = sizeof c->wake_addr;
    c->wake_addr.sin_family = AF_INET;
    c->wake_addr.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    if (c->wake != INVALID_SOCKET && vxh_nonblocking(c->wake) && bind(c->wake, (struct sockaddr *)&c->wake_addr, sizeof c->wake_addr) == 0 &&
        getsockname(c->wake, (struct sockaddr *)&c->wake_addr, &len) == 0) {
        atomic_store(&c->refs, 2);
        HANDLE t = CreateThread(NULL, 256 * 1024, vxh_check_thread, c, 0, NULL);
        if (t) {
            CloseHandle(t);
            started = true;
        } else {
            atomic_store(&c->refs, 1);
        }
    }
#else
    c->pipe[0] = c->pipe[1] = -1;
    if (pipe(c->pipe) == 0) {
        fcntl(c->pipe[0], F_SETFD, FD_CLOEXEC);
        fcntl(c->pipe[1], F_SETFD, FD_CLOEXEC);
        fcntl(c->pipe[0], F_SETFL, O_NONBLOCK);
        atomic_store(&c->refs, 2);
        pthread_t t;
        pthread_attr_t attr;
        pthread_attr_init(&attr);
        pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
        if (pthread_create(&t, &attr, vxh_check_thread, c) == 0) {
            started = true;
        } else {
            atomic_store(&c->refs, 1);
        }
        pthread_attr_destroy(&attr);
    }
#endif
    if (!started) vxh_check_run(c);
}

// Returns the descriptor that becomes readable when [c] finishes.
static int64_t vxh_check_fd(vxh_check *c) {
#ifdef _WIN32
    return (int64_t)c->wake;
#else
    return c->pipe[0];
#endif
}
#endif

// --- Sockets ---

typedef struct vxh_tls vxh_tls;
typedef struct vxh_tls_server vxh_tls_server;
static void vxh_tls_end(vxh_tls *t);
static void vxh_server_unref(vxh_tls_server *srv);

// A socket: a TCP connection, a listener or a UDP socket, and the TLS
// session of a connection that has one.
typedef struct vxh_sock {
    vxh_fd fd;
    int family;
    vxh_tls *tls;
    vxh_tls_server *server;         // a TLS listener's certificate and key
    bool handshaking;               // an accepted TLS connection before its handshake
    vxh_check *check;               // the certificate check a client handshake waits for
    struct sockaddr_storage from;   // where the last datagram came from
} vxh_sock;

static vxh_sock *vxh_sock_new(vxh_fd fd, int family) {
    vxh_sock *s = calloc(1, sizeof(vxh_sock));
    if (!s) {
        vxh_close_fd(fd);
        vxh_fail(VXH_K_OTHER, "out of memory");
        return NULL;
    }
    s->fd = fd;
    s->family = family;
    return s;
}

// Closes the socket [s], ending its TLS session with a close notice when
// the socket can take it, and frees it; the collector calls it too.
void vxh_sock_free(vxh_sock *s) {
    if (!s) return;
#if !VXH_OPENSSL
    if (s->check) vxh_check_unref(s->check);
#endif
    if (s->tls) vxh_tls_end(s->tls);
    if (s->server) vxh_server_unref(s->server);
    if (s->fd != VXH_BAD) vxh_close_fd(s->fd);
    free(s);
}

// Returns the descriptor of [s], for waiting, or that of the certificate
// check its handshake waits for.
int64_t vxh_sock_fd(vxh_sock *s) {
#if !VXH_OPENSSL
    if (s->check) return vxh_check_fd(s->check);
#endif
    return (int64_t)s->fd;
}

#if !VXH_OPENSSL
// Returns VXH_WANT_READ while the certificate check of [s] runs, and once
// it has finished, 0 when it passed or VXH_ERROR when it failed.
static int64_t vxh_check_wait(vxh_sock *s) {
    vxh_check *c = s->check;
    if (!c) return 0;
    if (!atomic_load(&c->done)) return VXH_WANT_READ;
    bool ok = c->ok;
    if (!ok) {
        memcpy(vxh_err, c->err, sizeof vxh_err);
        vxh_kind = c->kind;
    }
    s->check = NULL;
    vxh_check_unref(c);
    return ok ? 0 : VXH_ERROR;
}
#endif

// Starts connecting to the [i]th address of [l]. The Vex side waits until
// the socket is writable, then calls vxh_connect_finish.
vxh_sock *vxh_tcp_connect(vxh_lookup *l, int64_t i) {
    struct sockaddr_storage *a = &l->addrs[i];
    vxh_fd fd = vxh_socket(a->ss_family, SOCK_STREAM);
    if (fd == VXH_BAD) return NULL;
    int on = 1;
    setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, (const char *)&on, sizeof on);
    if (connect(fd, (struct sockaddr *)a, vxh_addr_len(a)) != 0 && !vxh_would_block(vxh_errno())) {
        vxh_fail_last();
        vxh_close_fd(fd);
        return NULL;
    }
    return vxh_sock_new(fd, a->ss_family);
}

// Returns 0 once the connection [s] started is made, or -1 when it failed.
int64_t vxh_connect_finish(vxh_sock *s) {
    int e = 0;
    socklen_t len = sizeof e;
    if (getsockopt(s->fd, SOL_SOCKET, SO_ERROR, (char *)&e, &len) != 0) e = vxh_errno();
    if (e != 0) {
        vxh_fail_code(e);
        return VXH_ERROR;
    }
    // A connection that isn't made yet has no peer.
    struct sockaddr_storage peer;
    len = sizeof peer;
    if (getpeername(s->fd, (struct sockaddr *)&peer, &len) != 0) {
        vxh_fail_last();
        return VXH_ERROR;
    }
    return 0;
}

// Binds a socket of [type] to the [i]th address of [l].
static vxh_sock *vxh_bind(vxh_lookup *l, int64_t i, int type) {
    struct sockaddr_storage *a = &l->addrs[i];
    vxh_fd fd = vxh_socket(a->ss_family, type);
    if (fd == VXH_BAD) return NULL;
    int on = 1, off = 0;
#ifdef _WIN32
    (void)on;
    if (type == SOCK_STREAM) setsockopt(fd, SOL_SOCKET, SO_EXCLUSIVEADDRUSE, (const char *)&on, sizeof on);
#else
    if (type == SOCK_STREAM) setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &on, sizeof on);
#endif
    if (a->ss_family == AF_INET6) {
        // Every interface takes IPv4 too.
        bool any = memcmp(&((struct sockaddr_in6 *)a)->sin6_addr, &in6addr_any, sizeof(struct in6_addr)) == 0;
        setsockopt(fd, IPPROTO_IPV6, IPV6_V6ONLY, (const char *)(any ? &off : &on), sizeof on);
    }
    if (bind(fd, (struct sockaddr *)a, vxh_addr_len(a)) != 0) {
        vxh_fail_last();
        vxh_close_fd(fd);
        return NULL;
    }
#ifdef _WIN32
    if (type == SOCK_DGRAM) {
        // Stops an ICMP port unreachable from failing the next receive.
        BOOL no = FALSE;
        DWORD got = 0;
        WSAIoctl(fd, _WSAIOW(IOC_VENDOR, 12), &no, sizeof no, NULL, 0, &got, NULL, NULL);
    }
#endif
    return vxh_sock_new(fd, a->ss_family);
}

// Listens on the [i]th address of [l].
vxh_sock *vxh_tcp_listen(vxh_lookup *l, int64_t i, int64_t backlog) {
    vxh_sock *s = vxh_bind(l, i, SOCK_STREAM);
    if (!s) return NULL;
    if (listen(s->fd, (int)backlog) != 0) {
        vxh_fail_last();
        vxh_sock_free(s);
        return NULL;
    }
    return s;
}

static int64_t vxh_tls_accept(vxh_sock *c, vxh_tls_server *srv);

// Returns the next connection waiting on the listener [s], or NULL with
// vxh_net_kind 0 when none is waiting yet. A TLS listener's connections
// start their handshake on their first read or write.
vxh_sock *vxh_accept(vxh_sock *s) {
    for (;;) {
        vxh_fd fd = accept(s->fd, NULL, NULL);
        if (fd == VXH_BAD) {
            int e = vxh_errno();
#ifndef _WIN32
            if (e == EINTR || e == ECONNABORTED) continue;
#else
            if (e == WSAECONNRESET) continue;
#endif
            if (vxh_would_block(e)) {
                vxh_kind = VXH_K_NONE;
                return NULL;
            }
            vxh_fail_code(e);
            return NULL;
        }
        if (!vxh_nonblocking(fd)) {
            vxh_fail_last();
            vxh_close_fd(fd);
            return NULL;
        }
        int on = 1;
        setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, (const char *)&on, sizeof on);
#ifdef SO_NOSIGPIPE
        setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &on, sizeof on);
#endif
        vxh_sock *c = vxh_sock_new(fd, s->family);
        if (c && s->server && vxh_tls_accept(c, s->server) < 0) {
            vxh_sock_free(c);
            return NULL;
        }
        return c;
    }
}

// Returns the numeric host of the near end of [s], or of the far end when
// [peer] is set.
const char *vxh_sock_host(vxh_sock *s, bool peer) {
    struct sockaddr_storage a;
    socklen_t len = sizeof a;
    int rc = peer ? getpeername(s->fd, (struct sockaddr *)&a, &len) : getsockname(s->fd, (struct sockaddr *)&a, &len);
    return rc == 0 ? vxh_addr_host(&a) : NULL;
}

// Returns the port of the near end of [s], or of the far end when [peer]
// is set.
int64_t vxh_sock_port(vxh_sock *s, bool peer) {
    struct sockaddr_storage a;
    socklen_t len = sizeof a;
    int rc = peer ? getpeername(s->fd, (struct sockaddr *)&a, &len) : getsockname(s->fd, (struct sockaddr *)&a, &len);
    return rc == 0 ? vxh_addr_port(&a) : 0;
}

// Reads up to [n] bytes from the plain socket [fd].
static int64_t vxh_raw_read(vxh_fd fd, uint8_t *buf, int64_t n) {
    if (n > 1 << 30) n = 1 << 30;
    for (;;) {
        int64_t r = recv(fd, (char *)buf, (int)n, 0);
        if (r > 0) return r;
        if (r == 0) return VXH_EOF;
        int e = vxh_errno();
#ifndef _WIN32
        if (e == EINTR) continue;
#endif
        if (vxh_would_block(e)) return VXH_WANT_READ;
        vxh_fail_code(e);
        return VXH_ERROR;
    }
}

// Writes up to [n] bytes to the plain socket [fd].
static int64_t vxh_raw_write(vxh_fd fd, const uint8_t *data, int64_t n) {
    if (n > 1 << 30) n = 1 << 30;
    for (;;) {
        int64_t r = send(fd, (const char *)data, (int)n, MSG_NOSIGNAL);
        if (r >= 0) return r;
        int e = vxh_errno();
#ifndef _WIN32
        if (e == EINTR) continue;
#endif
        if (vxh_would_block(e)) return VXH_WANT_WRITE;
        vxh_fail_code(e);
        return VXH_ERROR;
    }
}

static int64_t vxh_tls_read(vxh_tls *t, uint8_t *buf, int64_t n);
static bool vxh_tls_buffered(vxh_tls *t);
static int64_t vxh_tls_write(vxh_tls *t, const uint8_t *data, int64_t n);
static int64_t vxh_tls_flush(vxh_tls *t);
int64_t vxh_tls_handshake(vxh_sock *s);

// Runs the server handshake of an accepted TLS connection [s] as far as
// it can go now, returning 0 once it is done.
static int64_t vxh_ready(vxh_sock *s) {
    if (!s->handshaking) return 0;
    int64_t r = vxh_tls_handshake(s);
    if (r == 0) s->handshaking = false;
    return r;
}

// Reads up to [n] bytes from the connection [s].
int64_t vxh_read(vxh_sock *s, uint8_t *buf, int64_t n) {
    int64_t r = vxh_ready(s);
    if (r != 0) return r;
    return s->tls ? vxh_tls_read(s->tls, buf, n) : vxh_raw_read(s->fd, buf, n);
}

// Returns whether reading [s] would give something now: bytes, the end of
// the connection or an error.
bool vxh_sock_readable(vxh_sock *s) {
    if (s->fd == VXH_BAD) return false;
    // The TLS session may hold bytes the socket no longer has.
    if (s->tls && !s->handshaking && vxh_tls_buffered(s->tls)) return true;
#ifdef _WIN32
    fd_set set;
    FD_ZERO(&set);
    FD_SET(s->fd, &set);
    struct timeval now = {0, 0};
    return select(0, &set, NULL, NULL, &now) > 0;
#else
    struct pollfd p = {s->fd, POLLIN, 0};
    return poll(&p, 1, 0) > 0;
#endif
}

// Writes up to [n] bytes to the connection [s], returning how many it
// took. Bytes a TLS session took may wait in it until vxh_flush.
int64_t vxh_write(vxh_sock *s, const uint8_t *data, int64_t n) {
    if (n == 0) return 0;
    int64_t r = vxh_ready(s);
    if (r != 0) return r;
    return s->tls ? vxh_tls_write(s->tls, data, n) : vxh_raw_write(s->fd, data, n);
}

// Sends what the connection [s] holds back.
int64_t vxh_flush(vxh_sock *s) {
    int64_t r = vxh_ready(s);
    if (r != 0) return r;
    return s->tls ? vxh_tls_flush(s->tls) : 0;
}

// Binds a UDP socket to the [i]th address of [l].
vxh_sock *vxh_udp_bind(vxh_lookup *l, int64_t i) { return vxh_bind(l, i, SOCK_DGRAM); }

// Sends [data] as one datagram from [s] to the first address of [l] of
// the socket's family.
int64_t vxh_udp_send(vxh_sock *s, vxh_lookup *l, const uint8_t *data, int64_t n) {
    struct sockaddr_storage *to = NULL, mapped;
    for (int64_t i = 0; i < l->count; i++) {
        if (l->addrs[i].ss_family == s->family) {
            to = &l->addrs[i];
            break;
        }
    }
    if (!to && s->family == AF_INET6 && l->count > 0) {
        // An IPv4 address, from a socket bound to every interface.
        struct sockaddr_in *v4 = (struct sockaddr_in *)&l->addrs[0];
        struct sockaddr_in6 *v6 = (struct sockaddr_in6 *)&mapped;
        memset(&mapped, 0, sizeof mapped);
        v6->sin6_family = AF_INET6;
        v6->sin6_port = v4->sin_port;
        v6->sin6_addr.s6_addr[10] = v6->sin6_addr.s6_addr[11] = 0xff;
        memcpy(&v6->sin6_addr.s6_addr[12], &v4->sin_addr, 4);
        to = &mapped;
    }
    if (!to) {
        vxh_fail(VXH_K_UNREACHABLE, s->family == AF_INET6 ? "the socket is IPv6 and the host has no IPv6 address" : "the socket is IPv4 and the host has no IPv4 address");
        return VXH_ERROR;
    }
    for (;;) {
        int64_t r = sendto(s->fd, (const char *)data, (int)n, MSG_NOSIGNAL, (struct sockaddr *)to, vxh_addr_len(to));
        if (r >= 0) return r;
        int e = vxh_errno();
#ifndef _WIN32
        if (e == EINTR) continue;
#endif
        if (vxh_would_block(e)) return VXH_WANT_WRITE;
        vxh_fail_code(e);
        return VXH_ERROR;
    }
}

// Receives one datagram on [s] into [buf], cut to [n] bytes, returning
// its size; vxh_udp_from_host and vxh_udp_from_port tell where it came
// from.
int64_t vxh_udp_recv(vxh_sock *s, uint8_t *buf, int64_t n) {
    if (n > 1 << 30) n = 1 << 30;
    for (;;) {
        socklen_t len = sizeof s->from;
        int64_t r = recvfrom(s->fd, (char *)buf, (int)n, 0, (struct sockaddr *)&s->from, &len);
        if (r >= 0) return r;
        int e = vxh_errno();
#ifdef _WIN32
        if (e == WSAEMSGSIZE) return n;
        if (e == WSAECONNRESET) continue;
#else
        if (e == EINTR) continue;
#endif
        if (vxh_would_block(e)) return VXH_WANT_READ;
        vxh_fail_code(e);
        return VXH_ERROR;
    }
}

// Returns the host the last datagram [s] received came from.
const char *vxh_udp_from_host(vxh_sock *s) {
    struct sockaddr_storage *a = &s->from;
    if (a->ss_family == AF_INET6) {
        // An IPv4 sender to a socket on every interface shows as IPv4.
        struct sockaddr_in6 *v6 = (struct sockaddr_in6 *)a;
        static const uint8_t prefix[12] = {0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff};
        if (memcmp(v6->sin6_addr.s6_addr, prefix, 12) == 0) {
            struct sockaddr_storage v4s;
            memset(&v4s, 0, sizeof v4s);
            struct sockaddr_in *v4 = (struct sockaddr_in *)&v4s;
            v4->sin_family = AF_INET;
            v4->sin_port = v6->sin6_port;
            memcpy(&v4->sin_addr, &v6->sin6_addr.s6_addr[12], 4);
            return vxh_addr_host(&v4s);
        }
    }
    return vxh_addr_host(a);
}

// Returns the port the last datagram [s] received came from.
int64_t vxh_udp_from_port(vxh_sock *s) { return vxh_addr_port(&s->from); }

// --- TLS ---

// Reports whether [host] is a numeric address, which TLS checks against
// the certificate's IP addresses and doesn't send as the server name.
static bool vxh_is_ip(const char *host) {
    struct in6_addr a6;
    struct in_addr a4;
    return inet_pton(AF_INET, host, &a4) == 1 || inet_pton(AF_INET6, host, &a6) == 1;
}

// Reads the whole file at [path] into memory, NUL-terminated.
__attribute__((unused)) static uint8_t *vxh_read_file(const char *path, size_t *size) {
    FILE *f = fopen(path, "rb");
    if (!f) return NULL;
    size_t cap = 4096, n = 0;
    uint8_t *buf = malloc(cap + 1);
    while (buf) {
        size_t got = fread(buf + n, 1, cap - n, f);
        n += got;
        if (n < cap) break;
        cap *= 2;
        uint8_t *more = realloc(buf, cap + 1);
        if (!more) {
            free(buf);
            buf = NULL;
        }
        buf = more;
    }
    fclose(f);
    if (buf) {
        buf[n] = 0;
        *size = n;
    }
    return buf;
}

#if VXH_SECURE_TRANSPORT || defined(_WIN32)
// Decodes the base64 text from [p] to [q] in place, skipping line breaks,
// and returns the number of bytes now at [p].
static size_t vxh_base64(char *p, const char *q) {
    uint8_t *out = (uint8_t *)p;
    size_t n = 0;
    uint32_t acc = 0;
    int bits = 0;
    for (const char *c = p; c < q; c++) {
        int v;
        if (*c >= 'A' && *c <= 'Z') v = *c - 'A';
        else if (*c >= 'a' && *c <= 'z') v = *c - 'a' + 26;
        else if (*c >= '0' && *c <= '9') v = *c - '0' + 52;
        else if (*c == '+') v = 62;
        else if (*c == '/') v = 63;
        else continue;
        acc = acc << 6 | (uint32_t)v;
        bits += 6;
        if (bits >= 8) {
            bits -= 8;
            out[n++] = (uint8_t)(acc >> bits);
        }
    }
    return n;
}

// Calls [add] with the DER bytes of each certificate in the PEM or DER
// file text [text], returning how many it added, or -1 when [add] failed.
static int vxh_each_cert(uint8_t *text, size_t size, bool (*add)(void *, const uint8_t *, size_t), void *ctx) {
    static const char begin[] = "-----BEGIN CERTIFICATE-----", end[] = "-----END CERTIFICATE-----";
    char *p = strstr((char *)text, begin);
    if (!p) return add(ctx, text, size) ? 1 : -1;
    int count = 0;
    while (p) {
        p += sizeof begin - 1;
        char *q = strstr(p, end);
        if (!q) break;
        if (!add(ctx, (uint8_t *)p, vxh_base64(p, q))) return -1;
        count++;
        p = strstr(q + sizeof end - 1, begin);
    }
    return count;
}

// The forms of a private key in a PEM file.
enum { VXH_PKCS8, VXH_SEC1, VXH_PKCS1 };

// Finds the first private key in the PEM file text [text] and decodes it
// in place, setting [*der] and [*n] to its DER bytes. Returns its form,
// or records why there is none and returns -1.
static int vxh_pem_key(uint8_t *text, const char *path, uint8_t **der, size_t *n) {
    static const struct {
        const char *label;
        int form;
    } labels[] = {{"PRIVATE KEY-----", VXH_PKCS8}, {"EC PRIVATE KEY-----", VXH_SEC1}, {"RSA PRIVATE KEY-----", VXH_PKCS1}, {"ENCRYPTED PRIVATE KEY-----", -2}};
    for (char *p = strstr((char *)text, "-----BEGIN "); p; p = strstr(p + 1, "-----BEGIN ")) {
        char *label = p + 11;
        for (size_t i = 0; i < sizeof labels / sizeof *labels; i++) {
            size_t len = strlen(labels[i].label);
            if (strncmp(label, labels[i].label, len) != 0) continue;
            char *body = label + len, *q = strstr(body, "-----END ");
            if (labels[i].form == -2 || (q && strstr(body, "ENCRYPTED") && strstr(body, "ENCRYPTED") < q)) {
                snprintf(vxh_err, sizeof vxh_err, "the key in %s is encrypted; give it unencrypted", path);
                vxh_kind = VXH_K_TLS;
                return -1;
            }
            if (!q) break;
            *der = (uint8_t *)body;
            *n = vxh_base64(body, q);
            return labels[i].form;
        }
    }
    snprintf(vxh_err, sizeof vxh_err, "no private key in %s", path);
    vxh_kind = VXH_K_TLS;
    return -1;
}

// Records that [what] [path] can't be read.
static void vxh_fail_file(const char *what, const char *path) {
    snprintf(vxh_err, sizeof vxh_err, "can't read the %s file %s: %s", what, path, errno ? strerror(errno) : "it is empty");
    vxh_kind = VXH_K_TLS;
}
#endif

#if VXH_OPENSSL

struct vxh_tls {
    SSL *ssl;
    vxh_tls_server *srv;    // the listener's, for a server session
};

// A TLS listener's certificate chain and key, shared with the sessions
// of the connections it accepted.
struct vxh_tls_server {
    SSL_CTX *ctx;
    int refs;
};

// Records the TLS failure of [what], with OpenSSL's reason.
static void vxh_fail_ssl(const char *what) {
    unsigned long e = ERR_get_error();
    char reason[160] = "";
    if (e) ERR_error_string_n(e, reason, sizeof reason);
    ERR_clear_error();
    snprintf(vxh_err, sizeof vxh_err, "%s%s%s", what, reason[0] ? ": " : "", reason);
    vxh_kind = VXH_K_TLS;
}

// Bundles of trusted certificates where Linux distributions keep them,
// for an OpenSSL built with another directory, such as the SDK's.
static const char *vxh_bundles[] = {
    "/etc/ssl/certs/ca-certificates.crt",
    "/etc/pki/tls/certs/ca-bundle.crt",
    "/etc/ssl/ca-bundle.pem",
    "/etc/ssl/cert.pem",
};

#ifdef __ANDROID__
// The system's trusted certificates: those of the Conscrypt module, which
// updates them apart from the system since Android 14, or else the
// system's own. Each file holds one PEM certificate.
static const char *vxh_android_cacerts[] = {
    "/apex/com.android.conscrypt/cacerts",
    "/system/etc/security/cacerts",
};

static X509_STORE *vxh_android_store;
static pthread_once_t vxh_android_once = PTHREAD_ONCE_INIT;

// Loads the system's trusted certificates into [vxh_android_store] once.
static void vxh_android_store_init(void) {
    X509_STORE *store = X509_STORE_new();
    if (!store) return;
    int added = 0;
    for (size_t i = 0; i < sizeof vxh_android_cacerts / sizeof *vxh_android_cacerts && added == 0; i++) {
        DIR *dir = opendir(vxh_android_cacerts[i]);
        if (!dir) continue;
        struct dirent *e;
        while ((e = readdir(dir))) {
            if (e->d_name[0] == '.') continue;
            char path[512];
            snprintf(path, sizeof path, "%s/%s", vxh_android_cacerts[i], e->d_name);
            FILE *f = fopen(path, "r");
            if (!f) continue;
            X509 *cert = PEM_read_X509(f, NULL, NULL, NULL);
            fclose(f);
            if (!cert) continue;
            if (X509_STORE_add_cert(store, cert) == 1) added++;
            X509_free(cert);
        }
        closedir(dir);
    }
    ERR_clear_error();
    vxh_android_store = store;
}

// Returns a new store holding the system's trusted certificates.
static X509_STORE *vxh_android_store_copy(void) {
    X509_STORE *store = X509_STORE_new();
    if (!store || !vxh_android_store) return store;
    STACK_OF(X509) *certs = X509_STORE_get1_all_certs(vxh_android_store);
    for (int i = 0; i < sk_X509_num(certs); i++) X509_STORE_add_cert(store, sk_X509_value(certs, i));
    OSSL_STACK_OF_X509_free(certs);
    return store;
}
#endif

static SSL_CTX *vxh_ctx_new(const char *ca_file, bool verify) {
    SSL_CTX *ctx = SSL_CTX_new(TLS_client_method());
    if (!ctx) return NULL;
    SSL_CTX_set_min_proto_version(ctx, TLS1_2_VERSION);
#ifdef SSL_OP_IGNORE_UNEXPECTED_EOF
    SSL_CTX_set_options(ctx, SSL_OP_IGNORE_UNEXPECTED_EOF);
#endif
    SSL_CTX_set_mode(ctx, SSL_MODE_ACCEPT_MOVING_WRITE_BUFFER | SSL_MODE_ENABLE_PARTIAL_WRITE);
    if (verify) {
#ifdef __ANDROID__
        pthread_once(&vxh_android_once, vxh_android_store_init);
        if (ca_file) {
            // A CA file adds to the store, so it gets a copy of its own.
            X509_STORE *own = vxh_android_store_copy();
            if (own) SSL_CTX_set_cert_store(ctx, own);
        } else if (vxh_android_store) {
            SSL_CTX_set1_cert_store(ctx, vxh_android_store);
        }
#else
        SSL_CTX_set_default_verify_paths(ctx);
        if (!getenv("SSL_CERT_FILE")) {
            for (size_t i = 0; i < sizeof vxh_bundles / sizeof *vxh_bundles; i++) {
                FILE *f = fopen(vxh_bundles[i], "r");
                if (!f) continue;
                fclose(f);
                SSL_CTX_load_verify_locations(ctx, vxh_bundles[i], NULL);
                break;
            }
        }
#endif
        ERR_clear_error();
        if (ca_file && SSL_CTX_load_verify_locations(ctx, ca_file, NULL) != 1) {
            char what[200];
            snprintf(what, sizeof what, "can't load the CA file %s", ca_file);
            vxh_fail_ssl(what);
            SSL_CTX_free(ctx);
            return NULL;
        }
    }
    SSL_CTX_set_verify(ctx, verify ? SSL_VERIFY_PEER : SSL_VERIFY_NONE, NULL);
    return ctx;
}

static SSL_CTX *vxh_default_ctx;
static pthread_once_t vxh_default_once = PTHREAD_ONCE_INIT;

static void vxh_default_init(void) { vxh_default_ctx = vxh_ctx_new(NULL, true); }

// Starts a TLS client session on the connection [s], checking that the
// server's certificate is for [name] unless [verify] is off, and trusting
// the certificates in [ca_file] besides the system's.
int64_t vxh_tls_start(vxh_sock *s, const char *name, const char *ca_file, bool verify) {
    SSL_CTX *ctx;
    if (verify && !ca_file) {
        pthread_once(&vxh_default_once, vxh_default_init);
        ctx = vxh_default_ctx;
        if (ctx) SSL_CTX_up_ref(ctx);
    } else {
        ctx = vxh_ctx_new(ca_file, verify);
    }
    if (!ctx) {
        if (vxh_kind != VXH_K_TLS) vxh_fail_ssl("can't set up TLS");
        return VXH_ERROR;
    }
    SSL *ssl = SSL_new(ctx);
    SSL_CTX_free(ctx);
    if (!ssl) {
        vxh_fail_ssl("can't set up TLS");
        return VXH_ERROR;
    }
    bool ip = vxh_is_ip(name);
    if (!ip) SSL_set_tlsext_host_name(ssl, name);
    if (verify) {
        X509_VERIFY_PARAM *param = SSL_get0_param(ssl);
        if (ip ? X509_VERIFY_PARAM_set1_ip_asc(param, name) != 1 : X509_VERIFY_PARAM_set1_host(param, name, 0) != 1) {
            vxh_fail_ssl("can't set the name to verify");
            SSL_free(ssl);
            return VXH_ERROR;
        }
    }
    SSL_set_fd(ssl, (int)s->fd);
    SSL_set_connect_state(ssl);
    vxh_tls *t = calloc(1, sizeof(vxh_tls));
    if (!t) {
        SSL_free(ssl);
        vxh_fail(VXH_K_OTHER, "out of memory");
        return VXH_ERROR;
    }
    t->ssl = ssl;
    s->tls = t;
    return 0;
}

// Maps the result [r] of an SSL call on [t] to a VXH_ code.
static int64_t vxh_ssl_result(vxh_tls *t, int r, const char *what) {
    int e = SSL_get_error(t->ssl, r);
    switch (e) {
    case SSL_ERROR_WANT_READ: return VXH_WANT_READ;
    case SSL_ERROR_WANT_WRITE: return VXH_WANT_WRITE;
    case SSL_ERROR_ZERO_RETURN: return VXH_EOF;
    case SSL_ERROR_SYSCALL:
        if (ERR_peek_error() == 0) {
            if (errno == 0) return VXH_EOF;
            vxh_fail_code(errno);
            return VXH_ERROR;
        }
        break;
    }
    long v = SSL_get_verify_result(t->ssl);
    if (v != X509_V_OK) {
        ERR_clear_error();
        vxh_fail(VXH_K_CERTIFICATE, X509_verify_cert_error_string(v));
        return VXH_ERROR;
    }
    vxh_fail_ssl(what);
    return VXH_ERROR;
}

// Runs the handshake of the connection [s] as far as it can go now.
int64_t vxh_tls_handshake(vxh_sock *s) {
    ERR_clear_error();
    errno = 0;
    int r = SSL_do_handshake(s->tls->ssl);
    if (r == 1) return 0;
    int64_t code = vxh_ssl_result(s->tls, r, "the TLS handshake failed");
    if (code == VXH_EOF) {
        vxh_fail(VXH_K_TLS, s->tls->srv ? "the TLS handshake failed: the client closed the connection" : "the TLS handshake failed: the server closed the connection");
        return VXH_ERROR;
    }
    return code;
}

static bool vxh_tls_buffered(vxh_tls *t) { return SSL_pending(t->ssl) > 0; }

static int64_t vxh_tls_read(vxh_tls *t, uint8_t *buf, int64_t n) {
    if (n > 1 << 30) n = 1 << 30;
    ERR_clear_error();
    errno = 0;
    int r = SSL_read(t->ssl, buf, (int)n);
    if (r > 0) return r;
    return vxh_ssl_result(t, r, "reading TLS failed");
}

static int64_t vxh_tls_write(vxh_tls *t, const uint8_t *data, int64_t n) {
    if (n > 1 << 30) n = 1 << 30;
    ERR_clear_error();
    errno = 0;
    int r = SSL_write(t->ssl, data, (int)n);
    if (r > 0) return r;
    int64_t code = vxh_ssl_result(t, r, "writing TLS failed");
    if (code == VXH_EOF) {
        vxh_fail(VXH_K_RESET, "the other end closed the connection");
        return VXH_ERROR;
    }
    return code;
}

static int64_t vxh_tls_flush(vxh_tls *t) {
    (void)t;
    return 0;
}

static void vxh_tls_end(vxh_tls *t) {
    ERR_clear_error();
    if (SSL_is_init_finished(t->ssl)) SSL_shutdown(t->ssl);
    SSL_free(t->ssl);
    ERR_clear_error();
    if (t->srv) vxh_server_unref(t->srv);
    free(t);
}

// Loads the certificate chain in [cert_file] and the private key in
// [key_file] for a TLS listener.
static vxh_tls_server *vxh_server_new(const char *cert_file, const char *key_file) {
    SSL_CTX *ctx = SSL_CTX_new(TLS_server_method());
    if (!ctx) {
        vxh_fail_ssl("can't set up TLS");
        return NULL;
    }
    SSL_CTX_set_min_proto_version(ctx, TLS1_2_VERSION);
#ifdef SSL_OP_IGNORE_UNEXPECTED_EOF
    SSL_CTX_set_options(ctx, SSL_OP_IGNORE_UNEXPECTED_EOF);
#endif
    SSL_CTX_set_mode(ctx, SSL_MODE_ACCEPT_MOVING_WRITE_BUFFER | SSL_MODE_ENABLE_PARTIAL_WRITE);
    char what[200];
    ERR_clear_error();
    if (SSL_CTX_use_certificate_chain_file(ctx, cert_file) != 1) {
        snprintf(what, sizeof what, "can't load the certificate file %s", cert_file);
    } else if (SSL_CTX_use_PrivateKey_file(ctx, key_file, SSL_FILETYPE_PEM) != 1) {
        snprintf(what, sizeof what, "can't load the key file %s", key_file);
    } else if (SSL_CTX_check_private_key(ctx) != 1) {
        snprintf(what, sizeof what, "the key in %s isn't the certificate's", key_file);
    } else {
        vxh_tls_server *srv = calloc(1, sizeof(vxh_tls_server));
        if (!srv) {
            SSL_CTX_free(ctx);
            vxh_fail(VXH_K_OTHER, "out of memory");
            return NULL;
        }
        srv->ctx = ctx;
        srv->refs = 1;
        return srv;
    }
    vxh_fail_ssl(what);
    SSL_CTX_free(ctx);
    return NULL;
}

static void vxh_server_unref(vxh_tls_server *srv) {
    if (--srv->refs > 0) return;
    SSL_CTX_free(srv->ctx);
    free(srv);
}

// Starts a TLS server session on the accepted connection [c].
static int64_t vxh_tls_accept(vxh_sock *c, vxh_tls_server *srv) {
    SSL *ssl = SSL_new(srv->ctx);
    vxh_tls *t = ssl ? calloc(1, sizeof(vxh_tls)) : NULL;
    if (!t) {
        if (ssl) SSL_free(ssl);
        vxh_fail_ssl("can't set up TLS");
        return VXH_ERROR;
    }
    SSL_set_fd(ssl, (int)c->fd);
    SSL_set_accept_state(ssl);
    t->ssl = ssl;
    t->srv = srv;
    srv->refs++;
    c->tls = t;
    c->handshaking = true;
    return 0;
}

#elif VXH_SECURE_TRANSPORT

struct vxh_tls {
    SSLContextRef ctx;
    vxh_fd fd;
    char *name;
    CFArrayRef anchors;
    bool verify;
    int64_t blocked;        // VXH_WANT_READ or VXH_WANT_WRITE, when the socket was
    int sys_error;          // the socket error behind a failed read or write
    vxh_tls_server *srv;    // the listener's, for a server session
};

// A TLS listener's identity, its certificate with its private key, and
// the rest of its chain, shared with the sessions it accepted.
struct vxh_tls_server {
    CFArrayRef certs;
    int refs;
};

static OSStatus vxh_st_read(SSLConnectionRef conn, void *data, size_t *len) {
    vxh_tls *t = (vxh_tls *)conn;
    size_t want = *len, got = 0;
    while (got < want) {
        ssize_t r = recv(t->fd, (char *)data + got, want - got, 0);
        if (r > 0) {
            got += (size_t)r;
            continue;
        }
        *len = got;
        if (r == 0) return errSSLClosedGraceful;
        if (errno == EINTR) continue;
        if (vxh_would_block(errno)) {
            t->blocked = VXH_WANT_READ;
            return errSSLWouldBlock;
        }
        t->sys_error = errno;
        return errSSLClosedAbort;
    }
    *len = got;
    return noErr;
}

static OSStatus vxh_st_write(SSLConnectionRef conn, const void *data, size_t *len) {
    vxh_tls *t = (vxh_tls *)conn;
    size_t want = *len, put = 0;
    while (put < want) {
        ssize_t r = send(t->fd, (const char *)data + put, want - put, MSG_NOSIGNAL);
        if (r >= 0) {
            put += (size_t)r;
            continue;
        }
        if (errno == EINTR) continue;
        *len = put;
        if (vxh_would_block(errno)) {
            t->blocked = VXH_WANT_WRITE;
            return errSSLWouldBlock;
        }
        t->sys_error = errno;
        return errSSLClosedAbort;
    }
    *len = put;
    return noErr;
}

// Records the failure [st] of [what].
static void vxh_fail_st(vxh_tls *t, OSStatus st, const char *what) {
    if (t->sys_error) {
        vxh_fail_code(t->sys_error);
        t->sys_error = 0;
        return;
    }
    char reason[160] = "";
    CFStringRef s = SecCopyErrorMessageString(st, NULL);
    if (!s || !CFStringGetCString(s, reason, sizeof reason, kCFStringEncodingUTF8)) snprintf(reason, sizeof reason, "error %d", (int)st);
    if (s) CFRelease(s);
    snprintf(vxh_err, sizeof vxh_err, "%s: %s", what, reason);
    vxh_kind = VXH_K_TLS;
}

static bool vxh_st_add(void *ctx, const uint8_t *der, size_t n) {
    CFDataRef data = CFDataCreate(NULL, der, (CFIndex)n);
    SecCertificateRef cert = data ? SecCertificateCreateWithData(NULL, data) : NULL;
    if (data) CFRelease(data);
    if (!cert) return false;
    CFArrayAppendValue((CFMutableArrayRef)ctx, cert);
    CFRelease(cert);
    return true;
}

int64_t vxh_tls_start(vxh_sock *s, const char *name, const char *ca_file, bool verify) {
    vxh_tls *t = calloc(1, sizeof(vxh_tls));
    if (!t) {
        vxh_fail(VXH_K_OTHER, "out of memory");
        return VXH_ERROR;
    }
    t->fd = s->fd;
    t->verify = verify;
    t->name = strdup(name);
    if (verify && ca_file) {
        size_t size;
        uint8_t *text = vxh_read_file(ca_file, &size);
        CFMutableArrayRef certs = CFArrayCreateMutable(NULL, 0, &kCFTypeArrayCallBacks);
        int n = text ? vxh_each_cert(text, size, vxh_st_add, certs) : -1;
        free(text);
        if (n <= 0) {
            CFRelease(certs);
            snprintf(vxh_err, sizeof vxh_err, "can't load the CA file %s: %s", ca_file, n == 0 || errno == 0 ? "no certificate in it" : strerror(errno));
            vxh_kind = VXH_K_TLS;
            free(t->name);
            free(t);
            return VXH_ERROR;
        }
        t->anchors = certs;
    }
    t->ctx = SSLCreateContext(NULL, kSSLClientSide, kSSLStreamType);
    if (!t->ctx) {
        vxh_fail(VXH_K_TLS, "can't set up TLS");
        if (t->anchors) CFRelease(t->anchors);
        free(t->name);
        free(t);
        return VXH_ERROR;
    }
    SSLSetIOFuncs(t->ctx, vxh_st_read, vxh_st_write);
    SSLSetConnection(t->ctx, t);
    SSLSetProtocolVersionMin(t->ctx, kTLSProtocol12);
    if (!vxh_is_ip(name)) SSLSetPeerDomainName(t->ctx, name, strlen(name));
    // The certificate is checked here, so the system's checks and the
    // extra anchors work the same way.
    SSLSetSessionOption(t->ctx, kSSLSessionOptionBreakOnServerAuth, true);
    s->tls = t;
    return 0;
}

// A check of the server's certificate chain by the system's trust
// evaluation.
typedef struct {
    vxh_check base;
    SecTrustRef trust;
} vxh_st_check;

static bool vxh_st_evaluate(vxh_check *base) {
    vxh_st_check *c = (vxh_st_check *)base;
    CFErrorRef err = NULL;
    bool ok = SecTrustEvaluateWithError(c->trust, &err);
    if (!ok) {
        char reason[200] = "the certificate isn't trusted";
        CFStringRef d = err ? CFErrorCopyDescription(err) : NULL;
        if (d) {
            CFStringGetCString(d, reason, sizeof reason, kCFStringEncodingUTF8);
            CFRelease(d);
        }
        vxh_fail(VXH_K_CERTIFICATE, reason);
    }
    if (err) CFRelease(err);
    return ok;
}

static void vxh_st_check_free(vxh_check *base) {
    vxh_st_check *c = (vxh_st_check *)base;
    CFRelease(c->trust);
    free(c);
}

// Starts checking the server's certificate chain of [s] against the
// system's trust store and the extra anchors, and its name.
static bool vxh_st_trust(vxh_sock *s) {
    vxh_tls *t = s->tls;
    SecTrustRef trust = NULL;
    if (SSLCopyPeerTrust(t->ctx, &trust) != noErr || !trust) {
        vxh_fail(VXH_K_CERTIFICATE, "the server sent no certificate");
        return false;
    }
    CFStringRef host = CFStringCreateWithCString(NULL, t->name, kCFStringEncodingUTF8);
    SecPolicyRef policy = SecPolicyCreateSSL(true, host);
    SecTrustSetPolicies(trust, policy);
    CFRelease(policy);
    if (host) CFRelease(host);
    if (t->anchors) {
        SecTrustSetAnchorCertificates(trust, t->anchors);
        SecTrustSetAnchorCertificatesOnly(trust, false);
    }
    vxh_st_check *c = calloc(1, sizeof(vxh_st_check));
    if (!c) {
        CFRelease(trust);
        vxh_fail(VXH_K_OTHER, "out of memory");
        return false;
    }
    c->base.run = vxh_st_evaluate;
    c->base.free = vxh_st_check_free;
    c->trust = trust;
    s->check = &c->base;
    vxh_check_start(&c->base);
    return true;
}

int64_t vxh_tls_handshake(vxh_sock *s) {
    vxh_tls *t = s->tls;
    int64_t r = vxh_check_wait(s);
    if (r != 0) return r;
    for (;;) {
        t->blocked = VXH_WANT_READ;
        OSStatus st = SSLHandshake(t->ctx);
        if (st == noErr) return 0;
        if (st == errSSLWouldBlock) return t->blocked;
        if (st == errSSLPeerAuthCompleted) {
            if (!t->verify) continue;
            if (!vxh_st_trust(s)) return VXH_ERROR;
            return vxh_tls_handshake(s);
        }
        if (st == errSSLClosedGraceful || st == errSSLClosedNoNotify) {
            vxh_fail(VXH_K_TLS, t->srv ? "the TLS handshake failed: the client closed the connection" : "the TLS handshake failed: the server closed the connection");
            return VXH_ERROR;
        }
        vxh_fail_st(t, st, "the TLS handshake failed");
        return VXH_ERROR;
    }
}

static bool vxh_tls_buffered(vxh_tls *t) {
    size_t n = 0;
    return SSLGetBufferedReadSize(t->ctx, &n) == noErr && n > 0;
}

static int64_t vxh_tls_read(vxh_tls *t, uint8_t *buf, int64_t n) {
    size_t got = 0;
    t->blocked = VXH_WANT_READ;
    OSStatus st = SSLRead(t->ctx, buf, (size_t)n, &got);
    if (got > 0) return (int64_t)got;
    if (st == errSSLWouldBlock) return t->blocked;
    if (st == errSSLClosedGraceful || st == errSSLClosedNoNotify || st == noErr) return VXH_EOF;
    vxh_fail_st(t, st, "reading TLS failed");
    return VXH_ERROR;
}

// Secure Transport encrypts what it takes into a queue and sends what the
// socket accepts. Bytes it took count as written even while some of
// their records wait in the queue; a write that finds the queue still
// full takes nothing and reports that it would block. vxh_tls_flush
// sends the rest.
static int64_t vxh_tls_write(vxh_tls *t, const uint8_t *data, int64_t n) {
    size_t done = 0;
    t->blocked = VXH_WANT_WRITE;
    OSStatus st = SSLWrite(t->ctx, data, (size_t)n, &done);
    if (done > 0) return (int64_t)done;
    if (st == errSSLWouldBlock || st == noErr) return t->blocked;
    vxh_fail_st(t, st, "writing TLS failed");
    return VXH_ERROR;
}

static int64_t vxh_tls_flush(vxh_tls *t) {
    size_t done = 0;
    t->blocked = VXH_WANT_WRITE;
    OSStatus st = SSLWrite(t->ctx, NULL, 0, &done);
    if (st == noErr) return 0;
    if (st == errSSLWouldBlock) return t->blocked;
    vxh_fail_st(t, st, "writing TLS failed");
    return VXH_ERROR;
}

static void vxh_tls_end(vxh_tls *t) {
    SSLSessionState state;
    if (SSLGetSessionState(t->ctx, &state) == noErr && state == kSSLConnected) SSLClose(t->ctx);
    CFRelease(t->ctx);
    if (t->anchors) CFRelease(t->anchors);
    if (t->srv) vxh_server_unref(t->srv);
    free(t->name);
    free(t);
}

// Not in the SDK's headers, but exported by Security.framework since
// macOS 10.5: the one way to pair a certificate with a private key that
// isn't in a keychain.
extern SecIdentityRef SecIdentityCreate(CFAllocatorRef allocator, SecCertificateRef certificate, SecKeyRef privateKey);

// Reads the DER element at [*p], before [end]: returns its tag and sets
// [*body] and [*len] to its contents, moving [*p] past it, or returns -1
// when it is malformed.
static int vxh_der(const uint8_t **p, const uint8_t *end, const uint8_t **body, size_t *len) {
    if (end - *p < 2) return -1;
    int tag = (*p)[0];
    size_t n = (*p)[1];
    const uint8_t *q = *p + 2;
    if (n & 0x80) {
        int k = (int)(n & 0x7f);
        if (k == 0 || k > 4 || end - q < k) return -1;
        n = 0;
        while (k-- > 0) n = n << 8 | *q++;
    }
    if ((size_t)(end - q) < n) return -1;
    *body = q;
    *len = n;
    *p = q + n;
    return tag;
}

// Returns the private key in the DER bytes [der] of the given [form], for
// the certificate [cert], or NULL when it isn't an RSA or EC key.
static SecKeyRef vxh_st_key(const uint8_t *der, size_t n, int form, SecCertificateRef cert) {
    static const uint8_t ec_oid[] = {0x2a, 0x86, 0x48, 0xce, 0x3d, 0x02, 0x01};
    static const uint8_t rsa_oid[] = {0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x01, 0x01};
    const uint8_t *p = der, *body, *v, *alg, *oid;
    size_t len, vlen, alglen, oidlen;
    bool ec = form == VXH_SEC1;
    if (form == VXH_PKCS8) {
        // PrivateKeyInfo: a version, the algorithm and the key it wraps.
        if (vxh_der(&p, der + n, &body, &len) != 0x30) return NULL;
        const uint8_t *q = body, *end = body + len;
        if (vxh_der(&q, end, &v, &vlen) != 0x02 || vxh_der(&q, end, &alg, &alglen) != 0x30) return NULL;
        const uint8_t *a = alg;
        if (vxh_der(&a, alg + alglen, &oid, &oidlen) != 0x06) return NULL;
        if (oidlen == sizeof ec_oid && memcmp(oid, ec_oid, oidlen) == 0) ec = true;
        else if (oidlen != sizeof rsa_oid || memcmp(oid, rsa_oid, oidlen) != 0) return NULL;
        if (vxh_der(&q, end, &der, &n) != 0x04) return NULL;
    }
    CFDataRef data = NULL;
    if (ec) {
        // ECPrivateKey: a version and the private scalar. The public point
        // comes from the certificate.
        p = der;
        const uint8_t *d;
        size_t dlen;
        if (vxh_der(&p, der + n, &body, &len) != 0x30) return NULL;
        const uint8_t *q = body, *end = body + len;
        if (vxh_der(&q, end, &v, &vlen) != 0x02 || vxh_der(&q, end, &d, &dlen) != 0x04) return NULL;
        SecKeyRef pub = SecCertificateCopyKey(cert);
        CFDataRef point = pub ? SecKeyCopyExternalRepresentation(pub, NULL) : NULL;
        if (pub) CFRelease(pub);
        if (!point) return NULL;
        size_t plen = (size_t)CFDataGetLength(point), half = (plen - 1) / 2;
        if (plen < 3 || CFDataGetBytePtr(point)[0] != 4 || dlen > half) {
            CFRelease(point);
            return NULL;
        }
        CFMutableDataRef raw = CFDataCreateMutable(NULL, 0);
        CFDataAppendBytes(raw, CFDataGetBytePtr(point), (CFIndex)plen);
        for (size_t i = dlen; i < half; i++) CFDataAppendBytes(raw, (const UInt8 *)"", 1);
        CFDataAppendBytes(raw, d, (CFIndex)dlen);
        CFRelease(point);
        data = raw;
    } else {
        data = CFDataCreate(NULL, der, (CFIndex)n);
    }
    const void *keys[] = {kSecAttrKeyType, kSecAttrKeyClass};
    const void *values[] = {ec ? kSecAttrKeyTypeECSECPrimeRandom : kSecAttrKeyTypeRSA, kSecAttrKeyClassPrivate};
    CFDictionaryRef attrs = CFDictionaryCreate(NULL, keys, values, 2, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    SecKeyRef key = SecKeyCreateWithData(data, attrs, NULL);
    CFRelease(attrs);
    CFRelease(data);
    return key;
}

static vxh_tls_server *vxh_server_new(const char *cert_file, const char *key_file) {
    size_t size;
    errno = 0;
    uint8_t *text = vxh_read_file(cert_file, &size);
    if (!text || size == 0) {
        free(text);
        vxh_fail_file("certificate", cert_file);
        return NULL;
    }
    CFMutableArrayRef certs = CFArrayCreateMutable(NULL, 0, &kCFTypeArrayCallBacks);
    int count = vxh_each_cert(text, size, vxh_st_add, certs);
    free(text);
    if (count <= 0) {
        CFRelease(certs);
        snprintf(vxh_err, sizeof vxh_err, "can't load the certificate file %s: no certificate in it", cert_file);
        vxh_kind = VXH_K_TLS;
        return NULL;
    }
    errno = 0;
    text = vxh_read_file(key_file, &size);
    if (!text || size == 0) {
        free(text);
        CFRelease(certs);
        vxh_fail_file("key", key_file);
        return NULL;
    }
    uint8_t *der;
    size_t n;
    int form = vxh_pem_key(text, key_file, &der, &n);
    SecCertificateRef leaf = (SecCertificateRef)CFArrayGetValueAtIndex(certs, 0);
    SecKeyRef key = form >= 0 ? vxh_st_key(der, n, form, leaf) : NULL;
    memset(text, 0, size);
    free(text);
    SecIdentityRef id = key ? SecIdentityCreate(NULL, leaf, key) : NULL;
    if (key) CFRelease(key);
    if (!id) {
        if (form >= 0) {
            snprintf(vxh_err, sizeof vxh_err, "can't load the key file %s: it holds no RSA or EC key for the certificate", key_file);
            vxh_kind = VXH_K_TLS;
        }
        CFRelease(certs);
        return NULL;
    }
    CFArraySetValueAtIndex(certs, 0, id);
    CFRelease(id);
    vxh_tls_server *srv = calloc(1, sizeof(vxh_tls_server));
    if (!srv) {
        CFRelease(certs);
        vxh_fail(VXH_K_OTHER, "out of memory");
        return NULL;
    }
    srv->certs = certs;
    srv->refs = 1;
    return srv;
}

static void vxh_server_unref(vxh_tls_server *srv) {
    if (--srv->refs > 0) return;
    CFRelease(srv->certs);
    free(srv);
}

static int64_t vxh_tls_accept(vxh_sock *c, vxh_tls_server *srv) {
    vxh_tls *t = calloc(1, sizeof(vxh_tls));
    if (!t) {
        vxh_fail(VXH_K_OTHER, "out of memory");
        return VXH_ERROR;
    }
    t->fd = c->fd;
    t->ctx = SSLCreateContext(NULL, kSSLServerSide, kSSLStreamType);
    if (!t->ctx || SSLSetCertificate(t->ctx, srv->certs) != noErr) {
        if (t->ctx) CFRelease(t->ctx);
        free(t);
        vxh_fail(VXH_K_TLS, "can't set up TLS");
        return VXH_ERROR;
    }
    SSLSetIOFuncs(t->ctx, vxh_st_read, vxh_st_write);
    SSLSetConnection(t->ctx, t);
    SSLSetProtocolVersionMin(t->ctx, kTLSProtocol12);
    t->srv = srv;
    srv->refs++;
    c->tls = t;
    c->handshaking = true;
    return 0;
}

#elif defined(_WIN32)

#define VXH_TLS_IN 0x8000

struct vxh_tls {
    vxh_fd fd;
    CredHandle cred;
    CtxtHandle ctx;
    bool have_cred, have_ctx, done, eof, need_more;
    bool verify, checked;
    wchar_t name[256];
    char name_a[256];
    HCERTSTORE anchors;
    SecPkgContext_StreamSizes sizes;
    uint8_t in[VXH_TLS_IN];         // bytes received, not yet decrypted
    size_t in_len;
    uint8_t *plain;                 // bytes decrypted, not yet read
    size_t plain_off, plain_len;
    uint8_t *out;                   // bytes to send
    size_t out_off, out_len, out_cap;
    vxh_tls_server *srv;            // the listener's, for a server session
};

// A TLS listener's credentials: its certificate, with its private key
// imported into a key container of its own that is deleted with it,
// shared with the sessions it accepted.
struct vxh_tls_server {
    CredHandle cred;
    PCCERT_CONTEXT cert;
    HCERTSTORE store;
    wchar_t key_name[80];
    int refs;
};

static void vxh_fail_sec(SECURITY_STATUS st, const char *what) {
    char reason[160];
    DWORD n = FormatMessageA(FORMAT_MESSAGE_FROM_SYSTEM | FORMAT_MESSAGE_IGNORE_INSERTS, NULL, (DWORD)st, MAKELANGID(LANG_ENGLISH, SUBLANG_ENGLISH_US), reason, sizeof reason, NULL);
    while (n > 0 && (reason[n - 1] == '\n' || reason[n - 1] == '\r' || reason[n - 1] == '.')) reason[--n] = 0;
    if (n == 0) snprintf(reason, sizeof reason, "error 0x%08lx", (unsigned long)st);
    snprintf(vxh_err, sizeof vxh_err, "%s: %s", what, reason);
    vxh_kind = VXH_K_TLS;
}

static bool vxh_win_add(void *ctx, const uint8_t *der, size_t n) {
    return CertAddEncodedCertificateToStore((HCERTSTORE)ctx, X509_ASN_ENCODING, der, (DWORD)n, CERT_STORE_ADD_USE_EXISTING, NULL);
}

// Queues [n] bytes at [p] to be sent.
static bool vxh_queue(vxh_tls *t, const void *p, size_t n) {
    if (t->out_off > 0 && t->out_off == t->out_len) t->out_off = t->out_len = 0;
    if (t->out_len + n > t->out_cap) {
        size_t cap = t->out_cap ? t->out_cap : 0x4400;
        while (cap < t->out_len + n) cap *= 2;
        uint8_t *more = realloc(t->out, cap);
        if (!more) {
            vxh_fail(VXH_K_OTHER, "out of memory");
            return false;
        }
        t->out = more;
        t->out_cap = cap;
    }
    memcpy(t->out + t->out_len, p, n);
    t->out_len += n;
    return true;
}

// Sends what is queued, returning 0 once it is all sent.
static int64_t vxh_send_queued(vxh_tls *t) {
    while (t->out_off < t->out_len) {
        int64_t r = vxh_raw_write(t->fd, t->out + t->out_off, (int64_t)(t->out_len - t->out_off));
        if (r < 0) return r;
        t->out_off += (size_t)r;
    }
    t->out_off = t->out_len = 0;
    return 0;
}

int64_t vxh_tls_start(vxh_sock *s, const char *name, const char *ca_file, bool verify) {
    vxh_tls *t = calloc(1, sizeof(vxh_tls));
    if (!t) {
        vxh_fail(VXH_K_OTHER, "out of memory");
        return VXH_ERROR;
    }
    t->fd = s->fd;
    t->verify = verify;
    snprintf(t->name_a, sizeof t->name_a, "%s", name);
    MultiByteToWideChar(CP_UTF8, 0, name, -1, t->name, 256);
    t->plain = malloc(VXH_TLS_IN);
    if (!t->plain) {
        free(t);
        vxh_fail(VXH_K_OTHER, "out of memory");
        return VXH_ERROR;
    }
    if (verify && ca_file) {
        size_t size;
        uint8_t *text = vxh_read_file(ca_file, &size);
        t->anchors = CertOpenStore(CERT_STORE_PROV_MEMORY, 0, 0, 0, NULL);
        int n = text && t->anchors ? vxh_each_cert(text, size, vxh_win_add, t->anchors) : -1;
        int e = errno;
        free(text);
        if (n <= 0) {
            snprintf(vxh_err, sizeof vxh_err, "can't load the CA file %s: %s", ca_file, n == 0 || !e ? "no certificate in it" : strerror(e));
            vxh_kind = VXH_K_TLS;
            if (t->anchors) CertCloseStore(t->anchors, 0);
            free(t->plain);
            free(t);
            return VXH_ERROR;
        }
    }
    SCHANNEL_CRED cred = {0};
    cred.dwVersion = SCHANNEL_CRED_VERSION;
    cred.dwFlags = SCH_CRED_MANUAL_CRED_VALIDATION | SCH_CRED_NO_DEFAULT_CREDS | SCH_USE_STRONG_CRYPTO;
    cred.grbitEnabledProtocols = SP_PROT_TLS1_2_CLIENT;
    SECURITY_STATUS st = AcquireCredentialsHandleA(NULL, (char *)UNISP_NAME_A, SECPKG_CRED_OUTBOUND, NULL, &cred, NULL, NULL, &t->cred, NULL);
    if (st != SEC_E_OK) {
        vxh_fail_sec(st, "can't set up TLS");
        if (t->anchors) CertCloseStore(t->anchors, 0);
        free(t->plain);
        free(t);
        return VXH_ERROR;
    }
    t->have_cred = true;
    s->tls = t;
    return 0;
}

#define VXH_ISC_FLAGS (ISC_REQ_USE_SUPPLIED_CREDS | ISC_REQ_ALLOCATE_MEMORY | ISC_REQ_CONFIDENTIALITY | ISC_REQ_REPLAY_DETECT | ISC_REQ_SEQUENCE_DETECT | ISC_REQ_STREAM)
#define VXH_ASC_FLAGS (ASC_REQ_ALLOCATE_MEMORY | ASC_REQ_CONFIDENTIALITY | ASC_REQ_REPLAY_DETECT | ASC_REQ_SEQUENCE_DETECT | ASC_REQ_STREAM)

// A check of the server's certificate chain by the system's chain engine.
typedef struct {
    vxh_check base;
    PCCERT_CONTEXT cert;
    HCERTSTORE anchors;
    wchar_t name[256];
} vxh_win_check;

static bool vxh_win_verify(vxh_check *base) {
    vxh_win_check *c = (vxh_win_check *)base;
    PCCERT_CONTEXT cert = c->cert;
    HCERTSTORE extra = cert->hCertStore;
    HCERTSTORE both = NULL;
    if (c->anchors) {
        both = CertOpenStore(CERT_STORE_PROV_COLLECTION, 0, 0, 0, NULL);
        if (both) {
            CertAddStoreToCollection(both, cert->hCertStore, 0, 0);
            CertAddStoreToCollection(both, c->anchors, 0, 0);
            extra = both;
        }
    }
    LPSTR usage[] = {(LPSTR)szOID_PKIX_KP_SERVER_AUTH};
    CERT_CHAIN_PARA para = {0};
    para.cbSize = sizeof para;
    para.RequestedUsage.dwType = USAGE_MATCH_TYPE_OR;
    para.RequestedUsage.Usage.cUsageIdentifier = 1;
    para.RequestedUsage.Usage.rgpszUsageIdentifier = usage;
    PCCERT_CHAIN_CONTEXT chain = NULL;
    bool ok = false;
    if (!CertGetCertificateChain(NULL, cert, NULL, extra, &para, 0, NULL, &chain)) {
        vxh_fail(VXH_K_CERTIFICATE, "can't build the certificate's chain");
    } else {
        HTTPSPolicyCallbackData https = {0};
        https.cbStruct = sizeof https;
        https.dwAuthType = AUTHTYPE_SERVER;
        https.pwszServerName = c->name;
        CERT_CHAIN_POLICY_PARA policy = {0};
        policy.cbSize = sizeof policy;
        policy.pvExtraPolicyPara = &https;
        CERT_CHAIN_POLICY_STATUS status = {0};
        status.cbSize = sizeof status;
        ok = CertVerifyCertificateChainPolicy(CERT_CHAIN_POLICY_SSL, chain, &policy, &status) && status.dwError == 0;
        if (!ok && status.dwError == (DWORD)CERT_E_UNTRUSTEDROOT && c->anchors && chain->cChain > 0) {
            // A chain ending at one of the extra anchors is trusted.
            PCERT_SIMPLE_CHAIN simple = chain->rgpChain[0];
            PCCERT_CONTEXT root = simple->rgpElement[simple->cElement - 1]->pCertContext;
            PCCERT_CONTEXT found = CertFindCertificateInStore(c->anchors, X509_ASN_ENCODING, 0, CERT_FIND_EXISTING, root, NULL);
            if (found) {
                CertFreeCertificateContext(found);
                https.fdwChecks = 0x00000100; // SECURITY_FLAG_IGNORE_UNKNOWN_CA
                status.dwError = 0;
                ok = CertVerifyCertificateChainPolicy(CERT_CHAIN_POLICY_SSL, chain, &policy, &status) && status.dwError == 0;
            }
        }
        if (!ok) vxh_fail_sec((SECURITY_STATUS)status.dwError, "the server's certificate isn't trusted");
        if (!ok) vxh_kind = VXH_K_CERTIFICATE;
        CertFreeCertificateChain(chain);
    }
    if (both) CertCloseStore(both, 0);
    return ok;
}

static void vxh_win_check_free(vxh_check *base) {
    vxh_win_check *c = (vxh_win_check *)base;
    CertFreeCertificateContext(c->cert);
    if (c->anchors) CertCloseStore(c->anchors, 0);
    free(c);
}

// Starts checking the server's certificate chain of [s] against the
// system's trust store and the extra anchors, and its name.
static bool vxh_win_trust(vxh_sock *s) {
    vxh_tls *t = s->tls;
    PCCERT_CONTEXT cert = NULL;
    if (QueryContextAttributesA(&t->ctx, SECPKG_ATTR_REMOTE_CERT_CONTEXT, &cert) != SEC_E_OK || !cert) {
        vxh_fail(VXH_K_CERTIFICATE, "the server sent no certificate");
        return false;
    }
    vxh_win_check *c = calloc(1, sizeof(vxh_win_check));
    if (!c) {
        CertFreeCertificateContext(cert);
        vxh_fail(VXH_K_OTHER, "out of memory");
        return false;
    }
    c->base.run = vxh_win_verify;
    c->base.free = vxh_win_check_free;
    c->cert = cert;
    c->anchors = t->anchors ? CertDuplicateStore(t->anchors) : NULL;
    memcpy(c->name, t->name, sizeof c->name);
    s->check = &c->base;
    vxh_check_start(&c->base);
    return true;
}

// Queues the output token of a handshake step and frees it.
static bool vxh_take_token(vxh_tls *t, SecBuffer *b) {
    bool ok = true;
    if (b->pvBuffer && b->cbBuffer > 0) ok = vxh_queue(t, b->pvBuffer, b->cbBuffer);
    if (b->pvBuffer) FreeContextBuffer(b->pvBuffer);
    b->pvBuffer = NULL;
    return ok;
}

static int64_t vxh_win_accept(vxh_tls *t);

int64_t vxh_tls_handshake(vxh_sock *s) {
    vxh_tls *t = s->tls;
    if (t->srv) return vxh_win_accept(t);
    int64_t r = vxh_check_wait(s);
    if (r != 0) return r;
    if (!t->have_ctx) {
        SecBuffer out = {0, SECBUFFER_TOKEN, NULL};
        SecBufferDesc outd = {SECBUFFER_VERSION, 1, &out};
        DWORD attrs = 0;
        SECURITY_STATUS st = InitializeSecurityContextA(&t->cred, NULL, vxh_is_ip(t->name_a) ? NULL : t->name_a, VXH_ISC_FLAGS, 0, 0, NULL, 0, &t->ctx, &outd, &attrs, NULL);
        if (st != SEC_I_CONTINUE_NEEDED) {
            vxh_fail_sec(st, "the TLS handshake failed");
            return VXH_ERROR;
        }
        t->have_ctx = true;
        if (!vxh_take_token(t, &out)) return VXH_ERROR;
    }
    for (;;) {
        r = vxh_send_queued(t);
        if (r < 0) return r;
        if (t->done) {
            if (t->verify && !t->checked) {
                t->checked = true;
                if (!vxh_win_trust(s)) return VXH_ERROR;
                return vxh_tls_handshake(s);
            }
            SECURITY_STATUS st = QueryContextAttributesA(&t->ctx, SECPKG_ATTR_STREAM_SIZES, &t->sizes);
            if (st != SEC_E_OK) {
                vxh_fail_sec(st, "the TLS handshake failed");
                return VXH_ERROR;
            }
            return 0;
        }
        if (t->in_len == 0 || t->need_more) {
            if (t->in_len == sizeof t->in) {
                vxh_fail(VXH_K_TLS, "the TLS handshake failed: a message is too large");
                return VXH_ERROR;
            }
            r = vxh_raw_read(t->fd, t->in + t->in_len, (int64_t)(sizeof t->in - t->in_len));
            if (r == VXH_EOF) {
                vxh_fail(VXH_K_TLS, "the TLS handshake failed: the server closed the connection");
                return VXH_ERROR;
            }
            if (r < 0) return r;
            t->in_len += (size_t)r;
            t->need_more = false;
        }
        SecBuffer in[2] = {{(unsigned long)t->in_len, SECBUFFER_TOKEN, t->in}, {0, SECBUFFER_EMPTY, NULL}};
        SecBufferDesc ind = {SECBUFFER_VERSION, 2, in};
        SecBuffer out = {0, SECBUFFER_TOKEN, NULL};
        SecBufferDesc outd = {SECBUFFER_VERSION, 1, &out};
        DWORD attrs = 0;
        SECURITY_STATUS st = InitializeSecurityContextA(&t->cred, &t->ctx, NULL, VXH_ISC_FLAGS, 0, 0, &ind, 0, NULL, &outd, &attrs, NULL);
        if (st == SEC_E_INCOMPLETE_MESSAGE) {
            t->need_more = true;
            continue;
        }
        if (st != SEC_E_OK && st != SEC_I_CONTINUE_NEEDED) {
            if (out.pvBuffer) FreeContextBuffer(out.pvBuffer);
            if (st == SEC_I_INCOMPLETE_CREDENTIALS) {
                vxh_fail(VXH_K_TLS, "the TLS handshake failed: the server asks for a client certificate");
            } else {
                vxh_fail_sec(st, "the TLS handshake failed");
            }
            return VXH_ERROR;
        }
        if (!vxh_take_token(t, &out)) return VXH_ERROR;
        if (in[1].BufferType == SECBUFFER_EXTRA && in[1].cbBuffer > 0) {
            memmove(t->in, t->in + t->in_len - in[1].cbBuffer, in[1].cbBuffer);
            t->in_len = in[1].cbBuffer;
        } else {
            t->in_len = 0;
        }
        if (st == SEC_E_OK) t->done = true;
    }
}

// Bytes still encrypted count unless they are only part of a record.
static bool vxh_tls_buffered(vxh_tls *t) { return t->plain_len > 0 || (t->in_len > 0 && !t->need_more); }

static int64_t vxh_tls_read(vxh_tls *t, uint8_t *buf, int64_t n) {
    for (;;) {
        if (t->plain_len > 0) {
            size_t k = (size_t)n < t->plain_len ? (size_t)n : t->plain_len;
            memcpy(buf, t->plain + t->plain_off, k);
            t->plain_off += k;
            t->plain_len -= k;
            return (int64_t)k;
        }
        if (t->eof) return VXH_EOF;
        if (t->in_len > 0 && !t->need_more) {
            SecBuffer b[4] = {{(unsigned long)t->in_len, SECBUFFER_DATA, t->in}, {0, SECBUFFER_EMPTY, NULL}, {0, SECBUFFER_EMPTY, NULL}, {0, SECBUFFER_EMPTY, NULL}};
            SecBufferDesc d = {SECBUFFER_VERSION, 4, b};
            SECURITY_STATUS st = DecryptMessage(&t->ctx, &d, 0, NULL);
            if (st == SEC_E_INCOMPLETE_MESSAGE) {
                t->need_more = true;
                continue;
            }
            if (st == SEC_I_CONTEXT_EXPIRED) {
                t->eof = true;
                return VXH_EOF;
            }
            if (st != SEC_E_OK) {
                if (st == SEC_I_RENEGOTIATE) {
                    vxh_fail(VXH_K_TLS, "reading TLS failed: the server asked to renegotiate");
                } else {
                    vxh_fail_sec(st, "reading TLS failed");
                }
                return VXH_ERROR;
            }
            SecBuffer *data = NULL, *extra = NULL;
            for (int i = 1; i < 4; i++) {
                if (b[i].BufferType == SECBUFFER_DATA) data = &b[i];
                if (b[i].BufferType == SECBUFFER_EXTRA) extra = &b[i];
            }
            t->plain_off = 0;
            t->plain_len = 0;
            if (data && data->cbBuffer > 0) {
                memcpy(t->plain, data->pvBuffer, data->cbBuffer);
                t->plain_len = data->cbBuffer;
            }
            if (extra && extra->cbBuffer > 0) {
                memmove(t->in, t->in + t->in_len - extra->cbBuffer, extra->cbBuffer);
                t->in_len = extra->cbBuffer;
            } else {
                t->in_len = 0;
            }
            continue;
        }
        if (t->in_len == sizeof t->in) {
            vxh_fail(VXH_K_TLS, "reading TLS failed: a record is too large");
            return VXH_ERROR;
        }
        int64_t r = vxh_raw_read(t->fd, t->in + t->in_len, (int64_t)(sizeof t->in - t->in_len));
        if (r == VXH_EOF) {
            // A connection closed without a close notice ends the stream.
            t->eof = true;
            return VXH_EOF;
        }
        if (r < 0) return r;
        t->in_len += (size_t)r;
        t->need_more = false;
    }
}

static int64_t vxh_tls_write(vxh_tls *t, const uint8_t *data, int64_t n) {
    int64_t r = vxh_send_queued(t);
    if (r < 0) return r;
    size_t k = (size_t)n < t->sizes.cbMaximumMessage ? (size_t)n : t->sizes.cbMaximumMessage;
    size_t total = t->sizes.cbHeader + k + t->sizes.cbTrailer;
    uint8_t *rec = malloc(total);
    if (!rec) {
        vxh_fail(VXH_K_OTHER, "out of memory");
        return VXH_ERROR;
    }
    memcpy(rec + t->sizes.cbHeader, data, k);
    SecBuffer b[4] = {
        {t->sizes.cbHeader, SECBUFFER_STREAM_HEADER, rec},
        {(unsigned long)k, SECBUFFER_DATA, rec + t->sizes.cbHeader},
        {t->sizes.cbTrailer, SECBUFFER_STREAM_TRAILER, rec + t->sizes.cbHeader + k},
        {0, SECBUFFER_EMPTY, NULL},
    };
    SecBufferDesc d = {SECBUFFER_VERSION, 4, b};
    SECURITY_STATUS st = EncryptMessage(&t->ctx, 0, &d, 0);
    if (st != SEC_E_OK) {
        free(rec);
        vxh_fail_sec(st, "writing TLS failed");
        return VXH_ERROR;
    }
    bool ok = vxh_queue(t, rec, b[0].cbBuffer + b[1].cbBuffer + b[2].cbBuffer);
    free(rec);
    if (!ok) return VXH_ERROR;
    r = vxh_send_queued(t);
    if (r == VXH_ERROR) return r;
    return (int64_t)k;
}

static int64_t vxh_tls_flush(vxh_tls *t) { return vxh_send_queued(t); }

static void vxh_tls_end(vxh_tls *t) {
    if (t->done) {
        // Sends a close notice if the socket takes it now.
        DWORD type = SCHANNEL_SHUTDOWN;
        SecBuffer b = {sizeof type, SECBUFFER_TOKEN, &type};
        SecBufferDesc d = {SECBUFFER_VERSION, 1, &b};
        if (ApplyControlToken(&t->ctx, &d) == SEC_E_OK) {
            SecBuffer out = {0, SECBUFFER_TOKEN, NULL};
            SecBufferDesc outd = {SECBUFFER_VERSION, 1, &out};
            DWORD attrs = 0;
            SECURITY_STATUS st = t->srv ? AcceptSecurityContext(&t->srv->cred, &t->ctx, NULL, VXH_ASC_FLAGS, 0, NULL, &outd, &attrs, NULL)
                                        : InitializeSecurityContextA(&t->cred, &t->ctx, NULL, VXH_ISC_FLAGS, 0, 0, NULL, 0, NULL, &outd, &attrs, NULL);
            if (st == SEC_E_OK && vxh_take_token(t, &out)) {
                vxh_send_queued(t);
            } else if (out.pvBuffer) {
                FreeContextBuffer(out.pvBuffer);
            }
        }
    }
    if (t->have_ctx) DeleteSecurityContext(&t->ctx);
    if (t->have_cred) FreeCredentialsHandle(&t->cred);
    if (t->anchors) CertCloseStore(t->anchors, 0);
    if (t->srv) vxh_server_unref(t->srv);
    free(t->plain);
    free(t->out);
    free(t);
}

// Runs the server side of the handshake as far as it can go now.
static int64_t vxh_win_accept(vxh_tls *t) {
    for (;;) {
        int64_t r = vxh_send_queued(t);
        if (r < 0) return r;
        if (t->done) {
            SECURITY_STATUS st = QueryContextAttributesA(&t->ctx, SECPKG_ATTR_STREAM_SIZES, &t->sizes);
            if (st != SEC_E_OK) {
                vxh_fail_sec(st, "the TLS handshake failed");
                return VXH_ERROR;
            }
            return 0;
        }
        if (t->in_len == 0 || t->need_more) {
            if (t->in_len == sizeof t->in) {
                vxh_fail(VXH_K_TLS, "the TLS handshake failed: a message is too large");
                return VXH_ERROR;
            }
            r = vxh_raw_read(t->fd, t->in + t->in_len, (int64_t)(sizeof t->in - t->in_len));
            if (r == VXH_EOF) {
                vxh_fail(VXH_K_TLS, "the TLS handshake failed: the client closed the connection");
                return VXH_ERROR;
            }
            if (r < 0) return r;
            t->in_len += (size_t)r;
            t->need_more = false;
        }
        SecBuffer in[2] = {{(unsigned long)t->in_len, SECBUFFER_TOKEN, t->in}, {0, SECBUFFER_EMPTY, NULL}};
        SecBufferDesc ind = {SECBUFFER_VERSION, 2, in};
        SecBuffer out = {0, SECBUFFER_TOKEN, NULL};
        SecBufferDesc outd = {SECBUFFER_VERSION, 1, &out};
        DWORD attrs = 0;
        SECURITY_STATUS st = AcceptSecurityContext(&t->srv->cred, t->have_ctx ? &t->ctx : NULL, &ind, VXH_ASC_FLAGS, 0, &t->ctx, &outd, &attrs, NULL);
        if (st == SEC_E_INCOMPLETE_MESSAGE) {
            if (out.pvBuffer) FreeContextBuffer(out.pvBuffer);
            t->need_more = true;
            continue;
        }
        if (st != SEC_E_OK && st != SEC_I_CONTINUE_NEEDED) {
            if (out.pvBuffer) FreeContextBuffer(out.pvBuffer);
            vxh_fail_sec(st, "the TLS handshake failed");
            return VXH_ERROR;
        }
        t->have_ctx = true;
        if (!vxh_take_token(t, &out)) return VXH_ERROR;
        if (in[1].BufferType == SECBUFFER_EXTRA && in[1].cbBuffer > 0) {
            memmove(t->in, t->in + t->in_len - in[1].cbBuffer, in[1].cbBuffer);
            t->in_len = in[1].cbBuffer;
        } else {
            t->in_len = 0;
        }
        if (st == SEC_E_OK) t->done = true;
    }
}

// Records the failure [st] of the key call [what] for [path].
static void vxh_fail_key(const char *path, const char *what, SECURITY_STATUS st) {
    char reason[200];
    snprintf(reason, sizeof reason, "can't load the key file %s: %s", path, what);
    vxh_fail_sec(st, reason);
}

// Imports the private key in the PEM file [key_file] into a key
// container named [srv->key_name] and ties it to [srv->cert].
static bool vxh_win_key(vxh_tls_server *srv, const char *key_file) {
    size_t size;
    errno = 0;
    uint8_t *text = vxh_read_file(key_file, &size);
    if (!text || size == 0) {
        free(text);
        vxh_fail_file("key", key_file);
        return false;
    }
    uint8_t *der;
    size_t n;
    int form = vxh_pem_key(text, key_file, &der, &n);
    if (form < 0) {
        free(text);
        return false;
    }
    // CNG imports PKCS #8, which wraps the other forms with the
    // certificate's algorithm.
    BYTE *pkcs8 = NULL;
    DWORD pkcs8_len = 0;
    if (form != VXH_PKCS8) {
        CRYPT_PRIVATE_KEY_INFO info = {0};
        info.Algorithm = srv->cert->pCertInfo->SubjectPublicKeyInfo.Algorithm;
        info.PrivateKey.cbData = (DWORD)n;
        info.PrivateKey.pbData = der;
        if (!CryptEncodeObjectEx(X509_ASN_ENCODING, PKCS_PRIVATE_KEY_INFO, &info, CRYPT_ENCODE_ALLOC_FLAG, NULL, &pkcs8, &pkcs8_len)) {
            SecureZeroMemory(text, size);
            free(text);
            vxh_fail_key(key_file, "it isn't a valid key", (SECURITY_STATUS)GetLastError());
            return false;
        }
        der = pkcs8;
        n = pkcs8_len;
    }
    static volatile LONG counter;
    char name_a[80];
    snprintf(name_a, sizeof name_a, "vex-net-%lu-%ld-%llu", (unsigned long)GetCurrentProcessId(), (long)InterlockedIncrement(&counter), (unsigned long long)GetTickCount64());
    MultiByteToWideChar(CP_UTF8, 0, name_a, -1, srv->key_name, (int)(sizeof srv->key_name / sizeof *srv->key_name));
    NCRYPT_PROV_HANDLE prov = 0;
    NCRYPT_KEY_HANDLE key = 0;
    SECURITY_STATUS st = NCryptOpenStorageProvider(&prov, MS_KEY_STORAGE_PROVIDER, 0);
    if (st == ERROR_SUCCESS) {
        NCryptBuffer name = {(ULONG)((wcslen(srv->key_name) + 1) * sizeof(wchar_t)), NCRYPTBUFFER_PKCS_KEY_NAME, srv->key_name};
        NCryptBufferDesc params = {NCRYPTBUFFER_VERSION, 1, &name};
        st = NCryptImportKey(prov, 0, NCRYPT_PKCS8_PRIVATE_KEY_BLOB, &params, &key, der, (DWORD)n, NCRYPT_OVERWRITE_KEY_FLAG | NCRYPT_DO_NOT_FINALIZE_FLAG);
        if (st == ERROR_SUCCESS) st = NCryptFinalizeKey(key, 0);
    }
    SecureZeroMemory(text, size);
    free(text);
    if (pkcs8) {
        SecureZeroMemory(pkcs8, pkcs8_len);
        LocalFree(pkcs8);
    }
    if (key) NCryptFreeObject(key);
    if (prov) NCryptFreeObject(prov);
    if (st != ERROR_SUCCESS) {
        srv->key_name[0] = 0;
        vxh_fail_key(key_file, "it holds no RSA or EC key the system can import", st);
        return false;
    }
    CRYPT_KEY_PROV_INFO info = {0};
    info.pwszContainerName = srv->key_name;
    info.pwszProvName = (wchar_t *)MS_KEY_STORAGE_PROVIDER;
    if (!CertSetCertificateContextProperty(srv->cert, CERT_KEY_PROV_INFO_PROP_ID, 0, &info)) {
        vxh_fail_key(key_file, "can't tie it to the certificate", (SECURITY_STATUS)GetLastError());
        return false;
    }
    return true;
}

static void vxh_server_free(vxh_tls_server *srv) {
    if (srv->cred.dwLower || srv->cred.dwUpper) FreeCredentialsHandle(&srv->cred);
    if (srv->key_name[0]) {
        NCRYPT_PROV_HANDLE prov = 0;
        NCRYPT_KEY_HANDLE key = 0;
        if (NCryptOpenStorageProvider(&prov, MS_KEY_STORAGE_PROVIDER, 0) == ERROR_SUCCESS && NCryptOpenKey(prov, &key, srv->key_name, 0, 0) == ERROR_SUCCESS) {
            NCryptDeleteKey(key, 0);
        }
        if (prov) NCryptFreeObject(prov);
    }
    if (srv->cert) CertFreeCertificateContext(srv->cert);
    if (srv->store) CertCloseStore(srv->store, 0);
    free(srv);
}

static void vxh_server_unref(vxh_tls_server *srv) {
    if (--srv->refs == 0) vxh_server_free(srv);
}

static bool vxh_win_add_chain(void *ctx, const uint8_t *der, size_t n) {
    vxh_tls_server *srv = ctx;
    return CertAddEncodedCertificateToStore(srv->store, X509_ASN_ENCODING, der, (DWORD)n, CERT_STORE_ADD_ALWAYS, srv->cert ? NULL : &srv->cert);
}

static vxh_tls_server *vxh_server_new(const char *cert_file, const char *key_file) {
    vxh_init();
    vxh_tls_server *srv = calloc(1, sizeof(vxh_tls_server));
    if (!srv) {
        vxh_fail(VXH_K_OTHER, "out of memory");
        return NULL;
    }
    srv->refs = 1;
    size_t size;
    errno = 0;
    uint8_t *text = vxh_read_file(cert_file, &size);
    if (!text || size == 0) {
        free(text);
        vxh_fail_file("certificate", cert_file);
        vxh_server_free(srv);
        return NULL;
    }
    srv->store = CertOpenStore(CERT_STORE_PROV_MEMORY, 0, 0, 0, NULL);
    int count = srv->store ? vxh_each_cert(text, size, vxh_win_add_chain, srv) : -1;
    free(text);
    if (count <= 0 || !srv->cert) {
        snprintf(vxh_err, sizeof vxh_err, "can't load the certificate file %s: no certificate in it", cert_file);
        vxh_kind = VXH_K_TLS;
        vxh_server_free(srv);
        return NULL;
    }
    if (!vxh_win_key(srv, key_file)) {
        vxh_server_free(srv);
        return NULL;
    }
    SCHANNEL_CRED cred = {0};
    cred.dwVersion = SCHANNEL_CRED_VERSION;
    cred.cCreds = 1;
    cred.paCred = &srv->cert;
    cred.dwFlags = SCH_USE_STRONG_CRYPTO;
    cred.grbitEnabledProtocols = SP_PROT_TLS1_2_SERVER;
    SECURITY_STATUS st = AcquireCredentialsHandleA(NULL, (char *)UNISP_NAME_A, SECPKG_CRED_INBOUND, NULL, &cred, NULL, NULL, &srv->cred, NULL);
    if (st != SEC_E_OK) {
        memset(&srv->cred, 0, sizeof srv->cred);
        vxh_fail_sec(st, "can't use the certificate and key");
        vxh_server_free(srv);
        return NULL;
    }
    return srv;
}

static int64_t vxh_tls_accept(vxh_sock *c, vxh_tls_server *srv) {
    vxh_tls *t = calloc(1, sizeof(vxh_tls));
    if (t) t->plain = malloc(VXH_TLS_IN);
    if (!t || !t->plain) {
        free(t);
        vxh_fail(VXH_K_OTHER, "out of memory");
        return VXH_ERROR;
    }
    t->fd = c->fd;
    t->srv = srv;
    srv->refs++;
    c->tls = t;
    c->handshaking = true;
    return 0;
}

#endif

// Makes the listener [s] run TLS on the connections it accepts, as a
// server with the certificate chain in [cert_file] and the private key in
// [key_file], both PEM files.
int64_t vxh_tls_serve(vxh_sock *s, const char *cert_file, const char *key_file) {
    vxh_tls_server *srv = vxh_server_new(cert_file, key_file);
    if (!srv) return VXH_ERROR;
    if (s->server) vxh_server_unref(s->server);
    s->server = srv;
    return 0;
}
