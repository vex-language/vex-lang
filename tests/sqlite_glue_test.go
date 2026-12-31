package tests

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/cc"
)

// Checks the write turns of vex:sqlite's glue from C, for cases a Vex
// program can't reach: each subtest runs one check of [sqliteGlueCheck].
func TestSqliteGlue(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the checks use POSIX threads and paths")
	}
	command, err := cc.Command()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	packed, err := os.ReadFile("../compiler/modules/std/sqlite/sqlite3.c.gz")
	if err != nil {
		t.Fatal(err)
	}
	r, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	var amalgamation bytes.Buffer
	if _, err := amalgamation.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "check.c")
	if err := os.WriteFile(filepath.Join(dir, "sqlite3.c"), amalgamation.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(sqliteGlueCheck), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "check")
	std, _ := filepath.Abs("../compiler/modules/std")
	cargs := append(command[1:len(command):len(command)], "-std=gnu11", "-pthread", "-I", dir, "-I", std)
	cargs = append(cargs, strings.Fields(os.Getenv("VEX_CFLAGS"))...)
	cargs = append(cargs, "-o", exe, file, "-lm")
	if out, err := exec.Command(command[0], cargs...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	// Runs the check [name] of [exe] and returns whether it printed "ok",
	// with what it printed.
	check := func(exe, name string) (bool, string) {
		var stderr bytes.Buffer
		cmd := exec.Command(exe, name, t.TempDir())
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return err == nil && strings.TrimSpace(string(out)) == "ok", fmt.Sprintf("%v\n%s%s", err, out, stderr.String())
	}
	for _, name := range []string{"fallback", "root", "finalize", "exited", "progress", "schedule", "clock"} {
		t.Run(name, func(t *testing.T) {
			if ok, out := check(exe, name); !ok {
				t.Fatal(out)
			}
		})
	}
	// With a steady clock that moves in coarse steps, as Windows' does, a
	// stalled holder's reported hold still covers the busy timeout; with
	// the hold measured on that clock instead (VXSQL_PLANT_HELD_STEADY),
	// holds that cross no 10 s step read as 0 ms, so nearly all fall short.
	t.Run("held", func(t *testing.T) {
		for _, planted := range []bool{false, true} {
			flags := []string{"-DVXSQL_PLANT_COARSE_NOW"}
			if planted {
				flags = append(flags, "-DVXSQL_PLANT_HELD_STEADY")
			}
			coarse := filepath.Join(dir, fmt.Sprintf("check-coarse-%v", planted))
			args := append(cargs[:len(cargs)-4:len(cargs)-4], flags...)
			args = append(args, "-o", coarse, file, "-lm")
			if out, err := exec.Command(command[0], args...).CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			ok, out := check(coarse, "held")
			if ok == planted {
				t.Errorf("planted %v: ok %v\n%s", planted, ok, out)
			} else if planted {
				t.Logf("planted: %s", strings.TrimSpace(out))
			}
		}
	})
}

// The C side of [TestSqliteGlue]: `check <name> <folder>` runs the check
// [name] on databases in [folder] and prints "ok", or what failed.
const sqliteGlueCheck = `#include "sqlite/glue.c"
#include <pthread.h>
#include <unistd.h>
` + cCheckHeader + `
// The runtime's thread slots, as vexrt.h keeps them, for the C threads
// of these checks: each runs one task, 1, and its slot dies with it.
struct vx_task_slot {
    uint64_t task;
    int refs;
    int alive;
};
static pthread_key_t slot_key;
static pthread_once_t slot_once = PTHREAD_ONCE_INIT;
static __thread vx_task_slot *my_slot;

void vx_task_slot_drop(vx_task_slot *s) {
    if (s && __atomic_sub_fetch(&s->refs, 1, __ATOMIC_ACQ_REL) == 0) free(s);
}
static void slot_end(void *p) {
    vx_task_slot *s = p;
    __atomic_store_n(&s->alive, 0, __ATOMIC_RELEASE);
    vx_task_slot_drop(s);
}
static void slot_init(void) { pthread_key_create(&slot_key, slot_end); }
vx_task_slot *vx_task_slot_take(void) {
    if (!my_slot) {
        pthread_once(&slot_once, slot_init);
        my_slot = calloc(1, sizeof *my_slot);
        my_slot->refs = 1;
        my_slot->alive = 1;
        my_slot->task = 1;
        pthread_setspecific(slot_key, my_slot);
    }
    __atomic_add_fetch(&my_slot->refs, 1, __ATOMIC_ACQ_REL);
    return my_slot;
}
uint64_t vx_task_slot_task(vx_task_slot *s) { return __atomic_load_n(&s->task, __ATOMIC_ACQUIRE); }
int vx_task_slot_alive(vx_task_slot *s) { return __atomic_load_n(&s->alive, __ATOMIC_ACQUIRE); }

static sqlite3 *open_db(const char *path) {
    sqlite3 *db = NULL;
    EQ(vxsql_open(path, SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE | SQLITE_OPEN_NOMUTEX, &db), SQLITE_OK);
    sqlite3_busy_timeout(db, 2000);
    return db;
}

// Steps [sql] to its end through the glue and returns the last code.
static int64_t run(sqlite3 *db, const char *sql) {
    sqlite3_stmt *s = NULL;
    int64_t tail = 0, code = vxsql_prepare(db, sql, 0, &s, &tail);
    if (code != SQLITE_OK) return code;
    while ((code = vxsql_step(s)) == SQLITE_ROW) {}
    vxsql_finalize(s);
    return code;
}

static const char *path;
static int holding, release;

// Holds the turn of [path] through a BEGIN on its own connection until
// told to release it.
static void *holder(void *arg) {
    (void)arg;
    sqlite3 *db = open_db(path);
    EQ(run(db, "BEGIN"), SQLITE_DONE);
    __atomic_store_n(&holding, 1, __ATOMIC_RELEASE);
    while (!__atomic_load_n(&release, __ATOMIC_ACQUIRE)) usleep(1000);
    EQ(run(db, "COMMIT"), SQLITE_DONE);
    sqlite3_close_v2(db);
    return NULL;
}

// Opens a write transaction behind the glue's back.
static void raw_begin(sqlite3_context *ctx, int argc, sqlite3_value **argv) {
    (void)argc;
    (void)argv;
    sqlite3_result_int(ctx, sqlite3_exec(sqlite3_context_db_handle(ctx), "BEGIN IMMEDIATE", NULL, NULL, NULL));
}

// A transaction that a step opens without a BEGIN the glue sees, while
// another connection holds the turn, is rolled back and fails.
static void check_fallback(void) {
    sqlite3 *db = open_db(path);
    EQ(run(db, "CREATE TABLE t(x)"), SQLITE_DONE);
    EQ(sqlite3_create_function(db, "raw_begin", 0, SQLITE_UTF8, NULL, raw_begin, NULL, NULL), SQLITE_OK);
    pthread_t t;
    pthread_create(&t, NULL, holder, NULL);
    while (!__atomic_load_n(&holding, __ATOMIC_ACQUIRE)) usleep(1000);

    sqlite3_stmt *s = NULL;
    int64_t tail = 0;
    EQ(vxsql_prepare(db, "SELECT raw_begin()", 0, &s, &tail), SQLITE_OK);
    EQ(vxsql_step(s), SQLITE_BUSY);
    CHECK(sqlite3_get_autocommit(db));
    const char *msg = vxsql_errmsg(db);
    CHECK(strstr(msg, "rolled back") != NULL);
    CHECK(strstr(msg, "begin it with its own BEGIN statement") != NULL);
    vxsql_conn *c = sqlite3_get_clientdata(db, VXSQL_CONN);
    EQ(c->depth, 0);
    vxsql_finalize(s);

    __atomic_store_n(&release, 1, __ATOMIC_RELEASE);
    pthread_join(t, NULL);
    EQ(run(db, "INSERT INTO t VALUES (1)"), SQLITE_DONE);
    sqlite3_close_v2(db);
}

// A file not yet made in the root folder shares the key it has once made.
static void check_root(void) {
    char name[64];
    snprintf(name, sizeof name, "/vex-turns-%d.db", (int)getpid());
    CHECK(access(name, F_OK) != 0);
    char *key = vxsql_canonical(name);
    if (strcmp(key, name) != 0) printf("key of %s: %s\n", name, key);
    CHECK(strcmp(key, name) == 0);
    free(key);
}

static int profiled, held_at_finalize;

// Notes whether the connection still holds the turn as SQLite finishes a
// statement, before it lets go of the statement's lock.
static int profile(unsigned kind, void *ctx, void *p, void *x) {
    (void)kind;
    (void)p;
    (void)x;
    vxsql_conn *c = sqlite3_get_clientdata(ctx, VXSQL_CONN);
    profiled++;
    held_at_finalize = c && c->depth > 0 && c->queue->held && c->queue->owner == c;
    return 0;
}

// A write finalized partway through, which holds SQLite's lock until it
// is finalized, keeps the turn until then and gives it back after.
static void check_finalize(void) {
    sqlite3 *db = open_db(path);
    EQ(run(db, "CREATE TABLE t(x)"), SQLITE_DONE);
    sqlite3_stmt *s = NULL;
    int64_t tail = 0;
    EQ(vxsql_prepare(db, "INSERT INTO t VALUES (1), (2) RETURNING x", 0, &s, &tail), SQLITE_OK);
    sqlite3_trace_v2(db, SQLITE_TRACE_PROFILE, profile, db);
    EQ(vxsql_step(s), SQLITE_ROW);
    EQ(profiled, 0);
    vxsql_conn *c = sqlite3_get_clientdata(db, VXSQL_CONN);
    EQ(c->depth, 1);
    vxsql_finalize(s);
    sqlite3_trace_v2(db, 0, NULL, NULL);
    EQ(profiled, 1);
    EQ(held_at_finalize, 1);
    EQ(c->depth, 0);
    EQ(c->queue->held, 0);
    sqlite3_close_v2(db);
}

// Takes the turn of [path] with a BEGIN on its own connection and ends
// the thread without giving it back, as a thread that dies holding it.
static void *quitter(void *arg) {
    (void)arg;
    sqlite3 *db = open_db(path);
    EQ(run(db, "BEGIN"), SQLITE_DONE);
    EQ(run(db, "INSERT INTO t VALUES (1)"), SQLITE_DONE);
    return NULL;
}

// A holder whose thread ended makes no progress, so a waiter gives up
// within two busy timeouts, long before the cap.
static void check_exited(void) {
    sqlite3 *setup = open_db(path);
    EQ(run(setup, "CREATE TABLE t (i INTEGER)"), SQLITE_DONE);
    pthread_t t;
    pthread_create(&t, NULL, quitter, NULL);
    pthread_join(t, NULL);
    sqlite3 *db = open_db(path);
    sqlite3_busy_timeout(db, 300);
    int64_t start = vxsql_now();
    int64_t code = run(db, "INSERT INTO t VALUES (2)");
    int64_t took = vxsql_now() - start;
    EQ(code & 0xFF, SQLITE_BUSY);
    CHECK(strstr(vxsql_errmsg(db), "made no progress") != NULL);
    CHECK(took >= 300 && took < 900);
    if (took >= 900) printf("took %lld ms\n", (long long)took);
}

// The rules of docs/design/sqlite-turns.md on a turn set up by hand.
static void check_progress(void) {
    vxsql_queue q = {0};
    vxsql_conn c = {0};
    q.held = 1;
    q.owner = &c;
    q.who = vxsql_who_self();
    vxsql_seen was = vxsql_seen_now(&q);
    // Rule 3: granted and not awake counts, while the thread lives.
    q.woke = 0;
    CHECK(vxsql_progress(&q, was));
    // Rule 1: a step.
    q.woke = 1;
    vxsql_set(&c.steps, 1);
    CHECK(vxsql_progress(&q, was));
    was = vxsql_seen_now(&q);
    // Rule 2: inside a step.
    vxsql_set(&c.step_since, 5);
    CHECK(vxsql_progress(&q, was));
    vxsql_set(&c.step_since, 0);
    // Rule 4: this thread runs its task, 1. Another task holding it
    // doesn't run.
    CHECK(vxsql_progress(&q, was));
    q.who.task = 2;
    CHECK(!vxsql_progress(&q, was));
    q.who.task = 1;
    // A thread that ended wins over rules 3 and 4.
    __atomic_store_n(&q.who.slot->alive, 0, __ATOMIC_RELEASE);
    CHECK(!vxsql_progress(&q, was));
    q.woke = 0;
    CHECK(!vxsql_progress(&q, was));
    __atomic_store_n(&q.who.slot->alive, 1, __ATOMIC_RELEASE);
    // A new grant is the line moving.
    q.grants++;
    q.who.task = 2;
    CHECK(vxsql_progress(&q, was));
    vxsql_who_free(&q.who);
}

#define MS 1000000LL

// The waiter's check schedule, with checks every 150 ms under a busy
// timeout of 300 ms: a late check is skipped without undoing the valid
// ones before it, and two valid checks in a row without progress give up.
static void check_schedule(void) {
    vxsql_checks k = {0, 0};
    EQ(vxsql_check_kind(&k, 100 * MS, 150 * MS, 300 * MS), 0);
    EQ(vxsql_check_kind(&k, 150 * MS, 150 * MS, 300 * MS), 1);
    EQ(vxsql_check_kind(&k, 300 * MS, 150 * MS, 300 * MS), 1);
    EQ(vxsql_check_kind(&k, 301 * MS, 150 * MS, 300 * MS), 2);
    // One valid check without progress.
    CHECK(!vxsql_check_record(&k, 150 * MS, 1, false));
    EQ(k.stalls, 1);
    // A pause: the next check is 5 s late and is skipped; the stall stays.
    EQ(vxsql_check_kind(&k, 5150 * MS, 150 * MS, 300 * MS), 2);
    CHECK(!vxsql_check_record(&k, 5150 * MS, 2, false));
    EQ(k.stalls, 1);
    // The window starts again at the late check; the next valid check
    // without progress gives up.
    EQ(vxsql_check_kind(&k, 5300 * MS, 150 * MS, 300 * MS), 1);
    CHECK(vxsql_check_record(&k, 5300 * MS, 1, false));
    // Progress clears the run.
    k = (vxsql_checks){0, 0};
    CHECK(!vxsql_check_record(&k, 150 * MS, 1, false));
    CHECK(!vxsql_check_record(&k, 300 * MS, 1, true));
    EQ(k.stalls, 0);
    CHECK(!vxsql_check_record(&k, 450 * MS, 1, false));
}

// Runs the waiter's loop of vxsql_queue_take on a fake clock against a
// holder that makes no progress: it starts at [t0] nanoseconds, each
// step costs [cost], and each wait ends exactly when asked, as Linux's
// do. Returns how long the waiter waited before it gave up.
static int64_t waited_on(int64_t t0, int64_t cost, int64_t timeout) {
    int64_t every = timeout / 2, t = t0;
    vxsql_checks k = {vxsql_check_clock(t), 0};
    for (;;) {
        t += cost;
        int64_t up = vxsql_check_clock(t);
        int kind = vxsql_check_kind(&k, up, every, timeout);
        if (kind == 0) {
            t += vxsql_check_wait_ms(k.checked + every, up) * MS;
            continue;
        }
        if (vxsql_check_record(&k, up, kind, false)) return t - t0;
    }
}

// A waiter never gives up before a whole busy timeout, wherever in a
// millisecond its wait starts and however its steps cross millisecond
// boundaries.
static void check_clock(void) {
    for (int64_t f = 0; f < MS; f += MS / 10) {
        for (int64_t cost = 0; cost <= MS / 2; cost += MS / 20) {
            int64_t t0 = 1 * MS + f, waited = waited_on(t0, cost, 500 * MS);
            if (waited < 500 * MS) {
                fprintf(stderr, "starting at %lld ns with steps of %lld ns, gave up after %lld ns\n", (long long)t0, (long long)cost, (long long)waited);
                failures++;
                return;
            }
        }
    }
    // Starting at 1.9 ms, it gives up within a few steps of the timeout.
    CHECK(waited_on(1 * MS + 9 * MS / 10, MS * 15 / 100, 500 * MS) < 503 * MS);
}

// Under a steady clock that moves in 10 s steps, each of 20 waits on a
// holder that has just taken the turn and makes no progress reports a
// hold of at least its busy timeout, as the stall it gave up on was.
static void check_held(void) {
    sqlite3 *setup = open_db(path);
    EQ(run(setup, "CREATE TABLE t (i INTEGER)"), SQLITE_DONE);
    sqlite3 *db = open_db(path);
    sqlite3_busy_timeout(db, 50);
    int short_holds = 0;
    for (int i = 0; i < 20; i++) {
        __atomic_store_n(&holding, 0, __ATOMIC_RELEASE);
        __atomic_store_n(&release, 0, __ATOMIC_RELEASE);
        pthread_t t;
        pthread_create(&t, NULL, holder, NULL);
        while (!__atomic_load_n(&holding, __ATOMIC_ACQUIRE)) usleep(100);
        EQ(run(db, "INSERT INTO t VALUES (1)") & 0xFF, SQLITE_BUSY);
        const char *msg = vxsql_errmsg(db), *at = strstr(msg, "kept the write turn for ");
        long long held = at ? atoll(at + strlen("kept the write turn for ")) : -1;
        if (held < 50) {
            if (short_holds == 0) fprintf(stderr, "a hold of %lld ms under a 50 ms busy timeout: %s\n", held, msg);
            short_holds++;
        }
        __atomic_store_n(&release, 1, __ATOMIC_RELEASE);
        pthread_join(t, NULL);
    }
    if (short_holds > 0) fprintf(stderr, "%d of 20 holds fell short\n", short_holds);
    CHECK(short_holds == 0);
    sqlite3_close_v2(db);
    sqlite3_close_v2(setup);
}

int main(int argc, char **argv) {
    if (argc != 3) return 2;
    char file[4096];
    snprintf(file, sizeof file, "%s/check.db", argv[2]);
    path = file;
    if (strcmp(argv[1], "fallback") == 0) check_fallback();
    else if (strcmp(argv[1], "root") == 0) check_root();
    else if (strcmp(argv[1], "finalize") == 0) check_finalize();
    else if (strcmp(argv[1], "exited") == 0) check_exited();
    else if (strcmp(argv[1], "progress") == 0) check_progress();
    else if (strcmp(argv[1], "schedule") == 0) check_schedule();
    else if (strcmp(argv[1], "clock") == 0) check_clock();
    else if (strcmp(argv[1], "held") == 0) check_held();
    else return 2;
    if (failures == 0) printf("ok\n");
    return failures != 0;
}
`
