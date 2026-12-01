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

#include <stdbool.h>
#include <stdint.h>

// Release functions take the pointer as the runtime holds it.
void vxsql_close(void *db) { sqlite3_close_v2(db); }
void vxsql_finalize(void *stmt) { sqlite3_finalize(stmt); }

const char *vxsql_version(void) { return sqlite3_libversion(); }

int64_t vxsql_open(const char *path, int64_t flags, sqlite3 **out) {
    return sqlite3_open_v2(path, out, (int)flags | SQLITE_OPEN_EXRESCODE, NULL);
}

const char *vxsql_errmsg(sqlite3 *db) { return sqlite3_errmsg(db); }
const char *vxsql_errstr(int64_t code) { return sqlite3_errstr((int)code); }
int64_t vxsql_busy_timeout(sqlite3 *db, int64_t ms) { return sqlite3_busy_timeout(db, (int)ms); }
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

int64_t vxsql_step(sqlite3_stmt *s) { return sqlite3_step(s); }
int64_t vxsql_reset(sqlite3_stmt *s) { return sqlite3_reset(s); }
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
