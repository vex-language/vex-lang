// The few SQLite calls Vex can't make directly: those taking a destructor
// function pointer, and a user-defined SQL function whose callback has no
// context parameter of its own.
#include <sqlite3.h>
#include <stdint.h>
#include <stdlib.h>

void vex_release(void *ctx);

int glue_bind_text(sqlite3_stmt *stmt, int64_t i, const char *text) {
    return sqlite3_bind_text(stmt, (int)i, text, -1, SQLITE_TRANSIENT);
}

// Bytes arrive as a pointer and a count; an empty blob may have no pointer.
int glue_bind_blob(sqlite3_stmt *stmt, int64_t i, const uint8_t *data, int64_t len) {
    if (len == 0) return sqlite3_bind_zeroblob(stmt, (int)i, 0);
    return sqlite3_bind_blob64(stmt, (int)i, data, (sqlite3_uint64)len, SQLITE_TRANSIENT);
}

void glue_result_text(sqlite3_context *ctx, const char *text) {
    sqlite3_result_text(ctx, text, -1, SQLITE_TRANSIENT);
}

void glue_result_blob(sqlite3_context *ctx, const uint8_t *data, int64_t len) {
    if (len == 0) {
        sqlite3_result_zeroblob(ctx, 0);
    } else {
        sqlite3_result_blob64(ctx, data, (sqlite3_uint64)len, SQLITE_TRANSIENT);
    }
}

// The Vex callback: its context first, then the call's sqlite3_context,
// the argument count and the sqlite3_value array, with the types Vex gives
// them, so that -fsanitize=function accepts the call.
typedef void (*glue_fn)(void *ctx, void *call, int64_t argc, void **argv);

typedef struct {
    glue_fn fn;
    void *ctx;
} glue_function;

static void glue_call(sqlite3_context *call, int argc, sqlite3_value **argv) {
    glue_function *f = sqlite3_user_data(call);
    f->fn(f->ctx, call, argc, (void **)argv);
}

// SQLite calls this when the function is replaced or the database closes,
// so the closure is released exactly when SQLite lets go of it.
static void glue_destroy(void *p) {
    glue_function *f = p;
    vex_release(f->ctx);
    free(f);
}

int glue_create_function(sqlite3 *db, const char *name, int64_t argc, glue_fn fn, void *ctx) {
    glue_function *f = malloc(sizeof *f);
    if (!f) {
        vex_release(ctx);
        return SQLITE_NOMEM;
    }
    f->fn = fn;
    f->ctx = ctx;
    // On failure SQLite calls glue_destroy itself.
    return sqlite3_create_function_v2(db, name, (int)argc, SQLITE_UTF8 | SQLITE_DETERMINISTIC, f, glue_call, NULL, NULL, glue_destroy);
}
