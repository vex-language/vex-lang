#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

typedef struct { int32_t x, y; } Point;
typedef struct { Point origin, size; } Rect;
typedef struct { uint8_t rgba[4]; float weight; bool on; } Pixel;
typedef struct { Point pts[3]; int16_t grid[2][3]; double scale; } Shape;
typedef struct { int8_t a; int64_t b; int8_t c; } Padded;
typedef struct { void *buf; uint32_t len; } Slot;

Point point_add(Point a, Point b) { return (Point){a.x + b.x, a.y + b.y}; }
int64_t rect_area(Rect r) { return (int64_t)r.size.x * r.size.y; }

Rect rect_inset(Rect r, int32_t by) {
    r.origin.x += by;
    r.origin.y += by;
    r.size.x -= 2 * by;
    r.size.y -= 2 * by;
    return r;
}

Pixel pixel_invert(Pixel p) {
    for (int i = 0; i < 3; i++) p.rgba[i] = 255 - p.rgba[i];
    p.weight *= 2;
    p.on = !p.on;
    return p;
}

Shape shape_scale(Shape s, int32_t k) {
    for (int i = 0; i < 3; i++) {
        s.pts[i].x *= k;
        s.pts[i].y *= k;
    }
    for (int i = 0; i < 2; i++)
        for (int j = 0; j < 3; j++) s.grid[i][j] = (int16_t)(s.grid[i][j] * k);
    s.scale *= k;
    return s;
}

int64_t padded_sum(Padded p) { return p.a + p.b + p.c; }
int32_t padded_check(void) { return sizeof(Padded) == 24 && offsetof(Padded, c) == 16; }

static int marker;
Slot slot_make(uint32_t len) { return (Slot){len ? &marker : NULL, len}; }
bool slot_valid(Slot s) { return s.buf == &marker; }

Point vex_mirror(Point p);
Point call_mirror(int32_t x, int32_t y) { return vex_mirror((Point){x, y}); }

#include <stdarg.h>

int64_t point_sum_n(Point p, int16_t scale, int32_t n, ...) {
    va_list ap;
    va_start(ap, n);
    int64_t sum = (int64_t)(p.x + p.y) * scale;
    for (int32_t i = 0; i < n; i++) sum += va_arg(ap, long long);
    va_end(ap);
    return sum;
}
