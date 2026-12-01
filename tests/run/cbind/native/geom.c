#include "geom.h"

#include <math.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

struct geom_shape {
    geom_kind kind;
    double radius;
    geom_rect rect;
};

geom_shape *geom_circle(double radius) {
    geom_shape *s = calloc(1, sizeof *s);
    s->kind = GEOM_KIND_CIRCLE;
    s->radius = radius;
    return s;
}

geom_shape *geom_rect_shape(geom_rect r) {
    geom_shape *s = calloc(1, sizeof *s);
    s->kind = GEOM_KIND_RECT;
    s->rect = r;
    return s;
}

static int64_t freed;

void geom_free(geom_shape *s) {
    freed++;
    free(s);
}

int64_t geom_freed(void) { return freed; }

int32_t geom_make(double radius, geom_shape **out) {
    if (radius <= 0) {
        *out = NULL;
        return 1;
    }
    *out = geom_circle(radius);
    return 0;
}

geom_kind geom_kind_of(const geom_shape *s) { return s->kind; }

double geom_area(const geom_shape *s) {
    if (s->kind == GEOM_KIND_CIRCLE) {
        return 3.0 * s->radius * s->radius;
    }
    return (double)s->rect.size.x * s->rect.size.y;
}

bool geom_contains(const geom_shape *s, geom_point p) {
    if (s->kind == GEOM_KIND_CIRCLE) {
        return (double)p.x * p.x + (double)p.y * p.y <= s->radius * s->radius;
    }
    geom_point o = s->rect.origin, z = s->rect.size;
    return p.x >= o.x && p.y >= o.y && p.x < o.x + z.x && p.y < o.y + z.y;
}

const char *geom_name(const geom_shape *s) { return s->kind == GEOM_KIND_CIRCLE ? "circle" : "rect"; }

char *geom_describe(const geom_shape *s) {
    char *out = malloc(64);
    snprintf(out, 64, "%s of area %.1f", geom_name(s), geom_area(s));
    return out;
}

geom_rect geom_inset(geom_rect r, int32_t by) {
    r.origin.x += by;
    r.origin.y += by;
    r.size.x -= 2 * by;
    r.size.y -= 2 * by;
    r.layer += 1;
    return r;
}

geom_value geom_value_of(double d) {
    geom_value v;
    v.d = d;
    return v;
}

int64_t geom_sum(const int32_t *values, int64_t count) {
    int64_t total = 0;
    for (int64_t i = 0; i < count; i++) {
        total += values[i];
    }
    return total;
}

void geom_fill(int32_t *out, int64_t count, int32_t value) {
    for (int64_t i = 0; i < count; i++) {
        out[i] = value + (int32_t)i;
    }
}

int32_t geom_format(char *buf, int64_t size, const char *fmt, ...) {
    va_list args;
    va_start(args, fmt);
    int n = vsnprintf(buf, (size_t)size, fmt, args);
    va_end(args);
    return n;
}

void geom_visit(int64_t count, geom_visit_fn visit, void *ctx) {
    for (int64_t i = 0; i < count; i++) {
        visit(ctx, i, 1.5 * (double)i);
    }
}

void geom_bounds(const geom_shape *s, geom_rect *out) { *out = s->rect; }

long double geom_precise(void) { return 1.0L; }
