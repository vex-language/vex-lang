#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

// Connections come from a fixed pool and are never freed, so a second
// release is counted rather than touching freed memory.
typedef struct {
    int32_t id;
    int open;
} conn;

#define POOL 20000
static conn pool[POOL];
static int used;
static int64_t opened, released, doubles, misuses;

conn *conn_open(int32_t id) {
    if (used == POOL) {
        fprintf(stderr, "conn pool is empty\n");
        exit(2);
    }
    conn *c = &pool[used++];
    c->id = id;
    c->open = 1;
    opened++;
    return c;
}

void conn_free(conn *c) {
    if (!c->open) {
        doubles++;
        return;
    }
    c->open = 0;
    released++;
}

int32_t conn_id(conn *c) {
    if (!c->open) misuses++;
    return c->id;
}

conn *conn_same(conn *c) { return c; }

conn *conn_find(int32_t id) {
    for (int i = used - 1; i >= 0; i--) {
        if (pool[i].id == id && pool[i].open) return &pool[i];
    }
    return NULL;
}

int32_t conn_open_into(int32_t id, conn **out) {
    if (id < 0) return -1;
    *out = conn_open(id);
    return 0;
}

int conn_is_open(int32_t id) {
    for (int i = used - 1; i >= 0; i--) {
        if (pool[i].id == id) return pool[i].open;
    }
    return 0;
}

// Calls back [n] times, checking after each call that [c] is still open:
// the Vex value owning it must stay alive while C uses it.
void conn_each(conn *c, int32_t n, void (*cb)(void *, int64_t), void *ctx) {
    for (int32_t i = 0; i < n; i++) {
        cb(ctx, i);
        if (!c->open) misuses++;
    }
}

int64_t conn_stat(int32_t what) {
    switch (what) {
    case 0: return opened;
    case 1: return released;
    case 2: return doubles;
    default: return misuses;
    }
}
