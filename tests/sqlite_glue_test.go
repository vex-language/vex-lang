package tests

import (
	"bytes"
	"compress/gzip"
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
	for _, name := range []string{"fallback", "root", "finalize"} {
		t.Run(name, func(t *testing.T) {
			var stderr bytes.Buffer
			cmd := exec.Command(exe, name, t.TempDir())
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil || strings.TrimSpace(string(out)) != "ok" {
				t.Fatalf("%v\n%s%s", err, out, stderr.String())
			}
		})
	}
}

// The C side of [TestSqliteGlue]: `check <name> <folder>` runs the check
// [name] on databases in [folder] and prints "ok", or what failed.
const sqliteGlueCheck = `#include "sqlite/glue.c"
#include <pthread.h>
#include <unistd.h>
` + cCheckHeader + `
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

int main(int argc, char **argv) {
    if (argc != 3) return 2;
    char file[4096];
    snprintf(file, sizeof file, "%s/check.db", argv[2]);
    path = file;
    if (strcmp(argv[1], "fallback") == 0) check_fallback();
    else if (strcmp(argv[1], "root") == 0) check_root();
    else if (strcmp(argv[1], "finalize") == 0) check_finalize();
    else return 2;
    if (failures == 0) printf("ok\n");
    return failures != 0;
}
`
