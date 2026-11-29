#include "cenums.h"

int32_t mode_bits(Mode m) { return (int32_t)m * 10; }
Mode mode_next(Mode m) { return m == MODE_READ ? MODE_WRITE : m == MODE_WRITE ? MODE_APPEND : (Mode)3; }
Level level_up(Level l) { return l == LEVEL_HIGH ? LEVEL_HIGH : (Level)(l + 1); }

Value value_of_double(double d) { Value v; v.d = d; return v; }
int64_t value_int(Value v) { return v.i; }
Value value_point(int32_t x, int32_t y) { Value v = {0}; v.p = (Point){x, y}; return v; }

Packet packet_make(void) {
    Packet p = {0};
    p.mode = MODE_APPEND;
    p.value.i = 77;
    p.ready = 1;
    p.kind = 5;
    p.delta = -3;
    p.rest = 123456;
    return p;
}

int64_t packet_sum(Packet p) { return p.ready + p.kind + p.delta + p.rest + p.value.i + p.mode; }
int32_t packet_size(void) { return sizeof(Packet); }
