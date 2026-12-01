#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#ifdef _WIN32
#include <windows.h>
#else
#include <pthread.h>
#endif

void vex_release(void *ctx);

// The callbacks get Vex's own copy of the point layout, a struct type of
// another name, which -fsanitize=function would report on every call.
#if defined(__clang__)
#define ANY_FN __attribute__((no_sanitize("function")))
#else
#define ANY_FN
#endif

typedef struct {
    int32_t x, y;
} point;

// Calls a callback a few times from a thread of its own, then lets the
// Vex program stop waiting for it.
typedef struct {
    int32_t times;
    void (*cb)(void *, int64_t, const char *, point);
    void *ctx;
} job;

#ifdef _WIN32
ANY_FN static DWORD WINAPI worker(LPVOID p) {
#else
ANY_FN static void *worker(void *p) {
#endif
    job *j = p;
    char text[32];
    for (int32_t i = 0; i < j->times; i++) {
        strcpy(text, "tick ");
        text[5] = (char)('0' + i % 10);
        text[6] = 0;
        point pt = {i, i * i};
        j->cb(j->ctx, i, text, pt);
        memset(text, 'x', sizeof text - 1);
    }
    vex_release(j->ctx);
    free(j);
#ifdef _WIN32
    return 0;
#else
    return NULL;
#endif
}

// Starts a worker thread and returns at once.
void start_worker(int32_t times, void (*cb)(void *, int64_t, const char *, point), void *ctx) {
    job *j = malloc(sizeof *j);
    j->times = times;
    j->cb = cb;
    j->ctx = ctx;
#ifdef _WIN32
    HANDLE h = CreateThread(NULL, 0, worker, j, 0, NULL);
    CloseHandle(h);
#else
    pthread_t t;
    pthread_create(&t, NULL, worker, j);
    pthread_detach(t);
#endif
}

// Starts a worker thread and waits for it, so every call arrives while
// the Vex program is inside this function.
void run_worker(int32_t times, void (*cb)(void *, int64_t, const char *, point), void *ctx) {
    job *j = malloc(sizeof *j);
    j->times = times;
    j->cb = cb;
    j->ctx = ctx;
#ifdef _WIN32
    HANDLE h = CreateThread(NULL, 0, worker, j, 0, NULL);
    WaitForSingleObject(h, INFINITE);
    CloseHandle(h);
#else
    pthread_t t;
    pthread_create(&t, NULL, worker, j);
    pthread_join(t, NULL);
#endif
}

// Calls back with a struct, bytes and a pointer, on the calling thread.
ANY_FN void visit(point p, const uint8_t *data, int64_t len, int32_t *counts,
    void (*cb)(void *, point, const uint8_t *, int64_t, int32_t *), void *ctx) {
    cb(ctx, p, data, len, counts);
    cb(ctx, (point){p.y, p.x}, NULL, 0, counts);
}

ANY_FN point transform(point p, point (*f)(void *, point), void *ctx) { return f(ctx, p); }

// Calls a plain callback from another thread, which stops the program.
static void (*bad_cb)(void *, int64_t);
static void *bad_ctx;
#ifdef _WIN32
static DWORD WINAPI bad_worker(LPVOID p) {
    (void)p;
    bad_cb(bad_ctx, 1);
    return 0;
}
#else
static void *bad_worker(void *p) {
    (void)p;
    bad_cb(bad_ctx, 1);
    return NULL;
}
#endif

void call_from_thread(void (*cb)(void *, int64_t), void *ctx) {
    bad_cb = cb;
    bad_ctx = ctx;
#ifdef _WIN32
    HANDLE h = CreateThread(NULL, 0, bad_worker, NULL, 0, NULL);
    WaitForSingleObject(h, INFINITE);
    CloseHandle(h);
#else
    pthread_t t;
    pthread_create(&t, NULL, bad_worker, NULL);
    pthread_join(t, NULL);
#endif
}
