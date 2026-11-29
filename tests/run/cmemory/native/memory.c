#include <ctype.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

int32_t *squares(int32_t n) {
    int32_t *p = malloc((size_t)n * sizeof *p);
    for (int32_t i = 0; i < n; i++) p[i] = i * i;
    return p;
}

int32_t *nothing(void) { return NULL; }

int64_t total(const int32_t *p, int32_t n) {
    int64_t sum = 0;
    for (int32_t i = 0; i < n; i++) sum += p[i];
    return sum;
}

void scale(float *p, int32_t n, float by) {
    for (int32_t i = 0; i < n; i++) p[i] *= by;
}

void release(void *p) { free(p); }

int64_t checksum(const uint8_t *data, int64_t len) {
    int64_t sum = 0;
    for (int64_t i = 0; i < len; i++) sum = sum * 31 + data[i];
    return sum;
}

void fill(uint8_t *data, int64_t len, int32_t byte) { memset(data, byte, (size_t)len); }

int64_t length_or_minus(const uint8_t *data, int64_t len) { return data ? len : -1; }

const char *version(void) { return "memory 1.0"; }

char *shout(const char *s) {
    char *r = malloc(strlen(s) + 1);
    size_t i = 0;
    for (; s[i]; i++) r[i] = (char)toupper((unsigned char)s[i]);
    r[i] = 0;
    return r;
}

static const char *last;

int32_t seen_before(const char *s) {
    int32_t same = s == last;
    last = s;
    return same;
}

static uint8_t packet[] = {0xde, 0xad, 0xbe, 0xef};

uint8_t *packet_data(void) { return packet; }

typedef struct { int32_t *data; int32_t len; int32_t *spare; } Span;

Span span_make(int32_t n) { Span s = {squares(n), n, NULL}; return s; }

int64_t span_total(Span s) { return total(s.data, s.len) + (s.spare ? 1000 : 0); }
