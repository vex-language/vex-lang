#include <stdbool.h>
#include <stdint.h>

#define MAX_ITEMS 64
#define SCALE 2.5
#define GREETING "hello from C"
#define VERBOSE true
#define MASK 0xFFFFFFFFu

typedef enum { MODE_READ = 1, MODE_WRITE = 2, MODE_APPEND = 8 } Mode;
typedef uint8_t Level;
enum { LEVEL_LOW, LEVEL_MID, LEVEL_HIGH };

typedef struct { int32_t x, y; } Point;

typedef union {
    int64_t i;
    double d;
    uint8_t bytes[8];
    Point p;
} Value;

typedef struct {
    Mode mode;
    Value value;
    uint32_t ready : 1;
    uint32_t kind : 3;
    int32_t delta : 4;
    uint32_t rest : 24;
} Packet;

int32_t mode_bits(Mode m);
Value value_of_double(double d);
