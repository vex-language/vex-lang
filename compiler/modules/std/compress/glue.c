// The C side of vex:compress: zlib's deflate and inflate, compiled into
// this file with their API kept private, so they never clash with
// another zlib the program links, and the gzip framing around them, which
// reads joined members and checks each part of the header. A vxz_stream
// encodes or decodes one stream in steps, so input can come in pieces of
// any size and output leaves in pieces of the caller's size.
//
// The build compiles this file once for each compiler and target and keeps
// the object in its cache.

#define ZEXTERN static
#define NO_GZIP
// zlib's own functions shared between its files, renamed out of the way.
#define _tr_align vxz_tr_align
#define _tr_flush_bits vxz_tr_flush_bits
#define _tr_flush_block vxz_tr_flush_block
#define _tr_init vxz_tr_init
#define _tr_stored_block vxz_tr_stored_block
#define _tr_tally vxz_tr_tally
#define _dist_code vxz_dist_code
#define _length_code vxz_length_code
#define deflate_copyright vxz_deflate_copyright
#define inflate_copyright vxz_inflate_copyright
#define inflate_fast vxz_inflate_fast
#define inflate_fixed vxz_inflate_fixed
#define inflate_table vxz_inflate_table
#define z_errmsg vxz_z_errmsg
#define zcalloc vxz_zcalloc
#define zcfree vxz_zcfree

#include "adler32.c"
#include "crc32.c"
#include "deflate.c"
#include "inffast.c"
#include "inflate.c"
#include "inftrees.c"
#include "trees.c"
#include "zutil.c"

#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

// The formats, as the Vex side numbers them.
enum { VXZ_DEFLATE, VXZ_ZLIB, VXZ_GZIP };

// Where a gzip decoder is: in a member's header, its compressed data, its
// trailer, or between members.
enum { VXZ_HEADER, VXZ_EXTRA_LEN, VXZ_EXTRA, VXZ_NAME, VXZ_COMMENT, VXZ_HCRC, VXZ_BODY, VXZ_TRAILER, VXZ_END };

// The gzip header flags.
enum { VXZ_FHCRC = 2, VXZ_FEXTRA = 4, VXZ_FNAME = 8, VXZ_FCOMMENT = 16 };

typedef struct vxz_stream {
    bool encode;
    int format;
    int level;
    z_stream z;
    bool open;
    // Whether the whole stream has been decoded, or encoded and written.
    bool done;
    int phase;
    uint8_t flags;
    // Bytes of a header or trailer field collected so far.
    uint8_t field[10];
    int have;
    uint32_t skip;
    uint32_t crc, hcrc, size;
    // Header or trailer bytes of an encoder still to write.
    uint8_t pending[10];
    int pendingLen, pendingAt;
    // How far into its input the last step got.
    int64_t used;
    const char *err;
} vxz_stream;

// Returns a stream that encodes ([encode]) or decodes [format], with the
// compression [level] from 0 to 9 when encoding, or NULL when there is no
// memory.
vxz_stream *vxz_new(bool encode, int64_t format, int64_t level) {
    vxz_stream *s = calloc(1, sizeof *s);
    if (!s) return NULL;
    s->encode = encode;
    s->format = (int)format;
    s->level = (int)level;
    s->phase = format == VXZ_GZIP ? VXZ_HEADER : VXZ_BODY;
    s->err = "";
    if (encode && format == VXZ_GZIP) {
        // No name, no time and an unknown system, so the output is the
        // same everywhere.
        static const uint8_t header[10] = {0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 255};
        memcpy(s->pending, header, sizeof header);
        if (level == 9) s->pending[8] = 2;
        if (level == 1) s->pending[8] = 4;
        s->pendingLen = 10;
    }
    return s;
}

// Release functions take the pointer as the runtime holds it.
void vxz_free(void *p) {
    vxz_stream *s = p;
    if (s->open) {
        if (s->encode) deflateEnd(&s->z);
        else inflateEnd(&s->z);
    }
    free(s);
}

const char *vxz_error(vxz_stream *s) { return s->err; }
bool vxz_done(vxz_stream *s) { return s->done; }
int64_t vxz_used(vxz_stream *s) { return s->used; }

// Records [why] and returns -1.
static int64_t vxz_fail(vxz_stream *s, const char *why) {
    s->err = why;
    return -1;
}

// Starts the deflate stream inside the format.
static bool vxz_open(vxz_stream *s) {
    int bits = s->format == VXZ_ZLIB ? MAX_WBITS : -MAX_WBITS;
    memset(&s->z, 0, sizeof s->z);
    int rc = s->encode ? deflateInit2(&s->z, s->level, Z_DEFLATED, bits, 8, Z_DEFAULT_STRATEGY) : inflateInit2(&s->z, bits);
    if (rc != Z_OK) return false;
    s->open = true;
    return true;
}

// The most bytes handed to zlib at once, whose counts are 32 bits.
#define VXZ_MAX_STEP (1u << 30)

static void vxz_put32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)v;
    p[1] = (uint8_t)(v >> 8);
    p[2] = (uint8_t)(v >> 16);
    p[3] = (uint8_t)(v >> 24);
}

// Copies pending header or trailer bytes to [out]; returns how many.
static int64_t vxz_drain(vxz_stream *s, uint8_t *out, int64_t room) {
    int64_t n = s->pendingLen - s->pendingAt;
    if (n > room) n = room;
    if (n > 0) memcpy(out, s->pending + s->pendingAt, (size_t)n);
    s->pendingAt += (int)n;
    return n;
}

// Encodes from [in] at [*at], writing up to [room] bytes to [out]; with
// [finish], ends the stream once the input is used.
static int64_t vxz_encode(vxz_stream *s, const uint8_t *in, int64_t len, int64_t *at, uint8_t *out, int64_t room, bool finish) {
    int64_t made = vxz_drain(s, out, room);
    if (s->done) return made;
    if (!s->open && !vxz_open(s)) return vxz_fail(s, "out of memory");
    while (made < room && s->pendingAt == s->pendingLen) {
        int64_t left = len - *at;
        uint32_t give = left > VXZ_MAX_STEP ? VXZ_MAX_STEP : (uint32_t)left;
        uint32_t space = room - made > VXZ_MAX_STEP ? VXZ_MAX_STEP : (uint32_t)(room - made);
        s->z.next_in = in ? (Bytef *)(in + *at) : Z_NULL;
        s->z.avail_in = give;
        s->z.next_out = out + made;
        s->z.avail_out = space;
        int rc = deflate(&s->z, finish && give == left ? Z_FINISH : Z_NO_FLUSH);
        uint32_t used = give - s->z.avail_in;
        uint32_t wrote = space - s->z.avail_out;
        if (s->format == VXZ_GZIP && used) {
            s->crc = (uint32_t)crc32(s->crc, in + *at, used);
            s->size += used;
        }
        *at += used;
        made += wrote;
        if (rc == Z_STREAM_END) {
            if (s->format == VXZ_GZIP) {
                vxz_put32(s->pending, s->crc);
                vxz_put32(s->pending + 4, s->size);
                s->pendingLen = 8;
                s->pendingAt = 0;
                made += vxz_drain(s, out + made, room - made);
            }
            s->done = true;
            break;
        }
        if (rc != Z_OK && rc != Z_BUF_ERROR) return vxz_fail(s, "the encoder failed");
        if (!used && !wrote) break;
    }
    return made;
}

// Takes one byte of a gzip header into the header's checksum.
static uint8_t vxz_header_byte(vxz_stream *s, const uint8_t *in, int64_t *at) {
    uint8_t b = in[(*at)++];
    s->hcrc = (uint32_t)crc32(s->hcrc, &b, 1);
    return b;
}

// Starts a member's compressed data once its header has been read.
static int64_t vxz_body(vxz_stream *s) {
    s->phase = VXZ_BODY;
    s->have = 0;
    s->crc = 0;
    s->size = 0;
    return 0;
}

// Reads gzip header bytes from [in]; returns -1 when they are invalid.
static int64_t vxz_header(vxz_stream *s, const uint8_t *in, int64_t len, int64_t *at) {
    for (;;) {
        switch (s->phase) {
        case VXZ_HEADER:
            if (*at == len) return 0;
            s->field[s->have++] = vxz_header_byte(s, in, at);
            if (s->have == 1 && s->field[0] != 0x1f) return vxz_fail(s, "not gzip data");
            if (s->have == 2 && s->field[1] != 0x8b) return vxz_fail(s, "not gzip data");
            if (s->have == 3 && s->field[2] != 8) return vxz_fail(s, "an unknown gzip compression method");
            if (s->have == 4 && (s->field[3] & 0xe0)) return vxz_fail(s, "reserved gzip header flags are set");
            if (s->have == 10) {
                s->flags = s->field[3];
                s->have = 0;
                s->phase = VXZ_EXTRA_LEN;
            }
            break;
        case VXZ_EXTRA_LEN:
            if (!(s->flags & VXZ_FEXTRA)) {
                s->phase = VXZ_NAME;
                break;
            }
            if (*at == len) return 0;
            s->field[s->have++] = vxz_header_byte(s, in, at);
            if (s->have == 2) {
                s->skip = s->field[0] | (uint32_t)s->field[1] << 8;
                s->have = 0;
                s->phase = VXZ_EXTRA;
            }
            break;
        case VXZ_EXTRA: {
            if (s->skip == 0) {
                s->phase = VXZ_NAME;
                break;
            }
            if (*at == len) return 0;
            int64_t n = len - *at < s->skip ? len - *at : s->skip;
            s->hcrc = (uint32_t)crc32(s->hcrc, in + *at, (size_t)n);
            *at += n;
            s->skip -= (uint32_t)n;
            break;
        }
        case VXZ_NAME:
        case VXZ_COMMENT:
            if (!(s->flags & (s->phase == VXZ_NAME ? VXZ_FNAME : VXZ_FCOMMENT))) {
                s->phase++;
                break;
            }
            if (*at == len) return 0;
            if (vxz_header_byte(s, in, at) == 0) s->phase++;
            break;
        case VXZ_HCRC:
            if (!(s->flags & VXZ_FHCRC)) return vxz_body(s);
            if (*at == len) return 0;
            s->field[s->have++] = in[(*at)++];
            if (s->have == 2) {
                if ((s->field[0] | (uint32_t)s->field[1] << 8) != (s->hcrc & 0xffff)) return vxz_fail(s, "the gzip header's checksum doesn't match");
                return vxz_body(s);
            }
            break;
        default:
            return 0;
        }
    }
}

// Decodes from [in] at [*at], writing up to [room] bytes to [out].
static int64_t vxz_decode(vxz_stream *s, const uint8_t *in, int64_t len, int64_t *at, uint8_t *out, int64_t room) {
    int64_t made = 0;
    while (made < room) {
        if (s->done) {
            if (*at == len) break;
            if (s->format != VXZ_GZIP) return vxz_fail(s, "data follows the end of the stream");
            // Another gzip member follows, as gzip itself writes when
            // files are joined.
            s->done = false;
            s->phase = VXZ_HEADER;
            s->hcrc = 0;
        }
        if (s->phase < VXZ_BODY) {
            if (vxz_header(s, in, len, at) < 0) return -1;
            if (s->phase != VXZ_BODY) break;
        }
        if (s->phase == VXZ_TRAILER) {
            while (*at < len && s->have < 8) s->field[s->have++] = in[(*at)++];
            if (s->have < 8) break;
            uint32_t crc = s->field[0] | (uint32_t)s->field[1] << 8 | (uint32_t)s->field[2] << 16 | (uint32_t)s->field[3] << 24;
            uint32_t size = s->field[4] | (uint32_t)s->field[5] << 8 | (uint32_t)s->field[6] << 16 | (uint32_t)s->field[7] << 24;
            if (crc != s->crc) return vxz_fail(s, "the gzip checksum doesn't match");
            if (size != s->size) return vxz_fail(s, "the gzip size doesn't match");
            s->have = 0;
            s->phase = VXZ_END;
            s->done = true;
            continue;
        }
        if (!s->open && !vxz_open(s)) return vxz_fail(s, "out of memory");
        int64_t left = len - *at;
        uint32_t give = left > VXZ_MAX_STEP ? VXZ_MAX_STEP : (uint32_t)left;
        uint32_t space = room - made > VXZ_MAX_STEP ? VXZ_MAX_STEP : (uint32_t)(room - made);
        s->z.next_in = in ? (Bytef *)(in + *at) : Z_NULL;
        s->z.avail_in = give;
        s->z.next_out = out + made;
        s->z.avail_out = space;
        int rc = inflate(&s->z, Z_NO_FLUSH);
        uint32_t used = give - s->z.avail_in;
        uint32_t wrote = space - s->z.avail_out;
        if (s->format == VXZ_GZIP && wrote) {
            s->crc = (uint32_t)crc32(s->crc, out + made, wrote);
            s->size += wrote;
        }
        *at += used;
        made += wrote;
        if (rc == Z_STREAM_END) {
            inflateEnd(&s->z);
            s->open = false;
            if (s->format == VXZ_GZIP) {
                s->phase = VXZ_TRAILER;
                s->have = 0;
            } else {
                s->done = true;
            }
            continue;
        }
        if (rc == Z_DATA_ERROR) {
            if (s->z.msg && strcmp(s->z.msg, "incorrect data check") == 0) return vxz_fail(s, "the zlib checksum doesn't match");
            return vxz_fail(s, s->z.msg ? s->z.msg : "invalid data");
        }
        if (rc == Z_NEED_DICT) return vxz_fail(s, "the stream needs a preset dictionary");
        if (rc == Z_MEM_ERROR) return vxz_fail(s, "out of memory");
        if (rc != Z_OK && rc != Z_BUF_ERROR) return vxz_fail(s, "the decoder failed");
        if (!used && !wrote) break;
    }
    return made;
}

// Encodes or decodes [in] from byte [start], writing up to [room] bytes
// to [out]. Returns how many it wrote, or -1 with the reason in
// [vxz_error]; [vxz_used] then gives how far into [in] it got. Output is
// shorter than [room] only once the input is used up. [finish] ends an
// encoder's stream.
int64_t vxz_step(vxz_stream *s, const uint8_t *in, int64_t len, int64_t start, uint8_t *out, int64_t room, bool finish) {
    int64_t at = start;
    int64_t n = s->encode ? vxz_encode(s, in, len, &at, out, room, finish) : vxz_decode(s, in, len, &at, out, room);
    s->used = at;
    return n;
}
