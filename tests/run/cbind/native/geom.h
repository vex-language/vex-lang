#ifndef GEOM_H
#define GEOM_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#define GEOM_VERSION "1.2"
#define GEOM_MAX_SHAPES 16
#define GEOM_SCALE 2.5
#define GEOM_FLAG_BIT (1u << 3)
#define GEOM_SQUARE(x) ((x) * (x))

typedef struct geom_shape geom_shape;

typedef struct {
    int32_t x, y;
} geom_point;

typedef struct {
    geom_point origin;
    geom_point size;
    uint8_t rgba[4];
    uint32_t visible : 1;
    uint32_t layer : 4;
} geom_rect;

typedef enum {
    GEOM_KIND_CIRCLE,
    GEOM_KIND_RECT,
    GEOM_KIND_TRIANGLE = 5,
} geom_kind;

typedef union {
    int64_t i;
    double d;
    uint8_t bytes[8];
} geom_value;

enum { GEOM_ALIGN_LEFT = 1, GEOM_ALIGN_RIGHT = 2 };

typedef void (*geom_visit_fn)(void *ctx, int64_t index, double area);

geom_shape *geom_circle(double radius);
geom_shape *geom_rect_shape(geom_rect r);
void geom_free(geom_shape *s);
int64_t geom_freed(void);
int32_t geom_make(double radius, geom_shape **out);
geom_kind geom_kind_of(const geom_shape *s);
double geom_area(const geom_shape *s);
bool geom_contains(const geom_shape *s, geom_point p);
const char *geom_name(const geom_shape *s);
char *geom_describe(const geom_shape *s);
geom_rect geom_inset(geom_rect r, int32_t by);
geom_value geom_value_of(double d);
int64_t geom_sum(const int32_t *values, int64_t count);
void geom_fill(int32_t *out, int64_t count, int32_t value);
int32_t geom_format(char *buf, int64_t size, const char *fmt, ...);
void geom_visit(int64_t count, geom_visit_fn visit, void *ctx);

int32_t geom_join(const char *const *parts, const char *sep, char **out);
void geom_string_free(char *s);
int64_t geom_chars(int32_t argc, const char **argv);
void geom_label(int32_t i, const char **label);
void geom_steps(int32_t steps, void (*step)(void *ctx, int32_t i, geom_kind kind), void *ctx);
void geom_data(void (*cb)(void *ctx, const uint8_t *data, int64_t len), void *ctx);
void geom_later(void (*cb)(void *ctx, int32_t n), void *ctx);

/* Values above the largest int64, which bind as the same 64 bits. */
enum geom_mask { GEOM_MASK_NONE = 0, GEOM_MASK_HIGH = 0xF000000000000000ull, GEOM_MASK_ALL = UINT64_MAX };
bool geom_mask_is_all(enum geom_mask m);
bool geom_mask_top_nibble(enum geom_mask m);
enum geom_mask geom_mask_echo(enum geom_mask m);

void geom_bounds(const geom_shape *s, geom_rect *out);
long double geom_precise(void);
static inline int32_t geom_twice(int32_t x) { return 2 * x; }

#endif
