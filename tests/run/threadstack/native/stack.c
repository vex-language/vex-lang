#include <stdbool.h>
#include <stdint.h>
#ifdef _WIN32
// GetCurrentThreadStackLimits needs Windows 8 or later.
#define _WIN32_WINNT 0x0A00
#include <windows.h>
#else
#include <pthread.h>
#endif

#if defined(__linux__)
int pthread_getattr_np(pthread_t thread, pthread_attr_t *attr);
#endif

#if defined(__clang__)
#define ANY_FN __attribute__((no_sanitize("function")))
#else
#define ANY_FN
#endif

// Reports whether the stack pointer is inside the running thread's own
// stack, as the system gives its bounds.
__attribute__((noinline)) bool ts_on_thread_stack(void) {
    volatile char here = 0;
    uintptr_t sp = (uintptr_t)&here, lo = 0, hi = 0;
#if defined(__APPLE__)
    pthread_t t = pthread_self();
    hi = (uintptr_t)pthread_get_stackaddr_np(t);
    lo = hi - pthread_get_stacksize_np(t);
#elif defined(_WIN32)
    ULONG_PTR l, h;
    GetCurrentThreadStackLimits(&l, &h);
    lo = l;
    hi = h;
#else
    // The bounds are kept per thread: musl finds the main thread's by
    // probing page by page, which takes seconds under qemu-user.
    static __thread uintptr_t lo_kept, hi_kept;
    if (!hi_kept) {
        pthread_attr_t attr;
        void *addr;
        size_t size;
        if (pthread_getattr_np(pthread_self(), &attr) != 0) return false;
        pthread_attr_getstack(&attr, &addr, &size);
        pthread_attr_destroy(&attr);
        lo_kept = (uintptr_t)addr;
        hi_kept = lo_kept + size;
    }
    lo = lo_kept;
    hi = hi_kept;
#endif
    return sp >= lo && sp < hi;
}

// Calls [cb] with [n] and gives its result plus 1000 when both this
// function and the callback's return find the thread's stack, so Vex
// code called back from C runs there too.
ANY_FN int64_t ts_call_back(int64_t (*cb)(void *, int64_t), void *ctx, int64_t n) {
    bool before = ts_on_thread_stack();
    int64_t r = cb(ctx, n);
    return before && ts_on_thread_stack() ? r + 1000 : r;
}

// Gives the sum of its arguments, to check that many of them, of several
// types, and a struct result cross the switch.
typedef struct {
    int32_t a;
    double b;
    int64_t c;
} ts_mix;

ts_mix ts_mixed(int8_t a, int16_t b, int32_t c, int64_t d, float e, double f, const char *s, ts_mix m) {
    int64_t len = 0;
    while (s[len]) len++;
    return (ts_mix){a + b + c + m.a, e + f + m.b, d + len + m.c};
}

void ts_nothing(void) {}
