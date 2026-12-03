#include <stdint.h>
#include <stdlib.h>
#include <string.h>

// The visit callback takes uint8_t ** where C has char **, which
// -fsanitize=function would report.
#if defined(__clang__)
#define ANY_FN __attribute__((no_sanitize("function")))
#else
#define ANY_FN
#endif

// Joins the NULL-terminated [items] with [sep] into a string the caller
// frees, stored at [out], and returns how many items there were.
int32_t strs_join(const char **items, const char *sep, char **out) {
    size_t n = 1;
    int32_t count = 0;
    for (const char **p = items; *p; p++) {
        n += strlen(*p) + strlen(sep);
        count++;
    }
    char *s = calloc(n, 1);
    for (const char **p = items; *p; p++) {
        if (p != items) strcat(s, sep);
        strcat(s, *p);
    }
    *out = s;
    return count;
}

// Returns the total length of the first [n] of [items].
int64_t strs_total(int32_t n, const char **items) {
    int64_t t = 0;
    for (int32_t i = 0; i < n; i++) t += (int64_t)strlen(items[i]);
    return t;
}

// Points [out] at a constant name for [i], or NULL past the last.
void strs_name(int32_t i, const char **out) {
    static const char *names[] = {"zero", "one"};
    *out = i >= 0 && i < 2 ? names[i] : NULL;
}

// Calls [cb] with each index below [n] and a byte, summing its results.
int32_t strs_each(int32_t n, int32_t (*cb)(void *, int32_t, uint8_t), void *ctx) {
    int32_t t = 0;
    for (int32_t i = 0; i < n; i++) t += cb(ctx, i, (uint8_t)(200 + i));
    return t;
}

// Calls [cb] with the strings of [items] and their count.
ANY_FN void strs_visit(const char **items, void (*cb)(void *, int32_t, char **), void *ctx) {
    int32_t n = 0;
    while (items[n]) n++;
    cb(ctx, n, (char **)items);
}

void vex_release(void *ctx);

// Calls the queued [cb] once with a small number, then lets it go.
void strs_later(void (*cb)(void *, uint16_t), void *ctx) {
    cb(ctx, 65535);
    vex_release(ctx);
}
