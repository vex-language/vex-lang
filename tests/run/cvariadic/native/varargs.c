#include <stdarg.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>

int64_t sum(int32_t count, ...) {
    va_list ap;
    va_start(ap, count);
    long long total = 0;
    for (int32_t i = 0; i < count; i++) total += va_arg(ap, long long);
    va_end(ap);
    return total;
}

double mean(int32_t count, ...) {
    va_list ap;
    va_start(ap, count);
    double total = 0;
    for (int32_t i = 0; i < count; i++) total += va_arg(ap, double);
    va_end(ap);
    return count ? total / count : 0;
}

static char text[256];

const char *format(const char *fmt, ...) {
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(text, sizeof text, fmt, ap);
    va_end(ap);
    return text;
}

int64_t count_nulls(int32_t count, ...) {
    va_list ap;
    va_start(ap, count);
    int64_t n = 0;
    for (int32_t i = 0; i < count; i++) n += va_arg(ap, const char *) == NULL;
    va_end(ap);
    return n;
}

void vex_release(void *ctx);

void each_arg(void (*cb)(void *, int64_t), void *ctx, int32_t count, ...) {
    va_list ap;
    va_start(ap, count);
    for (int32_t i = 0; i < count; i++) cb(ctx, va_arg(ap, long long));
    va_end(ap);
    vex_release(ctx);
}
