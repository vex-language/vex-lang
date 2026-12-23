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

// A connection waiting for the turn.
typedef struct vxsql_waiter {
    struct vxsql_waiter *next;
    vxsql_cond cond;
    vxsql_thread thread;
    struct vxsql_conn *conn;
    int64_t slowest;        // the longest hold that ended while it waited
    int granted;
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
    int64_t grants;         // how many times the turn was taken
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
    return (int64_t)t.tv_sec * 1000 + t.tv_nsec / 1000000;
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
    vxsql_log("%s: thread %llu connection %lld waited %lld ms on %s; %d waiting ahead when it asked, %d still ahead, %d behind; turn taken %lld times meanwhile, finished holds %lld ms, of which waking %lld ms and in sqlite3_step %lld ms; longest hold so far %lld ms by connection %lld for \"%s\"; holder: %s",
              w->granted ? "slow wait" : "wait ran out", vxsql_thread_id(w->thread), w->conn ? (long long)w->conn->id : -1LL,
              (long long)(now - asked), q->key, ahead, still_ahead, behind, (long long)(q->grants - grants),
              (long long)(q->held_ms - base[0]), (long long)(q->wake_ms - base[1]), (long long)(q->step_ms - base[2]),
              (long long)q->max_hold, (long long)q->max_conn, q->max_sql, holder);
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
        q->grants++;
        vxsql_signal(&w->cond);
    } else {
        q->held = 0;
        q->owner = NULL;
    }
    vxsql_unlock(&q->mu);
}

// How a wait for a turn ran out.
typedef struct vxsql_late {
    int capped;             // the total wait passed the cap, not one holder
    int ahead;              // waiters ahead of this one when it gave up
    int64_t waited, slowest; // its total wait, and the longest hold it saw
} vxsql_late;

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
        q->grants++;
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
    vxsql_cond_init(&w.cond);
    int ahead = 0;
    for (vxsql_waiter *p = q->head; p; p = p->next) ahead++;
    if (q->tail) q->tail->next = &w;
    else q->head = &w;
    q->tail = &w;
    int64_t asked = vxsql_now(), grants = q->grants;
    int64_t base[3] = {q->held_ms, q->wake_ms, q->step_ms};
    // The busy timeout bounds each holder, so a long line that keeps moving
    // doesn't run out, and each new holder restarts it; the cap bounds the
    // whole wait.
    int64_t timeout = ms > 0 ? ms : 0, cap = asked + vxsql_cap_ms(timeout, c ? c->max_wait : 0);
    int capped = 0;
    while (!w.granted) {
        int64_t now = vxsql_now();
        int64_t left = q->taken_at + timeout - now, to_cap = cap - now;
        if (to_cap <= 0) {
            capped = 1;
            break;
        }
        if (left <= 0) break;
        vxsql_wait(&w.cond, &q->mu, left < to_cap ? left : to_cap);
    }
    int got = w.granted;
    if (!got && late) {
        int64_t held = vxsql_now() - q->taken_at;
        late->capped = capped;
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
    if (c->depth > 0 && c->queue) vxsql_queue_give(c->queue);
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
            snprintf(c->err, sizeof c->err, "another connection of this program has an open write transaction on %s; one holder kept the write turn for %lld ms, longer than the busy timeout (%d ms), with %d waiters ahead", sqlite3_db_filename(db, "main"), (long long)late.slowest, ms, late.ahead);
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
    vxsql_queue_give(c->queue);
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
