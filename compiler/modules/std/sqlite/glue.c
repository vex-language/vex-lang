// The C side of vex:sqlite: SQLite's amalgamation, compiled into this file
// with its API kept private, so it never clashes with another SQLite the
// program links, and the functions the Vex side calls. Numbers cross as
// int64_t, and text that may hold NUL characters crosses with its length.
//
// The build compiles this file once for each compiler and target and keeps
// the object in its cache.

#define SQLITE_API static
#define SQLITE_EXTERN
#define SQLITE_THREADSAFE 1
#define SQLITE_DQS 0
#define SQLITE_DEFAULT_MEMSTATUS 0
#define SQLITE_DEFAULT_FOREIGN_KEYS 1
#define SQLITE_LIKE_DOESNT_MATCH_BLOBS 1
#define SQLITE_OMIT_DEPRECATED 1
#define SQLITE_OMIT_LOAD_EXTENSION 1
#define SQLITE_OMIT_SHARED_CACHE 1
#define SQLITE_ENABLE_FTS5 1
#define SQLITE_ENABLE_MATH_FUNCTIONS 1
#ifndef _WIN32
// Without usleep, SQLite waits for a busy database in whole seconds.
#define HAVE_USLEEP 1
#define HAVE_LOCALTIME_R 1
#endif

#include "sqlite3.c"

#include <stdarg.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

// --- Writers taking turns ---
//
// Connections of one process that write the same file take turns in the
// order they asked, rather than racing SQLite's busy handler, which sleeps
// and polls: under a stream of writes from other isolates a connection
// could lose every poll until its busy timeout ran out. A connection takes
// the turn before a write statement that starts outside a transaction, and
// before BEGIN or SAVEPOINT starts one, and holds it while it has a
// transaction open: until the write is done (a RETURNING statement until
// it is reset or finalized, as SQLite holds its lock), or until COMMIT or
// ROLLBACK ends the transaction, or the connection closes. Reads outside a
// transaction never wait, so WAL readers stay concurrent. The busy timeout
// bounds each holder's turn: a waiter gives up when one holder keeps the
// turn past it, so a line that keeps moving never runs out. A waiter also
// gives up once its total wait passes the cap, the larger of 4 busy
// timeouts and 30 seconds. Other processes still wait through SQLite's busy handler.
//
// BEGIN takes the turn even for a transaction that only reads. Taking it
// at the first write instead would have a deferred transaction wait for
// the turn while holding a read lock: in rollback-journal mode that keeps
// the holder from committing until one of them times out, and in WAL mode
// the write then fails with SQLITE_BUSY_SNAPSHOT whenever another writer
// committed meanwhile. Reads meant to run beside writers run outside a
// transaction.

#ifdef _WIN32
typedef SRWLOCK vxsql_mutex;
typedef CONDITION_VARIABLE vxsql_cond;
#define vxsql_mutex_init(m) InitializeSRWLock(m)
#define vxsql_lock(m) AcquireSRWLockExclusive(m)
#define vxsql_unlock(m) ReleaseSRWLockExclusive(m)
#define vxsql_cond_init(c) InitializeConditionVariable(c)
#define vxsql_cond_free(c) ((void)(c))
#define vxsql_signal(c) WakeConditionVariable(c)
#define vxsql_wait(c, m, ms) SleepConditionVariableSRW(c, m, (DWORD)(ms), 0)
typedef DWORD vxsql_thread;
#define vxsql_self() GetCurrentThreadId()
#define vxsql_same(a, b) ((a) == (b))
#else
#include <pthread.h>
#include <time.h>
typedef pthread_mutex_t vxsql_mutex;
typedef pthread_cond_t vxsql_cond;
#define vxsql_mutex_init(m) pthread_mutex_init(m, NULL)
#define vxsql_lock(m) pthread_mutex_lock(m)
#define vxsql_unlock(m) pthread_mutex_unlock(m)
#ifdef __APPLE__
#define vxsql_cond_init(c) pthread_cond_init(c, NULL)
#else
// Its timed waits measure the steady clock.
static void vxsql_cond_init(pthread_cond_t *c) {
    pthread_condattr_t a;
    pthread_condattr_init(&a);
    pthread_condattr_setclock(&a, CLOCK_MONOTONIC);
    pthread_cond_init(c, &a);
    pthread_condattr_destroy(&a);
}
#endif
#define vxsql_cond_free(c) pthread_cond_destroy(c)
#define vxsql_signal(c) pthread_cond_signal(c)
// Waits on [c] for at most [ms] milliseconds of the steady clock, so a
// change of the wall clock neither cuts the wait short nor stretches it.
static void vxsql_wait(pthread_cond_t *c, pthread_mutex_t *m, int64_t ms) {
#ifdef __APPLE__
    struct timespec rel = {(time_t)(ms / 1000), (long)(ms % 1000) * 1000000L};
    pthread_cond_timedwait_relative_np(c, m, &rel);
#else
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    long long end = (long long)t.tv_sec * 1000000000LL + t.tv_nsec + ms * 1000000LL;
    struct timespec abs = {(time_t)(end / 1000000000LL), (long)(end % 1000000000LL)};
    pthread_cond_timedwait(c, m, &abs);
#endif
}
typedef pthread_t vxsql_thread;
#define vxsql_self() pthread_self()
#define vxsql_same(a, b) pthread_equal(a, b)
#endif

#ifndef _WIN32
// The runtime's view of a thread: the task running on it and whether it
// lives (vexrt.h, vx_task_slot).
typedef struct vx_task_slot vx_task_slot;
__attribute__((visibility("hidden"))) vx_task_slot *vx_task_slot_take(void);
__attribute__((visibility("hidden"))) void vx_task_slot_drop(vx_task_slot *s);
__attribute__((visibility("hidden"))) uint64_t vx_task_slot_task(vx_task_slot *s);
__attribute__((visibility("hidden"))) int vx_task_slot_alive(vx_task_slot *s);
#endif
#ifdef __APPLE__
#include <mach/mach.h>
#elif defined(__linux__)
#include <sys/syscall.h>
#include <unistd.h>
#endif

// Who holds a turn, or waits for one, as far as a waiter can watch it for
// progress (docs/design/sqlite-turns.md).
typedef struct vxsql_who {
#ifdef _WIN32
    HANDLE thread;          // opened to tell whether it ended, or NULL
#else
    vx_task_slot *slot;     // its task and whether it lives, or NULL
    uint64_t task;          // the task that holds the turn, as the slot shows it
#ifdef __APPLE__
    mach_port_t port;       // a send right to the thread, for its run state
#elif defined(__linux__)
    pid_t tid;
#endif
#endif
} vxsql_who;

// Returns who the running thread and task are.
static vxsql_who vxsql_who_self(void) {
    vxsql_who w = {0};
#ifdef _WIN32
    w.thread = OpenThread(SYNCHRONIZE, FALSE, GetCurrentThreadId());
#else
    w.slot = vx_task_slot_take();
    w.task = w.slot ? vx_task_slot_task(w.slot) : 0;
#ifdef __APPLE__
    w.port = mach_thread_self();
#elif defined(__linux__)
    w.tid = (pid_t)syscall(SYS_gettid);
#endif
#endif
    return w;
}

static void vxsql_who_free(vxsql_who *w) {
#ifdef _WIN32
    if (w->thread) CloseHandle(w->thread);
#else
    vx_task_slot_drop(w->slot);
#ifdef __APPLE__
    if (w->port) mach_port_deallocate(mach_task_self(), w->port);
#endif
#endif
    memset(w, 0, sizeof *w);
}

// Reports whether the thread of [w] has ended.
static bool vxsql_who_ended(const vxsql_who *w) {
#ifdef _WIN32
    return w->thread && WaitForSingleObject(w->thread, 0) == WAIT_OBJECT_0;
#else
    return w->slot && !vx_task_slot_alive(w->slot);
#endif
}

// Returns 1 when the task of [w] runs, or waits for the CPU, on its live
// thread; 0 when it doesn't; and -1 when that can't be told here, as on
// Windows or without /proc.
static int vxsql_who_running(const vxsql_who *w) {
#if defined(_WIN32) || !(defined(__APPLE__) || defined(__linux__))
    (void)w;
    return -1;
#else
    if (!w->slot) return -1;
    if (!vx_task_slot_alive(w->slot)) return 0;
    uint64_t task = vx_task_slot_task(w->slot);
#ifdef __APPLE__
    thread_basic_info_data_t info;
    mach_msg_type_number_t n = THREAD_BASIC_INFO_COUNT;
    if (thread_info(w->port, THREAD_BASIC_INFO, (thread_info_t)&info, &n) != KERN_SUCCESS) return 0;
    bool runnable = info.run_state == TH_STATE_RUNNING;
#else
    char path[64], buf[512];
    snprintf(path, sizeof path, "/proc/self/task/%d/stat", (int)w->tid);
    FILE *f = fopen(path, "r");
    if (!f) return -1;
    size_t len = fread(buf, 1, sizeof buf - 1, f);
    fclose(f);
    buf[len] = 0;
    // The state follows the command name, which is in parentheses and may
    // hold spaces or parentheses itself.
    char *close = strrchr(buf, ')');
    if (!close || close[1] != ' ') return -1;
    bool runnable = close[2] == 'R';
#endif
    return runnable && task != 0 && task == __atomic_load_n(&w->task, __ATOMIC_ACQUIRE);
#endif
}

// Returns a clock in nanoseconds that stops while the system sleeps, as
// a suspended app's time does, for measuring a holder's lack of progress.
static int64_t vxsql_uptime(void) {
#ifdef _WIN32
    ULONGLONG t;
    QueryUnbiasedInterruptTime(&t);
    return (int64_t)t * 100;
#elif defined(__APPLE__)
    return (int64_t)clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
#else
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (int64_t)t.tv_sec * 1000000000 + t.tv_nsec;
#endif
}

// Returns the time of a waiter's check for the [vxsql_uptime] reading
// [ns]: the reading itself, so no rounding brings a check forward.
static int64_t vxsql_check_clock(int64_t ns) {
#ifdef VXSQL_PLANT_MS_CHECKS
    return ns / 1000000 * 1000000;
#else
    return ns;
#endif
}

// Returns how many whole milliseconds to wait for the check due at
// [due] from [up], rounded up so the wait never ends before it.
static int64_t vxsql_check_wait_ms(int64_t due, int64_t up) {
    return (due - up + 999999) / 1000000;
}

struct vxsql_conn;

// The total wait for a turn is capped at the larger of this many busy
// timeouts and VXSQL_CAP_FLOOR_MS, unless the connection set its own
// (Database.open's maxWaitMs).
#define VXSQL_CAP_FACTOR 4
#define VXSQL_CAP_FLOOR_MS 30000

static int64_t vxsql_cap_ms(int64_t timeout, int64_t max_wait) {
    if (max_wait > 0) return max_wait;
    int64_t by_factor = timeout * VXSQL_CAP_FACTOR;
    return by_factor > VXSQL_CAP_FLOOR_MS ? by_factor : VXSQL_CAP_FLOOR_MS;
}

// Why a check found progress, for the turn log: what [vxsql_progress_why]
// returns.
enum {
    VXSQL_NO_PROGRESS,
    VXSQL_MOVED,      // the turn changed hands
    VXSQL_WAKING,     // rule 3: granted, not yet back from its wait
    VXSQL_IN_GLUE,    // rule 3: waiting in this file for the queue's lock
    VXSQL_STEPPED,    // rule 1
    VXSQL_IN_STEP,    // rule 2
    VXSQL_RUNNING,    // rule 4
    VXSQL_REASONS
};

// A connection waiting for the turn.
typedef struct vxsql_waiter {
    struct vxsql_waiter *next;
    vxsql_cond cond;
    vxsql_thread thread;
    struct vxsql_conn *conn;
    vxsql_who who;          // its thread and task, handed to the queue with the turn
    int64_t slowest;        // the longest hold that ended while it waited
    int granted;
    int why[VXSQL_REASONS], late; // its checks by what they found, and those skipped as late, for the turn log
} vxsql_waiter;

// The turn to write one file, by its canonical path.
typedef struct vxsql_queue {
    struct vxsql_queue *next;
    char *key;
    int refs;               // connections using it; guarded by vxsql_queues_mu
    vxsql_mutex mu;
    int held;
    vxsql_thread holder;    // the thread holding the turn, while held
    struct vxsql_conn *owner; // the connection holding it, while held
    int64_t taken_at;       // when the holder got it, in steady milliseconds
    int64_t taken_up;       // the same, in nanoseconds of [vxsql_uptime]
    int64_t grants;         // how many times the turn was taken
    int woke;               // whether the holder has run since it got the turn
    vxsql_who who;          // the holder's thread and task, while held
    // Totals over finished holds, for the turn log: milliseconds held,
    // spent waking the next holder, and spent in sqlite3_step.
    int64_t held_ms, wake_ms, step_ms, max_hold;
    int64_t max_conn;
    char max_sql[96];
    vxsql_waiter *head, *tail;
} vxsql_queue;

static vxsql_queue *vxsql_queues;
#ifdef _WIN32
static SRWLOCK vxsql_queues_mu = SRWLOCK_INIT;
#else
static pthread_mutex_t vxsql_queues_mu = PTHREAD_MUTEX_INITIALIZER;
#endif

// What a connection keeps about its turns: SQLite's client data, freed,
// with any turn released, when the connection closes.
typedef struct vxsql_conn {
    vxsql_queue *queue;     // NULL for an in-memory database
    int depth;              // 1 while this connection holds the turn
    sqlite3_stmt *stmt;     // the write outside a transaction holding it, or
                            // NULL while a transaction holds it
    char err[512];          // why taking the turn failed, for vxsql_errmsg
    // What the turn log reports about the holder; the holder writes these
    // while others may read them, so they are accessed atomically.
    int64_t id;
    int64_t step_since;     // when its running sqlite3_step began, or 0
    int64_t steps;          // sqlite3_step calls since it took the turn
    int64_t last_code;      // what its last sqlite3_step returned
    int64_t open;           // whether its last step left a transaction open
    char took_sql[160];     // the statement that took the turn
    int64_t hold_step;      // ms in sqlite3_step during the current hold
    int64_t max_wait;       // the cap on a whole wait for the turn, or 0
    int64_t in_glue;        // 1 while it holds the turn and waits for the queue's lock to hand it on
                            // for the default
} vxsql_conn;

#define VXSQL_CONN "vex.turns"

#define vxsql_get(p) __atomic_load_n(p, __ATOMIC_RELAXED)
#define vxsql_set(p, v) __atomic_store_n(p, v, __ATOMIC_RELAXED)

// Returns a steady clock in milliseconds.
static int64_t vxsql_now(void) {
#ifdef _WIN32
    return (int64_t)GetTickCount64();
#else
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    int64_t ms = (int64_t)t.tv_sec * 1000 + t.tv_nsec / 1000000;
#ifdef VXSQL_PLANT_COARSE_NOW
    // For tests: moves in 10 s steps, far coarser than GetTickCount64's
    // 15.6 ms, so that a short hold measured on it reads as 0 ms unless
    // it crosses a step.
    ms = ms / 10000 * 10000;
#endif
    return ms;
#endif
}

#ifdef _WIN32
#define vxsql_pid() ((int)GetCurrentProcessId())
#else
#include <unistd.h>
#define vxsql_pid() ((int)getpid())
#endif

static unsigned long long vxsql_thread_id(vxsql_thread t) {
#ifdef _WIN32
    return (unsigned long long)t;
#else
    return (unsigned long long)(uintptr_t)t;
#endif
}

// Where the turns report waits that ran out, and other slow waits and
// steps: VEX_SQLITE_TURN_LOG names a file to append to, or is 1 for
// standard error. Unset, nothing is reported.
static const char *vxsql_log_to(void) {
    static const char *to;
    static int read;
    if (!__atomic_load_n(&read, __ATOMIC_ACQUIRE)) {
        const char *e = getenv("VEX_SQLITE_TURN_LOG");
        __atomic_store_n(&to, e && e[0] && strcmp(e, "0") != 0 ? e : NULL, __ATOMIC_RELEASE);
        __atomic_store_n(&read, 1, __ATOMIC_RELEASE);
    }
    return __atomic_load_n(&to, __ATOMIC_ACQUIRE);
}
#define vxsql_logging() (vxsql_log_to() != NULL)

// Steps and waits that last at least this long are logged.
#define VXSQL_SLOW_MS 1000

static void vxsql_log(const char *fmt, ...) {
    char line[1024];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(line, sizeof line, fmt, ap);
    va_end(ap);
    for (char *p = line; *p; p++) {
        if (*p == '\n' || *p == '\r') *p = ' ';
    }
    const char *to = vxsql_log_to();
    FILE *f = strcmp(to, "1") == 0 ? stderr : fopen(to, "a");
    if (!f) return;
    fprintf(f, "[sqlite turns pid %d at %lld] %s\n", vxsql_pid(), (long long)vxsql_now(), line);
    if (f == stderr) fflush(f);
    else fclose(f);
}

// Returns the path every spelling of the file at [path] shares, as a
// malloc'd string: the real path of the file, or of its folder plus its
// name while the file doesn't exist yet, so connections that open it
// before and after it is created agree. On Windows it is the final path
// through a handle, lowercased, as Windows paths ignore case.
#ifdef _WIN32
// Returns the final path of the existing file or folder [w], lowercased,
// in UTF-8, or NULL.
static char *vxsql_final(const wchar_t *w) {
    HANDLE h = CreateFileW(w, 0, FILE_SHARE_READ | FILE_SHARE_WRITE | FILE_SHARE_DELETE, NULL, OPEN_EXISTING, FILE_FLAG_BACKUP_SEMANTICS, NULL);
    if (h == INVALID_HANDLE_VALUE) return NULL;
    wchar_t final[4096];
    DWORD len = GetFinalPathNameByHandleW(h, final, sizeof final / sizeof *final, 0);
    CloseHandle(h);
    if (len == 0 || len >= sizeof final / sizeof *final) return NULL;
    CharLowerW(final);
    int m = WideCharToMultiByte(CP_UTF8, 0, final, -1, NULL, 0, NULL, NULL);
    char *out = m > 0 ? malloc((size_t)m) : NULL;
    if (out) WideCharToMultiByte(CP_UTF8, 0, final, -1, out, m, NULL, NULL);
    return out;
}
#endif

static char *vxsql_canonical(const char *path) {
#ifdef _WIN32
    int n = MultiByteToWideChar(CP_UTF8, 0, path, -1, NULL, 0);
    wchar_t *w = n > 0 ? malloc((size_t)n * sizeof(wchar_t)) : NULL;
    char *out = NULL;
    if (w && MultiByteToWideChar(CP_UTF8, 0, path, -1, w, n) > 0) {
        out = vxsql_final(w);
        if (!out) {
            // Not created yet: its folder's final path and its name.
            wchar_t *slash = NULL;
            for (wchar_t *p = w; *p; p++) {
                if (*p == L'\\' || *p == L'/') slash = p;
            }
            if (slash) {
                wchar_t name[1024];
                wcsncpy(name, slash + 1, sizeof name / sizeof *name - 1);
                name[sizeof name / sizeof *name - 1] = 0;
                CharLowerW(name);
                // A drive's root keeps its backslash, as C: alone names
                // the drive's current folder.
                slash[slash > w && slash[-1] == L':' ? 1 : 0] = 0;
                char *dir = vxsql_final(w);
                int m = WideCharToMultiByte(CP_UTF8, 0, name, -1, NULL, 0, NULL, NULL);
                if (dir && m > 0 && (out = malloc(strlen(dir) + 1 + (size_t)m))) {
                    strcpy(out, dir);
                    if (!dir[0] || dir[strlen(dir) - 1] != '\\') strcat(out, "\\");
                    WideCharToMultiByte(CP_UTF8, 0, name, -1, out + strlen(out), m, NULL, NULL);
                }
                free(dir);
            }
        }
    }
    free(w);
    return out ? out : strdup(path);
#else
    char *out = realpath(path, NULL);
    if (out) return out;
    // Not created yet: its folder's real path and its name.
    const char *slash = strrchr(path, '/');
    if (slash) {
        size_t len = (size_t)(slash - path);
        char *dir = malloc(len + 2);
        if (dir) {
            memcpy(dir, path, len ? len : 1);
            dir[len ? len : 1] = 0;
            char *real = realpath(dir, NULL);
            free(dir);
            // A folder ending in a slash is the root, which needs no other.
            const char *name = real && real[strlen(real) - 1] == '/' ? slash + 1 : slash;
            if (real && (out = malloc(strlen(real) + strlen(name) + 1))) {
                strcpy(out, real);
                strcat(out, name);
            }
            free(real);
            if (out) return out;
        }
    }
    return strdup(path);
#endif
}

// Returns the queue of the file [path], counting one more user.
static vxsql_queue *vxsql_queue_get(const char *path) {
    char *key = vxsql_canonical(path);
    if (!key) return NULL;
    vxsql_lock(&vxsql_queues_mu);
    vxsql_queue *q = vxsql_queues;
    while (q && strcmp(q->key, key) != 0) q = q->next;
    if (q) {
        free(key);
    } else if ((q = calloc(1, sizeof *q))) {
        q->key = key;
        vxsql_mutex_init(&q->mu);
        q->next = vxsql_queues;
        vxsql_queues = q;
    } else {
        free(key);
    }
    if (q) q->refs++;
    vxsql_unlock(&vxsql_queues_mu);
    return q;
}

// Counts one user fewer of [q], freeing it once none is left.
static void vxsql_queue_put(vxsql_queue *q) {
    vxsql_lock(&vxsql_queues_mu);
    if (--q->refs == 0) {
        for (vxsql_queue **p = &vxsql_queues; *p; p = &(*p)->next) {
            if (*p == q) {
                *p = q->next;
                break;
            }
        }
        free(q->key);
        free(q);
    }
    vxsql_unlock(&vxsql_queues_mu);
}

// Logs a wait for the turn of [q] by [w] that ran out or was slow, with
// what the holder is doing. Called with q->mu held.
static void vxsql_log_wait(vxsql_queue *q, vxsql_waiter *w, int64_t asked, int ahead, int64_t grants, const int64_t *base) {
    int64_t now = vxsql_now();
    int behind = 0, still_ahead = 0, seen = 0;
    for (vxsql_waiter *p = q->head; p; p = p->next) {
        if (p == w) seen = 1;
        else if (seen) behind++;
        else still_ahead++;
    }
    struct vxsql_conn *h = q->owner;
    char holder[600];
    if (!q->held) {
        snprintf(holder, sizeof holder, "free");
    } else if (!h) {
        snprintf(holder, sizeof holder, "thread %llu, connection unknown, held %lld ms", vxsql_thread_id(q->holder), (long long)(now - q->taken_at));
    } else {
        int64_t since = vxsql_get(&h->step_since);
        snprintf(holder, sizeof holder, "thread %llu, connection %lld, held %lld ms, in sqlite3_step %s%lld ms, %lld steps since taking, last step code %lld, transaction %s, took it for \"%s\"",
                 vxsql_thread_id(q->holder), (long long)h->id, (long long)(now - q->taken_at),
                 since ? "for " : "no, ", (long long)(since ? now - since : 0),
                 (long long)vxsql_get(&h->steps), (long long)vxsql_get(&h->last_code),
                 vxsql_get(&h->open) ? "open" : "closed", h->took_sql);
    }
    vxsql_log("%s: thread %llu connection %lld waited %lld ms on %s; %d waiting ahead when it asked, %d still ahead, %d behind; turn taken %lld times meanwhile, finished holds %lld ms, of which waking %lld ms and in sqlite3_step %lld ms; longest hold so far %lld ms by connection %lld for \"%s\"; checks: no progress %d, moved %d, waking %d, in glue %d, stepped %d, in step %d, running %d, late %d; holder: %s",
              w->granted ? "slow wait" : "wait ran out", vxsql_thread_id(w->thread), w->conn ? (long long)w->conn->id : -1LL,
              (long long)(now - asked), q->key, ahead, still_ahead, behind, (long long)(q->grants - grants),
              (long long)(q->held_ms - base[0]), (long long)(q->wake_ms - base[1]), (long long)(q->step_ms - base[2]),
              (long long)q->max_hold, (long long)q->max_conn, q->max_sql,
              w->why[VXSQL_NO_PROGRESS], w->why[VXSQL_MOVED], w->why[VXSQL_WAKING], w->why[VXSQL_IN_GLUE], w->why[VXSQL_STEPPED], w->why[VXSQL_IN_STEP], w->why[VXSQL_RUNNING], w->late, holder);
}

// Hands the turn of [q] to the next waiter, or frees it.
static void vxsql_queue_give(vxsql_queue *q) {
    vxsql_lock(&q->mu);
    {
        int64_t held = vxsql_now() - q->taken_at;
        q->held_ms += held;
        if (q->owner) q->step_ms += q->owner->hold_step;
        if (held > q->max_hold) {
            q->max_hold = held;
            q->max_conn = q->owner ? q->owner->id : -1;
            snprintf(q->max_sql, sizeof q->max_sql, "%s", q->owner ? q->owner->took_sql : "");
        }
    }
    {
        int64_t held = vxsql_now() - q->taken_at;
        for (vxsql_waiter *p = q->head; p; p = p->next) {
            if (held > p->slowest) p->slowest = held;
        }
    }
    vxsql_waiter *w = q->head;
    if (w) {
        q->head = w->next;
        if (!q->head) q->tail = NULL;
        w->granted = 1;
        // The waiter's from now, before it wakes, so the giver asking again
        // waits its turn.
        q->holder = w->thread;
        q->owner = w->conn;
        q->taken_at = vxsql_now();
        q->taken_up = vxsql_uptime();
        q->grants++;
        // Until it wakes, the new holder is in this file's own code.
        q->woke = 0;
        vxsql_who_free(&q->who);
        q->who = w->who;
        memset(&w->who, 0, sizeof w->who);
        vxsql_signal(&w->cond);
    } else {
        q->held = 0;
        q->owner = NULL;
        vxsql_who_free(&q->who);
    }
    vxsql_unlock(&q->mu);
}

// Marks whether the holder [c] is in this file's own code, waiting for its
// queue's lock, which waiters read as progress (rule 3).
#define vxsql_in_glue(c, on) __atomic_store_n(&(c)->in_glue, (on), __ATOMIC_RELEASE)

// Gives the turn [c] holds back. Every give goes through here, so a holder
// waiting for the queue's lock never looks stuck to its waiters.
static void vxsql_holder_give(vxsql_conn *c) {
    vxsql_in_glue(c, 1);
    vxsql_queue_give(c->queue);
    vxsql_in_glue(c, 0);
}

// How a wait for a turn ran out.
typedef struct vxsql_late {
    int capped;             // the total wait passed the cap, not one holder
    int stalled;            // the holder made no progress for a whole busy timeout
    int64_t held;           // how long the holder it gave up on has held the turn, in milliseconds
    int ahead;              // waiters ahead of this one when it gave up
    int64_t waited, slowest; // its total wait, and the longest hold it saw
} vxsql_late;

// What a waiter saw of a turn at its last check.
typedef struct vxsql_seen {
    int64_t grants, steps;
} vxsql_seen;

static vxsql_seen vxsql_seen_now(vxsql_queue *q) {
    return (vxsql_seen){q->grants, q->owner ? vxsql_get(&q->owner->steps) : 0};
}

// A waiter's checks of a holder for progress: when it last checked, in
// nanoseconds of [vxsql_check_clock], and how many valid checks in a row
// found none.
typedef struct vxsql_checks {
    int64_t checked;
    int stalls;
} vxsql_checks;

// Returns what the waiter's check at [up] is, for checks every [every]
// nanoseconds under the busy timeout [timeout]: 0 not due yet, 1 valid,
// 2 late (more than half a timeout late: the waiter itself didn't run).
static int vxsql_check_kind(const vxsql_checks *k, int64_t up, int64_t every, int64_t timeout) {
    int64_t due = k->checked + every;
    if (up < due) return 0;
    return up - due <= timeout / 2 ? 1 : 2;
}

// Records the check at [up] of kind [kind], which found [progress] when
// valid, and reports whether the waiter gives up: two valid checks in a
// row without progress. A late check counts for nothing either way.
static bool vxsql_check_record(vxsql_checks *k, int64_t up, int kind, bool progress) {
    if (kind == 1) k->stalls = progress ? 0 : k->stalls + 1;
    k->checked = up;
    return k->stalls >= 2;
}

// Reports whether the holder of [q] made progress since a waiter saw
// [was], by the rules of docs/design/sqlite-turns.md, section 2. Runs
// under q->mu.

// Returns whether, and by which rule, the holder of [q] made progress
// since a waiter saw [was] (docs/design/sqlite-turns.md, section 2). Runs
// under q->mu.
static int vxsql_progress_why(vxsql_queue *q, vxsql_seen was) {
    if (!q->held || q->grants != was.grants) return VXSQL_MOVED;
    if (vxsql_who_ended(&q->who)) return VXSQL_NO_PROGRESS;
    if (!q->woke) return VXSQL_WAKING;
    if (q->owner && __atomic_load_n(&q->owner->in_glue, __ATOMIC_ACQUIRE)) return VXSQL_IN_GLUE;
    if (q->owner) {
        if (vxsql_get(&q->owner->steps) != was.steps) return VXSQL_STEPPED;
        if (vxsql_get(&q->owner->step_since) != 0) return VXSQL_IN_STEP;
    }
    return vxsql_who_running(&q->who) == 1 ? VXSQL_RUNNING : VXSQL_NO_PROGRESS;
}

static bool vxsql_progress(vxsql_queue *q, vxsql_seen was) { return vxsql_progress_why(q, was) != VXSQL_NO_PROGRESS; }

// Waits for the turn of [q] until one holder has held it for [ms]
// milliseconds, or the total wait passes the cap [vxsql_cap_ms].
// Returns 0 once the running thread holds it, 1 when the wait ran out
// (described in [late]), and 2 when this thread already holds it through
// another connection, which waiting would never see end.
static int vxsql_queue_take(vxsql_queue *q, int ms, struct vxsql_conn *c, const char *sql, vxsql_late *late) {
    vxsql_lock(&q->mu);
    if (c) {
        snprintf(c->took_sql, sizeof c->took_sql, "%s", sql ? sql : "");
        vxsql_set(&c->steps, 0);
        c->hold_step = 0;
    }
    if (!q->held) {
        q->held = 1;
        q->holder = vxsql_self();
        q->owner = c;
        q->taken_at = vxsql_now();
        q->taken_up = vxsql_uptime();
        q->grants++;
        q->woke = 1;
        vxsql_who_free(&q->who);
        q->who = vxsql_who_self();
        vxsql_unlock(&q->mu);
        return 0;
    }
    if (vxsql_same(q->holder, vxsql_self())) {
        vxsql_unlock(&q->mu);
        return 2;
    }
    vxsql_waiter w = {0};
    w.thread = vxsql_self();
    w.conn = c;
    w.who = vxsql_who_self();
    vxsql_cond_init(&w.cond);
    int ahead = 0;
    for (vxsql_waiter *p = q->head; p; p = p->next) ahead++;
    if (q->tail) q->tail->next = &w;
    else q->head = &w;
    q->tail = &w;
    int64_t asked = vxsql_now(), grants = q->grants;
    int64_t base[3] = {q->held_ms, q->wake_ms, q->step_ms};
    // The busy timeout bounds how long the holder may make no progress,
    // so a slow holder, or a long line that keeps moving, doesn't run out;
    // the cap bounds the whole wait (docs/design/sqlite-turns.md). The
    // waiter checks every half timeout, on a clock that stops while the
    // system sleeps, and gives up after two valid checks in a row without
    // progress. A check that comes more than half a timeout late, because
    // the waiter itself didn't run, is skipped without undoing the checks
    // before it.
    int64_t timeout = ms > 0 ? ms : 0, cap = asked + vxsql_cap_ms(timeout, c ? c->max_wait : 0);
    int64_t timeout_ns = timeout * 1000000, every = timeout_ns / 2 > 0 ? timeout_ns / 2 : 1;
    vxsql_checks checks = {vxsql_check_clock(vxsql_uptime()), 0};
    vxsql_seen seen = vxsql_seen_now(q);
    int capped = 0, stalled = 0;
    // waited_on in tests/sqlite_glue_test.go copies this loop's schedule;
    // keep the two in step.
    while (!w.granted) {
        int64_t to_cap = cap - vxsql_now();
        if (to_cap <= 0) {
            capped = 1;
            break;
        }
        if (timeout == 0) {
            stalled = 1;
            break;
        }
        int64_t up = vxsql_check_clock(vxsql_uptime());
        int kind = vxsql_check_kind(&checks, up, every, timeout_ns);
        if (kind == 0) {
            int64_t d = vxsql_check_wait_ms(checks.checked + every, up);
            vxsql_wait(&w.cond, &q->mu, d < to_cap ? d : to_cap);
            continue;
        }
        int why = kind == 1 ? vxsql_progress_why(q, seen) : VXSQL_NO_PROGRESS;
        if (kind == 1) w.why[why]++;
        else w.late++;
        bool gave_up = vxsql_check_record(&checks, up, kind, why != VXSQL_NO_PROGRESS);
        seen = vxsql_seen_now(q);
        if (gave_up) {
            stalled = 1;
            break;
        }
    }
    // Granted while giving up still takes the turn, so no grant is lost.
    int got = w.granted;
    if (got) q->woke = 1;
    else vxsql_who_free(&w.who);
    if (!got && late) {
        int64_t held = vxsql_now() - q->taken_at;
        late->capped = capped;
        late->stalled = stalled;
        // A stalled holder's hold is measured on the clock the stall was,
        // from the take, before the waiter asked: so it is never shorter
        // than the busy timeout, however coarse the clocks (GetTickCount64
        // moves in 15.6 ms steps).
#ifdef VXSQL_PLANT_HELD_STEADY
        // The negative control of the hold's clock: the steady one.
        late->held = held;
#else
        late->held = stalled ? (vxsql_uptime() - q->taken_up) / 1000000 : held;
#endif
        late->ahead = 0;
        for (vxsql_waiter *p = q->head; p && p != &w; p = p->next) late->ahead++;
        late->waited = vxsql_now() - asked;
        late->slowest = w.slowest > held ? w.slowest : held;
    }
    if (got) q->wake_ms += vxsql_now() - q->taken_at;
    if (vxsql_logging() && (!got || vxsql_now() - asked >= VXSQL_SLOW_MS)) vxsql_log_wait(q, &w, asked, ahead, grants, base);
    if (!got) {
        // Out of the line, so the turn never goes to a waiter that left.
        vxsql_waiter **p = &q->head, *prev = NULL;
        for (; *p; prev = *p, p = &(*p)->next) {
            if (*p == &w) {
                *p = w.next;
                if (q->tail == &w) q->tail = prev;
                break;
            }
        }
    }
    vxsql_unlock(&q->mu);
    vxsql_cond_free(&w.cond);
    return got ? 0 : 1;
}

static void vxsql_conn_free(void *p) {
    vxsql_conn *c = p;
    if (c->depth > 0 && c->queue) vxsql_holder_give(c);
    if (c->queue) vxsql_queue_put(c->queue);
    free(c);
}

// Returns what [db] keeps about its turns, made on first use.
static vxsql_conn *vxsql_conn_of(sqlite3 *db) {
    vxsql_conn *c = sqlite3_get_clientdata(db, VXSQL_CONN);
    if (c) return c;
    c = calloc(1, sizeof *c);
    if (!c) return NULL;
    static int64_t ids;
    c->id = __atomic_add_fetch(&ids, 1, __ATOMIC_RELAXED);
    const char *path = sqlite3_db_filename(db, "main");
    if (path && path[0]) c->queue = vxsql_queue_get(path);
    if (vxsql_logging()) {
        vxsql_log("connection %lld on thread %llu: %s shares the turn of %s", (long long)c->id, vxsql_thread_id(vxsql_self()), path ? path : "", c->queue ? c->queue->key : "nothing");
    }
    if (sqlite3_set_clientdata(db, VXSQL_CONN, c, vxsql_conn_free) != SQLITE_OK) {
        if (c->queue) vxsql_queue_put(c->queue);
        free(c);
        return NULL;
    }
    return c;
}

// Takes the turn to write for [db], within its busy timeout per holder.
// Returns SQLITE_OK, or SQLITE_BUSY with the reason vxsql_errmsg gives.
static int vxsql_turn_take(sqlite3 *db, const char *sql) {
    vxsql_conn *c = vxsql_conn_of(db);
    if (!c || !c->queue || c->depth > 0) return SQLITE_OK;
    int ms = db->busyTimeout;
    vxsql_late late = {0};
    switch (vxsql_queue_take(c->queue, ms, c, sql, &late)) {
    case 0:
        c->depth = 1;
        return SQLITE_OK;
    case 1:
        if (late.capped) {
            snprintf(c->err, sizeof c->err, "waited %lld ms behind %d writers for the write turn on %s, past the cap on the whole wait (%lld ms); the slowest holder kept it %lld ms, busy timeout %d ms", (long long)late.waited, late.ahead, sqlite3_db_filename(db, "main"), (long long)vxsql_cap_ms(ms, c->max_wait), (long long)late.slowest, ms);
        } else {
            snprintf(c->err, sizeof c->err, "another connection of this program has an open write transaction on %s; its holder kept the write turn for %lld ms and made no progress for the last %d ms (the busy timeout), with %d waiters ahead", sqlite3_db_filename(db, "main"), (long long)late.held, ms, late.ahead);
        }
        return SQLITE_BUSY;
    default:
        snprintf(c->err, sizeof c->err, "%s is being written through another connection on this thread, which can't finish while this one waits; write through that connection", sqlite3_db_filename(db, "main"));
        return SQLITE_BUSY;
    }
}

// Gives the turn of [db] back.
static void vxsql_turn_give(sqlite3 *db) {
    vxsql_conn *c = sqlite3_get_clientdata(db, VXSQL_CONN);
    if (!c || !c->queue || c->depth == 0) return;
    c->depth = 0;
    c->stmt = NULL;
    vxsql_holder_give(c);
}

// Gives back the turn the write [s] took, once it is reset or finalized,
// unless a transaction it opened holds it now.
static void vxsql_turn_stmt_done(sqlite3_stmt *s) {
    sqlite3 *db = sqlite3_db_handle(s);
    vxsql_conn *c = sqlite3_get_clientdata(db, VXSQL_CONN);
    if (c && c->stmt == s && sqlite3_get_autocommit(db)) vxsql_turn_give(db);
}

// Release functions take the pointer as the runtime holds it.
void vxsql_close(void *db) { sqlite3_close_v2(db); }
// A write finalized before it finished holds SQLite's lock until then,
// so its turn goes back after. A closed connection has no state left, and
// one that has state outlives the statement.
void vxsql_finalize(void *stmt) {
    sqlite3 *db = sqlite3_db_handle(stmt);
    vxsql_conn *c = sqlite3_get_clientdata(db, VXSQL_CONN);
    bool held = c && c->stmt == stmt;
    sqlite3_finalize(stmt);
    if (held && sqlite3_get_autocommit(db)) vxsql_turn_give(db);
}

const char *vxsql_version(void) { return sqlite3_libversion(); }

int64_t vxsql_open(const char *path, int64_t flags, sqlite3 **out) {
    return sqlite3_open_v2(path, out, (int)flags | SQLITE_OPEN_EXRESCODE, NULL);
}

// Returns why the last call on [db] failed: SQLite's message, or why it
// couldn't take the turn to write, which is told once.
const char *vxsql_errmsg(sqlite3 *db) {
    static _Thread_local char told[512];
    vxsql_conn *c = sqlite3_get_clientdata(db, VXSQL_CONN);
    if (c && c->err[0]) {
        memcpy(told, c->err, sizeof told);
        c->err[0] = 0;
        return told;
    }
    return sqlite3_errmsg(db);
}
const char *vxsql_errstr(int64_t code) { return sqlite3_errstr((int)code); }
int64_t vxsql_busy_timeout(sqlite3 *db, int64_t ms) { return sqlite3_busy_timeout(db, (int)ms); }

// Sets the cap on the whole wait for the write turn of [db], in
// milliseconds. Returns 0, or 1 when the connection's state can't be made.
int64_t vxsql_max_wait(sqlite3 *db, int64_t ms) {
    vxsql_conn *c = vxsql_conn_of(db);
    if (!c) return 1;
    c->max_wait = ms;
    return 0;
}
int64_t vxsql_changes(sqlite3 *db) { return sqlite3_changes64(db); }
int64_t vxsql_total_changes(sqlite3 *db) { return sqlite3_total_changes64(db); }
int64_t vxsql_last_insert_rowid(sqlite3 *db) { return sqlite3_last_insert_rowid(db); }
bool vxsql_autocommit(sqlite3 *db) { return sqlite3_get_autocommit(db) != 0; }

// Compiles the first statement of sql from byte [offset] on, setting *tail
// to the offset just past it. *out stays NULL when only spaces and comments
// are left.
int64_t vxsql_prepare(sqlite3 *db, const char *sql, int64_t offset, sqlite3_stmt **out, int64_t *tail) {
    const char *end = NULL;
    int code = sqlite3_prepare_v2(db, sql + offset, -1, out, &end);
    *tail = end ? (int64_t)(end - sql) : offset;
    return code;
}

// Records again which thread and task hold the turn of [c], which holds it
// and is about to step, so a waiter watches the task that runs it now.
// While [c] holds the turn, only its own thread changes who holds it, so
// the common case takes no lock: a holder never waits behind a waiter
// that the system stopped while it held the queue's lock.
static void vxsql_who_refresh(vxsql_conn *c) {
    vxsql_queue *q = c->queue;
    if (vxsql_same(q->holder, vxsql_self())) {
#ifndef _WIN32
        if (q->who.slot) __atomic_store_n(&q->who.task, vx_task_slot_task(q->who.slot), __ATOMIC_RELEASE);
#endif
        return;
    }
    vxsql_in_glue(c, 1);
    vxsql_lock(&q->mu);
    if (q->held && q->owner == c) {
        vxsql_who_free(&q->who);
        q->who = vxsql_who_self();
        q->holder = vxsql_self();
    }
    vxsql_unlock(&q->mu);
    vxsql_in_glue(c, 0);
}

// Reports whether [s] starts a transaction: BEGIN, or SAVEPOINT outside
// one, after any spaces and comments.
static bool vxsql_begins(sqlite3_stmt *s) {
    const char *sql = sqlite3_sql(s);
    if (!sql) return false;
    for (;;) {
        while (*sql == ' ' || *sql == '\t' || *sql == '\n' || *sql == '\r' || *sql == '\f') sql++;
        if (sql[0] == '-' && sql[1] == '-') {
            while (*sql && *sql != '\n') sql++;
        } else if (sql[0] == '/' && sql[1] == '*') {
            const char *end = strstr(sql + 2, "*/");
            if (!end) return false;
            sql = end + 2;
        } else {
            break;
        }
    }
    return sqlite3_strnicmp(sql, "BEGIN", 5) == 0 || sqlite3_strnicmp(sql, "SAVEPOINT", 9) == 0;
}

// Runs [s] to its next row. A write outside a transaction, and a statement
// that starts one, first take the turn to write; it goes back once the
// write is done or the transaction has ended.
int64_t vxsql_step(sqlite3_stmt *s) {
    sqlite3 *db = sqlite3_db_handle(s);
    vxsql_conn *c = NULL;
    bool was_auto = sqlite3_get_autocommit(db);
    if (was_auto && !sqlite3_stmt_busy(s)) {
        bool begins = vxsql_begins(s);
        if (begins || !sqlite3_stmt_readonly(s)) {
            c = vxsql_conn_of(db);
            if (c && c->queue && c->depth == 0) {
                int code = vxsql_turn_take(db, sqlite3_sql(s));
                if (code != SQLITE_OK) return code;
                c->stmt = begins ? NULL : s;
            }
        }
    }
    if (!c) c = sqlite3_get_clientdata(db, VXSQL_CONN);
    if (c && c->queue && c->depth > 0) vxsql_who_refresh(c);
    int64_t start = vxsql_now();
    if (c) vxsql_set(&c->step_since, start);
    int code = sqlite3_step(s);
    if (c) {
        vxsql_set(&c->step_since, 0);
        vxsql_set(&c->last_code, code);
        vxsql_set(&c->steps, vxsql_get(&c->steps) + 1);
        vxsql_set(&c->open, !sqlite3_get_autocommit(db));
        int64_t took = vxsql_now() - start;
        if (c->depth > 0) c->hold_step += took;
        if (took >= VXSQL_SLOW_MS && vxsql_logging()) {
            vxsql_log("slow step: connection %lld took %lld ms, code %d, %s the turn, for \"%.160s\"", (long long)c->id, (long long)took, code, c->depth > 0 ? "holding" : "not holding", sqlite3_sql(s));
        }
    }
    if (was_auto && !sqlite3_get_autocommit(db)) {
        // A transaction opened that vxsql_begins didn't see coming. It may
        // already hold SQLite's write lock, so it never waits for the turn
        // while holding it: it takes a free turn, or rolls back and fails.
        if (!c) c = vxsql_conn_of(db);
        if (c && c->queue && c->depth == 0) {
            if (vxsql_queue_take(c->queue, 0, c, sqlite3_sql(s), NULL) != 0) {
                sqlite3_exec(db, "ROLLBACK", NULL, NULL, NULL);
                snprintf(c->err, sizeof c->err, "a transaction began on %s in a way vex:sqlite couldn't tell in advance while another connection of this program was writing it, so it was rolled back; begin it with its own BEGIN statement to wait for its turn", sqlite3_db_filename(db, "main"));
                return SQLITE_BUSY;
            }
            c->depth = 1;
            c->stmt = NULL;
        }
    }
    if (!c) c = sqlite3_get_clientdata(db, VXSQL_CONN);
    if (c && c->queue && c->depth > 0) {
        if ((code & 0xFF) == SQLITE_BUSY && strcmp(sqlite3_errmsg(db), sqlite3_errstr(SQLITE_BUSY)) == 0) {
            // This program's other writers wait in line, so the lock is
            // another process's, or a reader's in rollback-journal mode.
            snprintf(c->err, sizeof c->err, "another process, or a reader on another connection, holds the database lock on %s for longer than the busy timeout (%d ms)", sqlite3_db_filename(db, "main"), db->busyTimeout);
        }
        bool open = !sqlite3_get_autocommit(db);
        if (c->stmt == s ? code != SQLITE_ROW && !open : c->stmt == NULL && !open) {
            vxsql_turn_give(db);
        } else if (open && (c->stmt == s || was_auto)) {
            // The write left a transaction open, or this statement opened
            // one while an earlier write was stepped part way: the
            // transaction holds the turn now, and COMMIT gives it back.
            c->stmt = NULL;
        }
    }
    return code;
}

int64_t vxsql_reset(sqlite3_stmt *s) {
    int64_t code = sqlite3_reset(s);
    vxsql_turn_stmt_done(s);
    return code;
}
int64_t vxsql_clear_bindings(sqlite3_stmt *s) { return sqlite3_clear_bindings(s); }
int64_t vxsql_parameter_count(sqlite3_stmt *s) { return sqlite3_bind_parameter_count(s); }
int64_t vxsql_parameter_index(sqlite3_stmt *s, const char *name) { return sqlite3_bind_parameter_index(s, name); }
const char *vxsql_parameter_name(sqlite3_stmt *s, int64_t i) { return sqlite3_bind_parameter_name(s, (int)i); }
bool vxsql_readonly(sqlite3_stmt *s) { return sqlite3_stmt_readonly(s) != 0; }

int64_t vxsql_bind_null(sqlite3_stmt *s, int64_t i) { return sqlite3_bind_null(s, (int)i); }
int64_t vxsql_bind_int(sqlite3_stmt *s, int64_t i, int64_t v) { return sqlite3_bind_int64(s, (int)i, v); }
int64_t vxsql_bind_float(sqlite3_stmt *s, int64_t i, double v) { return sqlite3_bind_double(s, (int)i, v); }

int64_t vxsql_bind_text(sqlite3_stmt *s, int64_t i, const char *text) {
    return sqlite3_bind_text(s, (int)i, text, -1, SQLITE_TRANSIENT);
}

// Text holding NUL characters, as its UTF-8 bytes.
int64_t vxsql_bind_text_bytes(sqlite3_stmt *s, int64_t i, const uint8_t *data, int64_t len) {
    return sqlite3_bind_text64(s, (int)i, len ? (const char *)data : "", (sqlite3_uint64)len, SQLITE_TRANSIENT, SQLITE_UTF8);
}

// Bytes arrive as a pointer and a count; an empty blob may have no pointer.
int64_t vxsql_bind_blob(sqlite3_stmt *s, int64_t i, const uint8_t *data, int64_t len) {
    if (len == 0) return sqlite3_bind_zeroblob(s, (int)i, 0);
    return sqlite3_bind_blob64(s, (int)i, data, (sqlite3_uint64)len, SQLITE_TRANSIENT);
}

int64_t vxsql_column_count(sqlite3_stmt *s) { return sqlite3_column_count(s); }
const char *vxsql_column_name(sqlite3_stmt *s, int64_t i) { return sqlite3_column_name(s, (int)i); }
const char *vxsql_column_decltype(sqlite3_stmt *s, int64_t i) { return sqlite3_column_decltype(s, (int)i); }
int64_t vxsql_column_type(sqlite3_stmt *s, int64_t i) { return sqlite3_column_type(s, (int)i); }
int64_t vxsql_column_int(sqlite3_stmt *s, int64_t i) { return sqlite3_column_int64(s, (int)i); }
double vxsql_column_float(sqlite3_stmt *s, int64_t i) { return sqlite3_column_double(s, (int)i); }
int64_t vxsql_column_bytes(sqlite3_stmt *s, int64_t i) { return sqlite3_column_bytes(s, (int)i); }
const uint8_t *vxsql_column_text(sqlite3_stmt *s, int64_t i) { return sqlite3_column_text(s, (int)i); }
const uint8_t *vxsql_column_blob(sqlite3_stmt *s, int64_t i) { return sqlite3_column_blob(s, (int)i); }
