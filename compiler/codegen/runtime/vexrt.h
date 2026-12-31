// Runtime library compiled into every Vex program.

#if defined(__linux__) && !defined(_GNU_SOURCE)
// glibc declares dladdr and dl_iterate_phdr only with _GNU_SOURCE, which
// must come before the first system header.
#define _GNU_SOURCE 1
#endif

#ifdef _WIN32
// Windows 10 and later, and file sizes past 2 GB.
#define _WIN32_WINNT 0x0A00
#define _FILE_OFFSET_BITS 64
#endif

#ifdef VX_FREESTANDING
// A microcontroller build: vexmcu.h, included first by the compiler,
// stands in for the C library and the operating system.
#else
#include <ctype.h>
#include <errno.h>
#include <inttypes.h>
#include <math.h>
#include <setjmp.h>
#include <signal.h>
#include <stdarg.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>
#include <string.h>
#include <dirent.h>
#include <sys/stat.h>
#include <unistd.h>
#ifdef _WIN32
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <bcrypt.h>
#include <direct.h>
#include <fcntl.h>
#include <io.h>
#include <locale.h>
#include <process.h>
#include <shellapi.h>
#else
#include <fcntl.h>
#include <paths.h>
#include <poll.h>
#include <pthread.h>
#include <spawn.h>
#include <sys/mman.h>
#include <sys/resource.h>
#include <sys/wait.h>
#endif
#endif

// iOS, on a device or the simulator, where a program can't start others.
#if defined(__APPLE__) && !defined(VX_FREESTANDING)
#include <TargetConditionals.h>
#if TARGET_OS_IPHONE
#define VX_IOS 1
#endif
#endif

// Runtime state is per thread, so each isolate has its own heap and loop.
// A microcontroller build has one thread.
#ifdef VX_FREESTANDING
#define VX_TLS
#else
#define VX_TLS _Thread_local
#endif

// The linkage of the runtime's functions and data. A program compiled as
// one translation unit keeps them static. A program split into units, one
// for the runtime and others for its modules, defines VX_SPLIT in each:
// the runtime's unit, which also defines VX_RT_DEFINE, holds the only
// definitions, and the other units see inline definitions, which they
// call but don't emit, and extern declarations of the data. VX_PUB marks
// the functions a library exports, VX_PFN the program's functions that
// one unit defines and others call, and VX_RT_BODY is 1 in the unit that
// emits the runtime's code, such as the assembly VX_ASM holds.
#if !defined(VX_SPLIT)
// A program uses only part of the runtime and of the helpers generated
// for its types; the rest is no warning.
#pragma GCC diagnostic ignored "-Wunused-function"
#define VX_FN static
#define VX_DATA static __attribute__((unused))
#define VX_INIT(...) = __VA_ARGS__
#define VX_PUB
#define VX_PFN static
#define VX_RT_BODY 1
#else
#if defined(_WIN32)
#define VX_HIDDEN
#else
#define VX_HIDDEN __attribute__((visibility("hidden")))
#endif
#define VX_PFN VX_HIDDEN
#if defined(VX_RT_DEFINE)
#define VX_FN extern VX_HIDDEN
#define VX_DATA VX_HIDDEN
#define VX_INIT(...) = __VA_ARGS__
#define VX_PUB
#define VX_RT_BODY 1
#else
#define VX_FN inline VX_HIDDEN
#define VX_DATA extern VX_HIDDEN
#define VX_INIT(...)
#define VX_PUB inline
#define VX_RT_BODY 0
#endif
#endif
#if VX_RT_BODY
#define VX_ASM(...) __asm__(__VA_ARGS__)
#else
#define VX_ASM(...)
#endif

// Lets a function call C through a pointer of another type, such as a
// release function declared as taking void * that C defines with its own
// pointer type, which -fsanitize=function would report.
#ifdef __clang__
#define VX_ANY_FN __attribute__((no_sanitize("function")))
#else
#define VX_ANY_FN
#endif

// Keeps [x] in a register or on the stack up to this point, where the
// collector sees it.
#define VX_KEEP(x) __asm__ volatile("" : : "r"(x) : "memory")

// An immutable UTF-8 string. [ptr] is not NUL-terminated.
typedef struct {
    const char *ptr;
    int64_t len;
} vx_str;

// A growable list of fixed-size elements.
typedef struct {
    int64_t len;
    int64_t cap;
    int64_t esz;
    char *data;
} vx_list;

// A function value: a closure's code and the variables it captured.
typedef struct {
    void *fn;
    void *env;
} vx_fn;

// The layout of a value: one bit for each of its 8-byte words that may
// hold a pointer, so the collector scans only those. An array repeats the
// layout of its element. A value over 512 bytes that holds pointers has
// every bit set, and the collector then scans all of its words. On 32-bit
// systems a word holds two pointers, and a field that starts inside a word
// sets the bits of both words it spans.
#define VX_SHW(m, w) ((w) < 64 ? (uint64_t)(m) << (w) : 0)
#define VX_SH(m, off) (VX_SHW(m, (off) / 8) | ((off) % 8 ? VX_SHW(m, (off) / 8 + 1) : 0))
#define VX_FIELD(T, f, m) VX_SH(m, offsetof(T, f))
#define VX_LAYOUT(T, m) (sizeof(T) > 512 ? ~(uint64_t)0 : (uint64_t)(m))
#define VX_ONES(n) ((n) >= 512 ? ~(uint64_t)0 : ((uint64_t)1 << (((n) + 7) / 8)) - 1)
#define VX_PM_STR ((uint64_t)1)
#define VX_PM_FN VX_FIELD(vx_fn, env, 1)
#define VX_PM_LIST VX_FIELD(vx_list, data, 1)

// The source file names used in runtime error messages. A line passed to
// the runtime holds the index of its file above the low 20 bits.
static const char *const vx_main_src[] = {"main.vx"};
VX_DATA const char *const *vx_files VX_INIT(vx_main_src);

#define VX_LIT(s) ((vx_str){(s), (int64_t)(sizeof(s) - 1)})

// --- Tests ---
//
// `vex test` runs each test in a child process, so a runtime error fails
// only that test. The child prints why it failed; [vx_test_marked] lives in
// memory shared with the parent, which prints the line for a test that
// passed or crashed. On Windows, which can't fork, the child is the
// program started again, told the test to run in VEX_TEST_CHILD.

VX_DATA const char *vx_test_name;   // the test this process runs, or NULL
VX_DATA const char *vx_test_file;   // the absolute path of the file declaring it
VX_DATA bool vx_test_update;        // set by `vex test --update-snapshots`
VX_DATA int *vx_test_marked;        // set once the test is reported as failed
VX_DATA const char *vx_test_fatal;  // the text the running test's fatal error must hold, or NULL

// Set while the text printed last didn't end its line. A test's child
// points it into the memory it shares with the parent, so the result line
// starts on a line of its own.
VX_DATA int vx_out_open_here;
VX_DATA int *vx_out_open VX_INIT(&vx_out_open_here);

// Records whether the text printed last left its line [open]. Isolates
// print too, so the flag is atomic.
VX_FN void vx_set_open(int open) { __atomic_store_n(vx_out_open, open, __ATOMIC_RELAXED); }

// Ends the line printed last, if it is still open.
VX_FN void vx_end_line(void) {
    if (__atomic_load_n(vx_out_open, __ATOMIC_RELAXED)) fputc('\n', stdout);
    vx_set_open(0);
}

// Reports the running test as failed, printing its name the first time.
VX_FN void vx_test_mark(void) {
    if (!vx_test_name || *vx_test_marked) return;
    *vx_test_marked = 1;
    vx_end_line();
    printf("\u2717 %s\n", vx_test_name);
    fflush(stdout);
}

// Reports the running test as failed for a fatal error, unless it expects
// one, which [vx_test_fatal_check] then decides.
VX_FN void vx_test_mark_fatal(void) {
    if (!vx_test_fatal) vx_test_mark();
}

// Ends a test that expects a fatal error, passing, when [msg] holds the
// text it expects; otherwise the test fails, with what it expected.
VX_FN void vx_test_fatal_check(const char *msg) {
    if (!vx_test_name || !vx_test_fatal || *vx_test_marked) return;
    if (strstr(msg ? msg : "", vx_test_fatal)) {
        fflush(stdout);
        _exit(0);
    }
    vx_test_mark();
    printf("  expected a fatal error containing \"%s\"\n", vx_test_fatal);
    fflush(stdout);
}

// Fails a test that expected a fatal error when it ended without one.
VX_FN void vx_test_fatal_missed(void) {
    if (!vx_test_fatal || *vx_test_marked) return;
    vx_test_mark();
    if (*vx_test_fatal) {
        printf("  expected a fatal error containing \"%s\", but the test ended without one\n", vx_test_fatal);
    } else {
        printf("  expected a fatal error, but the test ended without one\n");
    }
    fflush(stdout);
}

// --- Errors ---

// A call of a Vex function in progress, kept on the C stack. Each thread
// and each task has its own chain, from the innermost call out. Programs
// built without traces define no VX_TRACES and keep no frames.
typedef struct vx_frame {
    struct vx_frame *prev;
    const char *name;
    int line;                 // where this function last called another
} vx_frame;

// Programs reach it through the faster initial-exec model. Libraries, built
// as position-independent code that isn't an executable's, keep the default:
// initial-exec marks a library as needing static TLS, which dlopen can't
// give one with as much thread-local data as the runtime has.
#if defined(__APPLE__) || defined(VX_FREESTANDING) || (defined(__PIC__) && !defined(__PIE__))
VX_DATA VX_TLS vx_frame *vx_top;
#else
VX_DATA VX_TLS vx_frame *vx_top __attribute__((tls_model("initial-exec")));
#endif

VX_FN inline void vx_leave(vx_frame *f) { vx_top = f->prev; }

// Starts the frame of the function [name]. The frame ends with the C
// scope, however the function returns.
#define VX_ENTER(name) \
    vx_frame vx_fr __attribute__((cleanup(vx_leave))) = {vx_top, (name), 0}; \
    vx_top = &vx_fr

// Comes before a loop, which may never end. Without it the C compiler may
// drop the writes that fill in the frames, since no code after such a loop
// reads them, and leave [vx_top] pointing at garbage for the SIGQUIT dump.
#define VX_KEEP_FRAMES() __atomic_signal_fence(__ATOMIC_SEQ_CST)

// The calls that led to a runtime error or a throw, innermost first. A
// call repeated by recursion is kept once, with a count.
#define VX_TRACE_MAX 64
typedef struct {
    const char *name;
    int line;
    int repeat;               // how many times the same call follows it
    bool task;                // where the task running the calls above started
} vx_trace_entry;

typedef struct {
    int n;
    bool more;                // calls past the last entry were left out
    vx_trace_entry e[VX_TRACE_MAX];
} vx_trace_buf;

// The last error thrown on this thread and the calls that threw it, shown
// if it is passed up out of main.
VX_DATA VX_TLS void *vx_thrown;
VX_DATA VX_TLS int vx_thrown_line;
VX_DATA VX_TLS vx_trace_buf vx_thrown_trace;

__attribute__((noreturn))
VX_FN void vx_fatal(const char *msg, int line, bool has_line, const vx_trace_buf *trace, bool print_trace);
VX_FN void vx_trace_collect(vx_trace_buf *b, vx_frame *f, int line);

// Prints a runtime error with the source line and the calls that led to
// it, and stops the program.
__attribute__((noreturn, format(printf, 2, 3)))
VX_FN void vx_fail(int line, const char *fmt, ...) {
    vx_test_mark_fatal();
    fflush(stdout);
    char small[256];
    va_list ap;
    va_start(ap, fmt);
    int n = vsnprintf(small, sizeof small, fmt, ap);
    va_end(ap);
    char *msg = small;
    if (n >= (int)sizeof small) {
        char *big = malloc((size_t)n + 1);
        if (big) {
            va_start(ap, fmt);
            vsnprintf(big, (size_t)n + 1, fmt, ap);
            va_end(ap);
            msg = big;
        }
    }
    // Line 0 is an error raised inside the runtime, which has no line of
    // its own. Its calls are traced from the innermost, and it is shown at
    // the nearest call from the program's own code, or at none when calls
    // aren't traced.
#ifdef VX_TRACES
    bool traced = true;
#else
    bool traced = false;
#endif
    if (line > 0) vx_fatal(msg, line, true, NULL, traced);
    static vx_trace_buf trace;
#ifdef VX_TRACES
    vx_trace_collect(&trace, vx_top, vx_top ? vx_top->line : 0);
#endif
    for (vx_frame *f = vx_top; line == 0 && f; f = f->prev) {
        if (f->line > 0 && strncmp(vx_files[f->line >> 20], "vex:", 4) != 0) line = f->line;
    }
    vx_fatal(msg, line, line > 0, &trace, traced);
}

// --- Memory ---
//
// A mark-and-sweep garbage collector. The stacks and registers are scanned
// conservatively: any word there that points into an object keeps that
// object alive. Objects are scanned precisely: each allocation gives the
// layout of its words, and only the words that may hold pointers are read.
// Everything not reached is reused.
//
// Small objects live in 64 KB pages, each holding objects of one size class,
// and are handed out from per-class free lists. Larger objects get their own
// allocation.

#ifdef VX_FREESTANDING
// A microcontroller's whole heap is a few dozen kilobytes, so pages are
// small and few layouts are told apart.
#define VX_PAGE_SHIFT 10
#define VX_SMALL_MAX 512
#define VX_MIXED 32
// The bytes allocated before the first collection, and at least between
// two collections.
#define VX_GC_MIN ((size_t)VX_HEAP_SIZE / 4)
// The first size of the collector's own tables, and the most entries the
// remembered set grows to before it is compacted instead.
#define VX_TABLE_MIN 16
#define VX_REM_MAX 256
#else
#define VX_PAGE_SHIFT 16
#define VX_SMALL_MAX 2048
// Mixed layouts that pages can hold, beyond no pointers and all pointers.
#define VX_MIXED 256
#define VX_GC_MIN ((size_t)4 << 20)
#define VX_TABLE_MIN 256
#define VX_REM_MAX 4096
#endif
#define VX_PAGE_SIZE ((size_t)1 << VX_PAGE_SHIFT)
#define VX_CLASSES 24

static const uint32_t vx_class_size[VX_CLASSES] = {
    16, 32, 48, 64, 80, 96, 112, 128, 160, 192, 224, 256,
    320, 384, 448, 512, 640, 768, 896, 1024, 1280, 1536, 1792, 2048,
};

// Size class of each multiple of 16 bytes up to VX_SMALL_MAX.
VX_DATA uint8_t vx_class_of[VX_SMALL_MAX / 16 + 1];

// The objects of one size class and one layout, and the pages they come
// from. A page holds objects of a single kind, so its layout is stored
// once, in the page, and allocating sets nothing but the object.
struct vx_page;

typedef struct {
    void *free;           // free objects of the page allocated from now
    char *bump, *bump_end; // the unused end of the page allocated from in order
    struct vx_page *pages; // other pages of the kind with free objects, each holding its own list
} vx_kind;

// A kind whose objects mix pointers with other words.
typedef struct {
    vx_kind kind;
    uint64_t mask;
    uint32_t key;         // vx_kind_key of it; 0 for a free slot
    uint32_t tag;         // vx_kind_tag of it, for a layout of up to 16 words
} vx_mixed;

// The mixed kinds of a heap that has none yet.
VX_DATA const vx_mixed vx_no_mixed[VX_MIXED];

typedef struct vx_page {
    char *start;
    uint32_t size;    // object size; 0 while the page is unused
    uint32_t count;   // objects that fit
    uint32_t atomic;  // its objects hold no pointers, so they aren't scanned
    uint32_t live;
    // The layout of each object: word i may hold a pointer when bit
    // i % period of mask is set. A period of 1 means every word may.
    uint64_t mask;
    uint32_t period;
    vx_kind *kind;
    // ceil(2^32 / size): the object holding byte `off` is (off * recip) >> 32,
    // exact since size * VX_PAGE_SIZE < 2^32.
    uint32_t recip;
    bool released;      // its memory went back to the system
    // Its free objects while it waits in its kind's [pages], and the next
    // page there. A page that allocated since the last collection is
    // [touched]: only those get swept by a minor collection, since the
    // others can't have changed.
    // A mark set by a collection also touches the page: a stale word can
    // mark a free object, which must then leave the free list.
    void *free;
    struct vx_page *next_free;
    bool queued, touched;
    bool seen; // for [vx_queues_check]
    uint8_t marks[VX_PAGE_SIZE / 16];
} vx_page;

// A large object's header. Its size keeps objects 16-byte aligned.
typedef struct {
    size_t size;
    uint32_t atomic;
    uint32_t mark;
    uint64_t mask;    // the layout of its words, repeating every esz bytes
    size_t esz;
    // One byte for each [VX_CARD] bytes, set for a part written since the
    // last collection while old, so a minor collection scans only those
    // parts; NULL until first needed.
    uint8_t *cards;
    size_t pad;
} vx_large;

// The bytes of a large object that one card covers.
#define VX_CARD 512
// A large object's mark flag while its cards are being scanned.
#define VX_CARDED 4

// An object marked but not yet scanned. [info] is the page of an object
// with a mixed layout, or the size shifted left by 2 and tagged with
// VX_SPAN_ALL, when every word may hold a pointer, or VX_SPAN_LARGE, for a
// large object laid out by its header.
typedef struct {
    char *ptr;
    uintptr_t info;
} vx_span;

#define VX_SPAN_ALL 1
#define VX_SPAN_LARGE 2

// The holders [vx_pre_write] records under VEX_GC_VERIFY between two
// allocations.
#define VX_PRE_SEEN 16

// The phases of a collection that vex:runtime times: reading the
// remembered set, clearing marks and scanning the stack; marking from the
// other roots; sweeping; and returning pages to the system.
#define VX_PHASES 4

// The buckets of the pause histogram: four to an octave of nanoseconds,
// up to 2^40 (about 18 minutes).
#define VX_PAUSE_BUCKETS 160

// The heap of one thread. It is a single thread-local struct, rather than
// one variable per field, so that an allocation looks up thread-local
// storage once.
typedef struct {
    size_t heap_bytes;         // bytes in objects, live or not
    size_t allocs;             // objects allocated, for vex:runtime
    size_t gc_next;            // collect once heap_bytes passes this
    vx_kind kinds[2][VX_CLASSES]; // objects with all pointers and with none, by class
    size_t gc_countdown;
    size_t gc_total, gc_peak, gc_count;
    size_t gc_majors;          // major collections, for VEX_GC_STATS
    size_t gc_scanned;         // bytes of objects scanned by marking, for VEX_GC_STATS
    size_t gc_base;            // heap_bytes when the last collection ended
    uintptr_t lo, hi;          // bounds of all objects
    vx_page **pages;           // every page
    size_t pages_len, pages_cap;
    vx_page **page_table;      // open-addressing map from page number to page
    size_t page_table_cap;
    vx_large **larges;         // every large object; sorted during a collection
    size_t larges_len, larges_cap;
    size_t larges_sorted;      // the first of them, sorted by address at the last collection and so all old
    vx_span *gray;             // objects marked but not yet scanned
    size_t gray_len, gray_cap;
    vx_mixed *mixed;           // VX_MIXED kinds with mixed layouts, by vx_kind_slot
    size_t mixed_len;
    size_t page_scan;          // pages before this one aren't empty
    const void **rem;          // addresses written since the last collection
    size_t rem_len, rem_cap;
    size_t rem_done;           // entries before this one name distinct objects
    const void *rem_holder;    // the object of the last element [vx_remember_slot] recorded, or NULL
    size_t rem_card;           // and the card of it, so writes in one card record one entry
    size_t major_next;         // a major collection is due once gc_base passes this
    size_t minors;             // minor collections since the last major one
    size_t major_alloc;        // bytes allocated in the stalled rule's window, since the last major or restart
    size_t major_live;         // the old objects at the window's start: the heap the last major left, or more
    size_t young_cap;          // the most young bytes a minor collection may find, 0 until measured
    double young_rates[8];     // nanoseconds per surviving young byte of the last VX_YOUNG_WINDOW minor collections
    double young_fixeds[8];    // nanoseconds of their other work: roots, remembered set, sweep
    uint32_t young_rates_len, young_fixeds_len;
    uint32_t young_rates_at, young_fixeds_at;  // the next sample each overwrites once full
    uint32_t stall_factor;     // the stalled rule's multiple of the live heap, 0 for VX_STALLED_FACTOR
    uint8_t major_why;         // what made the running collection major: 1 the doubling, 2 the stalled rule
    size_t demand;             // the most pages needed at a collection since the last major one
    char **chunks;             // the memory pages are cut from
    size_t chunks_len, chunks_cap;
    char *chunk, *chunk_end;   // the unused end of the last chunk
    size_t committed;          // bytes of pages and large objects held from the system
    size_t committed_peak;
    size_t released_total;     // bytes of pages given back to the system
    size_t stats_allocs, stats_bytes; // allocations of vex:runtime's own snapshots
    size_t stats_mark_allocs, stats_mark_bytes; // the counters when the last snapshot was read
    size_t gc_idle;            // collections vex_collect_idle ran
    size_t gc_triggered;       // collections an allocation started at gc_next
    bool last_major;           // whether the last collection was major
    bool adopted;              // whether it took in the heap of an isolate.run worker
    int64_t pause_last, pause_max; // nanoseconds the collector held the thread
    uint32_t pause_hist[VX_PAUSE_BUCKETS]; // pauses by [vx_pause_bucket]
    double pause_rate[2];      // average nanoseconds per heap byte of minor and major collections, 0 until measured
    int64_t pause_kind_max[2]; // the longest pauses of minor and major collections
    int64_t phase_last[VX_PHASES], phase_max[VX_PHASES]; // nanoseconds of each [VX_PHASES] phase, in the last collection and at most
    size_t scan_max;           // the most bytes one collection scanned
    bool pre_slow;             // whether [vx_pre_write] takes its slow path: only under VEX_GC_VERIFY
    size_t pre_at;             // [allocs] when [pre_seen] was last emptied
    size_t pre_len;            // holders pre-written since then
    const void *pre_seen[VX_PRE_SEEN]; // the last of them, for the pairing check of [vx_remember]
} vx_heap;


VX_DATA VX_TLS vx_heap vx_h VX_INIT({.gc_next = VX_GC_MIN, .lo = UINTPTR_MAX, .mixed = (vx_mixed *)vx_no_mixed});

#define vx_heap_bytes vx_h.heap_bytes
#define vx_gc_next vx_h.gc_next
#define vx_gc_countdown vx_h.gc_countdown
#define vx_gc_total vx_h.gc_total
#define vx_gc_peak vx_h.gc_peak
#define vx_gc_count vx_h.gc_count
#define vx_lo vx_h.lo
#define vx_hi vx_h.hi
#define vx_pages vx_h.pages
#define vx_pages_len vx_h.pages_len
#define vx_pages_cap vx_h.pages_cap
#define vx_page_table vx_h.page_table
#define vx_page_table_cap vx_h.page_table_cap
#define vx_larges vx_h.larges
#define vx_larges_len vx_h.larges_len
#define vx_larges_cap vx_h.larges_cap
#define vx_gray vx_h.gray
#define vx_gray_len vx_h.gray_len
#define vx_gray_cap vx_h.gray_cap

VX_DATA VX_TLS char *vx_stack_base;

// The entries of the folder read by the last vx_fs_list_open, sorted. The
// collector marks them, since only the stack is scanned otherwise.
VX_DATA VX_TLS char **vx_fs_entries;
VX_DATA VX_TLS int64_t vx_fs_entry_count;

// The contexts of closures handed to C as callbacks. They stay alive,
// since C may keep them, until C passes the context to vex_release.
VX_DATA VX_TLS void **vx_kept;

// The globals holding the program's constants, built by the main thread
// before anything else runs and kept alive from then on, and the parts of
// them that may hold pointers.
VX_DATA const char *vx_roots_lo;
VX_DATA const struct vx_root *vx_roots_parts;
VX_DATA size_t vx_roots_len;
// This isolate's copy of the variables declared outside functions.
VX_DATA VX_TLS const char *vx_vars_lo;
VX_DATA const struct vx_root *vx_vars_parts;
VX_DATA size_t vx_vars_len;
VX_DATA VX_TLS size_t vx_kept_len, vx_kept_cap;
// The future of a library's async main that may fail, kept for vex_poll
// to report its error.
VX_DATA VX_TLS struct vx_future *vx_main_future;
// The async fn callbacks C may still call, which keep the event loop
// waiting until vex_release lets them go.
VX_DATA VX_TLS int64_t vx_listeners;


// A task: async work running on its own stack. The program's own stack
// is the main task. A task that isn't running keeps its registers on its
// stack, below [sp].
typedef struct vx_task vx_task;
struct vx_future;
struct vx_task {
    void *sp;
    char *stack;              // the mapping, starting with a guard page
    size_t size;
    char *top;                // where the stack starts; it grows down
    vx_task *caller;          // the task that resumed it, which it returns to
    vx_task *next;            // in the ready queue or a future's waiters
    void (*entry)(void *);
    void *arg;
    bool done;
    bool cancelled;           // stops at its next await
    uint32_t unwinds;         // how often a call it made unwound, cancelled
    uint32_t deferring;       // the awaits in deferred blocks it is in
    struct vx_future *future; // the future it settles, or NULL
    struct vx_future *waiting;// the future it waits for, while it waits
    vx_task **parked;         // where it is kept while it waits on a stream
    vx_task *parent;          // the task that started it; cancelling one cancels the other
    vx_task *kids;            // the tasks it started that are still live, newest first
    vx_task *kid_prev, *kid_next;  // in its parent's list of live tasks
    size_t slot;              // one more than its index in [vx_tasks], or 0
    struct vx_scope *scope;   // the task scope it was launched in, or NULL
    vx_task *scope_prev, *scope_next;  // in its scope's list of live tasks
    vx_frame *frames;         // its innermost call, while it isn't running
    const char *origin;       // the function that started it, for traces
    int origin_line;
    bool gen;                 // a generator's body, run by the task that asks for values
    uint64_t id;              // unique in its isolate; the main task's is 0
    uint64_t turn_id;         // unique in the process for its whole life, never reused; what vx_task_publish shows
    void *asan_fake;
    const void *asan_bottom;
    size_t asan_size;
};

VX_DATA VX_TLS vx_task vx_main_task;
VX_DATA VX_TLS vx_task *vx_cur;

#if !defined(VX_FREESTANDING) && !defined(_WIN32)
// What another thread can read about this one: which task runs on it, as
// its id plus one, or 0 while none does (between tasks, in the scheduler,
// while collecting), and whether the thread is still alive. vex:sqlite's
// write turns read it to tell a holder that is running, or waiting for
// the CPU, from one that waits for something else. Made on first use,
// shared by reference count, and marked dead when the thread ends.
typedef struct vx_task_slot {
    uint64_t task;
    int refs;
    int alive;
} vx_task_slot;
__attribute__((visibility("hidden"))) vx_task_slot *vx_task_slot_take(void);
__attribute__((visibility("hidden"))) void vx_task_slot_drop(vx_task_slot *s);
__attribute__((visibility("hidden"))) uint64_t vx_task_slot_task(vx_task_slot *s);
__attribute__((visibility("hidden"))) int vx_task_slot_alive(vx_task_slot *s);
VX_DATA VX_TLS vx_task_slot *vx_my_slot;
// The last turn id given out, counting across every thread and every
// vex_start, and never reset, so an id never names two tasks (an
// embedding host that stops and starts Vex keeps its thread).
VX_DATA uint64_t vx_turn_ids;
#define vx_turn_id_next() __atomic_add_fetch(&vx_turn_ids, 1, __ATOMIC_RELAXED)
VX_DATA VX_TLS int vx_sched_depth;  // how deeply the scheduler runs on this thread

// Whether any thread of the process has made a slot. Set once and never
// cleared, so a program without write turns pays for one relaxed load per
// task switch, a plain load on x86-64 and arm64, not for a thread-local
// one. A thread that hasn't seen the store yet has no slot of its own to
// publish to, and a thread with a slot made the store itself.
VX_DATA int vx_slots_made;

// Publishes [t] as the running task, or no task when it is the main task
// running the scheduler, or when [t] is NULL. A generator's body runs for
// the task that asks it for values, so that task is shown in its place.
VX_FN inline void vx_task_publish(vx_task *t) {
    if (__builtin_expect(!__atomic_load_n(&vx_slots_made, __ATOMIC_RELAXED), 1)) return;
    while (t != NULL && t->gen && t->caller != NULL) t = t->caller;
    if (vx_my_slot != NULL) {
        uint64_t v = t == NULL || (t == &vx_main_task && vx_sched_depth > 0) ? 0 : t->turn_id;
        __atomic_store_n(&vx_my_slot->task, v, __ATOMIC_RELEASE);
    }
}
#if VX_RT_BODY
static pthread_key_t vx_slot_key;
static pthread_once_t vx_slot_once = PTHREAD_ONCE_INIT;

void vx_task_slot_drop(vx_task_slot *s) {
    if (s && __atomic_sub_fetch(&s->refs, 1, __ATOMIC_ACQ_REL) == 0) free(s);
}

#ifdef VX_TEST_HOOKS
// For tests of an embedding host only: the task the running thread shows
// in its slot, made on first use.
__attribute__((visibility("default"))) uint64_t vex_test_turn_id(void) {
    vx_task_slot *s = vx_task_slot_take();
    uint64_t id = s ? __atomic_load_n(&s->task, __ATOMIC_ACQUIRE) : 0;
    vx_task_slot_drop(s);
    return id;
}
#endif

// Returns the task [s] shows running, read after the write that set it.
uint64_t vx_task_slot_task(vx_task_slot *s) { return __atomic_load_n(&s->task, __ATOMIC_ACQUIRE); }

// Returns whether the thread of [s] is still alive.
int vx_task_slot_alive(vx_task_slot *s) { return __atomic_load_n(&s->alive, __ATOMIC_ACQUIRE); }

// Runs when a thread with a slot ends, C threads included.
static void vx_slot_end(void *p) {
    vx_task_slot *s = p;
    __atomic_store_n(&s->alive, 0, __ATOMIC_RELEASE);
    __atomic_store_n(&s->task, 0, __ATOMIC_RELEASE);
    vx_my_slot = NULL;
    vx_task_slot_drop(s);
}

static void vx_slot_init(void) { pthread_key_create(&vx_slot_key, vx_slot_end); }

// Returns a new reference to the running thread's slot, made on first use
// with the running task published, or NULL when memory runs out.
vx_task_slot *vx_task_slot_take(void) {
    if (!vx_my_slot) {
        pthread_once(&vx_slot_once, vx_slot_init);
        vx_task_slot *s = calloc(1, sizeof *s);
        if (!s) return NULL;
        s->refs = 1;
        s->alive = 1;
        vx_my_slot = s;
        pthread_setspecific(vx_slot_key, s);
        __atomic_store_n(&vx_slots_made, 1, __ATOMIC_RELAXED);
        vx_task_publish(vx_cur);
    }
    __atomic_add_fetch(&vx_my_slot->refs, 1, __ATOMIC_ACQ_REL);
    return vx_my_slot;
}
#endif
#else
#define vx_task_publish(t) ((void)0)
#define vx_turn_id_next() ((uint64_t)0)
#endif
VX_DATA VX_TLS vx_task **vx_tasks;          // every task that has started and not finished
VX_DATA VX_TLS size_t vx_tasks_len, vx_tasks_cap;

// A call that runs on the thread's own stack while a task is running,
// for C that checks the stack pointer against the thread's stack bounds,
// such as Android's JNI. The assembly reads the first three fields.
typedef struct vx_tstack_call {
    void (*run)(struct vx_tstack_call *);
    void *to;                 // where the call's frames start on the thread's stack
    void *save;               // the task's stack pointer during the call
    void (*fn)(void *);
    void *arg;
    void *tib[3];             // the thread's stack bounds, on Windows
    void *asan_fake;
    const void *asan_bottom;
    size_t asan_size;
} vx_tstack_call;

// The thread-stack call running, or NULL. While it runs, the task's stack
// is scanned from [vx_tstack_call.save] and the thread's from the call's
// frames, and no task may switch.
VX_DATA VX_TLS vx_tstack_call *vx_tstack_cur;

VX_FN void vx_trace_add(vx_trace_buf *b, const char *name, int line, bool task) {
    if (b->n > 0) {
        vx_trace_entry *last = &b->e[b->n - 1];
        if (!task && !last->task && last->name == name && last->line == line) {
            last->repeat++;
            return;
        }
    }
    if (b->n == VX_TRACE_MAX) {
        b->more = true;
        return;
    }
    b->e[b->n++] = (vx_trace_entry){name, line, 0, task};
}

// Collects into [b] the calls from the frame [f] of the running task out,
// where [f] is at [line]. A generator's calls go on with those of the task
// asking it for a value; a task's end with where it was started.
VX_FN void vx_trace_collect(vx_trace_buf *b, vx_frame *f, int line) {
    b->n = 0;
    b->more = false;
    vx_task *t = vx_cur;
    for (int steps = 0; steps < 100000 && !b->more; steps++) {
        if (f) {
            vx_trace_add(b, f->name, line, false);
            f = f->prev;
            if (f) line = f->line;
            continue;
        }
        if (!t || t == &vx_main_task) break;
        if (t->gen && t->caller) {
            t = t->caller;
            f = t->frames;
            if (f) line = f->line;
            continue;
        }
        if (t->origin) vx_trace_add(b, t->origin, t->origin_line, true);
        break;
    }
}

VX_FN void vx_trace_print(const vx_trace_buf *b) {
    // A lone call of main says nothing the source line doesn't.
    if (b->n == 0 || (b->n == 1 && !b->more && !b->e[0].task && b->e[0].repeat == 0 && strcmp(b->e[0].name, "main") == 0)) return;
    for (int i = 0; i < b->n; i++) {
        const vx_trace_entry *e = &b->e[i];
        fprintf(stderr, e->task ? "  in a task started by %s (%s" : "  at %s (%s", e->name, vx_files[e->line >> 20]);
        if (e->line & 0xFFFFF) fprintf(stderr, ":%d", e->line & 0xFFFFF);
        fputs(")\n", stderr);
        if (e->repeat) fprintf(stderr, "  ... repeated %d more time%s\n", e->repeat, e->repeat == 1 ? "" : "s");
    }
    if (b->more) fputs("  ... and more calls\n", stderr);
}

// Records [err], thrown at [line], with the calls that led to it.
VX_FN void *vx_throw(void *err, int line) {
    vx_thrown = err;
    vx_thrown_line = line;
    vx_trace_collect(&vx_thrown_trace, vx_top, line);
    return err;
}

// Returns [err], an error made from [old] as it was passed up, which takes
// over the record of where [old] was thrown.
VX_FN void *vx_rethrow(void *old, void *err) {
    if (old == vx_thrown) vx_thrown = err;
    return err;
}

// --- Fatal errors ---
//
// Every runtime error that ends the program goes through [vx_fatal], which
// first calls the hooks os.onFatalError registered on the failing thread,
// newest first, then prints the usual message and ends the program with
// the usual status, whatever the hooks did.

// The function C calls for the hook: the message, the failing file and
// line, and the stack as lines of "function\tfile\tline", innermost first.
typedef void (*vx_fatal_fn)(void *ctx, const char *msg, const char *file, int64_t line, const char *frames);

// --- Logcat ---
//
// An Android app's stdout and stderr go nowhere, so a library built for
// Android, which the compiler gives VX_LOGCAT_TAG, sends them to logcat
// when it starts: each line of stdout as an info message and of stderr as
// an error, under that tag. Programs run from adb shell keep them.

#if defined(__ANDROID__) && defined(VX_LOGCAT_TAG) && !defined(VX_FREESTANDING)
#include <android/log.h>

// Set once stdout and stderr go to logcat; they stay there until the
// process ends. [vx_logcat_tried] is set by the first try.
VX_DATA int vx_logcat_on;
VX_DATA int vx_logcat_tried;

// The thread copying lines to logcat, and the read ends of the pipes
// that stdout and stderr now write to.
VX_DATA pthread_t vx_logcat_thread;
VX_DATA int vx_logcat_fds[2];

// Writes the [len] bytes at [text] to logcat as one message of [prio].
VX_FN void vx_logcat_line(int prio, char *text, size_t len) {
    text[len] = 0;
    __android_log_write(prio, VX_LOGCAT_TAG, text);
}

// Copies the pipes behind stdout and stderr to logcat a line at a time,
// splitting lines longer than one logcat message, until both are closed.
VX_FN void *vx_logcat_pump(void *arg) {
    (void)arg;
    const int prio[2] = {ANDROID_LOG_INFO, ANDROID_LOG_ERROR};
    char buf[2][4000];
    size_t len[2] = {0, 0};
    struct pollfd p[2] = {{vx_logcat_fds[0], POLLIN, 0}, {vx_logcat_fds[1], POLLIN, 0}};
    int open = 2;
    while (open > 0) {
        if (poll(p, 2, -1) < 0) {
            if (errno == EINTR) continue;
            break;
        }
        for (int i = 0; i < 2; i++) {
            if (p[i].fd < 0 || !(p[i].revents & (POLLIN | POLLHUP | POLLERR))) continue;
            ssize_t n = read(p[i].fd, buf[i] + len[i], sizeof buf[i] - 1 - len[i]);
            if (n < 0 && errno == EINTR) continue;
            bool closed = n <= 0;
            if (closed) {
                close(p[i].fd);
                p[i].fd = -1;
                open--;
                n = 0;
            }
            len[i] += (size_t)n;
            char *start = buf[i], *end = buf[i] + len[i], *nl;
            while ((nl = memchr(start, '\n', (size_t)(end - start)))) {
                vx_logcat_line(prio[i], start, (size_t)(nl - start));
                start = nl + 1;
            }
            size_t rest = (size_t)(end - start);
            if (rest == sizeof buf[i] - 1 || closed && rest > 0) {
                vx_logcat_line(prio[i], start, rest);
                rest = 0;
            }
            memmove(buf[i], start, rest); // gc: atomic: stack text
            len[i] = rest;
        }
    }
    return NULL;
}

// Closes stdout and stderr and waits for the lines already written to
// reach logcat, before the process ends.
VX_FN void vx_logcat_drain(void) {
    if (!__atomic_exchange_n(&vx_logcat_on, 0, __ATOMIC_ACQ_REL)) return;
    fflush(stdout);
    fflush(stderr);
    int null = open("/dev/null", O_WRONLY);
    if (null >= 0) {
        dup2(null, STDOUT_FILENO);
        dup2(null, STDERR_FILENO);
        close(null);
    }
    pthread_join(vx_logcat_thread, NULL);
}

// Points stdout and stderr at pipes whose lines a thread copies to
// logcat, once per process.
VX_FN void vx_logcat_start(void) {
    if (__atomic_exchange_n(&vx_logcat_tried, 1, __ATOMIC_ACQ_REL)) return;
    int out[2], err[2];
    if (pipe(out) != 0) return;
    if (pipe(err) != 0) {
        close(out[0]);
        close(out[1]);
        return;
    }
    fflush(stdout);
    fflush(stderr);
    dup2(out[1], STDOUT_FILENO);
    dup2(err[1], STDERR_FILENO);
    close(out[1]);
    close(err[1]);
    setvbuf(stdout, NULL, _IOLBF, 0);
    setvbuf(stderr, NULL, _IONBF, 0);
    vx_logcat_fds[0] = out[0];
    vx_logcat_fds[1] = err[0];
    if (pthread_create(&vx_logcat_thread, NULL, vx_logcat_pump, NULL) != 0) return;
    vx_logcat_on = 1;
    atexit(vx_logcat_drain);
}
#else
#define vx_logcat_start() ((void)0)
#define vx_logcat_drain() ((void)0)
#endif

// A fatal error hook: the function C calls and its closure's context.
typedef struct {
    vx_fatal_fn cb;
    void *ctx;
} vx_fatal_hook;

// The hooks of the isolate running on this thread, oldest first. Each is
// taken off before it is called, so it runs at most once.
VX_DATA VX_TLS vx_fatal_hook *vx_fatal_hooks;
VX_DATA VX_TLS size_t vx_fatal_hooks_len, vx_fatal_hooks_cap;

// Set on the thread ending the program, from the first fatal error on.
VX_DATA VX_TLS bool vx_fatal_mine;

// Set while the hook runs, which may run on a signal stack the collector
// can't scan; the heap just grows instead.
VX_DATA VX_TLS bool vx_gc_held;

// Set once a thread has started ending the program.
VX_DATA int vx_fatal_claimed;

// The first fatal error, kept so that its message is what ends the
// program even when the hook fails again.
VX_DATA struct {
    const char *msg;
    int line;                 // the failing line, valid when [has_line] is set
    bool has_line;
    bool print_trace;         // whether the message shows [trace]
    vx_trace_buf trace;
    int overflow;             // 1 for a stack overflow, 2 for one in a task
    int sig;                  // the signal that ends the program, or 0
    unsigned long code;       // the Windows exception that ends it, or 0
} vx_fatal_info;

VX_FN const char *vx_overflow_text(bool in_task, size_t *len);
VX_FN void vx_end_with_signal(int sig) __attribute__((noreturn));
VX_FN void vx_fatal_call_hooks(void);

// Ends the program as the first fatal error asks: its message on standard
// error, then the status it implies.
__attribute__((noreturn))
VX_FN void vx_fatal_finish(void) {
    fflush(stdout);
    if (vx_fatal_info.overflow) {
        size_t len;
        const char *text = vx_overflow_text(vx_fatal_info.overflow == 2, &len);
#ifdef _WIN32
        DWORD n;
        WriteFile(GetStdHandle(STD_ERROR_HANDLE), text, (DWORD)len, &n, NULL);
#else
        ssize_t n = write(STDERR_FILENO, text, len);
        (void)n;
#endif
        vx_logcat_drain();
        _exit(1);
    }
    fprintf(stderr, "error: %s\n", vx_fatal_info.msg);
    if (vx_fatal_info.has_line) {
        fprintf(stderr, " --> %s:%d\n", vx_files[vx_fatal_info.line >> 20], vx_fatal_info.line & 0xFFFFF);
    }
    if (vx_fatal_info.print_trace) vx_trace_print(&vx_fatal_info.trace);
    if (vx_fatal_info.sig) {
        vx_logcat_drain();
        vx_end_with_signal(vx_fatal_info.sig);
    }
#ifdef _WIN32
    if (vx_fatal_info.code) {
        fflush(stderr);
        TerminateProcess(GetCurrentProcess(), (UINT)vx_fatal_info.code);
    }
#endif
    exit(1);
}

// Appends [s] to the growing text [*buf] of length [*len] and capacity
// [*cap]. Returns false when memory runs out.
VX_FN bool vx_fatal_append(char **buf, size_t *len, size_t *cap, const char *s) {
    size_t n = strlen(s);
    if (*len + n + 1 > *cap) {
        size_t c = (*len + n + 1) * 2;
        char *p = realloc(*buf, c);
        if (!p) return false;
        *buf = p;
        *cap = c;
    }
    memcpy(*buf + *len, s, n + 1); // gc: atomic: malloc text
    *len += n;
    return true;
}

// Returns the frames of [b] as the hook takes them, with repeated calls
// written out up to [VX_TRACE_MAX] frames, or NULL when memory runs out.
VX_FN char *vx_fatal_frames(const vx_trace_buf *b) {
    char *buf = NULL;
    size_t len = 0, cap = 0;
    if (!vx_fatal_append(&buf, &len, &cap, "")) return NULL;
    int count = 0;
    for (int i = 0; i < b->n && count < VX_TRACE_MAX; i++) {
        const vx_trace_entry *e = &b->e[i];
        char line[32];
        snprintf(line, sizeof line, "\t%d\n", e->line & 0xFFFFF);
        for (int r = 0; r <= e->repeat && count < VX_TRACE_MAX; r++, count++) {
            if (!vx_fatal_append(&buf, &len, &cap, e->name) || !vx_fatal_append(&buf, &len, &cap, "\t")
                || !vx_fatal_append(&buf, &len, &cap, (e->line & 0xFFFFF) ? vx_files[e->line >> 20] : "")
                || !vx_fatal_append(&buf, &len, &cap, line)) {
                free(buf);
                return NULL;
            }
        }
    }
    return buf;
}

// Ends a hook that fails or calls os.exit: the hooks left run, deeper on
// the same stack since the failed one never returns, and the program ends
// with the first error.
__attribute__((noreturn))
VX_FN void vx_fatal_next(void) {
    vx_fatal_call_hooks();
    vx_fatal_finish();
}

// Starts ending the program for a fatal error on this thread. Returns
// whether this thread goes on to call the hooks and print the message;
// another thread's error already doing so leaves this one waiting for the
// end, and an error inside a hook goes on with the next one.
VX_FN bool vx_fatal_claim(void) {
    if (vx_fatal_mine) vx_fatal_next();
#ifdef VX_FREESTANDING
    vx_fatal_claimed = 1;
#else
    if (__atomic_exchange_n(&vx_fatal_claimed, 1, __ATOMIC_SEQ_CST)) {
        for (;;) {
#ifdef _WIN32
            Sleep(1000);
#else
            sleep(1);
#endif
        }
    }
#endif
    vx_fatal_mine = true;
    return true;
}

// The frames of the fatal error, as the hooks take them, once written.
VX_DATA const char *vx_fatal_hook_frames;

// Calls this thread's hooks not yet called, newest first, with the fatal
// error kept in [vx_fatal_info].
VX_FN void vx_fatal_call_hooks(void) {
    if (vx_fatal_hooks_len == 0) return;
    vx_gc_held = true;
    const char *file = vx_fatal_info.has_line ? vx_files[vx_fatal_info.line >> 20] : "";
    int64_t line = vx_fatal_info.has_line ? vx_fatal_info.line & 0xFFFFF : 0;
    if (!vx_fatal_hook_frames) {
        vx_fatal_hook_frames = vx_fatal_frames(&vx_fatal_info.trace);
        if (!vx_fatal_hook_frames) vx_fatal_hook_frames = "";
    }
    while (vx_fatal_hooks_len > 0) {
        vx_fatal_hook h = vx_fatal_hooks[--vx_fatal_hooks_len];
        h.cb(h.ctx, vx_fatal_info.msg, file, line, vx_fatal_hook_frames);
        fflush(stdout);
    }
}

// Collects the calls that led to a fatal error at [line] into the record
// of the error, in builds that keep them.
VX_FN void vx_fatal_trace(int line) {
#ifdef VX_TRACES
    vx_trace_collect(&vx_fatal_info.trace, vx_top, line);
#else
    (void)line;
    vx_fatal_info.trace.n = 0;
#endif
}

// Ends the program for the runtime error [msg] at [line], or at no line
// of its own when [has_line] is false, after calling the hook. [trace]
// holds the calls that led to it, or NULL to collect them here, and
// [print_trace] says whether the message shows them.
__attribute__((noreturn))
VX_FN void vx_fatal(const char *msg, int line, bool has_line, const vx_trace_buf *trace, bool print_trace) {
    // Makes the text at [msg] be written before this point. GCC otherwise
    // takes a copy made just before this call, read only once the program
    // is ending, for a dead store and drops it.
    VX_KEEP(msg);
    vx_fatal_claim();
    vx_test_fatal_check(msg);
    vx_fatal_info.msg = msg;
    vx_fatal_info.line = line;
    vx_fatal_info.has_line = has_line;
    vx_fatal_info.print_trace = print_trace;
    if (trace) vx_fatal_info.trace = *trace;
    else vx_fatal_trace(has_line ? line : (vx_top ? vx_top->line : 0));
    vx_fatal_call_hooks();
    vx_fatal_finish();
}

// Whether a hook is registered on this thread, so that a fatal signal is
// worth sending through [vx_fatal_signal].
VX_FN inline bool vx_fatal_hooked(void) { return vx_fatal_hooks_len > 0 || vx_fatal_mine; }

// The message of a stack overflow that ends the program.
VX_DATA char vx_fatal_text[256];

// Records a crash caught in a signal or exception handler as the fatal
// error: the fatal signal [sig] or Windows exception [code] with the
// message [msg], or a stack overflow, [overflow] as in [vx_fatal_info].
// Ends the program when a hook fails this way.
VX_FN void vx_fatal_signal_record(const char *msg, int overflow, int sig, unsigned long code) {
    VX_KEEP(msg);
    vx_fatal_claim();
    if (overflow) {
        // The message without its "error: " and line break.
        size_t len;
        const char *full = vx_overflow_text(overflow == 2, &len);
        len = len - 8 < sizeof vx_fatal_text - 1 ? len - 8 : sizeof vx_fatal_text - 1;
        memcpy(vx_fatal_text, full + 7, len); // gc: atomic: static text
        vx_fatal_text[len] = 0;
        msg = vx_fatal_text;
    }
    vx_fatal_info.msg = msg;
    vx_fatal_info.has_line = false;
    vx_fatal_info.print_trace = false;
    vx_fatal_info.overflow = overflow;
    vx_fatal_info.sig = sig;
    vx_fatal_info.code = code;
    vx_fatal_trace(vx_top ? vx_top->line : 0);
}

// Calls the hooks for a crash caught in a signal or exception handler, as
// [vx_fatal_signal_record] takes it. Ends the program when a hook fails
// again; otherwise returns, for the handler to end it as it always does.
VX_FN void vx_fatal_signal(const char *msg, int overflow, int sig, unsigned long code) {
    vx_fatal_signal_record(msg, overflow, sig, code);
    vx_fatal_call_hooks();
}

// Ends the program with the signal [sig], as the crash it stands for
// would have, from a signal handler or outside one.
__attribute__((noreturn))
VX_FN void vx_end_with_signal(int sig) {
    fflush(stderr);
#if !defined(_WIN32) && !defined(VX_FREESTANDING)
    signal(sig, SIG_DFL);
    sigset_t set;
    sigemptyset(&set);
    sigaddset(&set, sig);
    sigprocmask(SIG_UNBLOCK, &set, NULL);
    raise(sig);
#endif
    _exit(128 + sig);
}


VX_DATA size_t vx_gc_stress;         // VEX_GC_STRESS=N: collect every N allocations

__attribute__((noreturn))
VX_FN void vx_out_of_memory(void) {
    vx_fatal("out of memory", 0, false, NULL, false);
}

// Returns the size in bytes of [n] elements of [esz] bytes, stopping with
// out of memory when no allocation could hold them.
VX_FN inline size_t vx_size_of(int64_t n, int64_t esz) {
    uint64_t size;
    if (n < 0 || __builtin_mul_overflow((uint64_t)n, (uint64_t)esz, &size) || size > (uint64_t)PTRDIFF_MAX) vx_out_of_memory();
    return (size_t)size;
}

VX_FN void *vx_grow(void *p, size_t *cap, size_t esz) {
    *cap = *cap ? *cap * 2 : VX_TABLE_MIN;
    p = realloc(p, *cap * esz);
    if (!p) vx_out_of_memory();
    return p;
}

VX_FN size_t vx_page_hash(uintptr_t n, size_t cap) {
    return (size_t)((n * 0x9E3779B97F4A7C15ull) >> 7) & (cap - 1);
}

VX_FN void vx_page_table_put(vx_page *pg) {
    uintptr_t n = (uintptr_t)pg->start >> VX_PAGE_SHIFT;
    size_t i = vx_page_hash(n, vx_page_table_cap);
    while (vx_page_table[i]) i = (i + 1) & (vx_page_table_cap - 1);
    vx_page_table[i] = pg;
}

VX_FN vx_page *vx_page_of(uintptr_t p) {
    if (!vx_page_table) return NULL;
    uintptr_t n = p >> VX_PAGE_SHIFT;
    for (size_t i = vx_page_hash(n, vx_page_table_cap);; i = (i + 1) & (vx_page_table_cap - 1)) {
        vx_page *pg = vx_page_table[i];
        if (!pg) return NULL;
        if ((uintptr_t)pg->start >> VX_PAGE_SHIFT == n) return pg;
    }
}

VX_FN void vx_bounds(uintptr_t lo, uintptr_t hi) {
    if (lo < vx_lo) vx_lo = lo;
    if (hi > vx_hi) vx_hi = hi;
}

// Gives the objects of [pg] to kind [k] of class [cls], laid out as [mask]
// every [period] words, which allocates them in order.
VX_FN void vx_page_format(vx_page *pg, vx_kind *k, size_t cls, uint64_t mask, uint32_t period) {
    pg->size = vx_class_size[cls];
    pg->count = (uint32_t)(VX_PAGE_SIZE / pg->size);
    pg->recip = (uint32_t)((((uint64_t)1 << 32) + pg->size - 1) / pg->size);
    pg->atomic = period == 0;
    pg->mask = mask;
    pg->period = period;
    pg->kind = k;
    pg->free = NULL;
    pg->queued = false;
    pg->touched = true;
    k->bump = pg->start;
    k->bump_end = pg->start + (size_t)pg->count * pg->size;
}

// Makes the next page of kind [k] that has free objects the one it
// allocates from, and returns false when it has none.
VX_FN bool vx_kind_refill(vx_kind *k) {
    while (k->pages) {
        vx_page *pg = k->pages;
        k->pages = pg->next_free;
        pg->next_free = NULL;
        pg->queued = false;
        pg->touched = true;
        k->free = pg->free;
        pg->free = NULL;
        if (k->free) return true;
    }
    return false;
}

// --- Memory from the system ---
//
// The heap takes memory from the system and gives it back only through
// these functions.

// Returns [n] bytes of zeroed memory aligned to [align], a power of two,
// or NULL.
VX_FN char *vx_os_alloc(size_t n, size_t align) {
#if defined(VX_FREESTANDING)
    return vx_mcu_pages(n, align);
#elif defined(_WIN32)
    // Windows hands out memory in blocks of 64 KB, aligned to that size.
    if (align <= 65536) return VirtualAlloc(NULL, n, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    // Another thread can take the aligned range between the two calls.
    for (;;) {
        char *p = VirtualAlloc(NULL, n + align, MEM_RESERVE, PAGE_NOACCESS);
        if (!p) return NULL;
        char *q = (char *)(((uintptr_t)p + align - 1) & ~(uintptr_t)(align - 1));
        VirtualFree(p, 0, MEM_RELEASE);
        p = VirtualAlloc(q, n, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
        if (p) return p;
    }
#else
    if (align <= (size_t)getpagesize()) {
        char *p = mmap(NULL, n, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
        return p == MAP_FAILED ? NULL : p;
    }
    size_t len = n + align;
    char *p = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
    if (p == MAP_FAILED) return NULL;
    char *q = (char *)(((uintptr_t)p + align - 1) & ~(uintptr_t)(align - 1));
    if (q > p) munmap(p, (size_t)(q - p));
    if (q + n < p + len) munmap(q + n, (size_t)(p + len - (q + n)));
    return q;
#endif
}

// Gives back the [n] bytes at [p] that [vx_os_alloc] returned.
VX_FN void vx_os_free(char *p, size_t n) {
#if defined(VX_FREESTANDING)
    (void)p;
    (void)n;
#elif defined(_WIN32)
    (void)n;
    VirtualFree(p, 0, MEM_RELEASE);
#else
    munmap(p, n);
#endif
}

// Lets the system take back the memory of the [n] bytes at [p] while
// keeping their addresses. A released page must be readied with
// [vx_os_reuse] before it is used again.
VX_FN void vx_os_release(char *p, size_t n) {
#if defined(VX_FREESTANDING)
    (void)p;
    (void)n;
#elif defined(_WIN32)
    VirtualFree(p, n, MEM_DECOMMIT);
#elif defined(__APPLE__)
    madvise(p, n, MADV_FREE_REUSABLE);
#else
    madvise(p, n, MADV_DONTNEED);
#endif
}

// Readies the [n] bytes at [p], released before, for use again. They read
// as zeros or as before.
VX_FN void vx_os_reuse(char *p, size_t n) {
#if defined(VX_FREESTANDING)
    (void)p;
    (void)n;
#elif defined(_WIN32)
    if (!VirtualAlloc(p, n, MEM_COMMIT, PAGE_READWRITE)) vx_out_of_memory();
#elif defined(__APPLE__)
    madvise(p, n, MADV_FREE_REUSE);
#else
    (void)p;
    (void)n;
#endif
}

// Pages are cut from chunks of this many bytes. A microcontroller takes
// them from its arena one at a time.
#ifdef VX_FREESTANDING
#define VX_CHUNK VX_PAGE_SIZE
#else
#define VX_CHUNK ((size_t)1 << 20)
#endif

VX_FN void vx_committed(size_t add, size_t sub) {
    vx_h.committed = vx_h.committed + add - sub;
    if (vx_h.committed > vx_h.committed_peak) vx_h.committed_peak = vx_h.committed;
}

// Gives an empty page to kind [k], as [vx_page_new] does, and returns
// false when there is none.
VX_FN bool vx_page_reuse(vx_kind *k, size_t cls, uint64_t mask, uint32_t period) {
    for (size_t i = vx_h.page_scan; i < vx_pages_len; i++) {
        vx_page *pg = vx_pages[i];
        if (pg->size == 0) {
            vx_h.page_scan = i + 1;
            if (pg->released) {
                vx_os_reuse(pg->start, VX_PAGE_SIZE);
                pg->released = false;
                vx_committed(VX_PAGE_SIZE, 0);
            }
            vx_page_format(pg, k, cls, mask, period);
            return true;
        }
    }
    vx_h.page_scan = vx_pages_len + 1;
    return false;
}

VX_FN void vx_collect(void);

// Collects all garbage, old objects too, as when the arena is full.
VX_FN void vx_collect_full(void) {
    vx_h.major_next = 0;
    vx_collect();
}

// Adds [pg] to the pages of the heap and to its page table.
VX_FN void vx_page_add(vx_page *pg) {
    if (vx_pages_len == vx_pages_cap) vx_pages = vx_grow(vx_pages, &vx_pages_cap, sizeof(vx_page *));
    vx_pages[vx_pages_len++] = pg;
    if (vx_pages_len * 2 > vx_page_table_cap) {
        free(vx_page_table);
        vx_page_table_cap = vx_page_table_cap ? vx_page_table_cap * 2 : VX_TABLE_MIN * 4;
        vx_page_table = calloc(vx_page_table_cap, sizeof(vx_page *));
        if (!vx_page_table) vx_out_of_memory();
        for (size_t i = 0; i < vx_pages_len; i++) vx_page_table_put(vx_pages[i]);
    } else {
        vx_page_table_put(pg);
    }
    vx_bounds((uintptr_t)pg->start, (uintptr_t)pg->start + VX_PAGE_SIZE);
}

VX_FN void vx_page_new(vx_kind *k, size_t cls, uint64_t mask, uint32_t period) {
    if (vx_page_reuse(k, cls, mask, period)) return;
    vx_page *pg = calloc(1, sizeof(vx_page));
    if (!pg) vx_out_of_memory();
    if (vx_h.chunk == vx_h.chunk_end) {
        vx_h.chunk = vx_os_alloc(VX_CHUNK, VX_PAGE_SIZE);
#ifdef VX_FREESTANDING
        // The arena can't grow, but a collection gives back empty pages.
        if (!vx_h.chunk) {
            vx_collect_full();
            vx_h.chunk = vx_os_alloc(VX_CHUNK, VX_PAGE_SIZE);
        }
#endif
        if (!vx_h.chunk) vx_out_of_memory();
        vx_h.chunk_end = vx_h.chunk + VX_CHUNK;
        if (vx_h.chunks_len == vx_h.chunks_cap) vx_h.chunks = vx_grow(vx_h.chunks, &vx_h.chunks_cap, sizeof(char *));
        vx_h.chunks[vx_h.chunks_len++] = vx_h.chunk;
    }
    pg->start = vx_h.chunk;
    vx_h.chunk += VX_PAGE_SIZE;
    vx_committed(VX_PAGE_SIZE, 0);
    vx_page_add(pg);
    vx_page_format(pg, k, cls, mask, period);
}

VX_FN int vx_large_cmp(const void *a, const void *b) {
    uintptr_t x = (uintptr_t)*(vx_large *const *)a, y = (uintptr_t)*(vx_large *const *)b;
    return (x > y) - (x < y);
}

// Returns the large object holding [p] among the first [n], which are in
// address order, or NULL.
VX_FN vx_large *vx_large_of_in(uintptr_t p, size_t n) {
    size_t lo = 0, hi = n;
    while (lo < hi) {
        size_t mid = lo + (hi - lo) / 2;
        if ((uintptr_t)(vx_larges[mid] + 1) <= p) lo = mid + 1;
        else hi = mid;
    }
    if (lo == 0) return NULL;
    vx_large *l = vx_larges[lo - 1];
    return p < (uintptr_t)(l + 1) + l->size ? l : NULL;
}

VX_FN vx_large *vx_large_of(uintptr_t p) { return vx_large_of_in(p, vx_larges_len); }

VX_FN int vx_uintptr_cmp(const void *a, const void *b) {
    uintptr_t x = *(const uintptr_t *)a, y = *(const uintptr_t *)b;
    return (x > y) - (x < y);
}

// A mark byte holds the mark in its low bit. Bit 1 flags an object already
// in the remembered set, from when the set is compacted until the next
// collection, which clears it before marking.
#define VX_REMEMBERED 2

// Compacts the full remembered set to one entry per object, and grows it
// unless that freed half of it. An address outside the pages, as in a
// large object, which can't be looked up until a collection sorts the
// large objects, is kept once per address.
__attribute__((noinline, cold))
VX_FN void vx_rem_compact(void) {
    vx_heap *h = &vx_h;
    size_t k = h->rem_done;
    for (size_t i = h->rem_done; i < h->rem_len; i++) {
        uintptr_t p = (uintptr_t)h->rem[i];
        vx_page *pg = p >= h->lo && p < h->hi ? vx_page_of(p) : NULL;
        if (pg && pg->size) {
            size_t j = (size_t)(((uint64_t)(p - (uintptr_t)pg->start) * pg->recip) >> 32);
            if (j < pg->count) {
                if (pg->marks[j] & VX_REMEMBERED) continue;
                pg->marks[j] |= VX_REMEMBERED;
                h->rem[k++] = pg->start + j * pg->size;
                continue;
            }
        }
        // An address inside an old large object stands for its card, so
        // the set holds at most one entry per card however many elements
        // are written. Card 0's is one byte past the start, which alone
        // stands for the whole object.
        vx_large *l = h->larges_sorted ? vx_large_of_in(p, h->larges_sorted) : NULL;
        if (l && !l->atomic && p != (uintptr_t)(l + 1)) {
            size_t card = (p - (uintptr_t)(l + 1)) / VX_CARD;
            p = (uintptr_t)(l + 1) + card * VX_CARD + (card == 0);
        } else if (!l) {
            // One allocated since the last collection is young, which a
            // minor collection doesn't rescan, so its start stands for it.
            for (size_t i = h->larges_sorted; i < h->larges_len; i++) {
                vx_large *y = h->larges[i];
                if (p >= (uintptr_t)(y + 1) && p < (uintptr_t)(y + 1) + y->size) {
                    p = (uintptr_t)(y + 1);
                    break;
                }
            }
        }
        h->rem[k++] = (const void *)p;
    }
    // Page objects are distinct by now, so sorting leaves only repeated
    // addresses of other objects next to each other.
    qsort(h->rem, k, sizeof(void *), vx_uintptr_cmp);
    size_t n = 0;
    for (size_t i = 0; i < k; i++) {
        if (n == 0 || h->rem[n - 1] != h->rem[i]) h->rem[n++] = h->rem[i];
    }
    h->rem_len = h->rem_done = n;
    if (h->rem_len * 2 > h->rem_cap) h->rem = vx_grow(h->rem, &h->rem_cap, sizeof(void *));
}

// Makes room in the full remembered set.
__attribute__((noinline, cold))
VX_FN void vx_rem_full(void) {
    vx_heap *h = &vx_h;
    if (h->rem_cap < VX_REM_MAX) h->rem = vx_grow(h->rem, &h->rem_cap, sizeof(void *));
    else vx_rem_compact();
}

// Records under VEX_GC_VERIFY that the object holding [p] is about to be
// written, for the pairing check of [vx_remember].
__attribute__((noinline, cold))
VX_FN void vx_pre_write_slow(const void *p) {
    vx_heap *h = &vx_h;
    if (h->pre_at != h->allocs) {
        h->pre_at = h->allocs;
        h->pre_len = 0;
    }
    h->pre_seen[h->pre_len++ % VX_PRE_SEEN] = p;
}

// The barrier before a pointer is stored into the heap object holding [p].
// No collection marks incrementally yet, so only VEX_GC_VERIFY takes the
// slow path.
__attribute__((always_inline))
VX_FN inline void vx_pre_write(const void *p) {
    if (__builtin_expect(vx_h.pre_slow, 0)) vx_pre_write_slow(p);
}

// The barrier before the bytes from offset [lo] to [hi] of the heap object
// [obj] change in bulk, as by memmove, memcpy or memset.
__attribute__((always_inline))
VX_FN inline void vx_pre_write_range(const void *obj, size_t lo, size_t hi) {
    (void)lo;
    (void)hi;
    vx_pre_write(obj);
}

// Returns the start of the heap object holding [p], or NULL outside the
// heap. Large objects are searched one by one, since they are sorted only
// during a collection.
VX_FN const char *vx_holder_of(const void *p) {
    uintptr_t a = (uintptr_t)p;
    if (a < vx_h.lo || a >= vx_h.hi) return NULL;
    vx_page *pg = vx_page_of(a);
    if (pg && pg->size) {
        size_t j = (size_t)(a - (uintptr_t)pg->start) / pg->size;
        return j < pg->count ? pg->start + j * pg->size : NULL;
    }
    for (size_t i = 0; i < vx_h.larges_len; i++) {
        const char *start = (const char *)(vx_h.larges[i] + 1);
        if (a >= (uintptr_t)start && a < (uintptr_t)start + vx_h.larges[i]->size) return start;
    }
    return NULL;
}

// Stops the program unless the object holding [p] was pre-written since
// the last allocation: a store with the old barrier after it but not the
// new one before it.
__attribute__((noinline, cold))
VX_FN void vx_pair_check(const void *p) {
    vx_heap *h = &vx_h;
    size_t n = h->pre_at == h->allocs ? h->pre_len : 0;
    if (n > VX_PRE_SEEN) n = VX_PRE_SEEN;
    for (size_t i = 0; i < n; i++) {
        if (h->pre_seen[i] == p) return;
    }
    const char *obj = vx_holder_of(p);
    if (!obj) return;
    for (size_t i = 0; i < n; i++) {
        if (vx_holder_of(h->pre_seen[i]) == obj) return;
    }
    fprintf(stderr, "error: a write barrier is missing: %p, in the object at %p, was remembered without vx_pre_write "
        "since the last allocation\n", p, (const void *)obj);
    abort();
}

// The write barrier: records that the object holding [p] was written, so
// the next minor collection scans it again if it is old. It runs after the
// write, so that no collection can come between them. Writing the same
// object over and over records it once.
__attribute__((always_inline))
VX_FN inline void vx_remember(const void *p) {
    vx_heap *h = &vx_h;
    if (__builtin_expect(h->pre_slow, 0)) vx_pair_check(p);
    if (h->rem_len > 0 && h->rem[h->rem_len - 1] == p) return;
    if (__builtin_expect(h->rem_len == h->rem_cap, 0)) vx_rem_full();
    h->rem[h->rem_len++] = p;
}

// Returns whether a list element store can take the barrier's inline
// path: no barrier check is on and the remembered set has room.
__attribute__((always_inline))
VX_FN inline bool vx_slot_fast(void) {
    return !vx_h.pre_slow && vx_h.rem_len != vx_h.rem_cap;
}

// Records the element at [slot] of [holder], with room in the remembered
// set. It calls nothing, so the code it is inlined into keeps no copy of
// [holder] or [slot] across a call: on Win64 such a copy goes in a
// callee-saved register, which a callee's prologue then pushes onto the
// stack, where it keeps a dropped list alive for the conservative scan.
__attribute__((always_inline))
VX_FN inline void vx_remember_slot_fast(const void *holder, const void *slot) {
    vx_heap *h = &vx_h;
    size_t card = (size_t)((const char *)slot - (const char *)holder) / VX_CARD;
    if (h->rem_holder == holder && h->rem_card == card && h->rem_len > 0) return;
    h->rem_holder = holder;
    h->rem_card = card;
    h->rem[h->rem_len++] = slot;
}

// The write barrier for an element at [slot] of the object [holder], as
// [vx_remember] is for the object, when [vx_slot_fast] doesn't hold. It
// records through [vx_remember_slot_fast], so that VEX_GC_VERIFY, under
// which every store comes here, checks the same code.
__attribute__((noinline, cold))
VX_FN void vx_remember_slot_slow(const void *holder, const void *slot) {
    vx_heap *h = &vx_h;
    if (h->pre_slow) vx_pair_check(slot);
    if (h->rem_len == h->rem_cap) vx_rem_full();
    vx_remember_slot_fast(holder, slot);
}

// The write barrier for an element at [slot] of the object [holder], as
// [vx_remember] is for the object: it records the element's address, so a
// minor collection scans only the card of a large object that holds it,
// and once for many writes into one card in a row. Its calls are out of
// line and last, so nothing needs [holder] or [slot] after one.
__attribute__((always_inline))
VX_FN inline void vx_remember_slot(const void *holder, const void *slot) {
    if (__builtin_expect(vx_slot_fast(), 1)) vx_remember_slot_fast(holder, slot);
    else vx_remember_slot_slow(holder, slot);
}

// Stores the [size] bytes at [v] into the element at [slot] of [holder]
// between the barriers, for a store [vx_slot_fast] can't take inline.
__attribute__((noinline, cold))
VX_FN void vx_store_slot_slow(const void *holder, void *slot, const void *v, size_t size) {
    vx_pre_write(slot);
    memcpy(slot, v, size);
    vx_remember_slot_slow(holder, slot);
}

// Stores the value after [lvalue], a word of the heap object [holder],
// between the barriers. Generated code stores pointers into objects that
// may be old only through this. The value is worked out first, so nothing
// allocates between the barriers and the store.
#define VX_STORE(holder, lvalue, ...) do { \
    __typeof__(lvalue) vx_sv_ = (__VA_ARGS__); \
    vx_pre_write(holder); \
    (lvalue) = vx_sv_; \
    vx_remember(holder); \
} while (0)

#ifdef VX_GC_PLANT_MISSING_BARRIER
// The negative control of the barrier checks: list element stores lose
// their pre-write, which VEX_GC_VERIFY must catch.
#define VX_STORE_ELEM(holder, lvalue, ...) do { \
    (lvalue) = (__VA_ARGS__); \
    vx_remember_slot((holder), &(lvalue)); \
} while (0)
#elif defined(VX_GC_PLANT_MISSING_REMEMBER)
// The negative control of the write check: list element stores lose
// their write barrier, which VEX_GC_VERIFY must catch at the next minor
// collection.
#define VX_STORE_ELEM(holder, lvalue, ...) do { \
    __typeof__(lvalue) vx_sv_ = (__VA_ARGS__); \
    vx_pre_write(holder); \
    (lvalue) = vx_sv_; \
} while (0)
#else
// Like [VX_STORE], for an element of a list. It records the element's own
// address, so that in a large list a minor collection scans only the card
// holding it. The inline path calls nothing; every call is in
// [vx_store_slot_slow].
#define VX_STORE_ELEM(holder, lvalue, ...) do { \
    __typeof__(lvalue) vx_sv_ = (__VA_ARGS__); \
    if (__builtin_expect(vx_slot_fast(), 1)) { \
        (lvalue) = vx_sv_; \
        vx_remember_slot_fast((holder), &(lvalue)); \
    } else { \
        vx_store_slot_slow((holder), &(lvalue), &vx_sv_, sizeof vx_sv_); \
    } \
} while (0)
#endif

VX_FN void vx_gray_push(char *ptr, uintptr_t info) {
    if (vx_gray_len == vx_gray_cap) vx_gray = vx_grow(vx_gray, &vx_gray_cap, sizeof(vx_span));
    vx_gray[vx_gray_len++] = (vx_span){ptr, info};
}

// Returns the span info of the page object [pg] holds, which holds pointers.
VX_FN inline uintptr_t vx_page_info(const vx_page *pg) {
    return pg->period == 1 ? (uintptr_t)pg->size << 2 | VX_SPAN_ALL : (uintptr_t)pg;
}

// Returns the span info of the large object [l], which holds pointers.
VX_FN inline uintptr_t vx_large_info(const vx_large *l) {
    bool all = l->esz > 512 || l->esz < 8 || l->esz % 8 != 0 || l->mask == ~(uint64_t)0;
    return (uintptr_t)l->size << 2 | (all ? VX_SPAN_ALL : VX_SPAN_LARGE);
}

// Reads whole stack frames and objects on purpose, so it isn't checked by
// AddressSanitizer.
//
// The state of marking. It is a local copy of the heap's bounds and page
// table, so the compiler keeps them in registers rather than reading the
// thread-local heap again after each store to the work list.
//
// Objects near each other are usually on the same page, so the page last
// found is kept in [n] and [pg] and checked before the page table.
typedef struct {
    vx_heap *h;
    uintptr_t lo, hi;
    vx_page *const *table;
    size_t mask;
    uintptr_t n;
    vx_page *pg;
} vx_marker;

VX_FN inline vx_marker vx_marker_of(vx_heap *h) {
    return (vx_marker){h, h->lo, h->hi, h->page_table, h->page_table_cap - 1, 0, NULL};
}

// Marks the object that the word [p] points into, if any.
__attribute__((always_inline))
VX_FN inline void vx_mark_word(vx_marker *m, uintptr_t p) {
    if (p < m->lo || p >= m->hi) return;
    vx_heap *h = m->h;
    uintptr_t n = p >> VX_PAGE_SHIFT;
    vx_page *pg = NULL;
    if (n == m->n) {
        pg = m->pg;
    } else if (m->table) {
        for (size_t j = vx_page_hash(n, m->mask + 1);; j = (j + 1) & m->mask) {
            vx_page *t = m->table[j];
            if (!t || (uintptr_t)t->start >> VX_PAGE_SHIFT == n) {
                pg = t;
                break;
            }
        }
        if (pg) {
            m->n = n;
            m->pg = pg;
        }
    }
    if (pg) {
        if (pg->size == 0) return;
        size_t i = (size_t)(((uint64_t)(p - (uintptr_t)pg->start) * pg->recip) >> 32);
        if (i >= pg->count || pg->marks[i]) return;
#ifdef VX_GC_PLANT_START_ONLY
        // The negative control of the interior pointer test: a word marks
        // only the object it points to the start of.
        if (p != (uintptr_t)pg->start + i * pg->size) return;
#endif
        pg->marks[i] = 1;
        pg->live++;
#ifndef VX_GC_PLANT_NO_MARK_TOUCH
        pg->touched = true;
#endif
        if (!pg->atomic) {
            if (h->gray_len == h->gray_cap) h->gray = vx_grow(h->gray, &h->gray_cap, sizeof(vx_span));
            h->gray[h->gray_len++] = (vx_span){pg->start + i * pg->size, vx_page_info(pg)};
        }
        return;
    }
    vx_large *l = vx_large_of(p);
    if (!l || l->mark) return;
#ifdef VX_GC_PLANT_START_ONLY
    if (p != (uintptr_t)(l + 1)) return;
#endif
    l->mark = 1;
    if (!l->atomic) vx_gray_push((char *)(l + 1), vx_large_info(l));
}

// Scans every word from [lo] to [hi], as for a stack.
__attribute__((no_sanitize_address, always_inline))
VX_FN inline void vx_scan(vx_marker *m, const char *lo, const char *hi) {
    uintptr_t start = ((uintptr_t)lo + sizeof(void *) - 1) & ~(uintptr_t)(sizeof(void *) - 1);
    for (uintptr_t a = start; a + sizeof(void *) <= (uintptr_t)hi; a += sizeof(void *)) vx_mark_word(m, *(uintptr_t *)a);
}

// Marks what the 8-byte word at [p] points into: the pointer it holds, or
// on 32-bit systems either of the two.
__attribute__((no_sanitize_address, always_inline))
VX_FN inline void vx_mark_slot(vx_marker *m, const char *p) {
    const uintptr_t *w = (const uintptr_t *)p;
    vx_mark_word(m, w[0]);
#if UINTPTR_MAX == UINT32_MAX
    vx_mark_word(m, w[1]);
#endif
}

// Reports whether word [i] of the large object [l] may hold a pointer.
VX_FN inline bool vx_large_word(const vx_large *l, size_t i) {
    if (l->esz > 512 || l->esz < 8 || l->esz % 8 != 0) return l->mask != 0;
    return (l->mask >> (i % (l->esz / 8))) & 1;
}

// Scans the words of the marked object [obj] that may hold pointers, as
// told by the span info [info].
__attribute__((no_sanitize_address, always_inline))
VX_FN inline void vx_scan_object(vx_marker *m, char *obj, uintptr_t info) {
    if (info & VX_SPAN_ALL) {
        vx_scan(m, obj, obj + (info >> 2));
        return;
    }
    size_t n, period;
    uint64_t mask;
    if (info & VX_SPAN_LARGE) {
        const vx_large *l = (const vx_large *)obj - 1;
        n = (info >> 2) / 8;
        period = l->esz / 8;
        mask = l->mask & (period == 64 ? ~(uint64_t)0 : ((uint64_t)1 << period) - 1);
    } else {
        const vx_page *pg = (const vx_page *)info;
        n = pg->size / 8;
        period = pg->period;
        mask = pg->mask;
    }
    for (size_t e = 0; e < n; e += period) {
        for (uint64_t b = mask; b; b &= b - 1) {
            size_t i = e + (size_t)__builtin_ctzll(b);
            if (i < n) vx_mark_slot(m, obj + i * 8);
        }
    }
}

// Reports whether the word at offset [off] of the object [obj], which
// holds pointers, may hold one.
VX_FN bool vx_is_pointer_word(char *obj, size_t off) {
    vx_page *pg = vx_page_of((uintptr_t)obj);
    if (!pg) return vx_large_word((vx_large *)obj - 1, off / 8);
    return (pg->mask >> (off / 8 % pg->period)) & 1;
}

__attribute__((no_sanitize_address))
VX_FN void vx_mark_range(const char *lo, const char *hi) {
    vx_marker m = vx_marker_of(&vx_h);
    vx_scan(&m, lo, hi);
}

// A part of a struct of globals that may hold pointers: the [size] bytes
// at [off], laid out as [mask].
typedef struct vx_root {
    uint32_t off, size;
    uint64_t mask;
} vx_root;

// Marks what the struct of globals at [base] points to, as laid out by the
// [n] parts at [parts].
__attribute__((no_sanitize_address))
VX_FN void vx_mark_roots_at(const char *base, const vx_root *parts, size_t n) {
    vx_marker m = vx_marker_of(&vx_h);
    for (size_t i = 0; i < n; i++) {
        const char *p = base + parts[i].off;
        if (parts[i].size > 512) {
            vx_scan(&m, p, p + parts[i].size);
            continue;
        }
        for (uint64_t b = parts[i].mask; b; b &= b - 1) vx_mark_slot(&m, p + (size_t)__builtin_ctzll(b) * 8);
    }
}

// Scans the marked objects until none are left.
__attribute__((no_sanitize_address))
VX_FN void vx_mark_gray(void) {
    vx_heap *h = &vx_h;
    vx_marker m = vx_marker_of(h);
    size_t scanned = 0;
    while (h->gray_len > 0) {
        vx_span s = h->gray[--h->gray_len];
        scanned += s.info & (VX_SPAN_ALL | VX_SPAN_LARGE) ? s.info >> 2 : ((const vx_page *)s.info)->size;
        vx_scan_object(&m, s.ptr, s.info);
    }
    h->gc_scanned += scanned;
}

VX_DATA bool vx_gc_verify;           // VEX_GC_VERIFY=1: check every minor collection
VX_DATA bool vx_move_off;            // VEX_ISOLATE_COPY=1: copy isolate.run results rather than move them

__attribute__((noinline, no_sanitize_address))
VX_FN void vx_mark_stack(void) {
    // Spill callee-saved registers onto the stack so they are scanned too.
#if defined(__arm__) && defined(__thumb__) && !defined(__thumb2__)
    // ARMv6-M stores only r0 to r7 directly, so r8 to r11 go through one
    // of them.
    uintptr_t regs[8], tmp;
    __asm__ volatile(
        "str r4, [%1, #0]\n"
        "str r5, [%1, #4]\n"
        "str r6, [%1, #8]\n"
        "str r7, [%1, #12]\n"
        "mov %0, r8\n"
        "str %0, [%1, #16]\n"
        "mov %0, r9\n"
        "str %0, [%1, #20]\n"
        "mov %0, r10\n"
        "str %0, [%1, #24]\n"
        "mov %0, r11\n"
        "str %0, [%1, #28]\n"
        : "=&l"(tmp) : "l"(regs) : "memory");
#elif defined(__arm__)
    // The pointers kept in registers across calls are in r4 to r11.
    uintptr_t regs[8];
    __asm__ volatile("stm %0, {r4-r11}" : : "r"(regs) : "memory");
#else
    jmp_buf regs;
    setjmp(regs);
#endif
    char here;
    const char *lo = (const char *)&regs < &here ? (const char *)&regs : &here;
    vx_mark_range(lo, vx_stack_base);
}

VX_FN void vx_async_mark(void);
VX_FN void vx_gens_mark(void);
VX_FN void vx_gens_sweep(void);
VX_FN void vx_res_sweep(void);

// Finds the object holding the address [p], giving its start and size, or
// returns false when [p] isn't in an object. [marked] tells whether the
// object is marked, and [atomic] whether it holds no pointers.
VX_FN bool vx_object_at(uintptr_t p, char **start, size_t *size, bool *marked, bool *atomic) {
    if (p < vx_lo || p >= vx_hi) return false;
    vx_page *pg = vx_page_of(p);
    if (pg) {
        if (pg->size == 0) return false;
        size_t i = (size_t)(((uint64_t)(p - (uintptr_t)pg->start) * pg->recip) >> 32);
        if (i >= pg->count) return false;
        *start = pg->start + i * pg->size;
        *size = pg->size;
        *marked = pg->marks[i] & 1;
        *atomic = pg->atomic;
        return true;
    }
    vx_large *l = vx_large_of(p);
    if (!l) return false;
    *start = (char *)(l + 1);
    *size = l->size;
    *marked = l->mark;
    *atomic = l->atomic;
    return true;
}

// The old large objects with dirty cards in the minor collection running.
VX_DATA VX_TLS vx_large **vx_carded;
VX_DATA VX_TLS size_t vx_carded_len, vx_carded_cap;

// Scans the dirty cards of the old large object [l], unless it is being
// scanned whole, and cleans them.
__attribute__((no_sanitize_address))
VX_FN void vx_scan_cards(vx_large *l) {
    size_t cards = (l->size + VX_CARD - 1) / VX_CARD;
    bool whole = (l->mark & VX_REMEMBERED) != 0;
    char *obj = (char *)(l + 1);
    vx_marker m = vx_marker_of(&vx_h);
    for (size_t c = 0; c < cards; c++) {
        if (!l->cards[c]) continue;
        l->cards[c] = 0;
        if (whole) continue;
#ifdef VX_GC_PLANT_WRONG_CARD
        // The negative control of the card test: the card after the one
        // written is scanned instead.
        size_t lo = (c + 1) * VX_CARD / 8, hi = (c + 2) * VX_CARD / 8;
#else
        size_t lo = c * VX_CARD / 8, hi = (c + 1) * VX_CARD / 8;
#endif
        if (hi > l->size / 8) hi = l->size / 8;
        for (size_t w = lo; w < hi; w++) {
            if (vx_large_word(l, w)) vx_mark_slot(&m, obj + w * 8);
        }
    }
}

// Empties the remembered set, clearing its flags. Unless [major], the
// marked objects in it are scanned again, once each however often they
// were written, so what they now point to is marked too.
VX_FN void vx_mark_remembered(bool major) {
    vx_carded_len = 0;
    for (size_t i = 0; i < vx_h.rem_len; i++) {
        char *start;
        size_t size;
        bool marked, atomic;
        const char *at = vx_h.rem[i];
        if (!vx_object_at((uintptr_t)at, &start, &size, &marked, &atomic)) {
            vx_h.rem[i] = NULL;
            continue;
        }
        vx_h.rem[i] = start;
        // A write inside an old large object, not at its start, dirties
        // the card holding it; its entry is then done with.
        vx_large *l = vx_page_of((uintptr_t)start) ? NULL : (vx_large *)start - 1;
        if (!major && l && at != start && (l->mark & 1) && !l->atomic) {
            if (!l->cards && !(l->cards = calloc((l->size + VX_CARD - 1) / VX_CARD, 1))) vx_out_of_memory();
            l->cards[(size_t)(at - start) / VX_CARD] = 1;
            if (!(l->mark & VX_CARDED)) {
                l->mark |= VX_CARDED;
                if (vx_carded_len == vx_carded_cap) vx_carded = vx_grow(vx_carded, &vx_carded_cap, sizeof(vx_large *));
                vx_carded[vx_carded_len++] = l;
            }
            vx_h.rem[i] = NULL;
            continue;
        }
        vx_page *pg = vx_page_of((uintptr_t)start);
        if (pg) pg->marks[(size_t)(start - pg->start) / pg->size] &= 1;
    }
    if (!major) {
        // An object pushed is flagged, so its other entries are skipped;
        // the flags come off before marking reads the marks.
        size_t first = vx_gray_len;
        for (size_t i = 0; i < vx_h.rem_len; i++) {
            char *start = (char *)vx_h.rem[i];
            if (!start) continue;
            vx_page *pg = vx_page_of((uintptr_t)start);
            if (pg) {
                uint8_t *mark = &pg->marks[(size_t)(start - pg->start) / pg->size];
                if (*mark != 1 || pg->atomic) continue;
                *mark |= VX_REMEMBERED;
                vx_gray_push(start, vx_page_info(pg));
            } else {
                vx_large *l = (vx_large *)start - 1;
                if ((l->mark & ~(uint32_t)VX_CARDED) != 1 || l->atomic) continue;
                l->mark |= VX_REMEMBERED;
                vx_gray_push(start, vx_large_info(l));
            }
        }
        // The cards of an object pushed whole are cleaned without a scan.
        for (size_t i = 0; i < vx_carded_len; i++) {
            vx_scan_cards(vx_carded[i]);
            vx_carded[i]->mark &= ~(uint32_t)VX_CARDED;
        }
        for (size_t i = first; i < vx_gray_len; i++) {
            char *start = vx_gray[i].ptr;
            vx_page *pg = vx_page_of((uintptr_t)start);
            if (pg) pg->marks[(size_t)(start - pg->start) / pg->size] = 1;
            else ((vx_large *)start - 1)->mark = 1;
        }
    }
    vx_h.rem_len = vx_h.rem_done = 0;
    vx_h.rem_holder = NULL;
}

// While set, the bytes from [vx_only_lo] to [vx_only_hi] are a
// collection's only root: an isolate.run worker keeps nothing but its
// result before handing its heap over.
VX_DATA VX_TLS const char *vx_only_lo, *vx_only_hi;

VX_FN int64_t vx_time_ns(void);

// When marking began in the running collection, taken after the stack
// scan so the clock call can't overwrite stack words the scan reads.
VX_DATA VX_TLS int64_t vx_mark_at;

// Marks everything the program can reach directly, and what that reaches.
VX_FN void vx_mark_roots(void) {
    if (vx_only_lo) {
        vx_mark_at = vx_time_ns();
        vx_mark_range(vx_only_lo, vx_only_hi);
        vx_mark_gray();
        vx_gens_mark();
        return;
    }
    vx_mark_stack();
    vx_mark_at = vx_time_ns();
    vx_mark_range((const char *)&vx_fs_entries, (const char *)(&vx_fs_entries + 1));
    vx_mark_range((const char *)&vx_thrown, (const char *)(&vx_thrown + 1));
    if (vx_kept) vx_mark_range((const char *)vx_kept, (const char *)(vx_kept + vx_kept_len));
    vx_mark_range((const char *)&vx_main_future, (const char *)(&vx_main_future + 1));
    if (vx_roots_lo) vx_mark_roots_at(vx_roots_lo, vx_roots_parts, vx_roots_len);
    if (vx_vars_lo) vx_mark_roots_at(vx_vars_lo, vx_vars_parts, vx_vars_len);
    // The stacks of the tasks that aren't running, the program's own
    // included, from their saved registers up.
    if (vx_cur != &vx_main_task) vx_mark_range(vx_main_task.sp, vx_main_task.top);
    if (vx_tstack_cur) vx_mark_range(vx_tstack_cur->save, vx_cur->top);
    for (size_t i = 0; i < vx_tasks_len; i++) {
        if (vx_tasks[i] != vx_cur) vx_mark_range(vx_tasks[i]->sp, vx_tasks[i]->top);
    }
    vx_async_mark();
    vx_mark_gray();
    vx_gens_mark();
}

// Under VEX_GC_VERIFY, each collection ends by copying the old objects, and
// the next minor collection checks that each old object since changed to
// point at a young object is in the remembered set; otherwise a write
// skipped the write barrier. Comparing with the copy, rather than tracing
// from the roots, keeps dead objects that the stack still seems to point
// to from being checked: they never change.
VX_DATA VX_TLS char **vx_verify_pages;     // a copy of each page, NULL when it holds no old objects that hold pointers
VX_DATA VX_TLS size_t vx_verify_pages_len;
VX_DATA VX_TLS vx_large **vx_verify_larges; // the old large objects that hold pointers, and their copies
VX_DATA VX_TLS char **vx_verify_large_copies;
VX_DATA VX_TLS size_t vx_verify_larges_len;

// Checks the old object at [obj] against its copy [was].
VX_FN void vx_verify_object(char *obj, const char *was, size_t size, const uintptr_t *rem, size_t rem_len) {
    if (memcmp(obj, was, size) == 0) return;
    uintptr_t key = (uintptr_t)obj;
    if (bsearch(&key, rem, rem_len, sizeof(uintptr_t), vx_uintptr_cmp)) return;
    for (size_t off = 0; off + sizeof(void *) <= size; off += sizeof(void *)) {
        if (!vx_is_pointer_word(obj, off)) continue;
        uintptr_t p = *(uintptr_t *)(obj + off);
        char *start;
        size_t n;
        bool marked, atomic;
        if (p != *(const uintptr_t *)(was + off) && vx_object_at(p, &start, &n, &marked, &atomic) && !marked) {
            fprintf(stderr, "error: the collector missed a write: the old object at %p (%zu bytes) was changed at offset %zu "
                "to point at the young object at %p, but isn't in the remembered set\n", (void *)obj, size, off, (void *)start);
            abort();
        }
    }
}

// Runs at the start of a minor collection, before the remembered set is
// emptied.
VX_FN void vx_verify_writes(void) {
    uintptr_t *rem = malloc((vx_h.rem_len + 1) * sizeof(uintptr_t));
    if (!rem) vx_out_of_memory();
    size_t rem_len = 0;
    for (size_t i = 0; i < vx_h.rem_len; i++) {
        char *start;
        size_t size;
        bool marked, atomic;
        if (vx_object_at((uintptr_t)vx_h.rem[i], &start, &size, &marked, &atomic)) rem[rem_len++] = (uintptr_t)start;
    }
    qsort(rem, rem_len, sizeof(uintptr_t), vx_uintptr_cmp);
    for (size_t p = 0; p < vx_verify_pages_len; p++) {
        if (!vx_verify_pages[p]) continue;
        vx_page *pg = vx_pages[p];
        for (uint32_t i = 0; i < pg->count; i++) {
            size_t off = (size_t)i * pg->size;
            if (pg->marks[i] & 1) vx_verify_object(pg->start + off, vx_verify_pages[p] + off, pg->size, rem, rem_len);
        }
    }
    for (size_t i = 0; i < vx_verify_larges_len; i++) {
        vx_large *l = vx_verify_larges[i];
        vx_verify_object((char *)(l + 1), vx_verify_large_copies[i], l->size, rem, rem_len);
    }
    free(rem);
}

// The buffers the copies go into, kept from one collection to the next.
// A copy reuses them rather than taking fresh memory: on macOS a large
// malloc maps new pages, which fault in zeroed while the copy is made,
// and that made the copy most of a stressed run's time on Intel (#451).
VX_DATA VX_TLS char **vx_verify_bufs;      // a page-sized buffer for each page index, or NULL
VX_DATA VX_TLS size_t vx_verify_bufs_len;
VX_DATA VX_TLS char **vx_verify_lbufs;     // buffers for the copies of large objects
VX_DATA VX_TLS size_t *vx_verify_lcaps;    // the size of each
VX_DATA VX_TLS size_t vx_verify_lbufs_len;
VX_DATA VX_TLS size_t vx_verify_larges_cap;

// Grows the array [*a] of [*cap] entries of [size] bytes to hold at least
// [n], with the new entries zeroed.
VX_FN void vx_verify_grow(void **a, size_t size, size_t *cap, size_t n) {
    if (n <= *cap) return;
    size_t next = *cap * 2 > n ? *cap * 2 : n;
    char *b = realloc(*a, next * size);
    if (!b) vx_out_of_memory();
    memset(b + *cap * size, 0, (next - *cap) * size); // gc: atomic: malloc table
    *a = b;
    *cap = next;
}

// Makes room for copies of [pages] pages and [larges] large objects, the
// ones already taken kept: every array grows together, so the page copies
// can always be indexed by any page and the large copies by any large.
VX_FN void vx_verify_reserve(size_t pages, size_t larges) {
    size_t bufs_cap = vx_verify_bufs_len;
    vx_verify_grow((void **)&vx_verify_bufs, sizeof(char *), &vx_verify_bufs_len, pages + 1);
    if (bufs_cap != vx_verify_bufs_len || !vx_verify_pages) {
        char **next = calloc(vx_verify_bufs_len, sizeof(char *));
        if (!next) vx_out_of_memory();
        if (vx_verify_pages) memcpy(next, vx_verify_pages, vx_verify_pages_len * sizeof(char *)); // gc: atomic: malloc table
        free(vx_verify_pages);
        vx_verify_pages = next;
    }
    size_t want = larges + 1, copies_cap = vx_verify_larges_cap, lcaps_cap = vx_verify_lbufs_len;
    vx_verify_grow((void **)&vx_verify_larges, sizeof(vx_large *), &vx_verify_larges_cap, want);
    vx_verify_grow((void **)&vx_verify_large_copies, sizeof(char *), &copies_cap, want);
    vx_verify_grow((void **)&vx_verify_lbufs, sizeof(char *), &vx_verify_lbufs_len, want);
    vx_verify_grow((void **)&vx_verify_lcaps, sizeof(size_t), &lcaps_cap, want);
}

// Copies the old objects of page [p], if it holds any with pointers, into
// its buffer.
VX_FN void vx_verify_copy_page(size_t p) {
    vx_page *pg = vx_pages[p];
    vx_verify_pages[p] = NULL;
    if (!pg->size || pg->atomic || !pg->live) return;
    if (!vx_verify_bufs[p] && !(vx_verify_bufs[p] = malloc(VX_PAGE_SIZE))) vx_out_of_memory();
    vx_verify_pages[p] = vx_verify_bufs[p];
    memcpy(vx_verify_pages[p], pg->start, (size_t)pg->count * pg->size); // gc: atomic: malloc copy
}

// Copies the large object [l], if it is old and holds pointers, into the
// next large buffer.
VX_FN void vx_verify_copy_large(vx_large *l) {
    if (!l->mark || l->atomic) return;
    size_t n = vx_verify_larges_len++;
    if (vx_verify_lcaps[n] < l->size + 1) {
        free(vx_verify_lbufs[n]);
        if (!(vx_verify_lbufs[n] = malloc(l->size + 1))) vx_out_of_memory();
        vx_verify_lcaps[n] = l->size + 1;
    }
    memcpy(vx_verify_lbufs[n], l + 1, l->size); // gc: atomic: malloc copy
    vx_verify_larges[n] = l;
    vx_verify_large_copies[n] = vx_verify_lbufs[n];
}

// Runs at the end of every collection.
VX_FN void vx_verify_copy(void) {
    vx_verify_pages_len = vx_verify_larges_len = 0;
    vx_verify_reserve(vx_pages_len, vx_larges_len);
    vx_verify_pages_len = vx_pages_len;
    for (size_t p = 0; p < vx_pages_len; p++) vx_verify_copy_page(p);
    for (size_t i = 0; i < vx_larges_len; i++) vx_verify_copy_large(vx_larges[i]);
}

// Frees the verifier's copies and buffers, with the heap.
VX_FN void vx_verify_free(void) {
    for (size_t p = 0; p < vx_verify_bufs_len; p++) free(vx_verify_bufs[p]);
    for (size_t i = 0; i < vx_verify_lbufs_len; i++) free(vx_verify_lbufs[i]);
    free(vx_verify_bufs);
    free(vx_verify_lbufs);
    free(vx_verify_lcaps);
    free(vx_verify_pages);
    free(vx_verify_larges);
    free(vx_verify_large_copies);
    vx_verify_bufs = vx_verify_lbufs = vx_verify_pages = vx_verify_large_copies = NULL;
    vx_verify_lcaps = NULL;
    vx_verify_larges = NULL;
    vx_verify_bufs_len = vx_verify_lbufs_len = vx_verify_pages_len = vx_verify_larges_len = vx_verify_larges_cap = 0;
}


// Large objects of this many bytes or more, with their header, come
// straight from the system, so freeing one gives its memory back.
#define VX_LARGE_OS ((size_t)1 << 20)

VX_FN void vx_large_free(vx_large *l) {
    free(l->cards);
    size_t total = sizeof(vx_large) + l->size;
    vx_committed(0, total);
    if (total >= VX_LARGE_OS) vx_os_free((char *)l, total);
    else free(l);
}

// Gives back to the system the memory of empty pages. At each collection
// the pages needed are those in use and those the heap may fill before
// the next collection. A major collection keeps as many pages as were
// needed at any collection since the last major one, and releases the
// other empty pages, so a heap that grows and shrinks between major
// collections doesn't give back pages it soon takes again.
#ifdef VX_FREESTANDING
// Gives every empty page back to the arena, so C allocations such as task
// stacks can use its memory. Each page is a chunk of its own, and the
// list of chunks is only needed to free an isolate's heap.
VX_FN void vx_pages_trim(void) {
    size_t kept = 0;
    for (size_t i = 0; i < vx_pages_len; i++) {
        vx_page *pg = vx_pages[i];
        if (pg->size != 0) {
            vx_pages[kept++] = pg;
            continue;
        }
        vx_mcu_pages_free(pg->start, VX_PAGE_SIZE);
        free(pg);
        vx_committed(0, VX_PAGE_SIZE);
    }
    vx_h.chunks_len = 0;
    vx_h.chunk = vx_h.chunk_end = NULL;
    if (kept == vx_pages_len) return;
    vx_pages_len = kept;
    vx_h.page_scan = 0;
    memset(vx_page_table, 0, vx_page_table_cap * sizeof(vx_page *)); // gc: atomic: malloc table
    for (size_t i = 0; i < kept; i++) vx_page_table_put(vx_pages[i]);
}
#endif

#ifndef VX_FREESTANDING
// Gives back to the system each chunk whose pages are all released, other
// than the one pages are being cut from, and forgets its pages. It runs in
// heaps that adopted isolate.run results, whose chunks would otherwise
// pile up.
VX_FN void vx_chunks_trim(void) {
    char *cur = vx_h.chunk_end ? vx_h.chunk_end - VX_CHUNK : NULL;
    size_t per = VX_CHUNK / VX_PAGE_SIZE, kept = 0;
    bool any = false;
    for (size_t c = 0; c < vx_h.chunks_len; c++) {
        char *ch = vx_h.chunks[c];
        bool unused = ch != cur;
        for (size_t k = 0; unused && k < per; k++) {
            vx_page *pg = vx_page_of((uintptr_t)ch + k * VX_PAGE_SIZE);
            if (pg && (pg->size != 0 || !pg->released)) unused = false;
        }
        if (!unused) {
            vx_h.chunks[kept++] = ch;
            continue;
        }
        // A page without a start is dropped below.
        for (size_t k = 0; k < per; k++) {
            vx_page *pg = vx_page_of((uintptr_t)ch + k * VX_PAGE_SIZE);
            if (pg) pg->start = NULL;
        }
        vx_os_free(ch, VX_CHUNK);
        any = true;
    }
    vx_h.chunks_len = kept;
    if (!any) return;
    size_t n = 0;
    for (size_t i = 0; i < vx_pages_len; i++) {
        if (vx_pages[i]->start) vx_pages[n++] = vx_pages[i];
        else free(vx_pages[i]);
    }
    vx_pages_len = n;
    vx_h.page_scan = 0;
    memset(vx_page_table, 0, vx_page_table_cap * sizeof(vx_page *)); // gc: atomic: malloc table
    for (size_t i = 0; i < n; i++) vx_page_table_put(vx_pages[i]);
}
#endif

VX_FN void vx_release_pages(bool major) {
#ifdef VX_FREESTANDING
    (void)major;
    vx_pages_trim();
#else
    size_t used = 0;
    for (size_t p = 0; p < vx_pages_len; p++) used += vx_pages[p]->size != 0;
    size_t demand = used + (vx_gc_next - vx_heap_bytes) / VX_PAGE_SIZE + 1;
    if (demand > vx_h.demand) vx_h.demand = demand;
#ifdef VX_GC_PLANT_NO_RELEASE
    major = false;
#endif
    if (!major) return;
    size_t keep = vx_h.demand - used, released = 0;
    vx_h.demand = demand;
    for (size_t p = 0; p < vx_pages_len; p++) {
        vx_page *pg = vx_pages[p];
        if (pg->size != 0) continue;
        if (pg->released) {
            released++;
            continue;
        }
        if (keep > 0) {
            keep--;
            continue;
        }
        vx_os_release(pg->start, VX_PAGE_SIZE);
        pg->released = true;
        released++;
        vx_committed(0, VX_PAGE_SIZE);
        vx_h.released_total += VX_PAGE_SIZE;
    }
    if (vx_h.adopted && released >= VX_CHUNK / VX_PAGE_SIZE) vx_chunks_trim();
#endif
}

// Zeroes the stack just below the caller. Calls that have returned leave
// pointers there, which the collector's own frames would otherwise keep in
// slots they never write, and the stack scan would take as live.
__attribute__((noinline))
VX_FN void vx_clear_stack(void) {
#ifdef VX_FREESTANDING
    char pad[256];
#else
    char pad[4096];
#endif
    memset(pad, 0, sizeof pad); // gc: atomic: stack
    __asm__ volatile("" : : "r"(pad) : "memory");
}

VX_FN void vx_collect_now(void);
VX_FN void vx_res_run(void);
VX_FN void vx_overflow_report(bool in_task);

// Set while a microcontroller build collects.
VX_DATA bool vx_collecting;

VX_FN int64_t vx_time_ns(void);

// Returns the bucket of the pause histogram that [ns] falls in.
VX_FN size_t vx_pause_bucket(int64_t ns) {
    uint64_t n = ns > 0 ? (uint64_t)ns : 0;
    if (n < 4) return (size_t)n;
    size_t octave = 63 - (size_t)__builtin_clzll(n);
    size_t b = octave * 4 + ((n >> (octave - 2)) & 3);
    return b < VX_PAUSE_BUCKETS ? b : VX_PAUSE_BUCKETS - 1;
}

// Returns the largest pause in bucket [b] of the histogram.
VX_FN int64_t vx_pause_bucket_max(size_t b) {
    if (b < 4) return (int64_t)b;
    return (int64_t)(((uint64_t)(4 + b % 4 + 1) << (b / 4 - 2)) - 1);
}

// Records a pause of [ns] nanoseconds by a collection that started with
// [bytes] in the heap, for runtime statistics and for predicting the
// pauses of idle collections.
VX_FN void vx_pause_note(int64_t ns, size_t bytes, bool major) {
    if (ns < 0) ns = 0;
    vx_h.pause_last = ns;
    if (ns > vx_h.pause_max) vx_h.pause_max = ns;
    if (ns > vx_h.pause_kind_max[major]) vx_h.pause_kind_max[major] = ns;
    vx_h.pause_hist[vx_pause_bucket(ns)]++;
    if (ns == 0) return;
    double rate = (double)ns / (double)(bytes ? bytes : 1), *avg = &vx_h.pause_rate[major];
    // A pause much longer than usual, as when the system preempted the
    // thread, raises the average at once; shorter ones lower it slowly.
    *avg = *avg == 0 || rate > *avg ? rate : *avg * 0.75 + rate * 0.25;
}

// Returns the pause no more than 1 in 100 collections exceeded, from the
// histogram: the top of the bucket it falls in, at most the longest pause.
VX_FN int64_t vx_pause_p99(void) {
    uint64_t total = 0;
    for (size_t b = 0; b < VX_PAUSE_BUCKETS; b++) total += vx_h.pause_hist[b];
    if (total == 0) return 0;
    uint64_t rank = (total * 99 + 99) / 100, seen = 0;
    for (size_t b = 0; b < VX_PAUSE_BUCKETS; b++) {
        seen += vx_h.pause_hist[b];
        if (seen >= rank) {
            int64_t top = vx_pause_bucket_max(b);
            return top < vx_h.pause_max ? top : vx_h.pause_max;
        }
    }
    return vx_h.pause_max;
}

// Collects garbage, on a stack cleared of stale pointers below this frame,
// then releases the C pointers of the values found unreachable.
__attribute__((noinline))
VX_FN void vx_collect(void) {
    if (vx_gc_held) return;
    int64_t start = vx_time_ns();
    size_t bytes = vx_heap_bytes, count = vx_gc_count;
#ifdef VX_FREESTANDING
    if (vx_cur == &vx_main_task && !vx_mcu_stack_ok()) {
        vx_overflow_report(false);
        _exit(1);
    }
#endif
    vx_clear_stack();
#ifdef VX_FREESTANDING
    // The C library collects when the arena is full, which may happen
    // while collecting.
    if (vx_collecting) return;
    vx_collecting = true;
    vx_collect_now();
    vx_collecting = false;
#else
    vx_collect_now();
#endif
    vx_res_run();
    if (vx_gc_count != count) vx_pause_note(vx_time_ns() - start, bytes, vx_h.last_major);
}

// The time a minor collection may take, and the bounds of the young
// budget worked out from it (docs/design/gc.md, section 6).
#define VX_MINOR_BUDGET_NS 2500000.0
#define VX_YOUNG_MIN ((size_t)2 << 20)
#define VX_YOUNG_MAX ((size_t)16 << 20)
// The young budget follows the median of this many minor collections, so
// one slow sample, as when the system preempts the thread, doesn't shrink
// it; a slowdown that lasts does, within a few collections.
#define VX_YOUNG_WINDOW 8

// Returns the median of the [n] samples [xs].
VX_FN double vx_median(const double *xs, uint32_t n) {
    double v[VX_YOUNG_WINDOW];
    for (uint32_t i = 0; i < n; i++) {
        uint32_t j = i;
        for (; j > 0 && v[j - 1] > xs[i]; j--) v[j] = v[j - 1];
        v[j] = xs[i];
    }
    return n % 2 ? v[n / 2] : (v[n / 2 - 1] + v[n / 2]) / 2;
}

// Learns from the minor collection timed by [phase], in which [survived]
// young bytes survived, how long its young objects take, and sets the
// young budget so that a minor collection in which every young byte
// survives stays within [VX_MINOR_BUDGET_NS]. Freestanding heaps, a few
// hundred KB, keep their fixed budget.
VX_FN void vx_young_note(const int64_t *phase, size_t survived) {
#ifdef VX_TEST_YOUNG_CAP
    // For tests of the major rules, which shouldn't depend on how fast the
    // machine traces: a fixed budget.
    (void)phase;
    (void)survived;
    vx_h.young_cap = (size_t)(VX_TEST_YOUNG_CAP);
#elif !defined(VX_FREESTANDING)
    if (vx_gc_stress) return;
    // Below this many survivors the trace time is mostly fixed costs. Each
    // array keeps its own ring, since rates skip such collections.
    if (survived >= ((size_t)256 << 10)) {
        vx_h.young_rates[vx_h.young_rates_len < VX_YOUNG_WINDOW ? vx_h.young_rates_len++ : vx_h.young_rates_at++ % VX_YOUNG_WINDOW] = (double)(phase[2] - phase[1]) / (double)survived;
    }
    vx_h.young_fixeds[vx_h.young_fixeds_len < VX_YOUNG_WINDOW ? vx_h.young_fixeds_len++ : vx_h.young_fixeds_at++ % VX_YOUNG_WINDOW] = (double)(phase[1] - phase[0]) + (double)(phase[3] - phase[2]);
    if (vx_h.young_rates_len == 0) return;
    double rate = vx_median(vx_h.young_rates, vx_h.young_rates_len), fixed = vx_median(vx_h.young_fixeds, vx_h.young_fixeds_len);
    if (rate <= 0) return;
    double room = VX_MINOR_BUDGET_NS - fixed;
    double cap = room > 0 ? room / rate : 0;
    vx_h.young_cap = cap < (double)VX_YOUNG_MIN ? VX_YOUNG_MIN : cap > (double)VX_YOUNG_MAX ? VX_YOUNG_MAX : (size_t)cap;
#else
    (void)phase;
    (void)survived;
#endif
}

#ifdef VX_TEST_HOOKS
// For tests only: notes a minor collection whose survivors took [trace_ns]
// for [survived] bytes and whose other work took [fixed_ns], and returns
// the young budget that leaves.
__attribute__((visibility("default"))) int64_t vex_test_young_note(int64_t trace_ns, int64_t survived, int64_t fixed_ns) {
    int64_t phase[4] = {0, 0, trace_ns, trace_ns + fixed_ns};
    vx_young_note(phase, (size_t)survived);
    return (int64_t)vx_h.young_cap;
}
#endif

// The least growth of the old objects that starts a major collection,
// besides their doubling: a small heap that keeps growing then doesn't
// take a major at each doubling, which a small young budget would make
// it reach one by one. Phones, with less memory, take a smaller step.
// Stage (b)'s incremental majors replace this rule (docs/design/gc.md).
#ifndef VX_MAJOR_STEP_BYTES
#if defined(VX_IOS) || defined(__ANDROID__)
#define VX_MAJOR_STEP_BYTES ((size_t)4 << 20)
#elif defined(VX_FREESTANDING)
#define VX_MAJOR_STEP_BYTES ((size_t)0)
#else
#define VX_MAJOR_STEP_BYTES ((size_t)8 << 20)
#endif
#endif

// Returns the size the old objects must reach for the next major
// collection, after one left [heap] bytes: twice that, or [heap] plus
// VX_MAJOR_STEP_BYTES when more, and never less than VX_GC_MIN.
VX_FN size_t vx_major_next_of(size_t heap) {
    size_t next = heap * 2 > heap + VX_MAJOR_STEP_BYTES ? heap * 2 : heap + VX_MAJOR_STEP_BYTES;
    return next > VX_GC_MIN ? next : VX_GC_MIN;
}

#ifdef VX_TEST_HOOKS
// For tests only: the size of the old objects that starts the next major
// collection after one that left [heap] bytes.
__attribute__((visibility("default"))) int64_t vex_test_major_next(int64_t heap) { return (int64_t)vx_major_next_of((size_t)heap); }
#endif

// How many times the live heap must be allocated while the old objects
// grow by less than a quarter before a major collection looks for those
// that died. It can only free that quarter, so a rarer check holds at
// most a quarter of the live heap longer. Each such major that frees
// less than an eighth of the live heap doubles the multiple, up to
// VX_STALLED_MAX, and any major that frees more sets it back, so a heap
// whose old objects barely die isn't traced over and over. Stage (b)'s
// incremental majors replace this rule (docs/design/gc.md).
#ifndef VX_STALLED_FACTOR
#define VX_STALLED_FACTOR 16
#endif
#define VX_STALLED_MAX 256

// Returns the stalled rule's multiple of the live heap.
VX_FN size_t vx_stall_factor(void) { return vx_h.stall_factor ? vx_h.stall_factor : VX_STALLED_FACTOR; }

// Learns from a major collection that found [before] bytes of old objects
// and left [after], and that the stalled rule started when [stalled]:
// one that freed less than an eighth doubles the stalled rule's multiple,
// and one that freed more sets it back.
VX_FN void vx_stall_note(size_t before, size_t after, bool stalled) {
    // [after] counts the young survivors too, so this understates what was
    // freed and errs toward backing off.
    size_t freed = before > after ? before - after : 0;
    if (freed >= before / 8) {
#ifndef VX_GC_PLANT_NO_RESET
        vx_h.stall_factor = VX_STALLED_FACTOR;
#endif
    } else if (stalled) {
#ifndef VX_GC_PLANT_NO_BACKOFF
        size_t f = vx_stall_factor() * 2;
        vx_h.stall_factor = (uint32_t)(f < VX_STALLED_MAX ? f : VX_STALLED_MAX);
#endif
    }
}

// Returns whether [alloc] bytes allocated since the last major, while the
// old objects are [base] bytes, start a major by the stalled rule.
VX_FN bool vx_stalled(size_t alloc, size_t base) {
#ifdef VX_GC_PLANT_NO_STALL
    (void)alloc;
    (void)base;
    return false;
#else
    size_t live = vx_h.major_live > VX_GC_MIN ? vx_h.major_live : VX_GC_MIN;
#ifdef VX_GC_PLANT_MULTIPLY
    return alloc >= vx_stall_factor() * live && base < live + live / 4;
#else
    // Divided rather than multiplied, so a 32-bit size_t can't wrap.
    return alloc / vx_stall_factor() >= live && base < live + live / 4;
#endif
#endif
}

#ifdef VX_TEST_HOOKS
// For tests only: notes a major collection as [vx_stall_note] does, after
// one that left [live] bytes, and returns the stalled rule's multiple.
__attribute__((visibility("default"))) int64_t vex_test_stall_note(int64_t live, int64_t before, int64_t after, int stalled) {
    vx_h.major_live = (size_t)live;
    vx_stall_note((size_t)before, (size_t)after, stalled != 0);
    return (int64_t)vx_stall_factor();
}

// For tests only: whether [alloc] bytes allocated since the last major,
// which left [live] bytes, with [base] bytes of old objects now, start a
// major by the stalled rule.
__attribute__((visibility("default"))) int vex_test_stalled(int64_t live, int64_t alloc, int64_t base) {
    vx_h.major_live = (size_t)live;
    return vx_stalled((size_t)alloc, (size_t)base);
}
#endif

// Returns whether collection number [count] is major, and notes why.
VX_FN bool vx_major_due(size_t count) {
    if (vx_gc_stress) {
        vx_h.major_why = count % 4 == 0 || vx_h.major_next == 0;
        return vx_h.major_why != 0;
    }
    vx_h.major_why = vx_h.gc_base >= vx_h.major_next ? 1 : vx_stalled(vx_h.major_alloc, vx_h.gc_base) ? 2 : 0;
#ifndef VX_GC_PLANT_NO_RESTART
    // A window in which the old objects grew by a quarter or more starts
    // again from their size now, so a figure from before the program built
    // its live data doesn't keep the rule off.
    size_t live = vx_h.major_live > VX_GC_MIN ? vx_h.major_live : VX_GC_MIN;
    if (!vx_h.major_why && vx_h.major_alloc / vx_stall_factor() >= live) {
#ifdef VX_GC_LOG
        fprintf(stderr, "gc-log: restart %zu base_kb %zu live_kb %zu alloc_kb %zu\n", count, vx_h.gc_base >> 10, vx_h.major_live >> 10, vx_h.major_alloc >> 10);
#endif
        vx_h.major_live = vx_h.gc_base;
        vx_h.major_alloc = 0;
    }
#endif
    return vx_h.major_why != 0;
}

// Collects garbage. Objects that survive stay marked, which makes them old:
// a minor collection marks only from the roots and the old objects written
// since, so it doesn't trace the old objects again. A major collection
// clears every mark first and traces everything, once the old objects
// have doubled since the last one and grown by at least
// VX_MAJOR_STEP_BYTES ([vx_major_next_of]), or once 16 times the live heap after
// it has been allocated while they grew by less than a quarter, so that
// old objects that died are found even when the old objects stop growing.
// The rule counts bytes, not minor collections, so a smaller young budget
// doesn't make majors more frequent.
// Under VEX_GC_VERIFY, checks every kind's queue of pages: each page in it
// once, of that kind, queued, with a free object and no marked one on its
// list; and every queued page in its kind's queue. Returns what's wrong,
// or NULL.
VX_FN const char *vx_queue_check(vx_kind *k) {
    for (vx_page *pg = k->pages; pg; pg = pg->next_free) {
        if (pg->seen) return "a page is in its kind's queue twice";
        if (pg->kind != k || !pg->queued || pg->size == 0) return "a page in a kind's queue isn't queued there";
        if (!pg->free) return "a queued page has no free objects";
        for (void **q = pg->free; q; q = *q) {
            size_t i = (size_t)(((uint64_t)((uintptr_t)q - (uintptr_t)pg->start) * pg->recip) >> 32);
            if (pg->marks[i] & 1) return "a marked object is on a free list";
        }
        pg->seen = true;
    }
    return NULL;
}

VX_FN const char *vx_queues_check_why(void) {
    const char *why = NULL;
    for (size_t c = 0; c < VX_CLASSES && !why; c++) {
        for (int a = 0; a < 2 && !why; a++) why = vx_queue_check(&vx_h.kinds[a][c]);
    }
    for (size_t i = 0; i < VX_MIXED && vx_h.mixed_len > 0 && !why; i++) why = vx_queue_check(&vx_h.mixed[i].kind);
    for (size_t p = 0; p < vx_pages_len; p++) {
        vx_page *pg = vx_pages[p];
        if (!why && pg->size && pg->queued && !pg->seen) why = "a queued page is in no queue";
        pg->seen = false;
    }
    return why;
}

VX_FN void vx_queues_check(void) {
    const char *why = vx_queues_check_why();
    if (why) {
        fprintf(stderr, "VEX_GC_VERIFY: after collection %zu: %s\n", vx_gc_count, why);
        abort();
    }
}

__attribute__((noinline))
VX_FN void vx_collect_now_in(void);

VX_FN void vx_collect_now(void) {
    if (!vx_stack_base) return;
    vx_task_publish(NULL);
    vx_collect_now_in();
    vx_task_publish(vx_cur);
}

__attribute__((noinline))
VX_FN void vx_collect_now_in(void) {
    vx_gc_count++;
    size_t young = vx_heap_bytes > vx_h.gc_base ? vx_heap_bytes - vx_h.gc_base : 0;
    size_t old = vx_h.gc_base;
    vx_gc_total += vx_heap_bytes - vx_h.gc_base;
    if (vx_heap_bytes > vx_gc_peak) vx_gc_peak = vx_heap_bytes;
    if (vx_larges_len > 1) qsort(vx_larges, vx_larges_len, sizeof(vx_large *), vx_large_cmp);
    bool major = vx_h.last_major = vx_major_due(vx_gc_count);
    vx_h.minors = major ? 0 : vx_h.minors + 1;
#ifdef VX_GC_LOG
    size_t since_major = vx_h.major_alloc;
#endif
    vx_h.major_alloc = major ? 0 : vx_h.major_alloc + young < vx_h.major_alloc ? SIZE_MAX : vx_h.major_alloc + young;
    vx_h.gc_majors += major;
    if (vx_gc_verify && !major) vx_verify_writes();
    int64_t phase[VX_PHASES + 1];
    size_t scanned = vx_h.gc_scanned;
    phase[0] = vx_time_ns();
    vx_mark_remembered(major);
    if (major) {
        for (size_t p = 0; p < vx_pages_len; p++) {
            vx_page *pg = vx_pages[p];
            if (pg->size == 0 || pg->live == 0) continue;
            memset(pg->marks, 0, pg->count); // gc: atomic: mark bytes
            pg->live = 0;
        }
        for (size_t i = 0; i < vx_larges_len; i++) vx_larges[i]->mark = 0;
    }

    vx_mark_roots();
    phase[1] = vx_mark_at;
    phase[2] = vx_time_ns();
    vx_gens_sweep();
    vx_res_sweep();

    // Sweep: rebuild the free lists from the unmarked objects, keeping the
    // marks, each page its own, and queue the pages that have any on their
    // kind. A minor collection sweeps only the pages that allocated or got
    // a mark since the last collection: the others hold old objects and
    // the free ones their lists already have, and go back in the queues
    // as they are. A major one sweeps every page. A page with nothing live
    // is empty again, and a full one has nothing to add. The queues are
    // rebuilt either way, since a touched page may still be in one.
    for (size_t c = 0; c < VX_CLASSES; c++) {
        for (int a = 0; a < 2; a++) {
            vx_kind *k = &vx_h.kinds[a][c];
            k->free = k->bump = k->bump_end = NULL;
#ifdef VX_GC_PLANT_NO_QUEUE_RESET
            if (major)
#endif
            k->pages = NULL;
        }
    }
    if (vx_h.mixed_len > 0) {
        for (size_t i = 0; i < VX_MIXED; i++) {
            vx_kind *k = &vx_h.mixed[i].kind;
            k->free = k->bump = k->bump_end = NULL;
#ifdef VX_GC_PLANT_NO_QUEUE_RESET
            if (major)
#endif
            k->pages = NULL;
        }
    }
    vx_h.page_scan = 0;
    vx_heap_bytes = 0;
    for (size_t p = 0; p < vx_pages_len; p++) {
        vx_page *pg = vx_pages[p];
        if (pg->size == 0) continue;
        if (!major && !pg->touched) {
            vx_heap_bytes += (size_t)pg->live * pg->size;
#ifndef VX_GC_PLANT_NO_QUEUE_RESET
            if (pg->queued) {
                pg->next_free = pg->kind->pages;
                pg->kind->pages = pg;
            }
#endif
            continue;
        }
        pg->touched = false;
        pg->free = NULL;
        pg->queued = false;
        pg->next_free = NULL;
        if (pg->live == 0) {
            pg->size = 0;
            continue;
        }
        vx_heap_bytes += (size_t)pg->live * pg->size;
        if (pg->live == pg->count) continue;
        void **list = (void **)&pg->free;
        for (uint32_t i = pg->count; i-- > 0;) {
            if (pg->marks[i]) continue;
            void **obj = (void **)(pg->start + (size_t)i * pg->size);
            *obj = *list;
            *list = obj;
        }
        pg->next_free = pg->kind->pages;
        pg->kind->pages = pg;
        pg->queued = true;
    }
    size_t kept = 0;
    for (size_t i = 0; i < vx_larges_len; i++) {
        vx_large *l = vx_larges[i];
        if (l->mark) {
            vx_heap_bytes += l->size;
            vx_larges[kept++] = l;
        } else {
            vx_large_free(l);
        }
    }
    vx_larges_len = vx_h.larges_sorted = kept;
    vx_h.gc_base = vx_heap_bytes;
    if (major) {
#ifdef VX_GC_LOG
        size_t factor = vx_stall_factor();
#endif
        vx_stall_note(old, vx_heap_bytes, vx_h.major_why == 2);
#ifdef VX_GC_LOG
        fprintf(stderr, "gc-log: major %zu why %s old_kb %zu after_kb %zu freed_kb %zu live_kb %zu alloc_kb %zu threshold_kb %zu factor %zu next_factor %zu\n", vx_gc_count, vx_h.major_why == 2 ? "stalled" : "doubling", old >> 10, vx_heap_bytes >> 10, old > vx_heap_bytes ? (old - vx_heap_bytes) >> 10 : 0, vx_h.major_live >> 10, (since_major + young) >> 10, ((vx_h.major_live > VX_GC_MIN ? vx_h.major_live : VX_GC_MIN) >> 10) * factor, factor, vx_stall_factor());
#endif
        vx_h.major_live = vx_heap_bytes;
        vx_h.major_next = vx_major_next_of(vx_heap_bytes);
    }
    phase[3] = vx_time_ns();
    // The bytes traced, the survivors and the old objects scanned for them,
    // are what the trace time measures.
    if (!major) vx_young_note(phase, vx_h.gc_scanned - scanned);
#ifdef VX_GC_LOG
    if (!major) fprintf(stderr, "gc-log: minor %zu promoted_kb %zu traced_kb %zu young_kb %zu cap_kb %zu us %lld\n", vx_gc_count, vx_heap_bytes > old ? (vx_heap_bytes - old) >> 10 : 0, (vx_h.gc_scanned - scanned) >> 10, young >> 10, vx_h.young_cap >> 10, (long long)((phase[3] - phase[0]) / 1000));
#endif
    // The young objects may grow as large as the old ones before a minor
    // collection, but no larger than [young_cap].
    size_t budget = vx_heap_bytes > VX_GC_MIN ? vx_heap_bytes : VX_GC_MIN;
    if (vx_h.young_cap && budget > vx_h.young_cap) budget = vx_h.young_cap;
    vx_gc_next = vx_heap_bytes + budget;
    vx_release_pages(major);
    phase[4] = vx_time_ns();
    for (int i = 0; i < VX_PHASES; i++) {
        vx_h.phase_last[i] = phase[i + 1] - phase[i];
        if (vx_h.phase_last[i] > vx_h.phase_max[i]) vx_h.phase_max[i] = vx_h.phase_last[i];
    }
    if (vx_h.gc_scanned - scanned > vx_h.scan_max) vx_h.scan_max = vx_h.gc_scanned - scanned;
    if (vx_gc_verify) {
        vx_verify_copy();
        vx_queues_check();
    }
}

VX_FN void *vx_alloc_large(size_t n, uint64_t mask, size_t esz) {
    // The size is kept shifted left by 2 in a vx_span.
    if (n > SIZE_MAX >> 2) vx_out_of_memory();
    size_t total = sizeof(vx_large) + n;
    vx_large *l = total >= VX_LARGE_OS ? (vx_large *)vx_os_alloc(total, 16) : calloc(1, total);
#ifdef VX_FREESTANDING
    if (!l) {
        vx_collect_full();
        l = calloc(1, total);
    }
#endif
    if (!l) vx_out_of_memory();
    vx_committed(total, 0);
    l->size = n;
    l->atomic = mask == 0;
    l->mask = mask;
    l->esz = esz;
    if (vx_larges_len == vx_larges_cap) vx_larges = vx_grow(vx_larges, &vx_larges_cap, sizeof(vx_large *));
    vx_larges[vx_larges_len++] = l;
    vx_bounds((uintptr_t)(l + 1), (uintptr_t)(l + 1) + n);
    return l + 1;
}

// Returns the period in words of the layout [mask] repeating every [esz]
// bytes, as a page holds it: 0 when no word holds a pointer, 1 when every
// word may, and otherwise the words per element.
__attribute__((always_inline))
VX_FN inline uint32_t vx_period(uint64_t mask, size_t esz) {
    if (mask == 0) return 0;
    if (esz > 512 || esz < 16 || esz % 8 != 0) return 1;
    size_t period = esz / 8;
    uint64_t low = period == 64 ? ~(uint64_t)0 : ((uint64_t)1 << period) - 1;
    return (mask & low) == low || (mask & low) == 0 ? 1 : (uint32_t)period;
}

VX_FN inline uint32_t vx_kind_key(size_t cls, uint32_t period) { return (uint32_t)(cls + 1) | period << 8; }

// Returns a number that tells apart the mixed kinds whose layouts repeat
// within 16 words, so the inlined allocation checks its kind with one
// comparison.
VX_FN inline uint32_t vx_kind_tag(size_t cls, uint64_t mask, uint32_t period) {
    return period <= 16 ? vx_kind_key(cls, period) << 16 | (uint32_t)mask : 0;
}

// Returns the slot of [VX_MIXED] where the kind of class [cls] with the
// mixed layout [mask] every [period] words is looked for first.
__attribute__((always_inline))
VX_FN inline size_t vx_kind_slot(size_t cls, uint64_t mask, uint32_t period) {
    return (size_t)(((mask ^ (uint64_t)vx_kind_key(cls, period) << 52) * 0x9E3779B97F4A7C15ull) >> 56) & (VX_MIXED - 1);
}

// Returns the kind of class [cls] with layout [mask] every [period] words,
// adding it to the mixed kinds if it is new. When they are three quarters
// full, a new mixed layout is treated as all pointers.
VX_FN vx_kind *vx_kind_get(vx_heap *h, size_t cls, uint64_t *mask, uint32_t *period) {
    if (*period > 1) {
        uint32_t key = vx_kind_key(cls, *period);
        uint64_t m = *mask & (*period == 64 ? ~(uint64_t)0 : ((uint64_t)1 << *period) - 1);
        for (size_t i = vx_kind_slot(cls, m, *period);; i = (i + 1) & (VX_MIXED - 1)) {
            vx_mixed *k = &h->mixed[i];
            if (k->key == key && k->mask == m) {
                *mask = m;
                return &k->kind;
            }
            if (k->key != 0) continue;
            if (h->mixed_len * 4 >= VX_MIXED * 3) break;
            if (h->mixed_len++ == 0) {
                h->mixed = calloc(VX_MIXED, sizeof(vx_mixed));
                if (!h->mixed) vx_out_of_memory();
                k = &h->mixed[i];
            }
            k->key = key;
            k->tag = vx_kind_tag(cls, m, *period);
            k->mask = *mask = m;
            return &k->kind;
        }
        *period = 1;
    }
    *mask = *period;
    return &h->kinds[*period == 0][cls];
}

VX_FN void *vx_alloc_block(size_t n, uint64_t mask, size_t esz) {
    vx_heap *h = &vx_h;
    bool atomic = mask == 0;
    if (vx_gc_stress && --h->gc_countdown == 0) {
        h->gc_countdown = vx_gc_stress;
        vx_collect();
    } else if (h->heap_bytes + n > h->gc_next) {
        size_t count = h->gc_count;
        vx_collect();
        h->gc_triggered += h->gc_count != count;
    }
    void *p;
    if (n > VX_SMALL_MAX) {
        p = vx_alloc_large(n, mask, esz);
    } else {
        size_t cls = vx_class_of[(n + 15) / 16];
        n = vx_class_size[cls];
        uint32_t period = vx_period(mask, esz);
        vx_kind *k = vx_kind_get(h, cls, &mask, &period);
        if (k->free || (k->bump == k->bump_end && vx_kind_refill(k))) {
            p = k->free;
            k->free = *(void **)p;
        } else {
            if (k->bump == k->bump_end) vx_page_new(k, cls, mask, period);
            p = k->bump;
            k->bump += n;
        }
        if (atomic) {
            *(void **)p = NULL;
        } else if (n <= 64) {
            // Small objects, the most common, are cleared without a call.
            uint64_t *q = p;
            q[0] = q[1] = 0;
            if (n > 16) q[2] = q[3] = 0;
            if (n > 32) q[4] = q[5] = 0;
            if (n > 48) q[6] = q[7] = 0;
        } else {
            memset(p, 0, n); // gc: atomic: a new object
        }
    }
    h->heap_bytes += n;
    h->allocs++;
    return p;
}

// Allocates [n] bytes laid out as [mask], repeated every [esz] bytes; a
// mask of 0 means they never hold pointers. The bytes are zeroed, except
// that with a mask of 0 only the first word is: the caller writes the rest.
//
// The common case is inlined where it happens: an object of up to 128
// bytes, from its kind's free list or the page the kind allocates from in
// order, when no collection is due. The class and the kind are worked out
// here rather than looked up, so for a constant size and layout they are
// constants, and objects with no pointers or only pointers take the same
// instructions as an untyped allocation.
__attribute__((always_inline))
VX_FN inline void *vx_alloc_t(size_t n, uint64_t mask, size_t esz) {
    uint32_t period = vx_period(mask, esz);
    if (n - 1 < 128 && !vx_gc_stress) {
        vx_heap *h = &vx_h;
        size_t cls = (n - 1) >> 4, size = (cls + 1) << 4;
        vx_kind *k;
        if (period <= 1) {
            k = &h->kinds[period == 0][cls];
        } else if (period <= 16) {
            uint64_t m = mask & (((uint64_t)1 << period) - 1);
            vx_mixed *x = &h->mixed[vx_kind_slot(cls, m, period)];
            k = x->tag == vx_kind_tag(cls, m, period) ? &x->kind : NULL;
        } else {
            k = NULL;
        }
        if (__builtin_expect(k != NULL && h->heap_bytes + size <= h->gc_next, 1)) {
            void *p = k->free;
            if (p) {
                k->free = *(void **)p;
            } else if (k->bump != k->bump_end) {
                p = k->bump;
                k->bump += size;
            }
            if (__builtin_expect(p != NULL, 1)) {
                h->heap_bytes += size;
                h->allocs++;
                uint64_t *q = p;
                q[0] = 0;
                if (period != 0) {
                    q[1] = 0;
                    for (size_t i = 2; i < size / 8; i++) q[i] = 0;
                }
                return p;
            }
        }
    }
    return vx_alloc_block(n ? n : 1, mask, esz);
}

// Allocates [n] zeroed bytes, each word of which may hold a pointer.
VX_FN inline void *vx_alloc(size_t n) { return vx_alloc_t(n, 1, 8); }

// Allocates a zeroed object of [n] bytes laid out as [mask].
__attribute__((always_inline))
VX_FN inline void *vx_alloc_obj(size_t n, uint64_t mask) {
    void *p = vx_alloc_t(n, mask, n);
    // An object without pointers may reuse a dead one's bytes, and fields
    // its constructor leaves unset, such as a lazy field's state, must
    // read as zero.
    if (mask == 0 && n > sizeof(void *)) memset((char *)p + sizeof(void *), 0, n - sizeof(void *)); // gc: atomic: a new object
    return p;
}

// Allocates [n] bytes that never hold pointers, such as string text.
VX_FN inline void *vx_alloc_atomic(size_t n) { return vx_alloc_t(n, 0, 1); }

#ifdef VX_TEST_FREE_MARK
// For tests: a free object that a stale word marks in a minor collection,
// on a page that didn't allocate since the last one, leaves its page's
// free list, so the allocator never hands it out marked, as an old object
// whose young children a minor wouldn't trace. Prints "ok" or what failed.
typedef struct vx_test_node {
    struct vx_test_node *next;
    int64_t n;
} vx_test_node;

#define VX_TEST_NODES 12000

__attribute__((noinline)) static vx_test_node *vx_test_fm_build(vx_test_node **dropped) {
    vx_test_node *head = NULL;
    for (int64_t i = 0; i < VX_TEST_NODES; i++) {
        vx_test_node *o = vx_alloc_obj(sizeof(vx_test_node), VX_LAYOUT(vx_test_node, VX_FIELD(vx_test_node, next, 1)));
        o->n = i;
        if (i % 2) {
            o->next = head;
            head = o;
        } else {
            dropped[i / 2] = o;
        }
    }
    return head;
}

// Collects with [d] in a word of a live frame, as a stale pointer.
__attribute__((noinline)) static void vx_test_fm_minor(uintptr_t d) {
    volatile uintptr_t stale = d;
    vx_collect_now();
    stale = 0;
}

__attribute__((noinline)) static const char *vx_test_fm_run(vx_test_node **dropped, vx_test_node *volatile *keep) {
    *keep = vx_test_fm_build(dropped);
    vx_collect_full();
    // A dropped object, unmarked and on its page's free list, on a page
    // that waits in its kind's queue, untouched, and isn't the next one to
    // allocate from. A stale word may have kept some dropped ones alive.
    vx_test_node *d = NULL;
    vx_page *pg = NULL;
    for (size_t i = 0; i < VX_TEST_NODES / 2 && !d; i++) {
        vx_page *p = vx_page_of((uintptr_t)dropped[i]);
        if (!p || !p->queued || p->touched || p == p->kind->pages) continue;
        if (p->marks[(size_t)((char *)dropped[i] - p->start) / p->size] & 1) continue;
        for (void **q = p->free; q && !d; q = *q) {
            if ((void *)q == (void *)dropped[i]) {
                d = dropped[i];
                pg = p;
            }
        }
    }
    if (!d) return "setup: no dropped object on a queued page";
    size_t di = (size_t)((char *)d - pg->start) / pg->size;
    vx_kind *k = pg->kind;
    memset(dropped, 0, sizeof(vx_test_node *) * (VX_TEST_NODES / 2)); // gc: atomic: malloc table
    vx_test_fm_minor((uintptr_t)d);
    if (vx_h.last_major) return "setup: the collection was major";
    if (!(pg->marks[di] & 1)) return "setup: the stale word didn't mark the free object";
    const char *why = vx_queues_check_why();
    if (why) return why;
    size_t count = vx_gc_count;
    for (size_t n = 0; n < (size_t)VX_TEST_NODES * 8 && vx_gc_count == count; n++) {
        bool next = k->free == (void *)d || (!k->free && k->bump == k->bump_end && k->pages == pg && pg->free == (void *)d);
        vx_test_node *o = vx_alloc_obj(sizeof(vx_test_node), VX_LAYOUT(vx_test_node, VX_FIELD(vx_test_node, next, 1)));
        if (next && o == d && (pg->marks[di] & 1)) return "a marked free object was handed out";
    }
    return "ok";
}

VX_FN void vx_test_free_mark(void) {
    vx_test_node **dropped = calloc(VX_TEST_NODES / 2, sizeof(vx_test_node *));
    vx_test_node *volatile keep = NULL;
    printf("%s\n", vx_test_fm_run(dropped, &keep));
    keep = NULL;
    free(dropped);
}
#endif

// Allocates [n] bytes of text, a count worked out with ints, stopping with
// out of memory when no allocation could hold them, as on 32-bit systems
// where a size_t is narrower than an int.
VX_FN inline void *vx_alloc_text(int64_t n) {
    if (n < 0 || (uint64_t)n > (uint64_t)PTRDIFF_MAX) vx_out_of_memory();
    char *p = vx_alloc_atomic((size_t)n);
    // Text is allocated with room for a NUL after it; writing it here lets
    // vx_cstr_borrow pass the bytes to C without a copy, whatever the
    // reused memory held before.
    if (n > 0) p[n - 1] = 0;
    return p;
}

// --- C resources ---

// A value of an extern type with a release function: it owns a C
// pointer, which the collector releases once the value is unreachable,
// unless close() released it first.
typedef struct {
    void *ptr;                // NULL once released
    void (*release)(void *);
    const char *name;         // the extern type's, for errors
} vx_res;

// The values that own C pointers, found by pointer, so a pointer C gives
// again comes back as the value that already owns it rather than as a
// second owner. The collector doesn't scan the table, so it keeps none of
// them alive.
VX_DATA VX_TLS vx_res **vx_res_tab;
VX_DATA VX_TLS size_t vx_res_cap, vx_res_len;

// Pointers whose owners a collection found unreachable, released once
// the collection is over rather than while the heap is being swept.
typedef struct {
    void (*release)(void *);
    void *ptr;
} vx_res_due;
VX_DATA VX_TLS vx_res_due *vx_res_queue;
VX_DATA VX_TLS size_t vx_res_queue_len, vx_res_queue_cap;
VX_DATA VX_TLS bool vx_res_running;

VX_FN size_t vx_res_slot(void *p) {
    return (size_t)(((uint64_t)(uintptr_t)p * 0x9E3779B97F4A7C15ull) >> 32) & (vx_res_cap - 1);
}

VX_FN void vx_res_put(vx_res *r) {
    if ((vx_res_len + 1) * 2 > vx_res_cap) {
        vx_res **old = vx_res_tab;
        size_t cap = vx_res_cap;
        vx_res_cap = cap ? cap * 2 : 64;
        vx_res_tab = calloc(vx_res_cap, sizeof(vx_res *));
        if (!vx_res_tab) vx_out_of_memory();
        vx_res_len = 0;
        for (size_t i = 0; i < cap; i++) {
            if (old[i]) vx_res_put(old[i]);
        }
        free(old);
    }
    size_t i = vx_res_slot(r->ptr);
    while (vx_res_tab[i]) i = (i + 1) & (vx_res_cap - 1);
    vx_res_tab[i] = r;
    vx_res_len++;
}

VX_FN size_t vx_res_find(void *p) {
    if (vx_res_len == 0) return SIZE_MAX;
    for (size_t i = vx_res_slot(p); vx_res_tab[i]; i = (i + 1) & (vx_res_cap - 1)) {
        if (vx_res_tab[i]->ptr == p) return i;
    }
    return SIZE_MAX;
}

// Removes the entry at [i], moving later entries of its run back so that
// lookups still find them.
VX_FN void vx_res_remove(size_t i) {
    vx_res_tab[i] = NULL;
    vx_res_len--;
    for (size_t j = (i + 1) & (vx_res_cap - 1); vx_res_tab[j]; j = (j + 1) & (vx_res_cap - 1)) {
        vx_res *r = vx_res_tab[j];
        size_t home = vx_res_slot(r->ptr);
        // r stays when its home lies cyclically in (i, j].
        if (i <= j ? (i < home && home <= j) : (i < home || home <= j)) continue;
        vx_res_tab[i] = r;
        vx_res_tab[j] = NULL;
        i = j;
    }
}

// Returns the value owning the C pointer [p], which [release] frees: the
// one that owns it already, or a new one. NULL gives NULL.
__attribute__((unused))
VX_FN void *vx_res_adopt(void *p, void (*release)(void *), const char *name) {
    if (!p) return NULL;
    size_t i = vx_res_find(p);
    if (i != SIZE_MAX) return vx_res_tab[i];
    vx_res *r = vx_alloc_atomic(sizeof(vx_res));
    r->ptr = p;
    r->release = release;
    r->name = name;
    vx_res_put(r);
    return r;
}

// Returns the C pointer the value [v] owns, stopping the program when it
// was closed.
__attribute__((unused))
VX_FN void *vx_res_ptr(void *v) {
    vx_res *r = v;
    if (!r) return NULL;
    if (!r->ptr) vx_fail(vx_top ? vx_top->line : 0, "%s was used after close()", r->name);
    return r->ptr;
}

// Releases the C pointer the value [v] owns now, rather than when it is
// collected. Closing it again does nothing.
__attribute__((unused)) VX_ANY_FN
VX_FN void vx_res_close(void *v) {
    vx_res *r = v;
    if (!r || !r->ptr) return;
    void *p = r->ptr;
    size_t i = vx_res_find(p);
    if (i != SIZE_MAX) vx_res_remove(i);
    r->ptr = NULL;
    r->release(p);
}

VX_FN bool vx_is_marked(const void *p);

// Queues the release of the pointers owned by unreachable values, and
// forgets those values. Runs after marking, before the heap is swept.
VX_FN void vx_res_sweep(void) {
    size_t dead = 0;
    for (size_t i = 0; i < vx_res_cap; i++) dead += vx_res_tab[i] && !vx_is_marked(vx_res_tab[i]);
    if (dead == 0) return;
    vx_res **old = vx_res_tab;
    size_t cap = vx_res_cap;
    vx_res_tab = calloc(cap, sizeof(vx_res *));
    if (!vx_res_tab) vx_out_of_memory();
    vx_res_len = 0;
    for (size_t i = 0; i < cap; i++) {
        vx_res *r = old[i];
        if (!r) continue;
        if (vx_is_marked(r)) {
            vx_res_put(r);
            continue;
        }
        if (vx_res_queue_len == vx_res_queue_cap) vx_res_queue = vx_grow(vx_res_queue, &vx_res_queue_cap, sizeof(vx_res_due));
        vx_res_queue[vx_res_queue_len++] = (vx_res_due){r->release, r->ptr};
    }
    free(old);
}

// Runs the releases queued by collections. A release that leads to
// another collection leaves its releases to this loop.
VX_ANY_FN
VX_FN void vx_res_run(void) {
    if (vx_res_running) return;
    vx_res_running = true;
    while (vx_res_queue_len > 0) {
        vx_res_due d = vx_res_queue[--vx_res_queue_len];
        d.release(d.ptr);
    }
    vx_res_running = false;
}


// Returns the layout of the first element of [esz] bytes of the array [p].
VX_FN uint64_t vx_mask_of(const void *p, size_t esz) {
    vx_page *pg = vx_page_of((uintptr_t)p);
    if (pg) {
        if (pg->atomic) return 0;
        if (esz > 512 || esz < 8 || esz % 8 != 0 || pg->period == 1) return ~(uint64_t)0;
        uint64_t mask = 0;
        for (size_t i = 0; i < esz / 8; i++) mask |= ((pg->mask >> (i % pg->period)) & 1) << i;
        return mask;
    }
    const vx_large *l = (const vx_large *)p - 1;
    if (l->atomic) return 0;
    if (esz > 512 || esz < 8 || esz % 8 != 0) return ~(uint64_t)0;
    uint64_t mask = 0;
    for (size_t i = 0; i < esz / 8; i++) mask |= (uint64_t)vx_large_word(l, i) << i;
    return mask;
}

// Returns a copy of the array [p] of elements of [esz] bytes resized to
// [n] bytes. The old array is left for the collector, since other code may
// still be reading it.
VX_FN void *vx_realloc(void *p, size_t n, size_t esz) {
    vx_page *pg = vx_page_of((uintptr_t)p);
    size_t old = pg ? pg->size : ((vx_large *)p - 1)->size;
    char *q = vx_alloc_t(n, vx_mask_of(p, esz), esz);
    memcpy(q, p, old < n ? old : n); // gc: atomic: the copy is new
    return q;
}

// Runs a major collection for vex:runtime. The stack below is cleared
// first, so the collector's frames start out free of pointers left by
// calls that have returned.
__attribute__((noinline))
VX_FN void vx_rt_collect(void) {
    vx_clear_stack();
    vx_collect_full();
}

// An idle collection runs once the bytes allocated since the last
// collection reach this share of the bytes that start the next one.
#define VX_IDLE_SHARE 0.5
// The pause an idle collection predicts is its average rate times the
// heap, times this margin, plus [VX_IDLE_SLACK] nanoseconds.
#define VX_IDLE_MARGIN 1.5
#define VX_IDLE_SLACK 100000
// The nanoseconds per heap byte assumed before a collection of the kind
// has been measured.
#define VX_IDLE_RATE 1.0

// Collects garbage when the heap is at least [VX_IDLE_SHARE] of the way
// to its next collection and the collection is predicted to end before
// [deadline] on [vx_time_ns]'s clock. Returns whether it collected. A
// collection sets the next one's trigger from the heap it leaves, and an
// idle one restarts the stress countdown too, so collecting while idle
// puts off the collection an allocation would start.
__attribute__((noinline))
VX_FN bool vx_collect_idle(int64_t deadline) {
    if (vx_gc_held || !vx_stack_base) return false;
    // A base past the heap or the trigger, as a report can leave, counts
    // as nothing new or nothing left rather than wrapping around.
    size_t base = vx_h.gc_base;
    size_t young = vx_heap_bytes > base ? vx_heap_bytes - base : 0;
    size_t budget = vx_gc_next > base ? vx_gc_next - base : 0;
    if ((double)young < (double)budget * VX_IDLE_SHARE) return false;
    int64_t left = deadline - vx_time_ns();
    if (left <= 0) return false;
    double rate = vx_h.pause_rate[vx_major_due(vx_gc_count + 1)];
    double predicted = (rate > 0 ? rate : VX_IDLE_RATE) * (double)vx_heap_bytes * VX_IDLE_MARGIN + VX_IDLE_SLACK;
    if (predicted > (double)left) return false;
    size_t count = vx_gc_count;
    vx_collect();
    if (vx_gc_count == count) return false;
    vx_h.gc_idle++;
    // Under VEX_GC_STRESS the countdown is the trigger.
    vx_gc_countdown = vx_gc_stress;
    return true;
}

// Returns the bytes allocated by the running thread since it started.
VX_FN size_t vx_allocated_bytes(void) { return vx_h.gc_total + vx_heap_bytes - vx_h.gc_base; }

// Returns counter [which] of the running thread's heap for vex:runtime:
// objects and bytes allocated, collections, major collections, live bytes
// after the last collection, bytes held from the system, idle and
// triggered collections, the last, longest and 99th percentile pauses,
// the longest minor and major pauses, the last and longest time of each
// [VX_PHASES] phase, and the bytes scanned in all and by one collection
// at most. Reading the first one marks the start of a snapshot.
VX_FN int64_t vx_rt_stat(int64_t which) {
    switch (which) {
    case 0:
        vx_h.stats_mark_allocs = vx_h.allocs;
        vx_h.stats_mark_bytes = vx_allocated_bytes();
        return (int64_t)(vx_h.allocs - vx_h.stats_allocs);
    case 1: return (int64_t)(vx_allocated_bytes() - vx_h.stats_bytes);
    case 2: return (int64_t)vx_gc_count;
    case 3: return (int64_t)vx_h.gc_majors;
    case 4: return (int64_t)vx_h.gc_base;
    case 5: return (int64_t)vx_h.committed;
    case 6: return (int64_t)vx_h.gc_idle;
    case 7: return (int64_t)vx_h.gc_triggered;
    case 8: return vx_h.pause_last;
    case 9: return vx_h.pause_max;
    case 10: return vx_pause_p99();
    case 11: return vx_h.pause_kind_max[0];
    case 12: return vx_h.pause_kind_max[1];
    case 13: case 14: case 15: case 16: return vx_h.phase_last[which - 13];
    case 17: case 18: case 19: case 20: return vx_h.phase_max[which - 17];
    case 21: return (int64_t)vx_h.gc_scanned;
    default: return (int64_t)vx_h.scan_max;
    }
}

// Leaves the objects allocated since the snapshot was read, the snapshot
// itself, out of later snapshots' allocation counts.
VX_FN void vx_rt_stats_end(void) {
    vx_h.stats_allocs += vx_h.allocs - vx_h.stats_mark_allocs;
    vx_h.stats_bytes += vx_allocated_bytes() - vx_h.stats_mark_bytes;
}

VX_FN void vx_gc_report(void) {
    vx_gc_total += vx_heap_bytes - vx_h.gc_base;
    vx_h.gc_base = vx_heap_bytes;
    if (vx_heap_bytes > vx_gc_peak) vx_gc_peak = vx_heap_bytes;
    fprintf(stderr, "gc: %zu collections, %zu KB allocated, %zu KB peak heap, %zu KB live, %zu KB from the system, %zu KB at most, %zu KB given back, %zu major, %zu KB scanned\n",
        vx_gc_count, vx_gc_total / 1024, vx_gc_peak / 1024, vx_heap_bytes / 1024,
        vx_h.committed / 1024, vx_h.committed_peak / 1024, vx_h.released_total / 1024,
        vx_h.gc_majors, vx_h.gc_scanned / 1024);
}

// Starts the collector of the running thread; [base] is the top of the
// stack to scan.
VX_FN void vx_gc_thread_init(void *base) {
#ifdef _WIN32
    // A frame address on Windows can point into the middle of the frame's
    // locals, so the scan starts at the top of the thread's stack.
    ULONG_PTR lo, hi;
    GetCurrentThreadStackLimits(&lo, &hi);
    base = (void *)hi;
#endif
    vx_stack_base = base;
    vx_main_task.top = base;
    vx_main_task.turn_id = vx_turn_id_next();
    vx_cur = &vx_main_task;
    vx_task_publish(vx_cur);
    vx_gc_countdown = vx_gc_stress;
    vx_h.pre_slow = vx_gc_verify;
}

// Set once the collector reports its statistics at exit.
VX_DATA bool vx_gc_reporting;

// Starts the collector; [base] is the top of the stack to scan.
VX_FN void vx_gc_init(void *base) {
    for (int c = 0, i = 0; i <= VX_SMALL_MAX / 16; i++) {
        while (vx_class_size[c] < (uint32_t)i * 16) c++;
        vx_class_of[i] = (uint8_t)c;
    }
    const char *stress = getenv("VEX_GC_STRESS");
    if (stress) vx_gc_stress = (size_t)strtoull(stress, NULL, 10);
    const char *verify = getenv("VEX_GC_VERIFY");
    vx_gc_verify = verify && *verify && strcmp(verify, "0") != 0;
    vx_gc_thread_init(base);
#ifdef VX_FREESTANDING
    vx_mcu_on_full = vx_collect_full;
#endif
    const char *copy = getenv("VEX_ISOLATE_COPY");
    vx_move_off = copy && *copy && strcmp(copy, "0") != 0;
    const char *stats = getenv("VEX_GC_STATS");
    // Once, though a library's vex_start may run again after vex_stop.
    if (!vx_gc_reporting && stats && *stats && strcmp(stats, "0") != 0) {
        atexit(vx_gc_report);
        vx_gc_reporting = true;
    }
}

// --- Printing ---

// The structs being printed, so one that refers back to itself prints as
// Name(...) instead of recursing forever. An open-addressing set: entries
// are added and removed in stack order while printing nests.
VX_DATA VX_TLS const void **vx_repr_set;
VX_DATA VX_TLS size_t vx_repr_cap, vx_repr_count;

VX_FN bool vx_repr_enter(const void *p) {
    if ((vx_repr_count + 1) * 2 > vx_repr_cap) {
        const void **old = vx_repr_set;
        size_t old_cap = vx_repr_cap;
        vx_repr_cap = old_cap ? old_cap * 2 : 64;
        vx_repr_set = calloc(vx_repr_cap, sizeof(void *));
        if (!vx_repr_set) vx_out_of_memory();
        for (size_t i = 0; i < old_cap; i++) {
            if (!old[i]) continue;
            size_t j = vx_page_hash((uintptr_t)old[i], vx_repr_cap);
            while (vx_repr_set[j]) j = (j + 1) & (vx_repr_cap - 1);
            vx_repr_set[j] = old[i];
        }
        free(old);
    }
    size_t i = vx_page_hash((uintptr_t)p, vx_repr_cap);
    for (; vx_repr_set[i]; i = (i + 1) & (vx_repr_cap - 1)) {
        if (vx_repr_set[i] == p) return true;
    }
    vx_repr_set[i] = p;
    vx_repr_count++;
    return false;
}

VX_FN void vx_repr_leave(const void *p) {
    size_t mask = vx_repr_cap - 1, i = vx_page_hash((uintptr_t)p, vx_repr_cap);
    while (vx_repr_set[i] != p) i = (i + 1) & mask;
    // Backward-shift deletion keeps every probe chain unbroken.
    for (size_t j = i;;) {
        vx_repr_set[i] = NULL;
        for (;;) {
            j = (j + 1) & mask;
            if (!vx_repr_set[j]) {
                vx_repr_count--;
                return;
            }
            size_t k = vx_page_hash((uintptr_t)vx_repr_set[j], vx_repr_cap);
            if (i <= j ? (i < k && k <= j) : (i < k || k <= j)) continue;
            break;
        }
        vx_repr_set[i] = vx_repr_set[j];
        i = j;
    }
}

// --- Startup ---

#if defined(VX_FREESTANDING)
// A task's stack comes from the heap's arena.
#define VX_TASK_STACK ((size_t)4 << 10)
#define VX_TASK_STACK_TEXT "4 KB"
#elif defined(_WIN32)
// Windows commits the whole of a task's stack up front, so it stays small.
#define VX_TASK_STACK ((size_t)1 << 20)
#define VX_TASK_STACK_TEXT "1 MB"
#else
// A page of a task's stack takes memory only once it is used.
#define VX_TASK_STACK ((size_t)4 << 20)
#define VX_TASK_STACK_TEXT "4 MB"
#endif

static const char vx_overflow_msg[] = "error: stack overflow: too many nested function calls, "
                                      "probably a function that calls itself without stopping\n";
static const char vx_task_overflow_msg[] = "error: stack overflow: too many nested function calls for a task's "
                                           VX_TASK_STACK_TEXT " stack, probably a function that calls itself without stopping\n";
// Printing a struct shows the structs it holds by calling itself, so a
// long chain of them, such as a linked list, can run out of stack.
static const char vx_overflow_print_msg[] = "error: stack overflow while printing a value nested too deeply, "
                                            "such as a long linked list; print its parts in a loop instead\n";

// Returns the message for running out of stack, naming the task's stack
// when [in_task] is set, and stores its length in [len].
VX_FN const char *vx_overflow_text(bool in_task, size_t *len) {
    if (vx_repr_count > 0) {
        *len = sizeof(vx_overflow_print_msg) - 1;
        return vx_overflow_print_msg;
    }
    if (in_task) {
        *len = sizeof(vx_task_overflow_msg) - 1;
        return vx_task_overflow_msg;
    }
    *len = sizeof(vx_overflow_msg) - 1;
    return vx_overflow_msg;
}

// Writes the message for running out of stack to standard error, naming
// the task's stack when [in_task] is set.
VX_FN void vx_overflow_report(bool in_task) {
    fflush(stdout);
    size_t len;
    const char *msg = vx_overflow_text(in_task, &len);
#ifdef _WIN32
    DWORD n;
    WriteFile(GetStdHandle(STD_ERROR_HANDLE), msg, (DWORD)len, &n, NULL);
#else
    ssize_t n = write(STDERR_FILENO, msg, len);
    (void)n;
#endif
}

#ifdef _WIN32
// The bottom of a task's stack on Windows: room for vx_on_fault, which
// runs on the stack that overflowed, then a guard page. Pages are 4 KB on
// every CPU Windows runs on.
#define VX_STACK_GUARD ((size_t)36 << 10)
#define VX_GUARD_PAGE ((size_t)4 << 10)

VX_FN char *vx_stack_new(size_t size);

// The size of a stack the fatal error hooks run on after a stack overflow,
// laid out like a task's.
#define VX_HOOK_STACK ((size_t)256 << 10)

// The hook stack in use on this thread, or NULL.
VX_DATA VX_TLS char *vx_hook_stack;

// Calls the hooks left, then ends the program with the first fatal error.
__attribute__((noreturn))
VX_FN void vx_fatal_resume(void) {
    vx_fatal_call_hooks();
    vx_fatal_finish();
}

// Makes the exception handler whose context is [c] continue in
// [vx_fatal_resume] at the top of a new hook stack, which becomes the
// thread's stack, rather than run the hooks in the little room left on the
// stack that overflowed, where one that overflows again could only crash.
// A hook that overflows its own stack comes back here and the ones left
// get a fresh one; the old one stays, since the handler runs on it.
// Returns false when the stack can't be made or the CPU isn't known.
VX_FN bool vx_fatal_redirect(CONTEXT *c) {
#if defined(__x86_64__)
    char *p = vx_stack_new(VX_HOOK_STACK);
    if (!p) return false;
    vx_hook_stack = p;
    // The stack bounds a switch to a task sets too: its base, its limit
    // and where its memory starts.
    NT_TIB *tib = (NT_TIB *)NtCurrentTeb();
    tib->StackBase = p + VX_HOOK_STACK;
    tib->StackLimit = p + VX_STACK_GUARD;
    *(void **)((char *)tib + 0x1478) = p;
    // As after a call, which pushed the return address.
    c->Rip = (DWORD64)(uintptr_t)vx_fatal_resume;
    c->Rsp = (DWORD64)((((uintptr_t)p + VX_HOOK_STACK) & ~(uintptr_t)15) - 8);
    c->Rbp = 0;
    return true;
#else
    (void)c;
    return false;
#endif
}

// Turns running out of stack into a readable error: it means the program
// ran out of stack, almost always through endless recursion. Windows
// reports it for tasks too, since a switch to a task gives the thread its
// stack bounds; touching a task's or a hook stack's guard page is caught
// as well. An overflow while the hooks run ends that hook, and the ones
// left run on a fresh hook stack.
VX_FN LONG WINAPI vx_on_fault(EXCEPTION_POINTERS *e) {
    DWORD code = e->ExceptionRecord->ExceptionCode;
    uintptr_t addr = (uintptr_t)e->ExceptionRecord->ExceptionInformation[1];
    uintptr_t guard = vx_cur && vx_cur->stack ? (uintptr_t)vx_cur->stack + VX_STACK_GUARD - VX_GUARD_PAGE : 0;
    uintptr_t hook = vx_hook_stack ? (uintptr_t)vx_hook_stack + VX_STACK_GUARD - VX_GUARD_PAGE : 0;
    bool task_guard = code == STATUS_GUARD_PAGE_VIOLATION && guard && addr >= guard && addr < guard + VX_GUARD_PAGE;
    bool hook_guard = code == STATUS_GUARD_PAGE_VIOLATION && hook && addr >= hook && addr < hook + VX_GUARD_PAGE;
    if (code != EXCEPTION_STACK_OVERFLOW && !task_guard && !hook_guard) return EXCEPTION_CONTINUE_SEARCH;
    if (vx_fatal_mine && vx_fatal_hooks_len > 0 && vx_fatal_redirect(e->ContextRecord)) return EXCEPTION_CONTINUE_EXECUTION;
    bool in_task = vx_cur && vx_cur->stack && !vx_tstack_cur;
    if (vx_fatal_hooked()) {
        vx_fatal_signal_record(NULL, in_task ? 2 : 1, 0, 0);
        if (vx_fatal_hooks_len > 0 && vx_fatal_redirect(e->ContextRecord)) return EXCEPTION_CONTINUE_EXECUTION;
        vx_fatal_call_hooks();
    }
    vx_overflow_report(in_task);
    _exit(1);
}

// How many crashes have started being reported, and the message of one.
VX_DATA volatile LONG vx_crash_entered;
VX_DATA char vx_crash_text[160];

// Reports a crash that nothing handled, such as an access violation in C
// code, on standard error before the program ends with the exception's
// code. Without it Windows ends the program silently, and what it printed
// last is lost in the buffer of standard output.
VX_FN LONG WINAPI vx_on_crash(EXCEPTION_POINTERS *e) {
    DWORD code = e->ExceptionRecord->ExceptionCode;
    // A crash while flushing skips the flush the second time round.
    if (InterlockedIncrement(&vx_crash_entered) == 1) _fflush_nolock(stdout);
    const char *what = code == EXCEPTION_ACCESS_VIOLATION ? " (access violation)"
        : code == EXCEPTION_ILLEGAL_INSTRUCTION ? " (illegal instruction)"
        : code == EXCEPTION_INT_DIVIDE_BY_ZERO ? " (integer division by zero)"
        : code == EXCEPTION_IN_PAGE_ERROR ? " (in-page error)"
        : code == EXCEPTION_BREAKPOINT ? " (breakpoint or trap)"
        : "";
    char msg[160];
    int len = snprintf(msg, sizeof msg, "error: the program crashed with exception 0x%08lX%s at address %p\n",
                       (unsigned long)code, what, e->ExceptionRecord->ExceptionAddress);
    if (len > 0 && vx_fatal_hooked()) {
        snprintf(vx_crash_text, sizeof vx_crash_text, "%.*s", len - 8, msg + 7);
        vx_fatal_signal(vx_crash_text, 0, 0, (unsigned long)code);
    }
    DWORD n;
    if (len > 0) WriteFile(GetStdHandle(STD_ERROR_HANDLE), msg, (DWORD)len, &n, NULL);
    TerminateProcess(GetCurrentProcess(), code);
    return EXCEPTION_EXECUTE_HANDLER;
}

// Keeps room at the end of the running thread's stack for vx_on_fault.
VX_FN void vx_stack_reserve(void) {
    ULONG size = 32 << 10;
    SetThreadStackGuarantee(&size);
}

VX_FN void vx_catch_stack_overflow(void) {
    vx_stack_reserve();
    // Under the address sanitizer the handler goes after the sanitizer's,
    // which commits shadow memory when a read of it faults. Ahead of it,
    // this instrumented handler faulted on the same uncommitted shadow, in
    // a thread whose stack no checked code had touched, again and again
    // until the stack ran out and the program died silently.
    ULONG first = 1;
#if defined(__SANITIZE_ADDRESS__)
    first = 0;
#elif defined(__has_feature)
#if __has_feature(address_sanitizer)
    first = 0;
#endif
#endif
    AddVectoredExceptionHandler(first, vx_on_fault);
    SetUnhandledExceptionFilter(vx_on_crash);
}
#elif defined(VX_FREESTANDING)
// The bottom of a task's stack holds [VX_CANARY], checked at each switch,
// since nothing guards the memory below it.
#define VX_STACK_GUARD ((size_t)16)
#define VX_CANARY 0x56584b43u

VX_DATA size_t vx_stack_limit;

VX_FN void *vx_signal_stack(stack_t *old) {
    (void)old;
    return NULL;
}

// Runs when the hook at the start of each function finds the stack
// pointer below the running stack's limit.
VX_FN void vx_mcu_overflow(void) {
    vx_overflow_report(vx_cur && vx_cur->stack);
    _exit(1);
}

VX_FN void vx_catch_stack_overflow(void) { vx_mcu_on_overflow = vx_mcu_overflow; }
#else
// The guard page below a task's stack.
#define VX_STACK_GUARD ((size_t)getpagesize())

VX_DATA VX_TLS size_t vx_stack_limit;

// The message of a fault that ends the program.
VX_DATA char vx_fault_text[96];

// The size of the stack the fatal error hooks run on after a fault, whose
// lowest page is a guard.
#define VX_HOOK_STACK ((size_t)256 << 10)

// The stack the fatal error hooks run on after a fault, made on first use.
VX_DATA VX_TLS char *vx_hook_stack;

// Calls the hooks left, then ends the program with the first fatal error.
__attribute__((noreturn))
VX_FN void vx_fatal_resume(void) {
    vx_fatal_call_hooks();
    vx_fatal_finish();
}

// Makes the signal handler whose context is [ctx] return into
// [vx_fatal_resume] at the top of the hook stack, rather than run the
// hooks on the small, unguarded signal stack, where one that overflows
// could only crash. Leaving the handler also lets a second fault, such as
// an overflow of a hook, come back to it on the signal stack. Returns
// false when the hook stack can't be made, on a CPU it doesn't know, and
// under the address sanitizer, which would take the stack it doesn't know
// for a bug.
VX_FN bool vx_fatal_redirect(void *ctx) {
#if defined(__SANITIZE_ADDRESS__)
    (void)ctx;
    return false;
#elif defined(__has_feature)
#if __has_feature(address_sanitizer)
    (void)ctx;
    return false;
#endif
#endif
    if (!vx_hook_stack) {
        char *p = mmap(NULL, VX_HOOK_STACK, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
        if (p == MAP_FAILED) return false;
        mprotect(p, (size_t)getpagesize(), PROT_NONE);
        vx_hook_stack = p;
    }
    uintptr_t top = ((uintptr_t)vx_hook_stack + VX_HOOK_STACK) & ~(uintptr_t)15;
    uintptr_t fn = (uintptr_t)vx_fatal_resume;
    ucontext_t *uc = ctx;
#if defined(__APPLE__) && defined(__aarch64__)
    __darwin_arm_thread_state64_set_pc_fptr(uc->uc_mcontext->__ss, (void *)fn);
    __darwin_arm_thread_state64_set_lr_fptr(uc->uc_mcontext->__ss, NULL);
    __darwin_arm_thread_state64_set_sp(uc->uc_mcontext->__ss, top);
    __darwin_arm_thread_state64_set_fp(uc->uc_mcontext->__ss, 0);
#elif defined(__APPLE__) && defined(__x86_64__)
    // As after a call, which pushed the return address.
    uc->uc_mcontext->__ss.__rip = fn;
    uc->uc_mcontext->__ss.__rsp = top - 8;
    uc->uc_mcontext->__ss.__rbp = 0;
#elif defined(__linux__) && defined(__aarch64__)
    uc->uc_mcontext.pc = fn;
    uc->uc_mcontext.sp = top;
    uc->uc_mcontext.regs[29] = 0;
    uc->uc_mcontext.regs[30] = 0;
#elif defined(__linux__) && defined(__x86_64__)
    uc->uc_mcontext.gregs[REG_RIP] = (greg_t)fn;
    uc->uc_mcontext.gregs[REG_RSP] = (greg_t)(top - 8);
    uc->uc_mcontext.gregs[REG_RBP] = 0;
#elif defined(__linux__) && defined(__arm__)
    // The low bit of a Thumb function's address selects Thumb state.
    uc->uc_mcontext.arm_pc = fn & ~(uintptr_t)1;
    if (fn & 1) uc->uc_mcontext.arm_cpsr |= 0x20;
    else uc->uc_mcontext.arm_cpsr &= ~(unsigned long)0x20;
    uc->uc_mcontext.arm_sp = top;
    uc->uc_mcontext.arm_lr = 0;
    uc->uc_mcontext.arm_fp = 0;
#else
    (void)top;
    (void)fn;
    (void)uc;
    return false;
#endif
    return true;
}

// Turns a crash just below the stack into a readable error: it means the
// program ran out of stack, almost always through endless recursion.
// A fault while the hooks run, as when one overflows the hook stack, ends
// that hook, and the ones left run on a fresh hook stack.
VX_FN void vx_on_fault(int sig, siginfo_t *info, void *ctx) {
    if (vx_fatal_mine && vx_fatal_hooks_len > 0 && vx_fatal_redirect(ctx)) return;
    uintptr_t addr = (uintptr_t)info->si_addr, base = (uintptr_t)vx_stack_base;
    bool task_guard = vx_cur && vx_cur->stack && addr >= (uintptr_t)vx_cur->stack && addr < (uintptr_t)vx_cur->stack + VX_STACK_GUARD;
    if (task_guard || ((!vx_cur || vx_cur == &vx_main_task || vx_tstack_cur) && addr < base && base - addr <= vx_stack_limit + ((size_t)1 << 20))) {
        if (vx_fatal_hooked()) {
            vx_fatal_signal_record(NULL, task_guard ? 2 : 1, 0, 0);
            if (vx_fatal_hooks_len > 0 && vx_fatal_redirect(ctx)) return;
            vx_fatal_call_hooks();
        }
        vx_overflow_report(task_guard);
        _exit(1);
    }
    // Anything else is a real crash: it is reported, with what the program
    // printed before it, then happens as usual.
    fflush(stdout);
    char msg[96];
    int len = snprintf(msg, sizeof msg, "error: the program crashed with signal %d (%s)\n",
                       sig, sig == SIGSEGV ? "segmentation fault" : "bus error");
    if (len > 0 && vx_fatal_hooked()) {
        snprintf(vx_fault_text, sizeof vx_fault_text, "%.*s", len - 8, msg + 7);
        vx_fatal_signal_record(vx_fault_text, 0, sig, 0);
        if (vx_fatal_hooks_len > 0 && vx_fatal_redirect(ctx)) return;
        vx_fatal_call_hooks();
    }
    if (len > 0) {
        ssize_t n = write(STDERR_FILENO, msg, (size_t)len);
        (void)n;
    }
    // Raised again rather than left to the faulting instruction, which a
    // signal sent by raise or kill doesn't have; it is blocked until this
    // handler returns, then ends the program.
    signal(sig, SIG_DFL);
    raise(sig);
}

// Gives the running thread a stack for the fault handler, since the
// faulting stack has no room left. Returns it, for freeing when the thread
// ends, and stores the one it replaces in [old].
VX_FN void *vx_signal_stack(stack_t *old) {
    size_t n = 64 * 1024;
    void *p = malloc(n);
    stack_t ss = {.ss_sp = p, .ss_size = n};
    if (!p || sigaltstack(&ss, old) != 0) {
        free(p);
        return NULL;
    }
    return p;
}

VX_FN void vx_catch_stack_overflow(void) {
    struct rlimit rl;
    vx_stack_limit = getrlimit(RLIMIT_STACK, &rl) == 0 && rl.rlim_cur != RLIM_INFINITY
        ? (size_t)rl.rlim_cur : (size_t)1 << 30;
    if (!vx_signal_stack(NULL)) return;
    struct sigaction sa;
    memset(&sa, 0, sizeof(sa)); // gc: atomic: stack
    sa.sa_sigaction = vx_on_fault;
    // SA_NODEFER lets a crash inside the fatal error hook reach the
    // handler again, which ends the program with the first crash.
    sa.sa_flags = SA_SIGINFO | SA_ONSTACK | SA_NODEFER;
    sigemptyset(&sa.sa_mask);
    sigaction(SIGSEGV, &sa, NULL);
    sigaction(SIGBUS, &sa, NULL);
}

// --- Stack dumps on SIGQUIT ---

// The threads of a program's isolates, so SIGQUIT can ask each to print
// its tasks; a slot is free when its flag is 0.
#define VX_QUIT_THREADS 256
VX_DATA pthread_t vx_quit_threads[VX_QUIT_THREADS];
VX_DATA int vx_quit_used[VX_QUIT_THREADS];
// The slot of this thread, plus one, or 0 when it has none.
VX_DATA VX_TLS int vx_quit_slot;
// Set while one thread prints the dump; another that gets the signal
// then prints only its own part.
VX_DATA int vx_quit_dumping;
// The slot, plus one, of the thread that last printed its part, so an
// answer that comes late isn't taken for the next thread's.
VX_DATA int vx_quit_done;
// Whether the program dumps on SIGQUIT, which only programs do: a host
// app may use the signal itself, as Android does.
VX_DATA bool vx_quit_on;

// Records the running thread for stack dumps.
VX_FN void vx_quit_register(void) {
    if (!vx_quit_on) return;
    for (int i = 0; i < VX_QUIT_THREADS; i++) {
        int free_ = 0;
        if (__atomic_compare_exchange_n(&vx_quit_used[i], &free_, 2, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) {
            vx_quit_threads[i] = pthread_self();
            __atomic_store_n(&vx_quit_used[i], 1, __ATOMIC_RELEASE);
            vx_quit_slot = i + 1;
            return;
        }
    }
}

// Forgets the running thread, which is ending.
VX_FN void vx_quit_unregister(void) {
    if (vx_quit_slot) __atomic_store_n(&vx_quit_used[vx_quit_slot - 1], 0, __ATOMIC_RELEASE);
    vx_quit_slot = 0;
}

// Writes [len] bytes of [s] to standard error, from a signal handler.
VX_FN void vx_quit_write(const char *s, int len) {
    while (len > 0) {
        ssize_t n = write(STDERR_FILENO, s, (size_t)len);
        if (n <= 0) return;
        s += n;
        len -= (int)n;
    }
}

// Copies [len] bytes at [from] to [to] through the pipe [probe], and
// returns false when they can't be read: the kernel reports a bad address
// where reading it here would crash.
VX_FN bool vx_quit_read(const int probe[2], void *to, const void *from, size_t len) {
    ssize_t n = write(probe[1], from, len);
    return n > 0 && read(probe[0], to, (size_t)n) == n && (size_t)n == len;
}

// Copies the string [s] into the [size] bytes of [to], cut to fit, or "?"
// when it can't be read.
VX_FN void vx_quit_string(const int probe[2], char *to, size_t size, const char *s) {
    size_t i = 0;
    while (i + 1 < size && s && vx_quit_read(probe, to + i, s + i, 1)) {
        if (!to[i]) return;
        i++;
    }
    if (i == 0) to[i++] = '?';
    to[i] = '\0';
}

// Prints the calls from the frame [f] out, innermost first. A damaged chain
// of frames ends the list instead of crashing the dump.
VX_FN void vx_quit_frames(vx_frame *f) {
    char buf[512], name[256], file[200];
    int probe[2];
    if (!f || pipe(probe) != 0) return;
    for (int depth = 0; f && depth < 200; depth++) {
        vx_frame frame;
        if (!vx_quit_read(probe, &frame, f, sizeof frame)) {
            vx_quit_write("      at ?\n", 11);
            f = NULL;
            break;
        }
        int line = frame.line;
        const char *path = NULL;
        if (vx_files && !vx_quit_read(probe, &path, vx_files + (line >> 20), sizeof path)) path = NULL;
        vx_quit_string(probe, name, sizeof name, frame.name);
        vx_quit_string(probe, file, sizeof file, path);
        // The innermost call's line is set only once it calls another.
        int len = (line & 0xFFFFF)
            ? snprintf(buf, sizeof buf, "      at %s (%s:%d)\n", name, file, line & 0xFFFFF)
            : snprintf(buf, sizeof buf, "      at %s (%s)\n", name, file);
        if (len > 0) vx_quit_write(buf, len < (int)sizeof buf ? len : (int)sizeof buf - 1);
        f = frame.prev;
    }
    if (f) vx_quit_write("      ... and more calls\n", 26);
    close(probe[0]);
    close(probe[1]);
}

// Prints the tasks of the running thread: the one running, with the calls
// it is in, then every other with where it stopped and why. Only the
// dying program calls it: it reads the task list without a lock, and a
// thread that is ending may free what it reads.
VX_FN void vx_quit_dump_self(void) {
    char buf[512];
    int len = snprintf(buf, sizeof buf, "thread %d%s:\n", vx_quit_slot, vx_quit_slot == 1 ? " (main isolate)" : "");
    vx_quit_write(buf, len);
    vx_task *cur = vx_cur;
    len = snprintf(buf, sizeof buf, "  task %llu, running:\n", cur ? (unsigned long long)cur->id : 0ULL);
    vx_quit_write(buf, len);
    vx_quit_frames(vx_top);
    for (size_t i = 0; i <= vx_tasks_len; i++) {
        vx_task *t = i < vx_tasks_len ? vx_tasks[i] : &vx_main_task;
        if (!t || t == cur || (i == vx_tasks_len && (t->slot || !t->frames))) continue;
        const char *state = t->done ? "done" : t->waiting ? "waiting for a future" : t->parked ? "waiting on a stream" : "ready";
        len = snprintf(buf, sizeof buf, "  task %llu, %s%s", (unsigned long long)t->id, state, t->cancelled ? ", cancelled" : "");
        vx_quit_write(buf, len);
        if (t->origin) {
            len = snprintf(buf, sizeof buf, ", started by %s (%s:%d)", t->origin, vx_files ? vx_files[t->origin_line >> 20] : "?", t->origin_line & 0xFFFFF);
            vx_quit_write(buf, len);
        }
        vx_quit_write(":\n", 2);
        vx_quit_frames(t->frames);
    }
}

// Prints the stack of every task of every isolate to standard error and
// ends the program with status 2, as a test harness asks before killing
// a program that ran too long. The thread that gets the signal first asks
// each other isolate's thread to print its part, one at a time.
VX_FN void vx_on_quit(int sig) {
    (void)sig;
    if (__atomic_exchange_n(&vx_quit_dumping, 1, __ATOMIC_ACQ_REL)) {
        vx_quit_dump_self();
        __atomic_store_n(&vx_quit_done, vx_quit_slot, __ATOMIC_RELEASE);
        return;
    }
    static const char head[] = "\nSIGQUIT: the stacks of every task\n\n";
    vx_quit_write(head, (int)sizeof head - 1);
    vx_quit_dump_self();
    pthread_t me = pthread_self();
    for (int i = 0; i < VX_QUIT_THREADS; i++) {
        if (__atomic_load_n(&vx_quit_used[i], __ATOMIC_ACQUIRE) != 1 || pthread_equal(vx_quit_threads[i], me)) continue;
        __atomic_store_n(&vx_quit_done, 0, __ATOMIC_RELEASE);
        if (pthread_kill(vx_quit_threads[i], SIGQUIT) != 0) continue;
        // A thread blocked for long, such as in a C call that masks
        // signals, is left out after a second.
        for (int waited = 0; waited < 1000 && __atomic_load_n(&vx_quit_done, __ATOMIC_ACQUIRE) != i + 1; waited++) {
            struct timespec ms = {0, 1000000};
            nanosleep(&ms, NULL);
        }
        if (__atomic_load_n(&vx_quit_done, __ATOMIC_ACQUIRE) != i + 1) {
            char buf[64];
            int len = snprintf(buf, sizeof buf, "thread %d: didn't answer\n", i + 1);
            vx_quit_write(buf, len);
        }
    }
    _exit(2);
}

// Makes SIGQUIT print every task's stack and end the program, for a
// program, which owns its signals.
VX_FN void vx_catch_quit(void) {
    vx_quit_on = true;
    vx_quit_register();
    struct sigaction sa;
    memset(&sa, 0, sizeof(sa)); // gc: atomic: stack
    sa.sa_handler = vx_on_quit;
    sa.sa_flags = SA_ONSTACK | SA_RESTART;
    sigemptyset(&sa.sa_mask);
    sigaction(SIGQUIT, &sa, NULL);
}
#endif

// Prepares the runtime; [base] is the top of the stack.
VX_FN void vx_inbox_init(void);
#ifdef _WIN32
VX_FN void vx_windows_init(void);
#endif

// Set once the runtime is prepared, by main or by a library's vex_start.
VX_DATA volatile bool vx_started;

VX_FN void vx_out_init(void);

VX_FN void vx_init(void *base) {
#ifdef _WIN32
    vx_windows_init();
#endif
    vx_out_init();
    vx_gc_init(base);
    vx_catch_stack_overflow();
    vx_inbox_init();
    vx_started = true;
}

// --- Strings ---

// Returns a NUL-terminated copy of [s] for C code.
VX_FN const char *vx_cstr(vx_str s) {
    char *buf = vx_alloc_text((int64_t)s.len + 1);
    if (s.len > 0) memcpy(buf, s.ptr, (size_t)s.len); // gc: atomic: text
    buf[s.len] = 0;
    return buf;
}

// The symbol name of C function [name], for calling it under another name
// in Vex code.
#define VX_STR_(x) #x
#define VX_STR(x) VX_STR_(x)
#define VX_SYM(name) VX_STR(__USER_LABEL_PREFIX__) name

// Returns a string that owns a copy of [n] bytes at [p].
VX_FN vx_str vx_str_new(const char *p, int64_t n) {
    char *buf = vx_alloc_text((int64_t)n + 1);
    memcpy(buf, p, (size_t)n); // gc: atomic: text
    buf[n] = 0;
    return (vx_str){buf, n};
}

// Returns a Vex string holding a copy of the C string [p]; NULL gives "".
VX_FN vx_str vx_str_from_c(const char *p) {
    return p ? vx_str_new(p, (int64_t)strlen(p)) : VX_LIT("");
}

// --- C memory ---

// Returns a Vex string reading the C string [p] where it is, without a
// copy; NULL gives "". C must keep the bytes unchanged while it is used.
VX_FN vx_str vx_str_borrow(const char *p) {
    return p ? (vx_str){p, (int64_t)strlen(p)} : VX_LIT("");
}

// Returns [s] NUL-terminated for a call into C: its own bytes when a NUL
// follows them inside the same object, as it does for literals and most
// strings the runtime makes, and otherwise a copy. The collector never
// moves objects, and the pointer on the stack keeps the string alive.
VX_FN inline const char *vx_cstr_borrow(vx_str s) {
    if (__builtin_constant_p(s.ptr[s.len]) && s.ptr[s.len] == 0) return s.ptr;
    uintptr_t p = (uintptr_t)s.ptr, end = p + (uintptr_t)s.len;
    if (s.len > 0 && p >= vx_h.lo && p < vx_h.hi) {
        vx_page *pg = vx_page_of(p);
        uintptr_t limit = 0;
        if (pg && pg->size) {
            size_t j = (size_t)(((uint64_t)(p - (uintptr_t)pg->start) * pg->recip) >> 32);
            if (j < pg->count) limit = (uintptr_t)pg->start + (j + 1) * pg->size;
        } else if (!pg) {
            vx_large *l = vx_large_of(p);
            if (l) limit = (uintptr_t)(l + 1) + l->size;
        }
        if (end < limit && *(const char *)end == 0) return s.ptr;
    }
    return vx_cstr(s);
}

// Returns the strings of [l], a list of strings, as a C array of
// NUL-terminated strings followed by NULL, for a `[string]` parameter.
// The collector scans the array, so it keeps the strings alive.
VX_FN const char **vx_cstr_array(vx_list *l) {
    const char **a = (const char **)vx_alloc(((size_t)l->len + 1) * sizeof(char *));
    for (int64_t i = 0; i < l->len; i++) {
        const char *c = vx_cstr_borrow(((vx_str *)l->data)[i]);
        vx_pre_write(a);
        a[i] = c;
        vx_remember(a);
    }
    return a;
}

// Returns zeroed C memory for [n] elements of [size] bytes, for
// `Pointer<T>(count: n)`, stopping at [line] when there is none.
VX_FN void *vx_ptr_alloc(int64_t n, size_t size, int line) {
    if (n < 0) vx_fail(line, "Pointer(count:) needs a count of 0 or more, found %" PRId64, n);
    void *p = calloc(n > 0 ? (size_t)n : 1, size);
    if (!p) vx_fail(line, "out of memory allocating %" PRId64 " elements", n);
    return p;
}

VX_FN vx_list *vx_bytes_new(int64_t n, const void *items);

// Returns new Bytes holding a copy of the [n] bytes at [p].
VX_FN vx_list *vx_ptr_bytes(const void *p, int64_t n, int line) {
    if (n < 0) vx_fail(line, "copyBytes needs a count of 0 or more, found %" PRId64, n);
    return vx_bytes_new(n, n > 0 ? p : NULL);
}

#ifdef VX_TEST_CLOCK
// While [vx_clock_on] is set, the time a test clock shows, in nanoseconds
// since 1970-01-01 UTC. Only `vex test` builds have one, and only the
// isolate that started it reads it.
VX_DATA VX_TLS bool vx_clock_on;
VX_DATA VX_TLS int64_t vx_clock_ns;

// Returns [a] divided by [b], rounded down.
VX_FN int64_t vx_clock_floor(int64_t a, int64_t b) { return a / b - (a % b < 0); }
#endif

// The frequency of the performance counter, once read.
VX_DATA int64_t vx_time_freq;

// Nanoseconds from a fixed point in the past, for measuring time.
VX_FN int64_t vx_time_ns(void) {
#ifdef VX_TEST_CLOCK
    if (vx_clock_on) return vx_clock_ns;
#endif
#ifdef _WIN32
    LARGE_INTEGER now;
    if (!vx_time_freq) {
        LARGE_INTEGER f;
        QueryPerformanceFrequency(&f);
        vx_time_freq = f.QuadPart;
    }
    QueryPerformanceCounter(&now);
    return now.QuadPart / vx_time_freq * 1000000000 + now.QuadPart % vx_time_freq * 1000000000 / vx_time_freq;
#else
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (int64_t)ts.tv_sec * 1000000000 + ts.tv_nsec;
#endif
}

// Nanoseconds the system has been awake, from a fixed point in the past:
// time asleep or suspended doesn't count, for deadlines on an answer from
// elsewhere.
VX_FN int64_t vx_time_awake_ns(void) {
#ifdef VX_TEST_CLOCK
    if (vx_clock_on) return vx_clock_ns;
#endif
#ifdef _WIN32
    ULONGLONG t;
    QueryUnbiasedInterruptTime(&t);
    return (int64_t)t * 100;
#elif defined(__APPLE__)
    return (int64_t)clock_gettime_nsec_np(CLOCK_UPTIME_RAW);
#else
    return vx_time_ns();
#endif
}

// Seconds since 1970-01-01 UTC.
VX_FN int64_t vx_time_unix(void) {
#ifdef VX_TEST_CLOCK
    if (vx_clock_on) return vx_clock_floor(vx_clock_ns, 1000000000);
#endif
    return (int64_t)time(NULL);
}

// Microseconds since 1970-01-01 UTC, for vex:datetime.
VX_FN int64_t vx_datetime_now(void) {
#ifdef VX_TEST_CLOCK
    if (vx_clock_on) return vx_clock_floor(vx_clock_ns, 1000);
#endif
#ifdef _WIN32
    // In 100 ns steps since 1601-01-01 UTC.
    FILETIME ft;
    GetSystemTimePreciseAsFileTime(&ft);
    int64_t t = (int64_t)(((uint64_t)ft.dwHighDateTime << 32) | ft.dwLowDateTime);
    return t / 10 - INT64_C(11644473600000000);
#else
    struct timespec ts;
    clock_gettime(CLOCK_REALTIME, &ts);
    return (int64_t)ts.tv_sec * 1000000 + ts.tv_nsec / 1000;
#endif
}

// Returns how many seconds the local time zone is ahead of UTC at
// [seconds] after 1970-01-01 UTC. TZ is read again each time, so changes
// to it take effect.
VX_FN int64_t vx_datetime_offset(int64_t seconds) {
    tzset();
    time_t t = (time_t)seconds;
    struct tm tm;
#ifdef _WIN32
    // The local time read back as UTC is ahead of [t] by the offset.
    if (localtime_s(&tm, &t) != 0) return 0;
    return (int64_t)(_mkgmtime(&tm) - t);
#else
    if (!localtime_r(&t, &tm)) return 0;
    return (int64_t)tm.tm_gmtoff;
#endif
}

// Returns 64 bits from the operating system's random source, or the
// board's on a microcontroller, to seed an isolate's generator in
// vex:random.
VX_FN int64_t vx_random_seed(void) {
    uint64_t seed = 0;
#if defined(__APPLE__)
    arc4random_buf(&seed, sizeof seed);
#elif defined(_WIN32)
    BCryptGenRandom(NULL, (PUCHAR)&seed, sizeof seed, BCRYPT_USE_SYSTEM_PREFERRED_RNG);
#elif defined(VX_FREESTANDING)
    seed = vx_board_random_seed();
#else
    FILE *f = fopen("/dev/urandom", "rb");
    bool ok = f && fread(&seed, sizeof seed, 1, f) == 1;
    if (f) fclose(f);
    if (!ok) {
        struct timespec ts;
        clock_gettime(CLOCK_REALTIME, &ts);
        seed = (uint64_t)ts.tv_sec * 1000000007u ^ (uint64_t)ts.tv_nsec ^ (uint64_t)(uintptr_t)&seed;
    }
#endif
    return (int64_t)seed;
}

VX_FN vx_str vx_str_concat(vx_str a, vx_str b) {
    if (a.len == 0) return b;
    if (b.len == 0) return a;
    char *buf = vx_alloc_text((int64_t)(a.len + b.len) + 1);
    memcpy(buf, a.ptr, (size_t)a.len); // gc: atomic: text
    memcpy(buf + a.len, b.ptr, (size_t)b.len); // gc: atomic: text
    return (vx_str){buf, a.len + b.len};
}

// Joins [n] strings, as used by string interpolation.
VX_FN vx_str vx_str_join(int n, const vx_str *parts) {
    int64_t total = 0;
    for (int i = 0; i < n; i++) total += parts[i].len;
    char *buf = vx_alloc_text((int64_t)total + 1);
    int64_t at = 0;
    for (int i = 0; i < n; i++) {
        memcpy(buf + at, parts[i].ptr, (size_t)parts[i].len); // gc: atomic: text
        at += parts[i].len;
    }
    return (vx_str){buf, total};
}

VX_FN bool vx_str_eq(vx_str a, vx_str b) {
    return a.len == b.len && memcmp(a.ptr, b.ptr, (size_t)a.len) == 0;
}

// Compares [a] and [b] byte by byte; returns <0, 0 or >0.
VX_FN int vx_str_cmp(vx_str a, vx_str b) {
    int64_t n = a.len < b.len ? a.len : b.len;
    int c = memcmp(a.ptr, b.ptr, (size_t)n);
    if (c != 0) return c;
    return a.len < b.len ? -1 : a.len > b.len;
}

// Returns the byte length of the character starting at byte [i] of [s]. A
// byte that doesn't begin a valid UTF-8 sequence is a character of its
// own, so every way of counting characters agrees.
VX_FN inline int64_t vx_utf8_width(vx_str s, int64_t i) {
    unsigned char c = (unsigned char)s.ptr[i];
    int64_t n = c < 0x80 ? 1 : c >= 0xC2 && c < 0xE0 ? 2 : c >= 0xE0 && c < 0xF0 ? 3 : c >= 0xF0 && c < 0xF5 ? 4 : 1;
    if (n == 1 || i + n > s.len) return 1;
    for (int64_t k = 1; k < n; k++) {
        if (((unsigned char)s.ptr[i + k] & 0xC0) != 0x80) return 1;
    }
    return n;
}

// Returns the length of the valid UTF-8 sequence starting at [p], of the
// [n] bytes there, or 0 when none starts there: overlong forms, surrogates
// and code points past U+10FFFF are rejected.
VX_FN inline int vx_utf8_valid(const unsigned char *p, int64_t n) {
    unsigned c = p[0];
    if (c < 0x80) return 1;
    int k;
    uint32_t cp, min;
    if (c >= 0xC2 && c < 0xE0) k = 1, cp = c & 0x1F, min = 0x80;
    else if (c >= 0xE0 && c < 0xF0) k = 2, cp = c & 0x0F, min = 0x800;
    else if (c >= 0xF0 && c < 0xF5) k = 3, cp = c & 0x07, min = 0x10000;
    else return 0;
    if (n <= k) return 0;
    for (int j = 1; j <= k; j++) {
        if ((p[j] & 0xC0) != 0x80) return 0;
        cp = cp << 6 | (p[j] & 0x3F);
    }
    if (cp < min || cp > 0x10FFFF || (cp >= 0xD800 && cp < 0xE000)) return 0;
    return k + 1;
}

// Returns the number of characters (code points) in [s].
VX_FN int64_t vx_str_len(vx_str s) {
    int64_t n = 0;
    for (int64_t i = 0; i < s.len; i += vx_utf8_width(s, i)) n++;
    return n;
}

// --- Unicode ---

#include "vexuni.h"

#define VX_LEN(a) ((int64_t)(sizeof(a) / sizeof((a)[0])))

// Returns the code point starting at byte [i] of [s], [w] bytes long, or -1
// for a byte that doesn't begin a valid UTF-8 sequence or an encoding that
// is too long or a surrogate.
VX_FN int32_t vx_utf8_decode(vx_str s, int64_t i, int64_t w) {
    const unsigned char *p = (const unsigned char *)s.ptr + i;
    int32_t cp;
    switch (w) {
    case 1: return p[0] < 0x80 ? p[0] : -1;
    case 2: return ((p[0] & 0x1F) << 6) | (p[1] & 0x3F);
    case 3:
        cp = ((p[0] & 0x0F) << 12) | ((p[1] & 0x3F) << 6) | (p[2] & 0x3F);
        return cp < 0x800 || (cp >= 0xD800 && cp < 0xE000) ? -1 : cp;
    default:
        cp = ((p[0] & 0x07) << 18) | ((p[1] & 0x3F) << 12) | ((p[2] & 0x3F) << 6) | (p[3] & 0x3F);
        return cp < 0x10000 || cp > 0x10FFFF ? -1 : cp;
    }
}

// Writes [cp] as UTF-8 to [out], if not NULL; returns its byte length.
VX_FN int vx_utf8_put(char *out, int32_t cp) {
    unsigned char b[4];
    int n;
    if (cp < 0x80) { b[0] = (unsigned char)cp; n = 1; }
    else if (cp < 0x800) { b[0] = (unsigned char)(0xC0 | cp >> 6); b[1] = (unsigned char)(0x80 | (cp & 0x3F)); n = 2; }
    else if (cp < 0x10000) { b[0] = (unsigned char)(0xE0 | cp >> 12); b[1] = (unsigned char)(0x80 | (cp >> 6 & 0x3F)); b[2] = (unsigned char)(0x80 | (cp & 0x3F)); n = 3; }
    else { b[0] = (unsigned char)(0xF0 | cp >> 18); b[1] = (unsigned char)(0x80 | (cp >> 12 & 0x3F)); b[2] = (unsigned char)(0x80 | (cp >> 6 & 0x3F)); b[3] = (unsigned char)(0x80 | (cp & 0x3F)); n = 4; }
    if (out) memcpy(out, b, (size_t)n); // gc: atomic: text
    return n;
}

// Returns [cp] mapped by the simple case mapping [t] of [n] runs.
VX_FN int32_t vx_uni_map(const int32_t (*t)[4], int64_t n, int32_t cp) {
    int64_t lo = 0, hi = n;
    while (lo < hi) {
        int64_t mid = (lo + hi) / 2;
        if (t[mid][0] <= cp) lo = mid + 1; else hi = mid;
    }
    if (lo == 0) return cp;
    const int32_t *r = t[lo - 1];
    return cp <= r[1] && (cp - r[0]) % r[2] == 0 ? cp + r[3] : cp;
}

// Returns the text [cp] maps to in the special mappings [t], or NULL.
VX_FN const char *vx_uni_special_find(const vx_uni_special *t, int64_t n, int32_t cp) {
    int64_t lo = 0, hi = n;
    while (lo < hi) {
        int64_t mid = (lo + hi) / 2;
        if (t[mid].cp == (uint32_t)cp) return t[mid].s;
        if (t[mid].cp < (uint32_t)cp) lo = mid + 1; else hi = mid;
    }
    return NULL;
}

enum { VX_CASE_UPPER, VX_CASE_LOWER, VX_CASE_TITLE };

// Writes the case mapping [kind] of [cp] to [out], if not NULL; returns
// its byte length.
VX_FN int64_t vx_uni_case(char *out, int32_t cp, int kind) {
    const char *sp = kind == VX_CASE_UPPER ? vx_uni_special_find(vx_uni_special_upper, VX_LEN(vx_uni_special_upper), cp)
                   : kind == VX_CASE_LOWER ? vx_uni_special_find(vx_uni_special_lower, VX_LEN(vx_uni_special_lower), cp)
                   : vx_uni_special_find(vx_uni_special_title, VX_LEN(vx_uni_special_title), cp);
    if (sp) {
        int64_t n = (int64_t)strlen(sp);
        if (out) memcpy(out, sp, (size_t)n); // gc: atomic: text
        return n;
    }
    int32_t m;
    if (kind == VX_CASE_LOWER) m = vx_uni_map(vx_uni_lower, VX_LEN(vx_uni_lower), cp);
    else {
        m = vx_uni_map(vx_uni_upper, VX_LEN(vx_uni_upper), cp);
        if (kind == VX_CASE_TITLE) {
            for (int64_t i = 0; i < VX_LEN(vx_uni_title); i++) {
                if (vx_uni_title[i][0] == (uint32_t)cp) m = (int32_t)vx_uni_title[i][1];
            }
        }
    }
    return vx_utf8_put(out, m);
}

// Returns the Cased and Case_Ignorable flags of [cp].
VX_FN int vx_uni_casing_of(int32_t cp) {
    int64_t lo = 0, hi = VX_LEN(vx_uni_casing);
    while (lo < hi) {
        int64_t mid = (lo + hi) / 2;
        if (vx_uni_casing[mid][0] <= (uint32_t)cp) lo = mid + 1; else hi = mid;
    }
    return lo > 0 && (uint32_t)cp <= vx_uni_casing[lo - 1][1] ? (int)vx_uni_casing[lo - 1][2] : 0;
}

// Reports whether a cased character comes before byte [i] of [s], when
// [back], or from byte [i] on, with only case-ignorable ones between.
VX_FN bool vx_cased_near(vx_str s, int64_t i, bool back) {
    while (back ? i > 0 : i < s.len) {
        int64_t at = i;
        if (back) {
            at = i - 1;
            while (at > 0 && i - at < 4 && ((unsigned char)s.ptr[at] & 0xC0) == 0x80) at--;
        }
        int64_t w = vx_utf8_width(s, at);
        if (back && at + w != i) return false;
        int32_t cp = vx_utf8_decode(s, at, w);
        int f = cp < 0 ? 0 : vx_uni_casing_of(cp);
        if (f & VX_UNI_CASED) return true;
        if (!(f & VX_UNI_CASE_IGNORABLE)) return false;
        i = back ? at : at + w;
    }
    return false;
}

// Maps the characters of [s] from byte [from] up to [to] to the case
// [kind], writing them to [out], if not NULL; returns their byte length.
// Bytes that aren't valid UTF-8 stay as they are. A capital sigma ending
// a word becomes the final sigma in lower case.
VX_FN int64_t vx_str_case_into(char *out, vx_str s, int64_t from, int64_t to, int kind) {
    int64_t n = 0;
    for (int64_t i = from; i < to;) {
        unsigned char c = (unsigned char)s.ptr[i];
        if (c < 0x80) {
            if (kind == VX_CASE_LOWER ? c >= 'A' && c <= 'Z' : c >= 'a' && c <= 'z') c ^= 0x20;
            if (out) out[n] = (char)c;
            n++, i++;
            continue;
        }
        int64_t w = vx_utf8_width(s, i);
        int32_t cp = vx_utf8_decode(s, i, w);
        if (cp < 0) {
            if (out) memcpy(out + n, s.ptr + i, (size_t)w); // gc: atomic: text
            n += w;
        } else if (cp == 0x3A3 && kind == VX_CASE_LOWER && vx_cased_near(s, i, true) && !vx_cased_near(s, i + w, false)) {
            n += vx_utf8_put(out ? out + n : NULL, 0x3C2);
        } else {
            n += vx_uni_case(out ? out + n : NULL, cp, kind);
        }
        i += w;
    }
    return n;
}

// Returns [s] with its first character mapped to the case [first] and the
// rest to [rest], or left as they are when [rest] is -1.
VX_FN vx_str vx_str_case(vx_str s, int first, int rest) {
    int64_t w = s.len > 0 ? vx_utf8_width(s, 0) : 0;
    vx_str tail = {s.ptr + w, s.len - w};
    int64_t a = vx_str_case_into(NULL, s, 0, w, first);
    int64_t b = rest < 0 ? tail.len : vx_str_case_into(NULL, s, w, s.len, rest);
    char *buf = vx_alloc_text((int64_t)(a + b) + 1);
    vx_str_case_into(buf, s, 0, w, first);
    if (rest < 0) memcpy(buf + a, tail.ptr, (size_t)tail.len); // gc: atomic: text
    else vx_str_case_into(buf + a, s, w, s.len, rest);
    buf[a + b] = 0;
    return (vx_str){buf, a + b};
}

// Returns [s] in upper case, with Unicode's full case mappings that need
// no context, such as ß to SS.
VX_FN vx_str vx_str_upper(vx_str s) { return vx_str_case(s, VX_CASE_UPPER, VX_CASE_UPPER); }

// Returns [s] in lower case.
VX_FN vx_str vx_str_lower(vx_str s) { return vx_str_case(s, VX_CASE_LOWER, VX_CASE_LOWER); }

// Returns [s] with its first character in title case, which is upper case
// for most letters.
VX_FN vx_str vx_str_capitalize(vx_str s) { return vx_str_case(s, VX_CASE_TITLE, -1); }

// Returns the grapheme cluster break property of [cp], or of a byte that
// isn't valid UTF-8 when -1.
VX_FN int vx_uni_gcb_of(int32_t cp) {
    if (cp < 0) return VX_GCB_OTHER;
    if (cp >= 0x20 && cp < 0x7F) return VX_GCB_OTHER;
    if (cp >= 0xAC00 && cp <= 0xD7A3) return (cp - 0xAC00) % 28 == 0 ? VX_GCB_LV : VX_GCB_LVT;
    int64_t lo = 0, hi = VX_LEN(vx_uni_gcb);
    while (lo < hi) {
        int64_t mid = (lo + hi) / 2;
        if (vx_uni_gcb[mid][0] <= (uint32_t)cp) lo = mid + 1; else hi = mid;
    }
    return lo > 0 && (uint32_t)cp <= vx_uni_gcb[lo - 1][1] ? (int)vx_uni_gcb[lo - 1][2] : VX_GCB_OTHER;
}

// Reports whether a grapheme cluster goes on from a character with the
// break property [prev] to one with [cur]. [pict] is 2 after an emoji, any
// Extend and a ZWJ; [ri] counts the regional indicators before [cur].
VX_FN bool vx_grapheme_joins(int prev, int cur, int pict, int ri) {
    if (prev == VX_GCB_CR && cur == VX_GCB_LF) return true;
    if (prev == VX_GCB_CR || prev == VX_GCB_LF || prev == VX_GCB_CONTROL) return false;
    if (cur == VX_GCB_CR || cur == VX_GCB_LF || cur == VX_GCB_CONTROL) return false;
    if (prev == VX_GCB_L && (cur == VX_GCB_L || cur == VX_GCB_V || cur == VX_GCB_LV || cur == VX_GCB_LVT)) return true;
    if ((prev == VX_GCB_LV || prev == VX_GCB_V) && (cur == VX_GCB_V || cur == VX_GCB_T)) return true;
    if ((prev == VX_GCB_LVT || prev == VX_GCB_T) && cur == VX_GCB_T) return true;
    if (cur == VX_GCB_EXTEND || cur == VX_GCB_ZWJ || cur == VX_GCB_SPACINGMARK || prev == VX_GCB_PREPEND) return true;
    if (pict == 2 && cur == VX_GCB_EXTENDED_PICTOGRAPHIC) return true;
    return prev == VX_GCB_REGIONAL_INDICATOR && cur == VX_GCB_REGIONAL_INDICATOR && ri % 2 == 1;
}

// Returns the byte offset where the grapheme cluster starting at byte [i]
// of [s] ends, following the rules of Unicode Standard Annex #29.
VX_FN int64_t vx_grapheme_end(vx_str s, int64_t i) {
    int64_t w = vx_utf8_width(s, i);
    int prev = vx_uni_gcb_of(vx_utf8_decode(s, i, w));
    // [pict] is 1 after an emoji and any Extend, 2 after a ZWJ that
    // follows them.
    int pict = prev == VX_GCB_EXTENDED_PICTOGRAPHIC, ri = prev == VX_GCB_REGIONAL_INDICATOR;
    for (i += w; i < s.len; i += w) {
        w = vx_utf8_width(s, i);
        int cur = vx_uni_gcb_of(vx_utf8_decode(s, i, w));
        if (!vx_grapheme_joins(prev, cur, pict, ri)) break;
        if (cur == VX_GCB_EXTENDED_PICTOGRAPHIC) pict = 1;
        else if (cur == VX_GCB_EXTEND && pict == 1) pict = 1;
        else if (cur == VX_GCB_ZWJ && pict == 1) pict = 2;
        else pict = 0;
        ri = cur == VX_GCB_REGIONAL_INDICATOR ? ri + 1 : 0;
        prev = cur;
    }
    return i;
}

// Returns the number of grapheme clusters, the characters a reader sees,
// in [s].
VX_FN int64_t vx_str_grapheme_count(vx_str s) {
    int64_t n = 0;
    for (int64_t i = 0; i < s.len; i = vx_grapheme_end(s, i)) n++;
    return n;
}

// Returns the byte offset of [sub] in [s] from [from], or -1.
VX_FN int64_t vx_str_find(vx_str s, vx_str sub, int64_t from) {
    if (sub.len == 0) return from;
    for (int64_t i = from; i + sub.len <= s.len; i++) {
        if (memcmp(s.ptr + i, sub.ptr, (size_t)sub.len) == 0) return i;
    }
    return -1;
}

VX_FN bool vx_str_contains(vx_str s, vx_str sub) { return vx_str_find(s, sub, 0) >= 0; }

// --- Lists ---

// Returns a list of the [n] elements at [items], with room for at least
// [cap]. Its elements are laid out as [mask]; the elements of a list with
// a mask of 0 hold no pointers, so the collector doesn't scan them.
VX_FN vx_list *vx_list_make(int64_t esz, int64_t n, int64_t cap, const void *items, uint64_t mask) {
    vx_list *l = vx_alloc_obj(sizeof(vx_list), VX_PM_LIST);
    if (cap < n) cap = n;
    l->esz = esz;
    l->len = n;
    l->cap = cap < 4 ? 4 : cap;
    size_t size = vx_size_of(l->cap, esz);
    char *data = vx_alloc_t(size, mask, (size_t)esz);
    vx_pre_write(l);
    l->data = data;
    vx_pre_write_range(l->data, 0, (size_t)n * (size_t)esz);
    if (n > 0) memcpy(l->data, items, (size_t)n * (size_t)esz);
    vx_remember(l);
    vx_remember(l->data);
    return l;
}

VX_FN vx_list *vx_list_new(int64_t esz, uint64_t mask, int64_t n, const void *items) { return vx_list_make(esz, n, 0, items, mask); }

// Like [vx_list_new], for elements that hold no pointers.
VX_FN vx_list *vx_list_flat(int64_t esz, int64_t n, const void *items) { return vx_list_make(esz, n, 0, items, 0); }

// Returns the layout of the elements of [l].
VX_FN uint64_t vx_list_mask(vx_list *l);

// Returns the number of values in the range lo..hi, or lo..=hi when
// [inclusive], or 0 when it can't be counted.
VX_FN int64_t vx_range_len(int64_t lo, int64_t hi, bool inclusive) {
    int64_t n;
    if (__builtin_sub_overflow(hi, lo, &n) || (inclusive && __builtin_add_overflow(n, 1, &n))) return 0;
    return n > 0 ? n : 0;
}

// Reports whether the object [p] was allocated without pointers.
VX_FN bool vx_is_atomic(void *p) {
    vx_page *pg = vx_page_of((uintptr_t)p);
    return pg ? pg->atomic : ((vx_large *)p - 1)->atomic;
}

// The element [i] of list [l] of [T], or a stop at [line] when [i] is out
// of range. Unlike [vx_list_at], the element size is known, so indexing
// compiles to a single load.
#define VX_AT(T, l, i, line) ({ \
    vx_list *vx_at_l = (l); \
    int64_t vx_at_i = (i); \
    if (__builtin_expect((uint64_t)vx_at_i >= (uint64_t)vx_at_l->len, 0)) vx_list_at(vx_at_l, vx_at_i, line); \
    (T *)vx_at_l->data + vx_at_i; \
})

// Adds [v], a [T], to the end of [l]. Only a full or constant list takes
// the slow path through [vx_list_push].
#define VX_PUSH(T, l, v) ({ \
    vx_list *vx_push_l = (l); \
    T vx_push_v = (v); \
    if (__builtin_expect(vx_push_l->len < vx_push_l->cap, 1)) ((T *)vx_push_l->data)[vx_push_l->len++] = vx_push_v; \
    else vx_list_push(vx_push_l, &vx_push_v); \
})

// Like [VX_PUSH], for values that hold pointers: the list's elements are
// then recorded by the write barrier. It stores, records and counts the
// element in that order, with no pointer to the element kept: one taken
// first kept more pointers into the list's header live in the caller's
// frame, where a stale copy kept a dropped list alive under ASan.
#define VX_PUSH_REF(T, l, v) ({ \
    vx_list *vx_ref_l = (l); \
    T vx_ref_v = (v); \
    if (__builtin_expect(vx_ref_l->len < vx_ref_l->cap, 1)) { \
        if (__builtin_expect(vx_slot_fast(), 1)) { \
            ((T *)vx_ref_l->data)[vx_ref_l->len] = vx_ref_v; \
            vx_remember_slot_fast(vx_ref_l->data, &((T *)vx_ref_l->data)[vx_ref_l->len++]); \
        } else { \
            vx_store_slot_slow(vx_ref_l->data, &((T *)vx_ref_l->data)[vx_ref_l->len++], &vx_ref_v, sizeof vx_ref_v); \
        } \
    } else { \
        vx_list_push(vx_ref_l, &vx_ref_v); \
    } \
})

// Returns a pointer to element [i], stopping the program if it is out of range.
VX_FN void *vx_list_at(vx_list *l, int64_t i, int line) {
    if (i < 0 || i >= l->len) {
        if (l->len == 0) vx_fail(line, "index %" PRId64 " is out of range: the list is empty", i);
        vx_fail(line, "index %" PRId64 " is out of range for a list of length %" PRId64, i, l->len);
    }
    return l->data + i * l->esz;
}

// A list's capacity also tells whether it can be changed in place. A
// negative capacity sends every change down a slow path: a constant list
// can't change, a list being sorted or filtered by removeWhere can't
// change until that ends, and a list that loops are reading gets a fresh
// copy of its elements before its first change, so the loops keep
// visiting the elements it had when they started.
#define VX_CAP_FROZEN -1
#define VX_CAP_SORTING -2
#define VX_CAP_REMOVING -3
// A shared list of capacity c holds VX_CAP_SHARED - c.
#define VX_CAP_SHARED -4

// Stops the program at [line] for a change to [l], whose capacity says it
// can't change now.
__attribute__((noreturn, cold))
VX_FN void vx_list_stuck(vx_list *l, int line) {
    if (l->cap == VX_CAP_SORTING) vx_fail(line, "the list changed while it was being sorted");
    if (l->cap == VX_CAP_REMOVING) vx_fail(line, "the list changed while removeWhere was running");
    vx_fail(line, "can't change a frozen list; change a copy made with .copy()");
}

// Prepares [l], whose capacity is negative, for a change at [line]: gives
// a shared list its own copy of its elements, or stops the program.
__attribute__((noinline))
VX_FN void vx_list_unshare_for_change(vx_list *l, int line) {
    if (l->cap > VX_CAP_SHARED) vx_list_stuck(l, line);
    int64_t cap = VX_CAP_SHARED - l->cap;
    size_t size = vx_size_of(cap, l->esz);
    char *data = vx_alloc_t(size, vx_mask_of(l->data, (size_t)l->esz), (size_t)l->esz);
    vx_pre_write_range(data, 0, (size_t)l->len * (size_t)l->esz);
    memcpy(data, l->data, (size_t)l->len * (size_t)l->esz);
    vx_pre_write(l);
    l->data = data;
    l->cap = cap;
    vx_remember(l);
    vx_remember(data);
}

// Marks [l] as read by a loop, which then reads its elements from the
// data it has now. Returns the capacity to give back to [vx_list_done].
VX_FN inline int64_t vx_list_share(vx_list *l) {
    int64_t cap = l->cap;
    if (cap >= 0) l->cap = VX_CAP_SHARED - cap;
    return cap;
}

// Ends the loop over [l] that [vx_list_share] started, when the data it
// read was [data] and the list's capacity was [cap].
VX_FN inline void vx_list_done(vx_list *l, const void *data, int64_t cap) {
    // A list frozen during the loop stays frozen.
    if (cap >= 0 && l->data == data && l->cap == VX_CAP_SHARED - cap) l->cap = cap;
}

VX_FN void vx_list_push(vx_list *l, const void *item) {
    if (l->len >= l->cap) {
        if (l->cap < 0) vx_list_unshare_for_change(l, 0);
        if (l->len >= l->cap) {
            l->cap *= 2;
            char *data = vx_realloc(l->data, vx_size_of(l->cap, l->esz), (size_t)l->esz);
            vx_pre_write(l);
            l->data = data;
            vx_remember(l);
        }
    }
    vx_pre_write_range(l->data, (size_t)(l->len * l->esz), (size_t)((l->len + 1) * l->esz));
    memcpy(l->data + l->len * l->esz, item, (size_t)l->esz);
    l->len++;
#ifdef VX_GC_PLANT_PUSH_REMEMBERS_SLOT
    // The negative control of the mover test: the push records only the
    // element it wrote, so insert, which shifts every element after a push,
    // records none of the moves.
    vx_remember(l->data + (l->len - 1) * l->esz + (l->len == 1));
#else
    // The whole list: insert shifts every element after a push.
    vx_remember(l->data);
#endif
}

// Marks [l] as frozen, as the lists of constants are: changing it is then
// an error.
VX_FN vx_list *vx_list_freeze(vx_list *l) {
    l->cap = VX_CAP_FROZEN;
    return l;
}

// Freezes [l] for `freeze()` at [line]. A loop reading it keeps the data
// it has, which can no longer change; a list being sorted or filtered by
// removeWhere can't be frozen until that ends.
VX_FN vx_list *vx_list_freeze_at(vx_list *l, int line) {
    if (l->cap == VX_CAP_SORTING || l->cap == VX_CAP_REMOVING) vx_list_stuck(l, line);
    return vx_list_freeze(l);
}

// Returns [l], ready to change its length or order at [line].
VX_FN inline vx_list *vx_list_mut(vx_list *l, int line) {
    if (__builtin_expect(l->cap < 0, 0)) vx_list_unshare_for_change(l, line);
    return l;
}

// Returns [l], ready for an element to be set at [line]. Loops reading
// the list see the new value.
VX_FN inline vx_list *vx_list_set(vx_list *l, int line) {
    if (__builtin_expect(l->cap < 0, 0) && l->cap > VX_CAP_SHARED) vx_list_stuck(l, line);
    return l;
}

VX_FN uint64_t vx_list_mask(vx_list *l) { return vx_mask_of(l->data, (size_t)l->esz); }

VX_FN vx_list *vx_list_copy(vx_list *l) { return vx_list_make(l->esz, l->len, 0, l->data, vx_list_mask(l)); }

// Removes the last element of [l], storing it in [out].
VX_FN void vx_list_pop(vx_list *l, int line, void *out) {
    if (l->len == 0) vx_fail(line, "can't pop from an empty list");
    l->len--;
    char *p = l->data + l->len * l->esz;
    memcpy(out, p, (size_t)l->esz); // gc: atomic: out is the caller's local
    // A cleared slot no longer keeps what it held alive.
    vx_pre_write_range(l->data, (size_t)(p - l->data), (size_t)(p - l->data) + (size_t)l->esz);
    memset(p, 0, (size_t)l->esz);
}

// Empties [l], which [vx_list_mut] prepared, letting go of its elements.
VX_FN void vx_list_clear(vx_list *l) {
    vx_pre_write_range(l->data, 0, (size_t)l->len * (size_t)l->esz);
    memset(l->data, 0, (size_t)l->len * (size_t)l->esz);
    l->len = 0;
}

// Reports whether [a] goes before [b] in the order that puts NaN after
// every number.
VX_FN inline bool vx_float_before(double a, double b) { return a < b || (isnan(b) && !isnan(a)); }

// Reports whether the element at [a] goes before the one at [b].
typedef bool (*vx_less_fn)(void *ctx, const void *a, const void *b);

// Sorts [l], which [vx_list_mut] prepared, in place with a stable merge
// sort. A comparison that changes the list stops the program.
VX_FN void vx_list_sort(vx_list *l, vx_less_fn less, void *ctx) {
    int64_t n = l->len, esz = l->esz, cap = l->cap;
    if (n < 2) return;
    l->cap = VX_CAP_SORTING;
    uint64_t mask = vx_list_mask(l);
    bool atomic = mask == 0;
    size_t size = (size_t)n * (size_t)esz;
    char *a = vx_alloc_t(size, mask, (size_t)esz);
    char *b = vx_alloc_t(size, mask, (size_t)esz);
    memcpy(a, l->data, size); // gc: atomic: a new copy; l->data still holds every element
    for (int64_t w = 1; w < n; w *= 2) {
        for (int64_t lo = 0; lo < n; lo += 2 * w) {
            int64_t mid = lo + w < n ? lo + w : n, hi = lo + 2 * w < n ? lo + 2 * w : n;
            int64_t i = lo, j = mid, k = lo;
            // Takes from the right run only when it is strictly smaller,
            // which keeps equal elements in order.
            // A comparison may collect, after which [b] is old, so each
            // write goes through the barrier.
            while (i < mid && j < hi) {
                bool right = less(ctx, a + j * esz, a + i * esz);
                vx_pre_write_range(b, (size_t)(k * esz), (size_t)((k + 1) * esz));
                memcpy(b + k++ * esz, right ? a + j++ * esz : a + i++ * esz, (size_t)esz);
                if (!atomic) vx_remember(b);
            }
            vx_pre_write_range(b, (size_t)(k * esz), (size_t)(hi * esz));
            memcpy(b + k * esz, a + i * esz, (size_t)((mid - i) * esz));
            k += mid - i;
            memcpy(b + k * esz, a + j * esz, (size_t)((hi - j) * esz));
            if (!atomic) vx_remember(b);
        }
        char *t = a;
        a = b;
        b = t;
    }
    l->cap = cap;
    vx_pre_write_range(l->data, 0, size);
    memcpy(l->data, a, size);
    if (!atomic) vx_remember(l->data);
}

VX_FN void vx_list_insert(vx_list *l, const void *item, int64_t at, int line) {
    if (at < 0 || at > l->len) {
        vx_fail(line, "insert at %" PRId64 " is out of range for a list of length %" PRId64, at, l->len);
    }
    vx_list_push(l, item);
    char *p = l->data + at * l->esz;
    vx_pre_write_range(l->data, (size_t)(p - l->data), (size_t)(l->len * l->esz));
    memmove(p + l->esz, p, (size_t)((l->len - 1 - at) * l->esz));
    memcpy(p, item, (size_t)l->esz);
}

// Removes the element at [at], storing it in [out].
VX_FN void vx_list_remove_at(vx_list *l, int64_t at, int line, void *out) {
    char *p = vx_list_at(l, at, line);
    memcpy(out, p, (size_t)l->esz); // gc: atomic: out is the caller's local
    vx_pre_write_range(l->data, (size_t)(p - l->data), (size_t)(l->len * l->esz));
    memmove(p, p + l->esz, (size_t)((l->len - 1 - at) * l->esz));
    l->len--;
    memset(l->data + l->len * l->esz, 0, (size_t)l->esz);
    if (!vx_is_atomic(l->data)) vx_remember(l->data);
}

VX_FN vx_list *vx_list_slice(vx_list *l, int64_t from, int64_t to, int line) {
    // An end before the start gives [], as xs[from..to] does.
    if (from < 0 || from > l->len || (to > from && to > l->len)) {
        vx_fail(line, "slice(%" PRId64 ", %" PRId64 ") is out of range for a list of length %" PRId64, from, to, l->len);
    }
    return vx_list_make(l->esz, to > from ? to - from : 0, 0, l->data + from * l->esz, vx_list_mask(l));
}

VX_FN vx_list *vx_list_reversed(vx_list *l) {
    vx_list *r = vx_list_copy(l);
    for (int64_t i = 0, j = r->len - 1; i < j; i++, j--) {
        char t[r->esz];
        memcpy(t, r->data + i * r->esz, (size_t)r->esz); // gc: atomic: stack
        memcpy(r->data + i * r->esz, r->data + j * r->esz, (size_t)r->esz); // gc: atomic: a new list, nothing allocated since
        memcpy(r->data + j * r->esz, t, (size_t)r->esz); // gc: atomic: a new list, nothing allocated since
    }
    return r;
}

// Adds the elements of [src], which have the same size, to the end of [l].
VX_FN void vx_list_append(vx_list *l, vx_list *src) {
    int64_t n = src->len;
    if (l->len + n > l->cap) {
        if (l->cap < 0) vx_list_unshare_for_change(l, 0);
        while (l->len + n > l->cap) l->cap *= 2;
        char *data = vx_realloc(l->data, vx_size_of(l->cap, l->esz), (size_t)l->esz);
        vx_pre_write(l);
        l->data = data;
        vx_remember(l);
    }
    vx_pre_write_range(l->data, (size_t)(l->len * l->esz), (size_t)((l->len + n) * l->esz));
    if (n > 0) memcpy(l->data + l->len * l->esz, src->data, (size_t)(n * l->esz));
    l->len += n;
    vx_remember(l->data);
}

// Splits [s] at each [sep]. A positive [limit] gives at most that many
// parts, the last holding the rest of [s]; 0 gives them all.
VX_FN vx_list *vx_str_split(vx_str s, vx_str sep, int64_t limit, int line) {
    if (sep.len == 0) vx_fail(line, "split separator can't be empty");
    if (limit < 0) vx_fail(line, "split limit can't be negative, found %" PRId64, limit);
    vx_list *l = vx_list_new(sizeof(vx_str), VX_PM_STR, 0, NULL);
    int64_t start = 0;
    while (limit == 0 || l->len < limit - 1) {
        int64_t at = vx_str_find(s, sep, start);
        if (at < 0) break;
        vx_str part = {s.ptr + start, at - start};
        vx_list_push(l, &part);
        start = at + sep.len;
    }
    vx_str last = {s.ptr + start, s.len - start};
    vx_list_push(l, &last);
    return l;
}

VX_FN vx_str vx_str_replace(vx_str s, vx_str old, vx_str with, int line) {
    if (old.len == 0) vx_fail(line, "replace needs text to look for, not an empty string");
    int64_t at = vx_str_find(s, old, 0);
    if (at < 0) return s;
    int64_t n = 0, cap = s.len + 16;
    char *buf = vx_alloc_text((int64_t)cap + 1);
    int64_t start = 0;
    while (at >= 0) {
        int64_t need = n + (at - start) + with.len + (s.len - at);
        if (need > cap) {
            cap = need * 2;
            buf = vx_realloc(buf, (size_t)cap + 1, 1); // gc: atomic: text
        }
        memcpy(buf + n, s.ptr + start, (size_t)(at - start)); // gc: atomic: text
        n += at - start;
        if (with.len > 0) memcpy(buf + n, with.ptr, (size_t)with.len); // gc: atomic: text
        n += with.len;
        start = at + old.len;
        at = vx_str_find(s, old, start);
    }
    if (n + (s.len - start) > cap) buf = vx_realloc(buf, (size_t)(n + s.len - start) + 1, 1); // gc: atomic: text
    memcpy(buf + n, s.ptr + start, (size_t)(s.len - start)); // gc: atomic: text
    n += s.len - start;
    buf[n] = 0;
    return (vx_str){buf, n};
}

VX_FN inline bool vx_is_space(char c) { return c == ' ' || (c >= '\t' && c <= '\r'); }

VX_FN vx_str vx_str_trim_start(vx_str s) {
    int64_t i = 0;
    while (i < s.len && vx_is_space(s.ptr[i])) i++;
    return (vx_str){s.ptr + i, s.len - i};
}

VX_FN vx_str vx_str_trim_end(vx_str s) {
    int64_t n = s.len;
    while (n > 0 && vx_is_space(s.ptr[n - 1])) n--;
    return (vx_str){s.ptr, n};
}

VX_FN vx_str vx_str_trim(vx_str s) { return vx_str_trim_end(vx_str_trim_start(s)); }

VX_FN bool vx_str_starts_with(vx_str s, vx_str p) {
    return p.len <= s.len && (p.len == 0 || memcmp(s.ptr, p.ptr, (size_t)p.len) == 0);
}

VX_FN bool vx_str_ends_with(vx_str s, vx_str p) {
    return p.len <= s.len && (p.len == 0 || memcmp(s.ptr + s.len - p.len, p.ptr, (size_t)p.len) == 0);
}

// Returns the character index of [sub] in [s], or -1.
VX_FN int64_t vx_str_index_of(vx_str s, vx_str sub) {
    int64_t at = vx_str_find(s, sub, 0);
    return at < 0 ? -1 : vx_str_len((vx_str){s.ptr, at});
}

// Returns the byte offset of character [i] in [s], or s.len when [i] is
// the length.
VX_FN int64_t vx_str_offset(vx_str s, int64_t i) {
    int64_t b = 0;
    for (; b < s.len; b += vx_utf8_width(s, b)) {
        if (i == 0) return b;
        i--;
    }
    return s.len;
}

// Returns the characters of [s] from index [from] up to, not including,
// [to].
VX_FN vx_str vx_str_substring(vx_str s, int64_t from, int64_t to, int line) {
    int64_t n = vx_str_len(s);
    // An end before the start gives "", as s[from..to] does.
    if (from < 0 || from > n || (to > from && to > n)) {
        vx_fail(line, "substring(%" PRId64 ", %" PRId64 ") is out of range for a string of length %" PRId64, from, to, n);
    }
    if (to <= from) return VX_LIT("");
    int64_t a = vx_str_offset(s, from);
    int64_t b = a + vx_str_offset((vx_str){s.ptr + a, s.len - a}, to - from);
    return (vx_str){s.ptr + a, b - a};
}

// Returns the character index of the last [sub] in [s], or -1.
VX_FN int64_t vx_str_last_index_of(vx_str s, vx_str sub) {
    for (int64_t i = s.len - sub.len; i >= 0; i--) {
        if (memcmp(s.ptr + i, sub.ptr, (size_t)sub.len) == 0) return vx_str_len((vx_str){s.ptr, i});
    }
    return -1;
}

// Returns how many times [sub] appears in [s] without overlapping.
VX_FN int64_t vx_str_count(vx_str s, vx_str sub, int line) {
    if (sub.len == 0) vx_fail(line, "count needs text to look for, not an empty string");
    int64_t n = 0;
    for (int64_t at = vx_str_find(s, sub, 0); at >= 0; at = vx_str_find(s, sub, at + sub.len)) n++;
    return n;
}

// Returns [s] repeated [n] times; a count below 1 gives "".
VX_FN vx_str vx_str_repeat(vx_str s, int64_t n, int line) {
    if (n <= 0 || s.len == 0) return VX_LIT("");
    if (n > (INT64_MAX - 1) / s.len) vx_fail(line, "repeat(%" PRId64 ") makes a string too long", n);
    char *buf = vx_alloc_text((int64_t)(s.len * n) + 1);
    for (int64_t i = 0; i < n; i++) memcpy(buf + i * s.len, s.ptr, (size_t)s.len); // gc: atomic: text
    buf[s.len * n] = 0;
    return (vx_str){buf, s.len * n};
}

// Returns [s] with copies of [fill] added at the start, or at the end, until
// it is [width] characters long. The last copy is cut short when needed.
VX_FN vx_str vx_str_pad(vx_str s, int64_t width, vx_str fill, bool start, int line) {
    int64_t need = width - vx_str_len(s);
    if (need <= 0 || fill.len == 0) return s;
    int64_t per = vx_str_len(fill), whole = need / per;
    if (whole >= (INT64_MAX - s.len) / fill.len - 1) vx_fail(line, "padding to %" PRId64 " makes a string too long", width);
    int64_t rest = vx_str_offset(fill, need % per);
    int64_t pad = whole * fill.len + rest, n = s.len + pad;
    char *buf = vx_alloc_text((int64_t)n + 1);
    char *p = start ? buf : buf + s.len;
    for (int64_t i = 0; i < whole; i++) memcpy(p + i * fill.len, fill.ptr, (size_t)fill.len); // gc: atomic: text
    memcpy(p + whole * fill.len, fill.ptr, (size_t)rest); // gc: atomic: text
    memcpy(start ? buf + pad : buf, s.ptr, (size_t)s.len); // gc: atomic: text
    buf[n] = 0;
    return (vx_str){buf, n};
}

// Returns the grapheme clusters of [s] in reverse order, so accents and
// emoji sequences stay whole.
VX_FN vx_str vx_str_reversed(vx_str s) {
    char *buf = vx_alloc_text((int64_t)s.len + 1);
    for (int64_t i = 0; i < s.len;) {
        int64_t j = vx_grapheme_end(s, i);
        memcpy(buf + s.len - j, s.ptr + i, (size_t)(j - i)); // gc: atomic: text
        i = j;
    }
    buf[s.len] = 0;
    return (vx_str){buf, s.len};
}

// --- Ranges ---

// A range of ints: the [n] values from [first] on, [step] apart, with
// [step] negative once reversed. [start], [end] and [incl] keep the bounds
// as written, for printing. The whole of int has one more value than [n]
// can count, so it has [whole] set and [n] one short.
typedef struct { int64_t first, step, start, end; uint64_t n; bool incl, whole; } vx_range;

VX_FN vx_range vx_range_new(int64_t start, int64_t end, bool incl) {
    uint64_t n;
    bool whole = incl && start == INT64_MIN && end == INT64_MAX;
    if (incl) n = start > end ? 0 : whole ? UINT64_MAX : (uint64_t)end - (uint64_t)start + 1;
    else n = start >= end ? 0 : (uint64_t)end - (uint64_t)start;
    return (vx_range){start, 1, start, end, n, incl, whole};
}

// Returns the position of the last value of [r], which isn't empty.
VX_FN inline uint64_t vx_range_last(vx_range r) { return r.whole ? r.n : r.n - 1; }

// Returns the value at position [k] of [r].
VX_FN inline int64_t vx_range_at(vx_range r, uint64_t k) {
    return (int64_t)((uint64_t)r.first + k * (uint64_t)r.step);
}

VX_FN int64_t vx_range_count(vx_range r, int line) {
    if (r.n > (uint64_t)INT64_MAX) vx_fail(line, "the range has more than int.max values");
    return (int64_t)r.n;
}

// Returns every [by]th value of [r], starting from its first.
VX_FN vx_range vx_range_step(vx_range r, int64_t by, int line) {
    if (by <= 0) vx_fail(line, "a range's step must be more than 0, found %" PRId64, by);
    if (r.n > 0 && by > 1) {
        r.n = vx_range_last(r) / (uint64_t)by + 1;
        r.whole = false;
    }
    uint64_t mag = r.step < 0 ? -(uint64_t)r.step : (uint64_t)r.step, step;
    if (__builtin_mul_overflow(mag, (uint64_t)by, &step) || step > (uint64_t)INT64_MAX) {
        // With one value left the step no longer matters.
        if (r.n > 1) vx_fail(line, "a range's step can't be more than int.max");
        step = mag;
    }
    r.step = r.step < 0 ? -(int64_t)step : (int64_t)step;
    return r;
}

// Returns [r] with its values in the opposite order.
VX_FN vx_range vx_range_reversed(vx_range r) {
    if (r.n > 0) r.first = vx_range_at(r, vx_range_last(r));
    r.step = -r.step;
    return r;
}

VX_FN bool vx_range_contains(vx_range r, int64_t x) {
    if (r.n == 0) return false;
    int64_t a = r.first, b = vx_range_at(r, vx_range_last(r));
    int64_t lo = a < b ? a : b, hi = a < b ? b : a;
    uint64_t step = (uint64_t)(r.step < 0 ? -r.step : r.step);
    return x >= lo && x <= hi && ((uint64_t)x - (uint64_t)lo) % step == 0;
}

// Reports whether [a] and [b] give the same values.
VX_FN bool vx_range_eq(vx_range a, vx_range b) {
    return a.n == b.n && a.whole == b.whole && (a.n == 0 || (a.first == b.first && (a.n == 1 || a.step == b.step)));
}

// Writes into [buf] the range [start]..[end], or ..= when [incl], with
// `.step(step)` where step isn't 1 and `.reversed()` before or after it.
VX_FN int vx_range_form(char *buf, size_t size, int64_t start, int64_t end, bool incl, int64_t step, int reversed) {
    int n = snprintf(buf, size, incl ? "%" PRId64 "..=%" PRId64 : "%" PRId64 "..%" PRId64, start, end);
    if (step == 1 && !reversed) return n;
    char inner[64];
    memcpy(inner, buf, (size_t)n + 1); // gc: atomic: stack
    n = snprintf(buf, size, "(%s)", inner);
    if (reversed == 1) n += snprintf(buf + n, size - (size_t)n, ".reversed()");
    if (step != 1) n += snprintf(buf + n, size - (size_t)n, ".step(%" PRId64 ")", step);
    if (reversed == 2) n += snprintf(buf + n, size - (size_t)n, ".reversed()");
    return n;
}

// Returns code that gives the values of [r]: from the bounds as written
// when one of the forms using them does, otherwise from its first and
// last values.
VX_FN vx_str vx_range_str(vx_range r) {
    char buf[160];
    int64_t step = r.step < 0 ? -r.step : r.step;
    vx_range base = vx_range_new(r.start, r.end, r.incl);
    vx_range forms[2];
    int kinds[2], count = 0;
    if (r.step > 0) {
        forms[count] = vx_range_step(base, step, 0);
        kinds[count++] = 0;
    } else {
        forms[count] = vx_range_reversed(vx_range_step(base, step, 0));
        kinds[count++] = 2;
        forms[count] = vx_range_step(vx_range_reversed(base), step, 0);
        kinds[count++] = 1;
    }
    for (int i = 0; i < count; i++) {
        vx_range f = forms[i];
        if (f.n == r.n && f.whole == r.whole && f.first == r.first && f.step == r.step) {
            return vx_str_new(buf, vx_range_form(buf, sizeof buf, r.start, r.end, r.incl, step, kinds[i]));
        }
    }
    if (r.n == 0) return vx_str_new(buf, vx_range_form(buf, sizeof buf, r.start, r.start, false, 1, 0));
    int64_t last = vx_range_at(r, vx_range_last(r));
    if (r.step > 0) return vx_str_new(buf, vx_range_form(buf, sizeof buf, r.first, last, true, step, 0));
    return vx_str_new(buf, vx_range_form(buf, sizeof buf, last, r.first, true, step, 2));
}

VX_FN vx_list *vx_range_list(vx_range r, int line) {
    int64_t n = vx_range_count(r, line);
    vx_list *l = vx_list_make(sizeof(int64_t), 0, n, NULL, 0);
    for (int64_t k = 0; k < n; k++) ((int64_t *)l->data)[k] = vx_range_at(r, (uint64_t)k);
    l->len = n;
    return l;
}

// Returns the elements of [l] at the positions [r] gives. [what] names
// [l] in the message when [r] reaches outside it.
VX_FN vx_list *vx_slice_range(vx_list *l, vx_range r, int line, const char *what) {
    uint64_t flat = vx_list_mask(l);
    if (r.step == 1) {
        int64_t from = r.first, to = vx_range_at(r, r.n);
        if (from < 0 || from > l->len || (r.n > 0 && to > l->len) || r.n > (uint64_t)l->len) {
            vx_str s = vx_range_str(r);
            vx_fail(line, "range %.*s is out of range for %s of length %" PRId64, (int)s.len, s.ptr, what, l->len);
        }
        return vx_list_make(l->esz, (int64_t)r.n, 0, l->data + from * l->esz, flat);
    }
    int64_t n = vx_range_count(r, line);
    for (int64_t k = 0; k < n; k++) {
        int64_t i = vx_range_at(r, (uint64_t)k);
        if (i < 0 || i >= l->len) {
            vx_str s = vx_range_str(r);
            vx_fail(line, "range %.*s is out of range for %s of length %" PRId64, (int)s.len, s.ptr, what, l->len);
        }
    }
    vx_list *out = vx_list_make(l->esz, 0, n, NULL, flat);
    for (int64_t k = 0; k < n; k++) {
        memcpy(out->data + k * out->esz, l->data + vx_range_at(r, (uint64_t)k) * l->esz, (size_t)l->esz); // gc: atomic: a new list, nothing allocated since
    }
    out->len = n;
    return out;
}

VX_FN vx_list *vx_list_slice_range(vx_list *l, vx_range r, int line) { return vx_slice_range(l, r, line, "a list"); }

// Returns the characters of [s] at the positions [r] gives.
VX_FN vx_str vx_str_slice_range(vx_str s, vx_range r, int line) {
    int64_t len = vx_str_len(s);
    if (r.step == 1) {
        int64_t from = r.first, to = vx_range_at(r, r.n);
        if (from < 0 || from > len || r.n > (uint64_t)len || (r.n > 0 && to > len)) {
            vx_str rs = vx_range_str(r);
            vx_fail(line, "range %.*s is out of range for a string of length %" PRId64, (int)rs.len, rs.ptr, len);
        }
        if (r.n == 0) return VX_LIT("");
        return vx_str_substring(s, from, to, line);
    }
    int64_t n = vx_range_count(r, line);
    int64_t *offs = vx_alloc_text((int64_t)(len + 1) * 8);
    int64_t b = 0;
    for (int64_t i = 0; i < len; i++) {
        offs[i] = b;
        b += vx_utf8_width(s, b);
    }
    offs[len] = s.len;
    int64_t bytes = 0;
    for (int64_t k = 0; k < n; k++) {
        int64_t i = vx_range_at(r, (uint64_t)k);
        if (i < 0 || i >= len) {
            vx_str rs = vx_range_str(r);
            vx_fail(line, "range %.*s is out of range for a string of length %" PRId64, (int)rs.len, rs.ptr, len);
        }
        bytes += offs[i + 1] - offs[i];
    }
    char *buf = vx_alloc_text((int64_t)bytes + 1);
    int64_t at = 0;
    for (int64_t k = 0; k < n; k++) {
        int64_t i = vx_range_at(r, (uint64_t)k);
        memcpy(buf + at, s.ptr + offs[i], (size_t)(offs[i + 1] - offs[i])); // gc: atomic: text
        at += offs[i + 1] - offs[i];
    }
    buf[at] = 0;
    return (vx_str){buf, at};
}

// --- Bytes ---

// Bytes are a list of uint8_t elements, allocated without pointers so the
// collector never scans them.

// Returns new Bytes holding a copy of the [n] bytes at [items].
VX_FN vx_list *vx_bytes_new(int64_t n, const void *items) { return vx_list_make(1, n, 0, items, 0); }

// Returns [n] zero bytes.
VX_FN vx_list *vx_bytes_count(int64_t n, int line) {
    if (n < 0) vx_fail(line, "Bytes(count:) needs a count of 0 or more, found %" PRId64, n);
    vx_list *b = vx_list_make(1, 0, n, NULL, 0);
    // A large object comes zeroed from the system, which hands out its
    // pages only once they are touched.
    if ((size_t)b->cap <= VX_SMALL_MAX) memset(b->data, 0, (size_t)n); // gc: atomic: Bytes
    b->len = n;
    return b;
}

// Returns [v] as a byte, stopping the program when it is outside 0 to 255.
VX_FN inline uint8_t vx_byte(int64_t v, int line) {
    if (__builtin_expect((uint64_t)v > 255, 0)) vx_fail(line, "%" PRId64 " is not a byte; a byte is 0 to 255", v);
    return (uint8_t)v;
}

// Returns the ints of [l] as Bytes.
VX_FN vx_list *vx_bytes_from_list(vx_list *l, int line) {
    vx_list *b = vx_list_make(1, 0, l->len, NULL, 0);
    for (int64_t i = 0; i < l->len; i++) b->data[i] = (char)vx_byte(((int64_t *)l->data)[i], line);
    b->len = l->len;
    return b;
}

__attribute__((noreturn, cold))
VX_FN void vx_bytes_index_fail(vx_list *b, int64_t i, int line) {
    vx_fail(line, "index %" PRId64 " is out of range for Bytes of length %" PRId64, i, b->len);
}

// A pointer to byte [i] of [b], or a stop at [line] when [i] is out of
// range.
#define VX_BYTE(b, i, line) ({ \
    vx_list *vx_byte_b = (b); \
    int64_t vx_byte_i = (i); \
    if (__builtin_expect((uint64_t)vx_byte_i >= (uint64_t)vx_byte_b->len, 0)) vx_bytes_index_fail(vx_byte_b, vx_byte_i, line); \
    (uint8_t *)vx_byte_b->data + vx_byte_i; \
})

VX_FN vx_list *vx_bytes_slice_range(vx_list *b, vx_range r, int line) { return vx_slice_range(b, r, line, "Bytes"); }

VX_FN bool vx_bytes_eq(vx_list *a, vx_list *b) {
    return a == b || (a->len == b->len && memcmp(a->data, b->data, (size_t)a->len) == 0);
}

// Returns the bytes of [b] as a list of ints.
VX_FN vx_list *vx_bytes_list(vx_list *b) {
    vx_list *l = vx_list_make(sizeof(int64_t), 0, b->len, NULL, 0);
    for (int64_t i = 0; i < b->len; i++) ((int64_t *)l->data)[i] = (uint8_t)b->data[i];
    l->len = b->len;
    return l;
}

static const char vx_hex_digits[] = "0123456789abcdef";

// Returns [b] as lowercase hex, two digits a byte.
VX_FN vx_str vx_bytes_hex(vx_list *b) {
    char *buf = vx_alloc_text((int64_t)b->len * 2 + 1);
    for (int64_t i = 0; i < b->len; i++) {
        uint8_t c = (uint8_t)b->data[i];
        buf[2 * i] = vx_hex_digits[c >> 4];
        buf[2 * i + 1] = vx_hex_digits[c & 15];
    }
    buf[2 * b->len] = 0;
    return (vx_str){buf, 2 * b->len};
}

VX_FN int vx_hex_value(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}

// Returns the bytes the hex digits of [s] spell, or NULL when [s] isn't
// pairs of hex digits.
VX_FN vx_list *vx_bytes_from_hex(vx_str s) {
    if (s.len % 2 != 0) return NULL;
    vx_list *b = vx_list_make(1, 0, s.len / 2, NULL, 0);
    for (int64_t i = 0; i < s.len; i += 2) {
        int hi = vx_hex_value(s.ptr[i]), lo = vx_hex_value(s.ptr[i + 1]);
        if (hi < 0 || lo < 0) return NULL;
        b->data[i / 2] = (char)(hi << 4 | lo);
    }
    b->len = s.len / 2;
    return b;
}

// Returns [b] as a string, or a string with a NULL pointer when [b] isn't
// valid UTF-8: overlong forms, surrogates and code points past U+10FFFF
// are rejected.
VX_FN vx_str vx_bytes_utf8(vx_list *b) {
    const unsigned char *p = (const unsigned char *)b->data;
    int64_t n = b->len;
    for (int64_t i = 0; i < n;) {
        int w = vx_utf8_valid(p + i, n - i);
        if (!w) return (vx_str){NULL, 0};
        i += w;
    }
    return vx_str_new(b->data, n);
}

// Returns [b] as printed: its length and its first 32 bytes in hex, such
// as `Bytes(2 bytes: 48 69)`.
VX_FN vx_str vx_bytes_str(vx_list *b) {
    int64_t shown = b->len < 32 ? b->len : 32;
    char *buf = vx_alloc_text((int64_t)(48 + 3 * shown + 6));
    int n = snprintf(buf, 48, "Bytes(%" PRId64 " byte%s", b->len, b->len == 1 ? "" : "s");
    if (shown > 0) buf[n++] = ':';
    for (int64_t i = 0; i < shown; i++) {
        uint8_t c = (uint8_t)b->data[i];
        buf[n++] = ' ';
        buf[n++] = vx_hex_digits[c >> 4];
        buf[n++] = vx_hex_digits[c & 15];
    }
    if (b->len > shown) {
        memcpy(buf + n, " ...", 4); // gc: atomic: text
        n += 4;
    }
    buf[n++] = ')';
    buf[n] = 0;
    return (vx_str){buf, n};
}

static const char vx_base64_digits[] = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

// Returns [b] in standard base64, with padding.
VX_FN vx_str vx_bytes_base64(vx_list *b) {
    const unsigned char *p = (const unsigned char *)b->data;
    int64_t n = b->len, len = (n + 2) / 3 * 4;
    char *buf = vx_alloc_text((int64_t)len + 1);
    int64_t o = 0;
    for (int64_t i = 0; i < n; i += 3) {
        uint32_t v = (uint32_t)p[i] << 16 | (i + 1 < n ? (uint32_t)p[i + 1] << 8 : 0) | (i + 2 < n ? p[i + 2] : 0);
        buf[o++] = vx_base64_digits[v >> 18];
        buf[o++] = vx_base64_digits[v >> 12 & 63];
        buf[o++] = i + 1 < n ? vx_base64_digits[v >> 6 & 63] : '=';
        buf[o++] = i + 2 < n ? vx_base64_digits[v & 63] : '=';
    }
    buf[len] = 0;
    return (vx_str){buf, len};
}

// Returns the bytes the standard base64 text [s] holds, or NULL when it
// isn't base64. Padding may be left out.
VX_FN vx_list *vx_bytes_from_base64(vx_str s) {
    int64_t n = s.len;
    if (n % 4 == 0 && n > 0 && s.ptr[n - 1] == '=') n -= s.ptr[n - 2] == '=' ? 2 : 1;
    if (n % 4 == 1) return NULL;
    vx_list *b = vx_list_make(1, 0, n * 3 / 4, NULL, 0);
    uint32_t acc = 0;
    int bits = 0;
    int64_t o = 0;
    for (int64_t i = 0; i < n; i++) {
        const char *d = memchr(vx_base64_digits, s.ptr[i], 64);
        if (!d) return NULL;
        acc = acc << 6 | (uint32_t)(d - vx_base64_digits);
        bits += 6;
        if (bits >= 8) {
            bits -= 8;
            b->data[o++] = (char)(acc >> bits);
        }
    }
    b->len = o;
    return b;
}

VX_FN vx_list *vx_str_chars(vx_str s) {
    vx_list *l = vx_list_make(sizeof(vx_str), 0, vx_str_len(s), NULL, VX_PM_STR);
    int64_t i = 0;
    while (i < s.len) {
        int64_t j = i + vx_utf8_width(s, i);
        vx_str c = {s.ptr + i, j - i};
        vx_list_push(l, &c);
        i = j;
    }
    return l;
}

// Returns the grapheme clusters of [s].
VX_FN vx_list *vx_str_graphemes(vx_str s) {
    vx_list *l = vx_list_new(sizeof(vx_str), VX_PM_STR, 0, NULL);
    for (int64_t i = 0; i < s.len;) {
        int64_t j = vx_grapheme_end(s, i);
        vx_str g = {s.ptr + i, j - i};
        vx_list_push(l, &g);
        i = j;
    }
    return l;
}

// Returns the lines of [s], without their line endings (\n or \r\n). A
// final line ending doesn't start another line.
VX_FN vx_list *vx_str_lines(vx_str s) {
    vx_list *l = vx_list_new(sizeof(vx_str), VX_PM_STR, 0, NULL);
    int64_t start = 0;
    while (start < s.len) {
        int64_t end = start;
        while (end < s.len && s.ptr[end] != '\n') end++;
        int64_t n = end - start;
        if (n > 0 && s.ptr[start + n - 1] == '\r') n--;
        vx_str line = {s.ptr + start, n};
        vx_list_push(l, &line);
        start = end + 1;
    }
    return l;
}

// --- Maps ---

// How map keys are hashed and compared.
enum { VX_KEY_INT, VX_KEY_BOOL, VX_KEY_STR, VX_KEY_ENUM, VX_KEY_CUSTOM };

// A hash map that keeps insertion order. Entries sit in one array in the
// order they were added, and an index of slots points into it. Removing an
// entry leaves a hole that the next growth compacts away.
//
// Each entry is a hash, a sequence number (0 for a hole), the key and the
// value. Sequence numbers rise with each insertion, so a loop can find its
// place again after compaction moves the entries.
typedef struct {
    int64_t len;       // live entries
    int64_t used;      // entries in the array, holes included
    int64_t cap;       // capacity of the entry array
    int64_t mask;      // index slots minus one
    uint64_t next_seq;
    uint64_t epoch;    // changes whenever compaction moves entries
    int32_t kind, vsz, ksz, esz, voff;
    int32_t frozen;    // set by freeze() and for the maps of constants
    uint64_t emask;    // the layout of an entry
    int32_t *index;    // -1 empty, -2 removed, otherwise an entry number
    char *entries;
    // For VX_KEY_CUSTOM, the generated functions that hash and compare keys.
    uint64_t (*khash)(const void *);
    bool (*keq)(const void *, const void *);
} vx_map;

#define VX_MAP_KEY 16
#define VX_MAP_EMPTY -1
#define VX_MAP_REMOVED -2

VX_FN inline uint64_t vx_mix(uint64_t x) {
    x ^= x >> 30;
    x *= 0xbf58476d1ce4e5b9ULL;
    x ^= x >> 27;
    x *= 0x94d049bb133111ebULL;
    return x ^ (x >> 31);
}

VX_FN uint64_t vx_hash_bytes(const char *p, int64_t n) {
    uint64_t h = 0x9e3779b97f4a7c15ULL ^ (uint64_t)n;
    for (; n >= 8; p += 8, n -= 8) {
        uint64_t w;
        memcpy(&w, p, 8); // gc: atomic: stack
        h = (h ^ vx_mix(w)) * 0x100000001b3ULL;
    }
    uint64_t w = 0;
    if (n > 0) memcpy(&w, p, (size_t)n); // gc: atomic: stack
    return vx_mix(h ^ w);
}

// Combines the hash [h] built so far with the hash [v] of one more value.
VX_FN inline uint64_t vx_hash_add(uint64_t h, uint64_t v) {
    return vx_mix(h ^ (v + 0x9e3779b97f4a7c15ULL + (h << 6) + (h >> 2)));
}

// Hashes a float so that values == calls equal hash the same: 0.0 and -0.0.
VX_FN inline uint64_t vx_hash_float(double v) {
    if (v == 0) v = 0;
    uint64_t bits;
    memcpy(&bits, &v, 8); // gc: atomic: stack
    return vx_mix(bits);
}

VX_FN inline uint64_t vx_key_hash(const vx_map *m, const void *k) {
    switch (m->kind) {
    case VX_KEY_CUSTOM: return m->khash(k);
    case VX_KEY_INT: return vx_mix(*(const uint64_t *)k);
    case VX_KEY_BOOL: return vx_mix(*(const bool *)k);
    case VX_KEY_STR: {
        vx_str s = *(const vx_str *)k;
        return vx_hash_bytes(s.ptr, s.len);
    }
    }
    // Enum keys have no values, so the tag identifies them.
    return vx_mix((uint64_t)**(int32_t *const *)k);
}

VX_FN inline bool vx_key_eq(const vx_map *m, const void *a, const void *b) {
    switch (m->kind) {
    case VX_KEY_CUSTOM: return m->keq(a, b);
    case VX_KEY_INT: return *(const int64_t *)a == *(const int64_t *)b;
    case VX_KEY_BOOL: return *(const bool *)a == *(const bool *)b;
    case VX_KEY_STR: return vx_str_eq(*(const vx_str *)a, *(const vx_str *)b);
    }
    return **(int32_t *const *)a == **(int32_t *const *)b;
}

#define VX_PM_MAP (VX_FIELD(vx_map, entries, 1) | VX_FIELD(vx_map, index, 1))

// Returns a new map with keys of [ksz] bytes laid out as [kmask], and
// values of [vsz] bytes laid out as [vmask].
VX_FN vx_map *vx_map_new(int kind, int ksz, uint64_t kmask, int vsz, uint64_t vmask) {
    vx_map *m = vx_alloc_obj(sizeof(vx_map), VX_PM_MAP);
    m->kind = kind;
    m->ksz = ksz;
    m->vsz = vsz;
    m->voff = VX_MAP_KEY + ((ksz + 7) & ~7);
    m->esz = m->voff + ((vsz + 7) & ~7);
    m->emask = m->esz > 512 ? ~(uint64_t)0 : kmask << (VX_MAP_KEY / 8) | vmask << (m->voff / 8);
    m->next_seq = 1;
    return m;
}

// Returns a new map whose keys [khash] hashes and [keq] compares.
VX_FN vx_map *vx_map_new_custom(uint64_t (*khash)(const void *), bool (*keq)(const void *, const void *), int ksz, uint64_t kmask, int vsz, uint64_t vmask) {
    vx_map *m = vx_map_new(VX_KEY_CUSTOM, ksz, kmask, vsz, vmask);
    m->khash = khash;
    m->keq = keq;
    return m;
}

#define VX_MAP_ENTRY(m, i) ((m)->entries + (size_t)(i) * (size_t)(m)->esz)
#define VX_MAP_SEQ(e) (((uint64_t *)(e))[1])

// Returns the slot of [key], or -1 if it is missing.
VX_FN int64_t vx_map_slot(vx_map *m, const void *key, uint64_t h) {
    if (!m->index) return -1;
    for (size_t i = h & (size_t)m->mask;; i = (i + 1) & (size_t)m->mask) {
        int32_t e = m->index[i];
        if (e == VX_MAP_EMPTY) return -1;
        if (e >= 0) {
            char *ent = VX_MAP_ENTRY(m, e);
            if (*(uint64_t *)ent == h && vx_key_eq(m, ent + VX_MAP_KEY, key)) return (int64_t)i;
        }
    }
}

// Gives [m] room for [cap] entries, at least its live ones: compacts away
// holes and rebuilds the index.
VX_FN void vx_map_resize(vx_map *m, int64_t cap) {
    if (cap > INT32_MAX / 2) vx_fail(0, "map is too big");
    char *entries = cap == m->cap ? m->entries : vx_alloc_t((size_t)(cap * m->esz), m->emask, (size_t)m->esz);
    int64_t n = 0;
    vx_pre_write_range(entries, 0, (size_t)(m->used * m->esz));
    for (int64_t i = 0; i < m->used; i++) {
        char *e = VX_MAP_ENTRY(m, i);
        if (VX_MAP_SEQ(e) == 0) continue;
        if (entries + (size_t)n * (size_t)m->esz != e) memmove(entries + (size_t)n * (size_t)m->esz, e, (size_t)m->esz);
        n++;
    }
    if (n != m->used) m->epoch++;
    if (entries == m->entries) memset(VX_MAP_ENTRY(m, n), 0, (size_t)((m->used - n) * m->esz)); // gc: atomic: pre-written above as entries
    vx_pre_write(m);
    m->entries = entries;
    vx_remember(m);
    m->used = n;
    m->cap = cap;
    size_t slots = 16;
    while (slots < (size_t)cap * 2) slots *= 2;
    int32_t *index = vx_alloc_atomic(slots * sizeof(int32_t));
    memset(index, 0xff, slots * sizeof(int32_t)); // gc: atomic: the index holds numbers
    vx_pre_write(m);
    m->index = index;
    m->mask = (int64_t)slots - 1;
    for (int64_t i = 0; i < n; i++) {
        size_t s = *(uint64_t *)VX_MAP_ENTRY(m, i) & (size_t)m->mask;
        while (m->index[s] != VX_MAP_EMPTY) s = (s + 1) & (size_t)m->mask;
        m->index[s] = (int32_t)i;
    }
    vx_remember(m);
}

// Makes room for one more entry: compacts away holes, and doubles the
// capacity unless compaction alone frees enough.
VX_FN void vx_map_grow(vx_map *m) {
    vx_map_resize(m, m->cap == 0 ? 8 : (m->len * 2 > m->cap ? m->cap * 2 : m->cap));
}

// Returns the new, empty map [m] with room for [n] entries, so filling it
// allocates nothing more.
VX_FN vx_map *vx_map_room(vx_map *m, int64_t n) {
    if (n > 0) vx_map_resize(m, n < 8 ? 8 : n);
    return m;
}

// Returns a pointer to the value of [key], or NULL if it is missing.
VX_FN inline void *vx_map_find(vx_map *m, const void *key) {
    int64_t s = vx_map_slot(m, key, vx_key_hash(m, key));
    return s < 0 ? NULL : VX_MAP_ENTRY(m, m->index[s]) + m->voff;
}

// Returns a pointer to the value of [key], adding the key with a zero value
// at the end when it is missing.
VX_FN void *vx_map_set(vx_map *m, const void *key) {
    uint64_t h = vx_key_hash(m, key);
    int64_t s = vx_map_slot(m, key, h);
    if (s >= 0) {
        // The caller writes the value next, with nothing allocated between.
        vx_pre_write(m->entries);
        vx_remember(m->entries);
        return VX_MAP_ENTRY(m, m->index[s]) + m->voff;
    }
    if (m->used == m->cap) vx_map_grow(m);
    size_t i = h & (size_t)m->mask;
    while (m->index[i] >= 0) i = (i + 1) & (size_t)m->mask;
    char *e = VX_MAP_ENTRY(m, m->used);
    vx_pre_write_range(m->entries, (size_t)(e - m->entries), (size_t)(e - m->entries) + (size_t)m->esz);
    ((uint64_t *)e)[0] = h;
    VX_MAP_SEQ(e) = m->next_seq++;
    memcpy(e + VX_MAP_KEY, key, (size_t)m->ksz);
    m->index[i] = (int32_t)m->used++;
    m->len++;
    vx_remember(m->entries);
    return e + m->voff;
}

// Removes [key], copying its value to [out]. Returns false if it was
// missing.
VX_FN bool vx_map_remove(vx_map *m, const void *key, void *out) {
    int64_t s = vx_map_slot(m, key, vx_key_hash(m, key));
    if (s < 0) return false;
    char *e = VX_MAP_ENTRY(m, m->index[s]);
    memcpy(out, e + m->voff, (size_t)m->vsz); // gc: atomic: out is the caller's local
    vx_pre_write_range(m->entries, (size_t)(e - m->entries), (size_t)(e - m->entries) + (size_t)m->esz);
    memset(e, 0, (size_t)m->esz);
    m->index[s] = VX_MAP_REMOVED;
    m->len--;
    return true;
}

// Removes every entry of [m], keeping its capacity. A loop over it then
// ends, since the entries it would visit are gone.
VX_FN void vx_map_clear(vx_map *m) {
    if (m->used == 0) return;
    vx_pre_write_range(m->entries, 0, (size_t)(m->used * m->esz));
    memset(m->entries, 0, (size_t)(m->used * m->esz));
    memset(m->index, 0xff, (size_t)(m->mask + 1) * sizeof(int32_t)); // gc: atomic: the index holds numbers
    m->used = 0;
    m->len = 0;
    m->epoch++;
}

// The position of a loop over a map. It visits the entries that existed
// when the loop started, in order, skipping ones removed since.
typedef struct {
    int64_t i;
    uint64_t last, limit, epoch;
} vx_map_iter;

VX_FN inline vx_map_iter vx_map_iter_new(vx_map *m) {
    return (vx_map_iter){0, 0, m->next_seq, m->epoch};
}

// Returns the next entry of the loop, or NULL when it is done.
VX_FN inline char *vx_map_next(vx_map *m, vx_map_iter *it) {
    if (__builtin_expect(it->epoch != m->epoch, 0)) {
        // Entries moved: continue after the last one visited.
        it->i = 0;
        while (it->i < m->used && VX_MAP_SEQ(VX_MAP_ENTRY(m, it->i)) <= it->last) it->i++;
        it->epoch = m->epoch;
    }
    while (it->i < m->used) {
        char *e = VX_MAP_ENTRY(m, it->i++);
        uint64_t seq = VX_MAP_SEQ(e);
        if (seq == 0) continue;
        if (seq >= it->limit) return NULL;
        it->last = seq;
        return e;
    }
    return NULL;
}

// Returns the keys of [m], or its values when [values] is set, in order.
VX_FN vx_list *vx_map_list(vx_map *m, bool values) {
    uint64_t mask = m->esz > 512 ? ~(uint64_t)0 : m->emask >> ((values ? m->voff : VX_MAP_KEY) / 8);
    int64_t esz = values ? m->vsz : m->ksz;
    if (esz <= 512) mask &= VX_ONES(esz);
    vx_list *l = vx_list_make(esz, 0, m->len, NULL, mask);
    for (int64_t i = 0; i < m->used; i++) {
        char *e = VX_MAP_ENTRY(m, i);
        if (VX_MAP_SEQ(e) != 0) vx_list_push(l, e + (values ? m->voff : VX_MAP_KEY));
    }
    return l;
}

// Sets every entry of [src] in [m], in insertion order.
VX_FN void vx_map_merge(vx_map *m, vx_map *src) {
    for (int64_t i = 0; i < src->used; i++) {
        char *e = VX_MAP_ENTRY(src, i);
        if (VX_MAP_SEQ(e) == 0) continue;
        char *slot = vx_map_set(m, e + VX_MAP_KEY);
        vx_pre_write(slot);
        memcpy(slot, e + src->voff, (size_t)src->vsz);
    }
}

VX_FN vx_map *vx_map_freeze(vx_map *m) {
    m->frozen = 1;
    return m;
}

// Returns [m], failing at [line] if it is part of a constant.
VX_FN inline vx_map *vx_map_mut(vx_map *m, int line) {
    if (__builtin_expect(m->frozen, 0)) vx_fail(line, "can't change a frozen map; change a copy made with .copy()");
    return m;
}

VX_FN vx_map *vx_map_copy(vx_map *src) {
    vx_map *m = vx_map_new(src->kind, src->ksz, 0, src->vsz, 0);
    m->emask = src->emask;
    m->khash = src->khash;
    m->keq = src->keq;
    vx_map_merge(m, src);
    return m;
}

// --- Sets ---

// A set is a map whose entries have keys and no values.

// Returns a new, empty set that hashes and compares like [s].
VX_FN vx_map *vx_set_like(vx_map *s) {
    vx_map *m = vx_map_new(s->kind, s->ksz, 0, 0, 0);
    m->emask = s->emask;
    m->khash = s->khash;
    m->keq = s->keq;
    return m;
}

// Adds every item of [l] to [s], in order, and returns [s].
VX_FN vx_map *vx_set_add_list(vx_map *s, vx_list *l) {
    for (int64_t i = 0; i < l->len; i++) vx_map_set(s, (char *)l->data + (size_t)i * (size_t)s->ksz);
    return s;
}

// Returns [s], failing at [line] if it is part of a constant.
VX_FN inline vx_map *vx_set_mut(vx_map *s, int line) {
    if (__builtin_expect(s->frozen, 0)) vx_fail(line, "can't change a frozen set; change a copy made with .copy()");
    return s;
}

// Adds [x] to [s]. Returns false if it was already there.
VX_FN inline bool vx_set_insert(vx_map *s, const void *x) {
    int64_t n = s->len;
    vx_map_set(s, x);
    return s->len != n;
}

// Removes [x] from [s]. Returns false if it wasn't there.
VX_FN inline bool vx_set_remove(vx_map *s, const void *x) {
    char none;
    return vx_map_remove(s, x, &none);
}

// Returns the items of [a] that are in [b] when [keep] is set, or that
// aren't when it is clear, in the order of [a].
VX_FN vx_map *vx_set_filter(vx_map *a, vx_map *b, bool keep) {
    vx_map *m = vx_set_like(a);
    for (int64_t i = 0; i < a->used; i++) {
        char *e = VX_MAP_ENTRY(a, i);
        if (VX_MAP_SEQ(e) != 0 && (vx_map_find(b, e + VX_MAP_KEY) != NULL) == keep) vx_map_set(m, e + VX_MAP_KEY);
    }
    return m;
}

VX_FN vx_map *vx_set_union(vx_map *a, vx_map *b) {
    vx_map *m = vx_map_copy(a);
    vx_map_merge(m, b);
    return m;
}

// Reports whether every item of [a] is in [b].
VX_FN bool vx_set_subset(vx_map *a, vx_map *b) {
    if (a->len > b->len) return false;
    for (int64_t i = 0; i < a->used; i++) {
        char *e = VX_MAP_ENTRY(a, i);
        if (VX_MAP_SEQ(e) != 0 && !vx_map_find(b, e + VX_MAP_KEY)) return false;
    }
    return true;
}

VX_FN inline bool vx_set_eq(vx_map *a, vx_map *b) {
    return a == b || (a->len == b->len && vx_set_subset(a, b));
}

// --- Conversions ---

// Returns how a value of a C type called [name] at [p] is shown.
__attribute__((unused))
VX_FN vx_str vx_handle_str(const char *name, void *p) {
    char buf[128];
    // Not %p, which Windows prints without the 0x.
    int n = p ? snprintf(buf, sizeof buf, "<%s 0x%" PRIxPTR ">", name, (uintptr_t)p) : snprintf(buf, sizeof buf, "<%s null>", name);
    return vx_str_new(buf, n < (int)sizeof buf ? n : (int)sizeof buf - 1);
}

// Returns how the value [v] owning a C pointer prints.
__attribute__((unused))
VX_FN vx_str vx_res_str(const char *name, void *v) {
    vx_res *r = v;
    if (r && !r->ptr) {
        char buf[128];
        int n = snprintf(buf, sizeof buf, "<%s closed>", name);
        return vx_str_new(buf, n < (int)sizeof buf ? n : (int)sizeof buf - 1);
    }
    return vx_handle_str(name, r ? r->ptr : NULL);
}

VX_FN vx_str vx_int_str(int64_t v) {
    char buf[24];
    int n = snprintf(buf, sizeof buf, "%" PRId64, v);
    return vx_str_new(buf, n);
}

// The bytes a buffer needs to hold a finite float as [vx_float_fmt]
// writes it. The longest, such as -2.2250738585072014e-308 and
// -0.000012345678901234568, take 24 and a terminating zero.
#define VX_FLOAT_LEN 32

// Writes finite [v] as [vx_float_str] shows it into [buf], which holds
// [VX_FLOAT_LEN] bytes, and returns its length.
VX_FN int vx_float_fmt(char *buf, double v) {
    int prec = 1;
    for (; prec < 17; prec++) {
        snprintf(buf, VX_FLOAT_LEN, "%.*e", prec - 1, v);
        if (strtod(buf, NULL) == v) break;
    }
    snprintf(buf, VX_FLOAT_LEN, "%.*e", prec - 1, v);
    int exp10 = atoi(strchr(buf, 'e') + 1);
    int n;
    if (exp10 >= -5 && exp10 < 17) {
        int decimals = prec - 1 - exp10;
        n = snprintf(buf, VX_FLOAT_LEN, "%.*f", decimals > 0 ? decimals : 0, v);
    } else {
        n = snprintf(buf, VX_FLOAT_LEN, "%.*g", prec, v);
    }
    if (!strpbrk(buf, ".e")) {
        buf[n++] = '.';
        buf[n++] = '0';
        buf[n] = 0;
    }
    return n;
}

// Formats [v] with the fewest digits that read back as the same value,
// always showing a decimal point: 2.5, 10.0, 0.001. Very large or small
// values use an exponent: 1e+20, 1e-07.
VX_FN vx_str vx_float_str(double v) {
    if (isnan(v)) return VX_LIT("nan");
    if (isinf(v)) return v > 0 ? VX_LIT("inf") : VX_LIT("-inf");
    char buf[VX_FLOAT_LEN];
    return vx_str_new(buf, vx_float_fmt(buf, v));
}

// Like [vx_int_str], but writes the digits into [buf], which holds 24
// bytes, instead of allocating.
VX_FN vx_str vx_int_in(char *buf, int64_t v) {
    return (vx_str){buf, snprintf(buf, 24, "%" PRId64, v)};
}

// Like [vx_float_str], but writes the digits into [buf], which holds
// [VX_FLOAT_LEN] bytes, instead of allocating.
VX_FN vx_str vx_float_in(char *buf, double v) {
    if (isnan(v) || isinf(v)) return vx_float_str(v);
    return (vx_str){buf, vx_float_fmt(buf, v)};
}

VX_FN vx_str vx_bool_str(bool v) { return v ? VX_LIT("true") : VX_LIT("false"); }

// Writes [s] in quotes with escapes into [buf], which holds at least
// `6 * s.len + 2` bytes, and returns the length written. Other control
// characters are written as `\u{...}`.
VX_FN int64_t vx_quote_into(char *buf, vx_str s) {
    int64_t n = 0;
    buf[n++] = '"';
    for (int64_t i = 0; i < s.len; i++) {
        char c = s.ptr[i];
        switch (c) {
        case '"': buf[n++] = '\\'; buf[n++] = '"'; break;
        case '\\': buf[n++] = '\\'; buf[n++] = '\\'; break;
        case '\n': buf[n++] = '\\'; buf[n++] = 'n'; break;
        case '\t': buf[n++] = '\\'; buf[n++] = 't'; break;
        case '\r': buf[n++] = '\\'; buf[n++] = 'r'; break;
        default:
            if ((unsigned char)c < 0x20 || c == 0x7f) {
                static const char hex[] = "0123456789abcdef";
                buf[n++] = '\\'; buf[n++] = 'u'; buf[n++] = '{';
                if ((unsigned char)c >= 0x10) buf[n++] = hex[(unsigned char)c >> 4];
                buf[n++] = hex[c & 0xf]; buf[n++] = '}';
            } else {
                buf[n++] = c;
            }
        }
    }
    buf[n++] = '"';
    return n;
}

// Returns [s] in quotes with escapes, as shown inside lists and structs.
VX_FN vx_str vx_str_quote(vx_str s) {
    char *buf = vx_alloc_text((int64_t)s.len * 6 + 3);
    return (vx_str){buf, vx_quote_into(buf, s)};
}

// --- Showing values ---
//
// A value is shown by writing it, and everything inside it, into one
// growing buffer that becomes a string at the end, so showing takes time in
// proportion to the text. The text holds no pointers, so it is allocated
// atomic; the [vx_buf] itself lives on the stack, where the collector finds
// its pointer.

// Text being built up for a shown value.
typedef struct {
    char *ptr;
    int64_t len, cap;
} vx_buf;

// Returns where [n] more bytes go in [b], growing it if needed.
VX_FN char *vx_buf_reserve(vx_buf *b, int64_t n) {
    if (b->len + n > b->cap) {
        int64_t cap = b->cap ? b->cap * 2 : 64;
        while (cap < b->len + n) cap *= 2;
        char *p = vx_alloc_text((int64_t)cap + 1);
        if (b->len > 0) memcpy(p, b->ptr, (size_t)b->len); // gc: atomic: text
        b->ptr = p;
        b->cap = cap;
    }
    return b->ptr + b->len;
}

VX_FN void vx_buf_add(vx_buf *b, vx_str s) {
    if (s.len == 0) return;
    memcpy(vx_buf_reserve(b, s.len), s.ptr, (size_t)s.len); // gc: atomic: text
    b->len += s.len;
}

VX_FN void vx_buf_int(vx_buf *b, int64_t v) {
    char *p = vx_buf_reserve(b, 24);
    b->len += snprintf(p, 24, "%" PRId64, v);
}

VX_FN void vx_buf_float(vx_buf *b, double v) {
    if (isnan(v) || isinf(v)) {
        vx_buf_add(b, vx_float_str(v));
        return;
    }
    char buf[VX_FLOAT_LEN];
    vx_buf_add(b, (vx_str){buf, vx_float_fmt(buf, v)});
}

VX_FN void vx_buf_quote(vx_buf *b, vx_str s) {
    b->len += vx_quote_into(vx_buf_reserve(b, s.len * 6 + 2), s);
}

// Returns the text of [b] as a string.
VX_FN vx_str vx_buf_done(vx_buf *b) {
    if (b->len == 0) return VX_LIT("");
    b->ptr[b->len] = 0;
    return (vx_str){b->ptr, b->len};
}

// Copies [s] into a NUL-terminated buffer, trimming surrounding spaces, and
// stores the trimmed length in [len].
VX_FN char *vx_cstr_trim(vx_str s, int64_t *len) {
    int64_t a = 0, b = s.len;
    while (a < b && (s.ptr[a] == ' ' || s.ptr[a] == '\t' || s.ptr[a] == '\n' || s.ptr[a] == '\r')) a++;
    while (b > a && (s.ptr[b - 1] == ' ' || s.ptr[b - 1] == '\t' || s.ptr[b - 1] == '\n' || s.ptr[b - 1] == '\r')) b--;
    char *buf = vx_alloc_text((int64_t)(b - a) + 1);
    memcpy(buf, s.ptr + a, (size_t)(b - a)); // gc: atomic: text
    buf[b - a] = '\0';
    *len = b - a;
    return buf;
}

VX_FN void vx_check_radix(int64_t radix, int line) {
    if (radix < 2 || radix > 36) vx_fail(line, "radix %" PRId64 " is outside 2 to 36", radix);
}

// The value of digit [c] in bases up to 36, or 36 if it isn't one.
VX_FN int vx_digit(char c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'z') return c - 'a' + 10;
    if (c >= 'A' && c <= 'Z') return c - 'A' + 10;
    return 36;
}

// Parses [s], with surrounding spaces and an optional sign, as an int in
// [radix]. Returns 0 on success, 1 if it isn't a number and 2 if it doesn't
// fit in an int.
VX_FN int vx_parse_int(vx_str s, int64_t radix, int64_t *out) {
    int64_t a = 0, b = s.len;
    while (a < b && (s.ptr[a] == ' ' || s.ptr[a] == '\t' || s.ptr[a] == '\n' || s.ptr[a] == '\r')) a++;
    while (b > a && (s.ptr[b - 1] == ' ' || s.ptr[b - 1] == '\t' || s.ptr[b - 1] == '\n' || s.ptr[b - 1] == '\r')) b--;
    bool neg = a < b && s.ptr[a] == '-';
    if (a < b && (s.ptr[a] == '-' || s.ptr[a] == '+')) a++;
    if (a == b) return 1;
    // Accumulates the negative value, which reaches INT64_MIN.
    int64_t v = 0;
    bool big = false;
    for (int64_t i = a; i < b; i++) {
        int d = vx_digit(s.ptr[i]);
        if (d >= radix) return 1;
        if (!big && (__builtin_mul_overflow(v, radix, &v) || __builtin_sub_overflow(v, d, &v))) big = true;
    }
    if (big || (!neg && v == INT64_MIN)) return 2;
    *out = neg ? v : -v;
    return 0;
}

VX_FN int64_t vx_str_to_int(vx_str s, int line) {
    int64_t v;
    switch (vx_parse_int(s, 10, &v)) {
    case 1: vx_fail(line, "can't convert \"%.*s\" to int", (int)s.len, s.ptr);
    case 2: {
        int64_t n;
        vx_fail(line, "can't convert \"%s\" to int: the number is too big", vx_cstr_trim(s, &n));
    }
    }
    return v;
}

VX_FN bool vx_int_parse(vx_str s, int64_t radix, int line, int64_t *out) {
    vx_check_radix(radix, line);
    *out = 0;
    return vx_parse_int(s, radix, out) == 0;
}

// Parses [s], with surrounding spaces, as a decimal float into [out];
// unlike strtod, hex, nan and inf aren't accepted, nor values too big for
// a float.
VX_FN bool vx_parse_float(vx_str s, double *out) {
    int64_t n;
    char *c = vx_cstr_trim(s, &n), *end;
    bool digit = false;
    for (int64_t i = 0; i < n; i++) {
        if (c[i] >= '0' && c[i] <= '9') digit = true;
        else if (!strchr(".eE+-", c[i]) || c[i] == 0) return false;
    }
    if (!digit) return false;
    double v = strtod(c, &end);
    if (end != c + n || isinf(v)) return false;
    *out = v;
    return true;
}

VX_FN double vx_str_to_float(vx_str s, int line) {
    double v;
    if (!vx_parse_float(s, &v)) vx_fail(line, "can't convert \"%.*s\" to float", (int)s.len, s.ptr);
    return v;
}

VX_FN bool vx_float_parse(vx_str s, double *out) {
    *out = 0;
    return vx_parse_float(s, out);
}

// Returns [v] in [radix], with lowercase letters for digits past 9.
VX_FN vx_str vx_int_str_radix(int64_t v, int64_t radix, int line) {
    vx_check_radix(radix, line);
    char tmp[66];
    int n = 0;
    uint64_t u = v < 0 ? 0 - (uint64_t)v : (uint64_t)v;
    do {
        tmp[n++] = "0123456789abcdefghijklmnopqrstuvwxyz"[u % (uint64_t)radix];
        u /= (uint64_t)radix;
    } while (u);
    if (v < 0) tmp[n++] = '-';
    char *buf = vx_alloc_text((int64_t)n);
    for (int i = 0; i < n; i++) buf[i] = tmp[n - 1 - i];
    return (vx_str){buf, n};
}

// Returns [v] with exactly [digits] digits after the point. A value exactly
// halfway rounds away from zero, as in Dart and JavaScript, where printf
// would round it to even.
VX_FN vx_str vx_float_fixed(double v, int64_t digits, int line) {
    if (digits < 0 || digits > 20) vx_fail(line, "toFixed(%" PRId64 "): the digits must be 0 to 20", digits);
    if (isnan(v) || isinf(v)) return vx_float_str(v);
    int d = (int)digits;
    // The exact digits of |v|, after a '-' slot and a '0' slot for a carry.
    int n = snprintf(NULL, 0, "%.*f", d + 40, fabs(v));
    char *buf = vx_alloc_text((int64_t)n + 3);
    snprintf(buf + 2, (size_t)n + 1, "%.*f", d + 40, fabs(v));
    char *dot = strchr(buf + 2, '.'), *cut = dot + 1 + d;
    bool tie = *cut == '5';
    for (char *p = cut + 1; tie && *p; p++) tie = *p == '0';
    if (!tie) {
        n = snprintf(NULL, 0, "%.*f", d, v);
        char *out = vx_alloc_text((int64_t)n + 1);
        snprintf(out, (size_t)n + 1, "%.*f", d, v);
        return (vx_str){out, n};
    }
    char *end = d == 0 ? dot : cut;
    buf[1] = '0';
    for (char *p = end - 1;; p--) {
        if (*p == '.') continue;
        if (*p != '9') {
            (*p)++;
            break;
        }
        *p = '0';
    }
    char *start = buf[1] == '0' ? buf + 2 : buf + 1;
    if (signbit(v)) *--start = '-';
    return (vx_str){start, end - start};
}

// --- Format specs ---

// The flags of a format spec, such as `{n:+,}`.
enum { VX_FMT_PLUS = 1, VX_FMT_ALT = 2, VX_FMT_UPPER = 4, VX_FMT_COMMA = 8, VX_FMT_ZERO = 16 };

// Returns the sign, [prefix] and [digits] of a number as one string, with
// thousands separators in the leading digits and zeros after the prefix up
// to [width] when [flags] ask for them.
VX_FN vx_str vx_fmt_num(bool neg, const char *prefix, vx_str digits, int flags, int64_t width) {
    int64_t lead = 0;
    while (lead < digits.len && digits.ptr[lead] >= '0' && digits.ptr[lead] <= '9') lead++;
    char sign = neg ? '-' : (flags & VX_FMT_PLUS) ? '+' : 0;
    int64_t plen = (int64_t)strlen(prefix);
    // Zero padding adds digits to the whole part, so separators go between
    // them too, as in 0,001,234; a separator never comes first.
    int64_t whole = lead, room = width - (sign != 0) - plen - (digits.len - lead);
    if (flags & VX_FMT_ZERO) {
        while (whole + ((flags & VX_FMT_COMMA) ? (whole - 1) / 3 : 0) < room) whole++;
    }
    int64_t zeros = whole - lead;
    bool comma = (flags & VX_FMT_COMMA) && whole > 3;
    int64_t n = (sign != 0) + plen + zeros + digits.len + (comma ? (whole - 1) / 3 : 0);
    char *buf = vx_alloc_text((int64_t)n), *p = buf;
    if (sign) *p++ = sign;
    memcpy(p, prefix, (size_t)plen); // gc: atomic: text
    p += plen;
    for (int64_t i = 0; i < whole; i++) {
        if (comma && i > 0 && (whole - i) % 3 == 0) *p++ = ',';
        *p++ = i < zeros ? '0' : digits.ptr[i - zeros];
    }
    memcpy(p, digits.ptr + lead, (size_t)(digits.len - lead)); // gc: atomic: text
    return (vx_str){buf, n};
}

// Formats [v] in [base] for a format spec such as `{n:#x}` or `{n:+05}`.
VX_FN vx_str vx_fmt_int(int64_t v, int base, int flags, int64_t width) {
    const char *letters = flags & VX_FMT_UPPER ? "0123456789ABCDEF" : "0123456789abcdef";
    char tmp[64];
    int n = 0;
    uint64_t u = v < 0 ? 0 - (uint64_t)v : (uint64_t)v;
    do {
        tmp[63 - n++] = letters[u % (uint64_t)base];
        u /= (uint64_t)base;
    } while (u);
    const char *prefix = "";
    if (flags & VX_FMT_ALT) prefix = base == 16 ? "0x" : base == 2 ? "0b" : "0o";
    return vx_fmt_num(v < 0, prefix, (vx_str){tmp + 64 - n, n}, flags, width);
}

// Pads [s] with [fill] to [width] characters, keeping it on the side that
// [align] names: '<', '>' or '^', where an odd padding leans right.
VX_FN vx_str vx_fmt_pad(vx_str s, int64_t width, char align, const char *fill) {
    int64_t chars = vx_str_len(s);
    if (chars >= width) return s;
    int64_t pad = width - chars, left = align == '>' ? pad : align == '^' ? pad / 2 : 0;
    int64_t flen = (int64_t)strlen(fill);
    char *buf = vx_alloc_text((int64_t)(s.len + pad * flen)), *p = buf;
    for (int64_t i = 0; i < left; i++, p += flen) memcpy(p, fill, (size_t)flen); // gc: atomic: text
    memcpy(p, s.ptr, (size_t)s.len); // gc: atomic: text
    p += s.len;
    for (int64_t i = left; i < pad; i++, p += flen) memcpy(p, fill, (size_t)flen); // gc: atomic: text
    return (vx_str){buf, s.len + pad * flen};
}

// Formats [v] for a format spec such as `{x:.2}` or `{x:+08,}`, with
// [precision] digits after the point, rounded as by `toFixed`, or as
// printed when it is negative. Nan and infinity pad with spaces.
VX_FN vx_str vx_fmt_float(double v, int64_t precision, int flags, int64_t width) {
    if (isnan(v) || isinf(v)) {
        vx_str s = vx_fmt_num(v < 0, "", isnan(v) ? VX_LIT("nan") : VX_LIT("inf"), isnan(v) ? 0 : flags & VX_FMT_PLUS, 0);
        return flags & VX_FMT_ZERO ? vx_fmt_pad(s, width, '>', " ") : s;
    }
    vx_str digits = precision < 0 ? vx_float_str(fabs(v)) : vx_float_fixed(fabs(v), precision, 0);
    return vx_fmt_num(signbit(v), "", digits, flags, width);
}

// Formats the int [v] for a format spec with a precision, such as
// `{n:.2}`: its exact digits, then [precision] zeros after the point.
VX_FN vx_str vx_fmt_int_fixed(int64_t v, int64_t precision, int flags, int64_t width) {
    char tmp[24];
    int n = snprintf(tmp, sizeof tmp, "%" PRIu64, v < 0 ? 0 - (uint64_t)v : (uint64_t)v);
    char *digits = vx_alloc_text((int64_t)(n + 1 + precision));
    memcpy(digits, tmp, (size_t)n); // gc: atomic: text
    if (precision > 0) {
        digits[n++] = '.';
        memset(digits + n, '0', (size_t)precision); // gc: atomic: text
        n += (int)precision;
    }
    return vx_fmt_num(v < 0, "", (vx_str){digits, n}, flags, width);
}

VX_FN int64_t vx_float_to_int(double v, int line) {
    if (isnan(v) || v >= 9223372036854775808.0 || v < -9223372036854775808.0) {
        vx_str f = vx_float_str(v);
        vx_fail(line, "can't convert %.*s to int: it's out of range", (int)f.len, f.ptr);
    }
    return (int64_t)v;
}

// --- Errors ---

// Stops the program after an error passed up out of main.
// [err] is the error itself, which shows where it was thrown if it is
// the last one thrown.
__attribute__((noreturn))
VX_FN void vx_uncaught(vx_str message, void *err) {
    vx_test_mark_fatal();
    fflush(stdout);
    char *msg = malloc((size_t)message.len + 1);
    if (msg) {
        memcpy(msg, message.ptr, (size_t)message.len); // gc: atomic: malloc text
        msg[message.len] = 0;
    }
    static const vx_trace_buf none;
    bool known = err && err == vx_thrown;
    vx_fatal(msg ? msg : "out of memory", vx_thrown_line, known, known ? &vx_thrown_trace : &none, known);
}

// --- Arithmetic ---

__attribute__((noreturn, cold, noinline))
VX_FN void vx_overflow(int64_t a, char op, int64_t b, int line) {
    vx_fail(line, "integer overflow: %" PRId64 " %c %" PRId64 " doesn't fit in an int; use &%c to wrap around", a, op, b, op);
}

// Checked int arithmetic. The overflow test is a single flag check after
// the instruction, and the failure path is kept out of the hot code.
VX_FN inline int64_t vx_add(int64_t a, int64_t b, int line) {
    int64_t r;
    if (__builtin_expect(__builtin_add_overflow(a, b, &r), 0)) vx_overflow(a, '+', b, line);
    return r;
}

VX_FN inline int64_t vx_sub(int64_t a, int64_t b, int line) {
    int64_t r;
    if (__builtin_expect(__builtin_sub_overflow(a, b, &r), 0)) vx_overflow(a, '-', b, line);
    return r;
}

VX_FN inline int64_t vx_mul(int64_t a, int64_t b, int line) {
    // With a constant factor, two comparisons against precomputed limits
    // are cheaper than a full overflow test (which needs smulh on arm64).
    if (__builtin_constant_p(b) && b > 0) {
        if (__builtin_expect(a > INT64_MAX / b || a < INT64_MIN / b, 0)) vx_overflow(a, '*', b, line);
        return a * b;
    }
    if (__builtin_constant_p(a) && a > 0) {
        if (__builtin_expect(b > INT64_MAX / a || b < INT64_MIN / a, 0)) vx_overflow(a, '*', b, line);
        return a * b;
    }
    int64_t r;
    if (__builtin_expect(__builtin_mul_overflow(a, b, &r), 0)) vx_overflow(a, '*', b, line);
    return r;
}

VX_FN inline int64_t vx_neg(int64_t a, int line) {
    if (__builtin_expect(a == INT64_MIN, 0)) vx_fail(line, "integer overflow: -(%" PRId64 ") doesn't fit in an int", a);
    return -a;
}

// Wrapping arithmetic for &+, &- and &*.
#define VX_WRAP(a, op, b) ((int64_t)((uint64_t)(a) op (uint64_t)(b)))

VX_FN int64_t vx_div(int64_t a, int64_t b, int line) {
    if (b == 0) vx_fail(line, "division by zero");
    if (b == -1) {
        if (a == INT64_MIN) vx_fail(line, "integer overflow: %" PRId64 " / -1 doesn't fit in an int", a);
        return -a;
    }
    return a / b;
}

VX_FN int64_t vx_mod(int64_t a, int64_t b, int line) {
    if (b == 0) vx_fail(line, "division by zero in %%");
    if (b == -1) return 0;
    return a % b;
}

// Bits shifted out of the top are lost, as in Swift and Go; `>>` copies the
// sign bit in.
#define VX_SHL(a, b) ((int64_t)((uint64_t)(a) << (b)))

VX_FN int64_t vx_shl(int64_t a, int64_t b, int line) {
    if ((uint64_t)b > 63) vx_fail(line, "shift by %" PRId64 ", outside 0 to 63", b);
    return VX_SHL(a, b);
}

VX_FN int64_t vx_shr(int64_t a, int64_t b, int line) {
    if ((uint64_t)b > 63) vx_fail(line, "shift by %" PRId64 ", outside 0 to 63", b);
    return a >> b;
}

// --- Input and output ---

#ifdef _WIN32
// Stops the program once standard output is a closed pipe, as SIGPIPE
// does elsewhere, with the status a shell shows for that.
#define VX_CHECK_OUT() do { \
    if (ferror(stdout) && (GetLastError() == ERROR_NO_DATA || GetLastError() == ERROR_BROKEN_PIPE)) _exit(128 + 13); \
} while (0)
#else
#define VX_CHECK_OUT() ((void)0)
#endif

// Set when standard output passes each line on as soon as it ends.
VX_DATA bool vx_out_lines;

// Makes standard output line-buffered, so a program reading it through a
// pipe sees each line when it is printed. It stays fully buffered for a
// regular file, which nobody watches line by line and which takes many
// lines a write that way.
VX_FN void vx_out_init(void) {
#if defined(VX_FREESTANDING)
    // A board writes each byte to its serial port as it comes.
#elif defined(_WIN32)
    vx_out_lines = GetFileType(GetStdHandle(STD_OUTPUT_HANDLE)) != FILE_TYPE_DISK;
#else
    struct stat st;
    vx_out_lines = fstat(1, &st) != 0 || !S_ISREG(st.st_mode);
    if (vx_out_lines) setvbuf(stdout, NULL, _IOLBF, BUFSIZ);
#endif
}

// Passes on the lines printed so far when standard output is
// line-buffered. The Windows C library has no line buffering, so it is
// done here; elsewhere the C library does it.
#ifdef _WIN32
#define VX_LINE_DONE() do { if (vx_out_lines) fflush(stdout); } while (0)
#else
#define VX_LINE_DONE() ((void)0)
#endif

VX_FN void vx_write(vx_str s) {
    fwrite(s.ptr, 1, (size_t)s.len, stdout);
    if (s.len > 0) vx_set_open(s.ptr[s.len - 1] != '\n');
#ifdef _WIN32
    if (s.len > 0 && memchr(s.ptr, '\n', (size_t)s.len)) VX_LINE_DONE();
#endif
    VX_CHECK_OUT();
}

// Prints [n] strings separated by spaces, then a newline if [newline] is set.
VX_FN void vx_print(bool newline, int n, const vx_str *parts) {
    for (int i = 0; i < n; i++) {
        if (i > 0) {
            fputc(' ', stdout);
            vx_set_open(1);
        }
        vx_write(parts[i]);
    }
    if (newline) {
        fputc('\n', stdout);
        vx_set_open(0);
        VX_LINE_DONE();
    }
    VX_CHECK_OUT();
}

// Prints like vx_print, to standard error. Standard output is flushed
// first, so the two keep their order in a terminal.
VX_FN void vx_eprint(bool newline, int n, const vx_str *parts) {
    fflush(stdout);
    for (int i = 0; i < n; i++) {
        if (i > 0) fputc(' ', stderr);
        fwrite(parts[i].ptr, 1, (size_t)parts[i].len, stderr);
    }
    if (newline) fputc('\n', stderr);
}

#ifdef _WIN32
VX_FN char *vx_utf8_of(const wchar_t *w, int n);

// Reads a line from standard input into [*line], growing it, as getline
// does. A console is read as UTF-16, which is the only way it gives
// every character, and the line converted to UTF-8.
VX_FN ssize_t vx_getline(char **line, size_t *cap, FILE *f) {
    HANDLE in = GetStdHandle(STD_INPUT_HANDLE);
    DWORD mode;
    if (f == stdin && GetConsoleMode(in, &mode)) {
        wchar_t buf[1024];
        wchar_t *w = NULL;
        int len = 0;
        DWORD got;
        while (ReadConsoleW(in, buf, 1024, &got, NULL) && got > 0) {
            w = realloc(w, (size_t)(len + (int)got) * sizeof(wchar_t));
            if (!w) vx_out_of_memory();
            memcpy(w + len, buf, got * sizeof(wchar_t)); // gc: atomic: malloc text
            len += (int)got;
            if (w[len - 1] == L'\n') break;
        }
        if (len == 0 || w[0] == 26) {  // Ctrl+Z ends the input
            free(w);
            return -1;
        }
        free(*line);
        *line = vx_utf8_of(w, len);
        free(w);
        *cap = strlen(*line) + 1;
        return (ssize_t)strlen(*line);
    }
    size_t n = 0;
    int c;
    while ((c = getc(f)) != EOF) {
        if (n + 2 > *cap) {
            *cap = *cap ? *cap * 2 : 128;
            *line = realloc(*line, *cap);
            if (!*line) vx_out_of_memory();
        }
        (*line)[n++] = (char)c;
        if (c == '\n') break;
    }
    if (n == 0) return -1;
    (*line)[n] = 0;
    return (ssize_t)n;
}
#elif defined(VX_FREESTANDING)
#define vx_getline getline
#else
// Input read ahead of the line [vx_getline] returned, guarded by
// [vx_in_mu]. Standard input is read with read(2) rather than through
// stdin's FILE, whose lock a reader holds while it waits: the C library
// takes that lock in exit() and fflush(NULL), which would then wait
// forever for an isolate blocked in input().
VX_DATA pthread_mutex_t vx_in_mu VX_INIT(PTHREAD_MUTEX_INITIALIZER);
VX_DATA char vx_in_buf[4096];
VX_DATA size_t vx_in_pos, vx_in_len;

// Reads a line from standard input into [*line], growing it, as getline
// does.
VX_FN ssize_t vx_getline(char **line, size_t *cap, FILE *f) {
    (void)f;
    pthread_mutex_lock(&vx_in_mu);
    size_t n = 0;
    for (;;) {
        if (vx_in_pos == vx_in_len) {
            ssize_t got = read(0, vx_in_buf, sizeof vx_in_buf);
            if (got < 0 && errno == EINTR) continue;
            if (got <= 0) break;
            vx_in_pos = 0;
            vx_in_len = (size_t)got;
        }
        char *start = vx_in_buf + vx_in_pos;
        size_t avail = vx_in_len - vx_in_pos;
        char *nl = memchr(start, '\n', avail);
        size_t take = nl ? (size_t)(nl - start) + 1 : avail;
        if (n + take + 1 > *cap) {
            while (n + take + 1 > *cap) *cap = *cap ? *cap * 2 : 128;
            *line = realloc(*line, *cap);
            if (!*line) vx_out_of_memory();
        }
        memcpy(*line + n, start, take); // gc: atomic: malloc text
        n += take;
        vx_in_pos += take;
        if (nl) break;
    }
    pthread_mutex_unlock(&vx_in_mu);
    if (n == 0) return -1;
    (*line)[n] = 0;
    return (ssize_t)n;
}
#endif

// Reads one line from standard input without its line break; "" at the end
// of input.
VX_FN vx_str vx_input(vx_str prompt) {
    vx_write(prompt);
    fflush(stdout);
    char *line = NULL;
    size_t cap = 0;
    ssize_t n = vx_getline(&line, &cap, stdin);
    if (n <= 0) {
        free(line);
        return VX_LIT("");
    }
    if (line[n - 1] == '\n') n--;
    if (n > 0 && line[n - 1] == '\r') n--;
    char *buf = vx_alloc_text((int64_t)n + 1);
    memcpy(buf, line, (size_t)n); // gc: atomic: text
    free(line);
    return (vx_str){buf, (int64_t)n};
}

__attribute__((noreturn))
VX_FN void vx_panic(vx_str msg, int line) {
    vx_fail(line, "%.*s", (int)msg.len, msg.ptr);
}

VX_FN void vx_assert(bool cond, vx_str msg, int line) {
    if (cond) return;
    if (msg.len == 0) vx_fail(line, "assertion failed");
    vx_fail(line, "assertion failed: %.*s", (int)msg.len, msg.ptr);
}

// Reports a failed `expect([text])` at [line], with [msg] when it isn't
// empty, and the values [left] and [right] of a comparison when [sides].
// The test goes on, so one run shows every failure.
VX_FN void vx_expect_fail(int line, const char *text, vx_str msg, bool sides, vx_str left, vx_str right) {
    vx_test_mark();
    printf("  %s:%d: expect(%s)\n", vx_files[line >> 20], line & 0xFFFFF, text);
    if (msg.len > 0) printf("    %.*s\n", (int)msg.len, msg.ptr);
    if (sides) {
        printf("    left:  %.*s\n", (int)left.len, left.ptr);
        printf("    right: %.*s\n", (int)right.len, right.ptr);
    }
    fflush(stdout);
}

// Reports an error passed up out of the running test.
VX_FN void vx_test_error(vx_str message) {
    vx_test_mark();
    printf("  error: %.*s\n", (int)message.len, message.ptr);
    fflush(stdout);
}

// --- Files and the system ---
//
// Helpers behind vex:fs and vex:os. Functions that can fail return NULL,
// false or -1 and keep errno for vx_os_error.

VX_DATA VX_TLS int vx_errno;
VX_DATA int vx_argc;

// The vx_errno of a call that would start a program where none can be
// started; no errno has this value.
#define VX_NO_SPAWN (-1)
VX_DATA char **vx_argv;

#ifdef _WIN32
// Returns a malloc'd UTF-8 copy of the [n] UTF-16 units at [w], or of the
// whole NUL-terminated string when [n] is -1.
VX_FN char *vx_utf8_of(const wchar_t *w, int n) {
    int len = WideCharToMultiByte(CP_UTF8, 0, w, n, NULL, 0, NULL, NULL);
    char *s = malloc((size_t)len + 1);
    if (!s) vx_out_of_memory();
    WideCharToMultiByte(CP_UTF8, 0, w, n, s, len, NULL, NULL);
    s[len] = 0;
    return s;
}

// Returns a malloc'd UTF-16 copy of the UTF-8 string [s].
VX_FN wchar_t *vx_utf16_of(const char *s) {
    int len = MultiByteToWideChar(CP_UTF8, 0, s, -1, NULL, 0);
    wchar_t *w = malloc((size_t)len * sizeof(wchar_t));
    if (!w) vx_out_of_memory();
    MultiByteToWideChar(CP_UTF8, 0, s, -1, w, len);
    return w;
}

VX_DATA UINT vx_console_cp;

VX_FN void vx_console_restore(void) { SetConsoleOutputCP(vx_console_cp); }

// Makes a program on Windows work in UTF-8 as it does elsewhere: its
// arguments, the file names it passes to the C library and the text it
// shows in a console. Its output is written byte for byte, so a newline
// stays one byte.
VX_FN void vx_windows_init(void) {
    setlocale(LC_CTYPE, ".UTF8");
    vx_console_cp = GetConsoleOutputCP();
    if (vx_console_cp != CP_UTF8 && SetConsoleOutputCP(CP_UTF8)) atexit(vx_console_restore);
    _setmode(_fileno(stdout), _O_BINARY);
    _setmode(_fileno(stderr), _O_BINARY);
    int argc;
    wchar_t **wargv = CommandLineToArgvW(GetCommandLineW(), &argc);
    if (!wargv) return;
    char **argv = malloc(((size_t)argc + 1) * sizeof(char *));
    if (!argv) vx_out_of_memory();
    for (int i = 0; i < argc; i++) argv[i] = vx_utf8_of(wargv[i], -1);
    argv[argc] = NULL;
    LocalFree(wargv);
    vx_argc = argc;
    vx_argv = argv;
}
#endif

VX_FN const char *vx_os_error(void) {
#ifdef VX_IOS
    if (vx_errno == VX_NO_SPAWN) return "iOS apps can't start other programs";
#endif
    return strerror(vx_errno);
}

// Writes [text] to standard output when [fd] is 1, or standard error.
VX_FN void vx_os_write(int64_t fd, vx_str text) {
    if (fd == 1) {
        vx_write(text);
        return;
    }
    fflush(stdout);
    fwrite(text.ptr, 1, (size_t)text.len, stderr);
}

VX_FN void vx_os_flush(int64_t fd) { fflush(fd == 1 ? stdout : stderr); }

// Returns the bytes of the file at [path], or a string with a null pointer
// on failure.
VX_FN vx_str vx_fs_read(const char *path) {
    FILE *f = fopen(path, "rb");
    if (!f) { vx_errno = errno; return (vx_str){NULL, 0}; }
    size_t cap = 4096, len = 0;
    char *buf = vx_alloc_atomic(cap);
    size_t n;
    while ((n = fread(buf + len, 1, cap - len - 1, f)) > 0) {
        len += n;
        if (cap - len < 2) {
            buf = vx_realloc(buf, cap * 2, 1); // gc: atomic: text
            cap *= 2;
        }
    }
    bool failed = ferror(f);
    if (failed) vx_errno = errno;
    fclose(f);
    if (failed) return (vx_str){NULL, 0};
    buf[len] = 0;
    return (vx_str){buf, (int64_t)len};
}

VX_FN bool vx_fs_write(const char *path, vx_str text, bool append) {
    FILE *f = fopen(path, append ? "ab" : "wb");
    if (!f) { vx_errno = errno; return false; }
    size_t n = (size_t)text.len;
    bool ok = n == 0 || fwrite(text.ptr, 1, n, f) == n;
    if (!ok) vx_errno = errno;
    if (fclose(f) != 0 && ok) { vx_errno = errno; ok = false; }
    return ok;
}

// Returns the contents of the file at [path] as Bytes, or NULL on failure.
VX_FN vx_list *vx_fs_read_bytes(const char *path) {
    vx_str s = vx_fs_read(path);
    if (!s.ptr) return NULL;
    vx_list *b = vx_alloc_obj(sizeof(vx_list), VX_PM_LIST);
    vx_pre_write(b);
    *b = (vx_list){s.len, s.len + 1, 1, (char *)s.ptr};
    vx_remember(b);
    return b;
}

VX_FN bool vx_fs_write_bytes(const char *path, vx_list *data, bool append) {
    return vx_fs_write(path, (vx_str){data->data, data->len}, append);
}

VX_FN bool vx_fs_exists(const char *path) {
    struct stat st;
    return stat(path, &st) == 0;
}

VX_FN bool vx_fs_is_dir(const char *path) {
    struct stat st;
    return stat(path, &st) == 0 && S_ISDIR(st.st_mode);
}

VX_FN int64_t vx_fs_size(const char *path) {
    struct stat st;
    if (stat(path, &st) != 0) { vx_errno = errno; return -1; }
    return (int64_t)st.st_size;
}

VX_FN bool vx_fs_remove(const char *path) {
#ifdef _WIN32
    // The C library's remove takes only files there.
    int r = vx_fs_is_dir(path) ? _rmdir(path) : remove(path);
#else
    int r = remove(path);
#endif
    if (r != 0) { vx_errno = errno; return false; }
    return true;
}

#ifdef _WIN32
// Creates the folder [p]; a drive, such as C:, is there already.
VX_FN int vx_mkdir(const char *p) {
    if (isalpha((unsigned char)p[0]) && p[1] == ':' && !p[2]) return 0;
    return _mkdir(p);
}
#define VX_IS_SEP(c) ((c) == '/' || (c) == '\\')
#else
#define vx_mkdir(p) mkdir(p, 0777)
#define VX_IS_SEP(c) ((c) == '/')
#endif

// Creates the folder [path] and any missing parents.
VX_FN bool vx_fs_make_dir(const char *path) {
    size_t n = strlen(path);
    char *p = vx_alloc_atomic(n + 1);
    memcpy(p, path, n + 1); // gc: atomic: text
    for (size_t i = 1; i <= n; i++) {
        if (!VX_IS_SEP(p[i]) && p[i] != 0) continue;
        char saved = p[i];
        p[i] = 0;
        if (vx_mkdir(p) != 0 && errno != EEXIST) { vx_errno = errno; return false; }
        p[i] = saved;
    }
    if (!vx_fs_is_dir(path)) { vx_errno = ENOTDIR; return false; }
    return true;
}

VX_FN int vx_fs_cmp(const void *a, const void *b) {
    return strcmp(*(char *const *)a, *(char *const *)b);
}

#ifdef _WIN32
// A folder being read with FindFirstFileW, since the C library's opendir
// doesn't take UTF-8 names.
typedef struct {
    HANDLE h;
    WIN32_FIND_DATAW found;
    bool fresh; // [found] holds an entry not yet read
    char *name;
} vx_dir;

VX_FN vx_dir *vx_opendir(const char *path) {
    size_t n = strlen(path);
    char *pattern = malloc(n + 3);
    if (!pattern) vx_out_of_memory();
    memcpy(pattern, path, n); // gc: atomic: malloc text
    memcpy(pattern + n, n > 0 && VX_IS_SEP(path[n - 1]) ? "*" : "\\*", 3); // gc: atomic: malloc text
    wchar_t *w = vx_utf16_of(pattern);
    free(pattern);
    vx_dir *d = calloc(1, sizeof(vx_dir));
    if (!d) vx_out_of_memory();
    d->h = FindFirstFileW(w, &d->found);
    free(w);
    if (d->h == INVALID_HANDLE_VALUE) {
        DWORD e = GetLastError();
        errno = e == ERROR_FILE_NOT_FOUND || e == ERROR_PATH_NOT_FOUND ? ENOENT
              : e == ERROR_DIRECTORY ? ENOTDIR : e == ERROR_ACCESS_DENIED ? EACCES : EIO;
        free(d);
        return NULL;
    }
    d->fresh = true;
    return d;
}

// Returns the name of the next entry of [d], or NULL after the last.
VX_FN const char *vx_readdir(vx_dir *d) {
    if (!d->fresh && !FindNextFileW(d->h, &d->found)) return NULL;
    d->fresh = false;
    free(d->name);
    d->name = vx_utf8_of(d->found.cFileName, -1);
    return d->name;
}

VX_FN void vx_closedir(vx_dir *d) {
    FindClose(d->h);
    free(d->name);
    free(d);
}
#else
typedef DIR vx_dir;
#define vx_opendir opendir
#define vx_closedir closedir

VX_FN const char *vx_readdir(vx_dir *d) {
    struct dirent *e = readdir(d);
    return e ? e->d_name : NULL;
}
#endif

VX_FN int64_t vx_fs_list_open(const char *path) {
    vx_dir *d = vx_opendir(path);
    if (!d) { vx_errno = errno; return -1; }
    int64_t cap = 16, n = 0;
    char **names = vx_alloc((size_t)cap * sizeof(char *));
    const char *name;
    while ((name = vx_readdir(d)) != NULL) {
        if (strcmp(name, ".") == 0 || strcmp(name, "..") == 0) continue;
        if (n == cap) {
            names = vx_realloc(names, (size_t)cap * 2 * sizeof(char *), sizeof(char *)); // gc: atomic: the copy is new and names is a local
            cap *= 2;
        }
        size_t len = strlen(name);
        char *copy = vx_alloc_atomic(len + 1);
        vx_pre_write(names);
        names[n] = copy;
        vx_remember(names);
        memcpy(copy, name, len + 1); // gc: atomic: text
        n++;
    }
    vx_closedir(d);
    qsort(names, (size_t)n, sizeof(char *), vx_fs_cmp);
    vx_fs_entries = names;
    vx_fs_entry_count = n;
    return n;
}

VX_FN const char *vx_fs_list_name(int64_t i) {
    return i >= 0 && i < vx_fs_entry_count ? vx_fs_entries[i] : NULL;
}

// JSON text is read straight into values of a known type by code the
// compiler generates, with the [vx_jd] cursor below. That code only tells
// whether the text fits; when it doesn't, vx_json_scan finds the first
// syntax error, and when there is none the text is read as a `Json` value
// and matched against the type, for an error that names the path.
VX_DATA VX_TLS char vx_json_err[160];
VX_DATA VX_TLS int64_t vx_json_err_line, vx_json_err_col;

// Reports a scan error at byte [at] of [s], with its line and column.
VX_FN bool vx_json_fail(const char *s, int64_t at, const char *what) {
    int64_t line = 1, col = 1;
    for (int64_t i = 0; i < at; i++) {
        if (s[i] == '\n') { line++; col = 1; } else if (((unsigned char)s[i] & 0xC0) != 0x80) col++;
    }
    snprintf(vx_json_err, sizeof vx_json_err, "%s", what);
    vx_json_err_line = line;
    vx_json_err_col = col;
    return false;
}

VX_FN void vx_json_space(const char *s, int64_t n, int64_t *i) {
    while (*i < n && (s[*i] == ' ' || s[*i] == '\t' || s[*i] == '\n' || s[*i] == '\r')) (*i)++;
}

VX_FN bool vx_json_string(const char *s, int64_t n, int64_t *i) {
    int64_t start = ++*i;
    while (*i < n && s[*i] != '"') {
        unsigned char c = (unsigned char)s[*i];
        if (c < 0x20) return vx_json_fail(s, *i, "control character in a string");
        if (c >= 0x80) {
            int w = vx_utf8_valid((const unsigned char *)s + *i, n - *i);
            if (!w) return vx_json_fail(s, *i, "invalid UTF-8 in a string");
            *i += w;
            continue;
        }
        if (c == '\\') {
            (*i)++;
            if (*i >= n) break;
            switch (s[*i]) {
            case '"': case '\\': case '/': case 'b': case 'f': case 'n': case 'r': case 't': break;
            case 'u':
                for (int k = 1; k <= 4; k++) {
                    if (*i + k >= n || !isxdigit((unsigned char)s[*i + k])) return vx_json_fail(s, *i, "bad \\u escape");
                }
                *i += 4;
                break;
            default: return vx_json_fail(s, *i, "bad escape in a string");
            }
        }
        (*i)++;
    }
    if (*i >= n) return vx_json_fail(s, start - 1, "unclosed string");
    (*i)++;
    return true;
}

VX_FN bool vx_json_number(const char *s, int64_t n, int64_t *i) {
    int64_t start = *i;
    if (s[*i] == '-') (*i)++;
    if (*i >= n || !isdigit((unsigned char)s[*i])) return vx_json_fail(s, start, "bad number");
    if (s[*i] == '0') (*i)++;
    else while (*i < n && isdigit((unsigned char)s[*i])) (*i)++;
    if (*i < n && s[*i] == '.') {
        (*i)++;
        if (*i >= n || !isdigit((unsigned char)s[*i])) return vx_json_fail(s, start, "bad number");
        while (*i < n && isdigit((unsigned char)s[*i])) (*i)++;
    }
    if (*i < n && (s[*i] == 'e' || s[*i] == 'E')) {
        (*i)++;
        if (*i < n && (s[*i] == '+' || s[*i] == '-')) (*i)++;
        if (*i >= n || !isdigit((unsigned char)s[*i])) return vx_json_fail(s, start, "bad number");
        while (*i < n && isdigit((unsigned char)s[*i])) (*i)++;
    }
    return true;
}

VX_FN bool vx_json_value(const char *s, int64_t n, int64_t *i, int depth) {
    vx_json_space(s, n, i);
    if (*i >= n) return vx_json_fail(s, *i, "expected a value, found the end");
    if (depth > 512) return vx_json_fail(s, *i, "nested too deeply");
    char c = s[*i];
    if (c == '{' || c == '[') {
        bool obj = c == '{';
        char close = obj ? '}' : ']';
        (*i)++;
        vx_json_space(s, n, i);
        if (*i < n && s[*i] == close) {
            (*i)++;
            return true;
        }
        for (;;) {
            if (obj) {
                vx_json_space(s, n, i);
                if (*i >= n || s[*i] != '"') return vx_json_fail(s, *i, "expected a key in quotes");
                if (!vx_json_string(s, n, i)) return false;
                vx_json_space(s, n, i);
                if (*i >= n || s[*i] != ':') return vx_json_fail(s, *i, "expected ':' after the key");
                (*i)++;
            }
            if (!vx_json_value(s, n, i, depth + 1)) return false;
            vx_json_space(s, n, i);
            if (*i < n && s[*i] == ',') { (*i)++; continue; }
            if (*i < n && s[*i] == close) break;
            return vx_json_fail(s, *i, obj ? "expected ',' or '}'" : "expected ',' or ']'");
        }
        (*i)++;
        return true;
    }
    if (c == '"') return vx_json_string(s, n, i);
    if (c == '-' || isdigit((unsigned char)c)) return vx_json_number(s, n, i);
    static const char *const words[] = {"null", "true", "false"};
    for (int k = 0; k < 3; k++) {
        size_t len = strlen(words[k]);
        if ((size_t)(n - *i) >= len && memcmp(s + *i, words[k], len) == 0) {
            *i += (int64_t)len;
            return true;
        }
    }
    return vx_json_fail(s, *i, "unexpected character");
}

// Checks [text] as JSON. Returns 0, or -1 with the reason in
// vx_json_error.
VX_FN int64_t vx_json_scan(vx_str text) {
    int64_t i = 0;
    if (!vx_json_value(text.ptr, text.len, &i, 0)) return -1;
    vx_json_space(text.ptr, text.len, &i);
    if (i < text.len) {
        vx_json_fail(text.ptr, i, "unexpected text after the value");
        return -1;
    }
    return 0;
}

VX_FN vx_str vx_json_error(void) { return vx_str_from_c(vx_json_err); }

VX_FN int64_t vx_json_error_line(void) { return vx_json_err_line; }

VX_FN int64_t vx_json_error_column(void) { return vx_json_err_col; }

// A step from the outermost JSON value to the one being read: a field
// name, or an item index when [key] has no pointer.
typedef struct vx_jpath { const struct vx_jpath *up; vx_str key; int64_t index; } vx_jpath;

// Returns [p] written as in `users[2].age`; empty for the outermost value.
VX_FN vx_str vx_json_path(const vx_jpath *p) {
    if (!p) return VX_LIT("");
    vx_str up = vx_json_path(p->up);
    char tail[32];
    vx_str seg;
    if (p->key.ptr) {
        seg = p->key;
    } else {
        int n = snprintf(tail, sizeof tail, "[%lld]", (long long)p->index);
        seg = (vx_str){tail, n};
    }
    bool dot = p->key.ptr && up.len > 0;
    int64_t len = up.len + dot + seg.len;
    char *buf = vx_alloc_text((int64_t)len + 1);
    memcpy(buf, up.ptr, (size_t)up.len); // gc: atomic: text
    if (dot) buf[up.len] = '.';
    memcpy(buf + up.len + dot, seg.ptr, (size_t)seg.len); // gc: atomic: text
    buf[len] = 0;
    return (vx_str){buf, len};
}

// Returns the path [inner], found inside the value at [outer].
VX_FN vx_str vx_json_join(vx_str outer, vx_str inner) {
    if (outer.len == 0) return inner;
    if (inner.len == 0) return outer;
    bool dot = inner.ptr[0] != '[';
    int64_t len = outer.len + dot + inner.len;
    char *buf = vx_alloc_text((int64_t)len + 1);
    memcpy(buf, outer.ptr, (size_t)outer.len); // gc: atomic: text
    if (dot) buf[outer.len] = '.';
    memcpy(buf + outer.len + dot, inner.ptr, (size_t)inner.len); // gc: atomic: text
    buf[len] = 0;
    return (vx_str){buf, len};
}

// The kinds of JSON value, in the order of the cases of `Json`.
static const char *const vx_json_kinds[] = {"null", "a bool", "an int", "a float", "a string", "a list", "an object"};

// Returns the reason a value of kind [tag] doesn't fit where [want] is
// expected.
VX_FN vx_str vx_json_want(const char *want, int32_t tag) {
    char buf[160];
    snprintf(buf, sizeof buf, "expected %s, found %s", want, tag >= 0 && tag < 7 ? vx_json_kinds[tag] : "a value");
    return vx_str_from_c(buf);
}

// Returns the reason [name] doesn't name a case of the enum [type].
VX_FN vx_str vx_json_unknown_case(vx_str name, const char *type) {
    size_t n = (size_t)name.len + strlen(type) + 32;
    char *buf = vx_alloc_atomic(n);
    int len = snprintf(buf, n, "unknown case '%.*s' of %s", (int)name.len, name.ptr, type);
    return (vx_str){buf, len};
}

// Writes code point [cp] to [out] as UTF-8, returning the bytes written.
VX_FN int vx_json_utf8(char *out, uint32_t cp) {
    if (cp < 0x80) { out[0] = (char)cp; return 1; }
    if (cp < 0x800) { out[0] = (char)(0xC0 | cp >> 6); out[1] = (char)(0x80 | (cp & 0x3F)); return 2; }
    if (cp < 0x10000) {
        out[0] = (char)(0xE0 | cp >> 12); out[1] = (char)(0x80 | (cp >> 6 & 0x3F)); out[2] = (char)(0x80 | (cp & 0x3F));
        return 3;
    }
    out[0] = (char)(0xF0 | cp >> 18); out[1] = (char)(0x80 | (cp >> 12 & 0x3F));
    out[2] = (char)(0x80 | (cp >> 6 & 0x3F)); out[3] = (char)(0x80 | (cp & 0x3F));
    return 4;
}

// Returns the value of the 4 hex digits at [s].
VX_FN uint32_t vx_json_hex4(const char *s) {
    uint32_t v = 0;
    for (int k = 0; k < 4; k++) {
        char c = s[k];
        v = v << 4 | (uint32_t)(c <= '9' ? c - '0' : (c | 0x20) - 'a' + 10);
    }
    return v;
}

// Returns the [n] bytes of checked string text at [s] with their escapes
// decoded.
VX_FN vx_str vx_json_unescape(const char *s, int64_t n) {
    char *buf = vx_alloc_text((int64_t)n + 1);
    int64_t len = 0;
    for (int64_t k = 0; k < n; k++) {
        if (s[k] != '\\') { buf[len++] = s[k]; continue; }
        char e = s[++k];
        switch (e) {
        case 'b': buf[len++] = '\b'; break;
        case 'f': buf[len++] = '\f'; break;
        case 'n': buf[len++] = '\n'; break;
        case 'r': buf[len++] = '\r'; break;
        case 't': buf[len++] = '\t'; break;
        case 'u': {
            uint32_t cp = vx_json_hex4(s + k + 1);
            k += 4;
            if (cp >= 0xD800 && cp < 0xDC00 && k + 6 < n && s[k + 1] == '\\' && s[k + 2] == 'u') {
                uint32_t lo = vx_json_hex4(s + k + 3);
                if (lo >= 0xDC00 && lo < 0xE000) {
                    cp = 0x10000 + ((cp - 0xD800) << 10) + (lo - 0xDC00);
                    k += 6;
                }
            }
            if (cp >= 0xD800 && cp < 0xE000) cp = 0xFFFD;
            len += vx_json_utf8(buf + len, cp);
            break;
        }
        default: buf[len++] = e;
        }
    }
    buf[len] = 0;
    return (vx_str){buf, len};
}

// A cursor reading JSON text: [p] is the next byte and [depth] how deep
// the next value is nested. Its functions accept exactly what
// vx_json_scan accepts and return false where the text isn't valid or
// isn't what they read. [ran] is set once reading ran the program's own
// code, such as a type's `decode`, and [bad] is the first `Json` value
// such a `decode` failed on, with its error in [bad_err].
typedef struct { const char *p, *end; int64_t depth; bool ran; void *bad, *bad_err; } vx_jd;

// The cursor whose reading failed, while a `Json` value is read into a
// type only to find the error: that runs none of the program's code,
// takes the error of a `decode` on a value equal to its [bad], and
// builds no values.
VX_DATA VX_TLS vx_jd *vx_json_dry;

VX_FN inline void vx_jd_space(vx_jd *d) {
    while (d->p < d->end && (*d->p == ' ' || *d->p == '\n' || *d->p == '\t' || *d->p == '\r')) d->p++;
}

// Skips space and takes the byte [c] when it comes next.
VX_FN inline bool vx_jd_take(vx_jd *d, char c) {
    vx_jd_space(d);
    if (d->p < d->end && *d->p == c) {
        d->p++;
        return true;
    }
    return false;
}

// Reports whether only space is left.
VX_FN inline bool vx_jd_done(vx_jd *d) {
    vx_jd_space(d);
    return d->p == d->end;
}

// Takes a `null` when it comes next.
VX_FN inline bool vx_jd_null(vx_jd *d) {
    vx_jd_space(d);
    if (d->end - d->p >= 4 && memcmp(d->p, "null", 4) == 0) {
        d->p += 4;
        return true;
    }
    return false;
}

VX_FN inline bool vx_jd_bool(vx_jd *d, bool *out) {
    vx_jd_space(d);
    if (d->end - d->p >= 4 && memcmp(d->p, "true", 4) == 0) {
        d->p += 4;
        *out = true;
        return true;
    }
    if (d->end - d->p >= 5 && memcmp(d->p, "false", 5) == 0) {
        d->p += 5;
        *out = false;
        return true;
    }
    return false;
}

// Opens the list or object that starts with [open] and ends with
// [close], telling in [more] whether it has an item.
VX_FN inline bool vx_jd_open(vx_jd *d, char open, char close, bool *more) {
    if (d->depth > 512 || !vx_jd_take(d, open)) return false;
    *more = !vx_jd_take(d, close);
    // An item nested deeper than 512 is an error, as in vx_json_value.
    if (*more && ++d->depth > 512) return false;
    return true;
}

// After an item, takes the ',' before the next one or the [close] that
// ends the list or object. Returns 1 when another item follows, 0 at the
// end and -1 when neither comes next.
VX_FN inline int vx_jd_next(vx_jd *d, char close) {
    vx_jd_space(d);
    if (d->p < d->end) {
        if (*d->p == ',') {
            d->p++;
            return 1;
        }
        if (*d->p == close) {
            d->p++;
            d->depth--;
            return 0;
        }
    }
    return -1;
}

// Returns the high bit of each of the 8 bytes of [w] that is a quote, a
// backslash, a control character or not ASCII, which is checked as UTF-8.
// Bits above the first may be wrong, as a byte test borrows from the
// bytes after a match, but the first is exact, and there is one whenever
// a byte matches.
VX_FN inline uint64_t vx_jd_special8(uint64_t w) {
    const uint64_t ones = 0x0101010101010101ull, highs = 0x8080808080808080ull;
    uint64_t q = w ^ (ones * '"'), b = w ^ (ones * '\\');
    return (((q - ones) & ~q) | ((b - ones) & ~b) | ((w - ones * 0x20) & ~w) | w) & highs;
}

// Returns how many bytes of 8 read from memory surely come before the
// first that [vx_jd_special8] found in [mask]. On a big-endian system the
// first byte read is the one a wrong bit can hide, so it gives 0 there.
VX_FN inline int vx_jd_first8(uint64_t mask) {
#if defined(__BYTE_ORDER__) && __BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__
    return __builtin_ctzll(mask) >> 3;
#else
    (void)mask;
    return 0;
#endif
}

// Moves [d] from the first byte of a string's text to its closing quote,
// checking it as vx_json_string does. Sets [esc] when it has escapes.
VX_FN inline bool vx_jd_strend(vx_jd *d, bool *esc) {
    const char *p = d->p, *end = d->end;
    for (;;) {
        while (end - p >= 8) {
            uint64_t w;
            memcpy(&w, p, 8); // gc: atomic: stack
            uint64_t m = vx_jd_special8(w);
            if (m) {
                p += vx_jd_first8(m);
                break;
            }
            p += 8;
        }
        if (p >= end) return false;
        unsigned char c = (unsigned char)*p;
        if (c == '"') break;
        if (c < 0x20) return false;
        if (c >= 0x80) {
            int n = vx_utf8_valid((const unsigned char *)p, end - p);
            if (!n) return false;
            p += n;
            continue;
        }
        if (c == '\\') {
            *esc = true;
            if (++p >= end) return false;
            switch (*p) {
            case '"': case '\\': case '/': case 'b': case 'f': case 'n': case 'r': case 't': break;
            case 'u':
                if (end - p <= 4) return false;
                for (int k = 1; k <= 4; k++) {
                    if (!isxdigit((unsigned char)p[k])) return false;
                }
                p += 4;
                break;
            default: return false;
            }
        }
        p++;
    }
    d->p = p;
    return true;
}

// Reads a string, giving its text in place when it has no escapes, so
// [out] is only good while the JSON text is.
VX_FN inline bool vx_jd_view(vx_jd *d, vx_str *out) {
    vx_jd_space(d);
    if (d->p >= d->end || *d->p != '"') return false;
    const char *s = ++d->p;
    bool esc = false;
    if (!vx_jd_strend(d, &esc)) return false;
    int64_t n = d->p - s;
    d->p++;
    *out = esc ? vx_json_unescape(s, n) : (vx_str){s, n};
    return true;
}

// Reads an object's key and the ':' after it, in place as [vx_jd_view].
VX_FN inline bool vx_jd_key(vx_jd *d, vx_str *out) {
    return vx_jd_view(d, out) && vx_jd_take(d, ':');
}

VX_FN inline bool vx_jd_str(vx_jd *d, vx_str *out) {
    vx_jd_space(d);
    if (d->p >= d->end || *d->p != '"') return false;
    const char *s = ++d->p;
    bool esc = false;
    if (!vx_jd_strend(d, &esc)) return false;
    int64_t n = d->p - s;
    d->p++;
    if (esc) *out = vx_json_unescape(s, n);
    else *out = n == 0 ? VX_LIT("") : vx_str_new(s, n);
    return true;
}

// Powers of ten that a double holds exactly.
static const double vx_json_p10[] = {1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11,
    1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22};

// Returns the double nearest the number text of [n] bytes at [s].
__attribute__((noinline))
VX_FN double vx_json_strtod(const char *s, int64_t n) {
    char small[64];
    char *buf = n < (int64_t)sizeof small ? small : malloc((size_t)n + 1);
    if (!buf) vx_out_of_memory();
    memcpy(buf, s, (size_t)n); // gc: atomic: malloc text
    buf[n] = 0;
    double v = strtod(buf, NULL);
    if (buf != small) free(buf);
    return v;
}

// Reads a number. Returns 1 with it in [i], and as a double in [f], when it
// is a whole number an int holds, 2 with it in [f] for any other number,
// or 0.
VX_FN inline int vx_jd_num(vx_jd *d, int64_t *i, double *f) {
    vx_jd_space(d);
    const char *p = d->p, *end = d->end, *start = p;
    bool neg = p < end && *p == '-';
    if (neg) p++;
    if (p >= end || (unsigned)(*p - '0') > 9) return 0;
    // The first 19 significant digits, the power of ten they are scaled
    // by, and whether digits after them were left out.
    uint64_t m = 0;
    int digits = 0;
    int64_t scale = 0;
    bool lost = false, whole = true;
    if (*p == '0') {
        p++;
    } else {
        for (; p < end && (unsigned)(*p - '0') <= 9; p++) {
            if (digits < 19) {
                m = m * 10 + (uint64_t)(*p - '0');
                digits++;
            } else {
                scale++;
                lost = true;
            }
        }
    }
    if (p < end && *p == '.') {
        whole = false;
        p++;
        if (p >= end || (unsigned)(*p - '0') > 9) return 0;
        for (; p < end && (unsigned)(*p - '0') <= 9; p++) {
            if (digits < 19) {
                m = m * 10 + (uint64_t)(*p - '0');
                if (m) digits++;
                scale--;
            } else if (*p != '0') {
                lost = true;
            }
        }
    }
    if (p < end && (*p == 'e' || *p == 'E')) {
        whole = false;
        p++;
        bool eneg = false;
        if (p < end && (*p == '+' || *p == '-')) eneg = *p++ == '-';
        if (p >= end || (unsigned)(*p - '0') > 9) return 0;
        int64_t e = 0;
        for (; p < end && (unsigned)(*p - '0') <= 9; p++) {
            if (e < 100000) e = e * 10 + (*p - '0');
        }
        scale += eneg ? -e : e;
    }
    d->p = p;
    if (whole && !lost && m <= (uint64_t)INT64_MAX + neg) {
        *i = neg ? (int64_t)(0 - m) : (int64_t)m;
        // -0 keeps its sign as a float.
        *f = neg && m == 0 ? -0.0 : (double)*i;
        return 1;
    }
    if (!lost && m < (1ull << 53) && scale >= -22 && scale <= 22) {
        // Exact: both are doubles and one rounding gives the nearest.
        double v = scale < 0 ? (double)m / vx_json_p10[-scale] : (double)m * vx_json_p10[scale];
        *f = neg ? -v : v;
    } else {
        *f = vx_json_strtod(start, p - start);
    }
    return 2;
}

// Reads a whole number, or a negative zero such as -0.0 as 0, as a `Json`
// number read into an int does.
VX_FN inline bool vx_jd_int(vx_jd *d, int64_t *out) {
    double f;
    switch (vx_jd_num(d, out, &f)) {
    case 1: return true;
    case 2:
        *out = 0;
        return f == 0 && signbit(f);
    }
    return false;
}

VX_FN inline bool vx_jd_float(vx_jd *d, double *out) {
    int64_t i;
    switch (vx_jd_num(d, &i, out)) {
    case 1: return true;
    case 2: return isfinite(*out);
    }
    return false;
}

// Reads past one value of any kind, checking it.
VX_FN bool vx_jd_skip(vx_jd *d) {
    vx_jd_space(d);
    if (d->p >= d->end) return false;
    char c = *d->p;
    if (c == '[' || c == '{') {
        char close = c == '[' ? ']' : '}';
        bool more;
        if (!vx_jd_open(d, c, close, &more)) return false;
        while (more) {
            if (c == '{') {
                bool esc = false;
                if (!vx_jd_take(d, '"') || !vx_jd_strend(d, &esc)) return false;
                d->p++;
                if (!vx_jd_take(d, ':')) return false;
            }
            if (!vx_jd_skip(d)) return false;
            int r = vx_jd_next(d, close);
            if (r < 0) return false;
            more = r;
        }
        return true;
    }
    if (c == '"') {
        d->p++;
        bool esc = false;
        if (!vx_jd_strend(d, &esc)) return false;
        d->p++;
        return true;
    }
    if (c == 'n') return vx_jd_null(d);
    if (c == 't' || c == 'f') {
        bool b;
        return vx_jd_bool(d, &b);
    }
    int64_t i;
    double f;
    return vx_jd_num(d, &i, &f) != 0;
}

// A buffer that JSON text is written into, outside the heap, indenting
// by [indent] spaces per level when it is above 0.
typedef struct { char *buf; int64_t len, cap, indent; } vx_jw;

__attribute__((noinline))
VX_FN void vx_jw_grow(vx_jw *w, int64_t more) {
    int64_t cap = w->cap < 256 ? 256 : w->cap * 2;
    while (cap - w->len < more) cap *= 2;
    char *buf = realloc(w->buf, (size_t)cap);
    if (!buf) vx_out_of_memory();
    w->buf = buf;
    w->cap = cap;
}

// Returns room for [n] more bytes.
VX_FN inline char *vx_jw_room(vx_jw *w, int64_t n) {
    if (w->cap - w->len < n) vx_jw_grow(w, n);
    return w->buf + w->len;
}

VX_FN inline void vx_jw_put(vx_jw *w, const char *s, int64_t n) {
    memcpy(vx_jw_room(w, n), s, (size_t)n); // gc: atomic: text
    w->len += n;
}

VX_FN inline void vx_jw_byte(vx_jw *w, char c) {
    *vx_jw_room(w, 1) = c;
    w->len++;
}

// Starts a new line at [depth] levels when indenting.
VX_FN inline void vx_jw_line(vx_jw *w, int64_t depth) {
    if (w->indent <= 0) return;
    int64_t n = w->indent * depth;
    char *p = vx_jw_room(w, n + 1);
    p[0] = '\n';
    memset(p + 1, ' ', (size_t)n); // gc: atomic: text
    w->len += n + 1;
}

// Writes the ':' after an object's key.
VX_FN inline void vx_jw_colon(vx_jw *w) {
    if (w->indent > 0) vx_jw_put(w, ": ", 2);
    else vx_jw_byte(w, ':');
}

VX_FN inline void vx_jw_int(vx_jw *w, int64_t v) {
    char tmp[20];
    int n = 0;
    uint64_t u = v < 0 ? 0 - (uint64_t)v : (uint64_t)v;
    do {
        tmp[sizeof tmp - ++n] = (char)('0' + u % 10);
        u /= 10;
    } while (u);
    char *p = vx_jw_room(w, n + 1);
    if (v < 0) {
        *p++ = '-';
        w->len++;
    }
    memcpy(p, tmp + sizeof tmp - n, (size_t)n); // gc: atomic: text
    w->len += n;
}

// Writes finite [v] into [buf] as `%.15g`, or with more digits when that
// doesn't read back as [v], always with a '.', 'e' or "nan" in it, and
// returns the length.
VX_FN int vx_json_fmt(char *buf, double v) {
    double a = fabs(v);
    int n = 0;
    if (a >= 1e-4 && a < 1e15) {
        // The fewest decimals that read back as [v], when there are at
        // most 15 digits: then `%.15g` writes exactly them.
        for (int k = 0; k <= 18; k++) {
            double scaled = a * vx_json_p10[k];
            if (scaled >= 1e15) break;
            uint64_t m = (uint64_t)(scaled + 0.5);
            if ((double)m / vx_json_p10[k] != a) continue;
            if (v < 0) buf[n++] = '-';
            uint64_t whole = m / (uint64_t)vx_json_p10[k], frac = m % (uint64_t)vx_json_p10[k];
            char tmp[20];
            int t = 0;
            do {
                tmp[t++] = (char)('0' + whole % 10);
                whole /= 10;
            } while (whole);
            while (t > 0) buf[n++] = tmp[--t];
            buf[n++] = '.';
            if (k == 0) {
                buf[n++] = '0';
            } else {
                for (int j = k - 1; j >= 0; j--) {
                    buf[n + j] = (char)('0' + frac % 10);
                    frac /= 10;
                }
                n += k;
            }
            buf[n] = 0;
            return n;
        }
    }
    for (int p = 15; p <= 17; p++) {
        n = snprintf(buf, 32, "%.*g", p, v);
        if (strtod(buf, NULL) == v) break;
    }
    if (!strpbrk(buf, ".eEn")) { buf[n++] = '.'; buf[n++] = '0'; buf[n] = 0; }
    return n;
}

// Writes [v] as a JSON number. JSON has no spelling for infinity or NaN,
// so they stop the program rather than write something that doesn't read
// back.
VX_FN inline void vx_jw_float(vx_jw *w, double v) {
    if (!isfinite(v)) {
        free(w->buf);
        vx_fail(0, "can't write %s as JSON: it isn't a finite number", isnan(v) ? "nan" : v < 0 ? "-inf" : "inf");
    }
    w->len += vx_json_fmt(vx_jw_room(w, 32), v);
}

// Writes [s] as a JSON string, escaping quotes, backslashes and control
// characters. Each byte that isn't part of valid UTF-8, as text from the
// system may hold, is written as U+FFFD, so the JSON is always valid.
VX_FN void vx_jw_str(vx_jw *w, vx_str s) {
    const char *p = s.ptr, *end = s.ptr + s.len;
    char *o = vx_jw_room(w, s.len + 2);
    *o++ = '"';
    for (;;) {
        const char *run = p;
        while (end - p >= 8) {
            uint64_t x;
            memcpy(&x, p, 8); // gc: atomic: stack
            uint64_t m = vx_jd_special8(x);
            if (m) {
                p += vx_jd_first8(m);
                break;
            }
            p += 8;
        }
        while (p < end) {
            unsigned char c = (unsigned char)*p;
            if (c == '"' || c == '\\' || c < 0x20) break;
            if (c >= 0x80) {
                int n = vx_utf8_valid((const unsigned char *)p, end - p);
                if (!n) break;
                p += n;
                continue;
            }
            p++;
        }
        memcpy(o, run, (size_t)(p - run)); // gc: atomic: text
        o += p - run;
        if (p == end) break;
        // An escape takes up to 6 bytes in place of 1.
        w->len = o - w->buf;
        o = vx_jw_room(w, (end - p) + 6 + 1);
        unsigned char c = (unsigned char)*p++;
        if (c >= 0x80) {
            memcpy(o, "\xEF\xBF\xBD", 3); // gc: atomic: text
            o += 3;
            continue;
        }
        *o++ = '\\';
        switch (c) {
        case '"': *o++ = '"'; break;
        case '\\': *o++ = '\\'; break;
        case '\n': *o++ = 'n'; break;
        case '\r': *o++ = 'r'; break;
        case '\t': *o++ = 't'; break;
        default:
            *o++ = 'u';
            *o++ = '0';
            *o++ = '0';
            *o++ = "0123456789abcdef"[c >> 4];
            *o++ = "0123456789abcdef"[c & 15];
        }
    }
    *o++ = '"';
    w->len = o - w->buf;
}

// Returns the text written to [w] and frees its buffer.
VX_FN vx_str vx_jw_finish(vx_jw *w) {
    vx_str s = vx_str_new(w->buf ? w->buf : "", w->len);
    free(w->buf);
    return s;
}

VX_FN int64_t vx_os_argc(void) { return vx_argc; }

VX_FN const char *vx_os_arg(int64_t i) { return i >= 0 && i < vx_argc ? vx_argv[i] : NULL; }

__attribute__((noreturn))
VX_FN void vx_os_exit(int64_t code) {
    // Leaving from a fatal error hook runs the hooks left, then ends the
    // program as the error would have.
    if (vx_fatal_mine) vx_fatal_next();
    fflush(stdout);
    exit((int)code);
}

#ifdef _WIN32
// Returns a copy of the malloc'd string [s] on the collected heap, and
// frees [s].
VX_FN const char *vx_collected(char *s) {
    size_t n = strlen(s);
    char *out = vx_alloc_atomic(n + 1);
    memcpy(out, s, n + 1); // gc: atomic: text
    free(s);
    return out;
}

VX_FN const char *vx_os_cwd(void) {
    wchar_t *w = _wgetcwd(NULL, 0);
    if (!w) { vx_errno = errno; return NULL; }
    const char *out = vx_collected(vx_utf8_of(w, -1));
    free(w);
    return out;
}

// Returns the environment variable [name], or NULL when it isn't set.
VX_FN const char *vx_os_get_env(const char *name) {
    wchar_t *wname = vx_utf16_of(name);
    DWORD n = GetEnvironmentVariableW(wname, NULL, 0);
    if (n == 0) {
        bool empty = GetLastError() != ERROR_ENVVAR_NOT_FOUND;
        free(wname);
        return empty ? "" : NULL;
    }
    wchar_t *w = malloc(n * sizeof(wchar_t));
    if (!w) vx_out_of_memory();
    GetEnvironmentVariableW(wname, w, n);
    free(wname);
    const char *out = vx_collected(vx_utf8_of(w, -1));
    free(w);
    return out;
}

// Sets the environment variable [name] for this program, its C library
// and the programs it starts.
VX_FN void vx_os_set_env(const char *name, const char *value) {
    wchar_t *wname = vx_utf16_of(name), *wvalue = vx_utf16_of(value);
    _wputenv_s(wname, wvalue);
    // The C library removes a variable set to "", which Windows keeps.
    if (!*value) SetEnvironmentVariableW(wname, L"");
    free(wname);
    free(wvalue);
}

// Returns the exit status of a finished child.
VX_FN int64_t vx_os_status(int status) { return status; }
#else
VX_FN const char *vx_os_cwd(void) {
    char buf[4096];
    if (!getcwd(buf, sizeof buf)) { vx_errno = errno; return NULL; }
    size_t n = strlen(buf);
    char *out = vx_alloc_atomic(n + 1);
    memcpy(out, buf, n + 1); // gc: atomic: text
    return out;
}

// Returns the environment variable [name], or NULL when it isn't set.
VX_FN const char *vx_os_get_env(const char *name) { return getenv(name); }

VX_FN void vx_os_set_env(const char *name, const char *value) { setenv(name, value, 1); }

// Returns the exit status of a finished child, or 128 + the signal that
// stopped it.
VX_FN int64_t vx_os_status(int status) {
    if (WIFEXITED(status)) return WEXITSTATUS(status);
    if (WIFSIGNALED(status)) return 128 + WTERMSIG(status);
    return -1;
}
#endif

VX_DATA int64_t vx_os_last_status;

#if !defined(_WIN32) && !defined(VX_FREESTANDING) && !defined(VX_IOS)
// Starting programs, here and in vex:process, holds a lock, since macOS
// can't make a pipe or socket that closes on exec in one step: a program
// another isolate starts between the two would inherit it, and keep the
// pipe open after the program it was made for ends. Hidden, so a library
// doesn't export them.
__attribute__((visibility("hidden"))) void vx_spawn_lock(void);
__attribute__((visibility("hidden"))) void vx_spawn_unlock(void);
#if VX_RT_BODY
static pthread_mutex_t vx_spawn_mu = PTHREAD_MUTEX_INITIALIZER;
void vx_spawn_lock(void) { pthread_mutex_lock(&vx_spawn_mu); }
void vx_spawn_unlock(void) { pthread_mutex_unlock(&vx_spawn_mu); }
#endif

extern char **environ;

// Starts [cmd] with the shell, with this program's standard streams, or
// its stdout sent to [out] unless that is -1, and the default handling of
// every signal. On macOS it inherits no other descriptor, even one not yet
// marked to close on exec. Called with the spawn lock held. Returns its
// process ID, or -1 with the reason in errno.
VX_FN pid_t vx_os_spawn(const char *cmd, int out) {
    char *argv[] = {"sh", "-c", (char *)cmd, NULL};
#if defined(__ANDROID__) && __ANDROID_API__ < 28
    // Android has posix_spawn from API level 28. Only async-signal-safe
    // calls in the child.
    pid_t pid = fork();
    if (pid != 0) return pid;
    struct sigaction dfl;
    memset(&dfl, 0, sizeof dfl); // gc: atomic: stack
    dfl.sa_handler = SIG_DFL;
    sigaction(SIGINT, &dfl, NULL);
    sigaction(SIGQUIT, &dfl, NULL);
    sigaction(SIGPIPE, &dfl, NULL);
    sigset_t none;
    sigemptyset(&none);
    sigprocmask(SIG_SETMASK, &none, NULL);
    if (out >= 0 && dup2(out, 1) < 0) _exit(127);
    execve(_PATH_BSHELL, argv, environ);
    _exit(127);
#else
    posix_spawn_file_actions_t fa;
    posix_spawnattr_t at;
    posix_spawn_file_actions_init(&fa);
    posix_spawnattr_init(&at);
    short flags = POSIX_SPAWN_SETSIGDEF | POSIX_SPAWN_SETSIGMASK;
#ifdef __APPLE__
    flags |= POSIX_SPAWN_CLOEXEC_DEFAULT;
    for (int i = 0; i < 3; i++) {
        if (i != 1 || out < 0) posix_spawn_file_actions_addinherit_np(&fa, i);
    }
#endif
    if (out >= 0) posix_spawn_file_actions_adddup2(&fa, out, 1);
    sigset_t sigs;
    sigemptyset(&sigs);
    posix_spawnattr_setsigmask(&at, &sigs);
    sigaddset(&sigs, SIGINT);
    sigaddset(&sigs, SIGQUIT);
    sigaddset(&sigs, SIGPIPE);
    posix_spawnattr_setsigdefault(&at, &sigs);
    posix_spawnattr_setflags(&at, flags);
    pid_t pid;
    int e = posix_spawn(&pid, _PATH_BSHELL, &fa, &at, argv, environ);
    posix_spawn_file_actions_destroy(&fa);
    posix_spawnattr_destroy(&at);
    if (e) {
        errno = e;
        return -1;
    }
    return pid;
#endif
}

// Waits for the child [pid] and returns its status, or -1.
VX_FN int vx_os_reap(pid_t pid) {
    int status;
    while (waitpid(pid, &status, 0) < 0) {
        if (errno != EINTR) return -1;
    }
    return status;
}

// Runs [cmd] with the shell; returns its exit status, or -1 if it couldn't
// start. As with system(), Ctrl-C and Ctrl-\ stop the command but not
// this program while it waits.
VX_FN int64_t vx_os_run(const char *cmd) {
    fflush(stdout);
    struct sigaction ign, old_int, old_quit;
    memset(&ign, 0, sizeof ign); // gc: atomic: stack
    ign.sa_handler = SIG_IGN;
    sigemptyset(&ign.sa_mask);
    sigaction(SIGINT, &ign, &old_int);
    sigaction(SIGQUIT, &ign, &old_quit);
    vx_spawn_lock();
    pid_t pid = vx_os_spawn(cmd, -1);
    vx_spawn_unlock();
    int status = pid < 0 ? -1 : vx_os_reap(pid);
    int e = errno;
    sigaction(SIGINT, &old_int, NULL);
    sigaction(SIGQUIT, &old_quit, NULL);
    if (status == -1) { vx_errno = e; return -1; }
    return vx_os_status(status);
}

// Runs [cmd] with the shell and returns what it printed; its exit status
// is left in vx_os_last_status.
VX_FN const char *vx_os_output(const char *cmd) {
    fflush(stdout);
    int fds[2];
    vx_spawn_lock();
#ifdef __linux__
    int made = pipe2(fds, O_CLOEXEC);
#else
    int made = pipe(fds);
    if (made == 0) {
        fcntl(fds[0], F_SETFD, FD_CLOEXEC);
        fcntl(fds[1], F_SETFD, FD_CLOEXEC);
    }
#endif
    pid_t pid = made < 0 ? -1 : vx_os_spawn(cmd, fds[1]);
    vx_spawn_unlock();
    if (pid < 0) {
        vx_errno = errno;
        if (made == 0) {
            close(fds[0]);
            close(fds[1]);
        }
        return NULL;
    }
    close(fds[1]);
    size_t cap = 4096, len = 0;
    char *buf = vx_alloc_atomic(cap);
    for (;;) {
        ssize_t n = read(fds[0], buf + len, cap - len - 1);
        if (n < 0 && errno == EINTR) continue;
        if (n <= 0) break;
        len += (size_t)n;
        if (cap - len < 2) {
            buf = vx_realloc(buf, cap * 2, 1); // gc: atomic: text
            cap *= 2;
        }
    }
    buf[len] = 0;
    close(fds[0]);
    int status = vx_os_reap(pid);
    vx_os_last_status = status == -1 ? -1 : vx_os_status(status);
    return buf;
}
#elif defined(_WIN32)
// Sets vx_errno from a Windows error that stopped a start.
VX_FN void vx_os_win_fail(DWORD e) {
    vx_errno = e == ERROR_FILE_NOT_FOUND || e == ERROR_PATH_NOT_FOUND ? ENOENT
               : e == ERROR_ACCESS_DENIED                          ? EACCES
               : e == ERROR_NOT_ENOUGH_MEMORY || e == ERROR_OUTOFMEMORY ? ENOMEM
                                                                    : EIO;
}

// Returns an inheritable copy of this program's standard handle [which],
// or of the null device when it has none.
VX_FN HANDLE vx_os_win_std(DWORD which) {
    HANDLE self = GetCurrentProcess(), h = NULL, std = GetStdHandle(which);
    if (std && std != INVALID_HANDLE_VALUE && DuplicateHandle(self, std, self, &h, 0, TRUE, DUPLICATE_SAME_ACCESS)) return h;
    SECURITY_ATTRIBUTES sa = {sizeof sa, NULL, TRUE};
    h = CreateFileW(L"NUL", which == STD_INPUT_HANDLE ? GENERIC_READ : GENERIC_WRITE, FILE_SHARE_READ | FILE_SHARE_WRITE, &sa, OPEN_EXISTING, 0, NULL);
    return h == INVALID_HANDLE_VALUE ? NULL : h;
}

// Starts [cmd] with the command interpreter, as system() does, with this
// program's stdin and stderr and its stdout sent to [out], or this
// program's when [out] is NULL, and returns the process, or NULL with
// vx_errno set. The child inherits only those three handles, never one
// that vex:process is handing to a program it starts on another isolate:
// system() and popen() pass every inheritable handle on, which kept a
// pipe of another child open after that child ended.
VX_FN HANDLE vx_os_win_start(const char *cmd, HANDLE out) {
    wchar_t *wcmd = vx_utf16_of(cmd);
    wchar_t shell[MAX_PATH];
    // CreateProcessW doesn't look an application name up on PATH, so the
    // fallback is the full path of the system's cmd.exe. Without one the
    // start fails: a bare "cmd.exe" would be looked for in the current
    // directory first.
    DWORD n = GetEnvironmentVariableW(L"ComSpec", shell, MAX_PATH);
    if (n == 0 || n >= MAX_PATH) {
        UINT s = GetSystemDirectoryW(shell, MAX_PATH - 8);
        if (s == 0 || s >= MAX_PATH - 8) {
            DWORD e = s == 0 ? GetLastError() : ERROR_INSUFFICIENT_BUFFER;
            free(wcmd);
            vx_os_win_fail(e);
            return NULL;
        }
        wcscat(shell, L"\\cmd.exe");
    }
    size_t len = wcslen(shell) + wcslen(wcmd) + 8;
    wchar_t *line = malloc(len * sizeof(wchar_t));
    HANDLE child[3] = {vx_os_win_std(STD_INPUT_HANDLE), NULL, vx_os_win_std(STD_ERROR_HANDLE)};
    HANDLE self = GetCurrentProcess(), proc = NULL;
    if (out) {
        if (!DuplicateHandle(self, out, self, &child[1], 0, TRUE, DUPLICATE_SAME_ACCESS)) child[1] = NULL;
    } else {
        child[1] = vx_os_win_std(STD_OUTPUT_HANDLE);
    }
    LPPROC_THREAD_ATTRIBUTE_LIST attrs = NULL;
    DWORD e = ERROR_NOT_ENOUGH_MEMORY;
    if (!line || !child[0] || !child[1] || !child[2]) {
        if (line) e = GetLastError();
        goto done;
    }
    wcscpy(line, L"\"");
    wcscat(line, shell);
    wcscat(line, L"\" /c ");
    wcscat(line, wcmd);
    SIZE_T size = 0;
    InitializeProcThreadAttributeList(NULL, 1, 0, &size);
    if (!(attrs = malloc(size))) goto done;
    if (!InitializeProcThreadAttributeList(attrs, 1, 0, &size)) {
        e = GetLastError();
        free(attrs);
        attrs = NULL;
        goto done;
    }
    if (!UpdateProcThreadAttribute(attrs, 0, PROC_THREAD_ATTRIBUTE_HANDLE_LIST, child, sizeof child, NULL, NULL)) {
        e = GetLastError();
        goto done;
    }
    STARTUPINFOEXW si;
    memset(&si, 0, sizeof si); // gc: atomic: stack
    si.StartupInfo.cb = sizeof si;
    si.StartupInfo.dwFlags = STARTF_USESTDHANDLES;
    si.StartupInfo.hStdInput = child[0];
    si.StartupInfo.hStdOutput = child[1];
    si.StartupInfo.hStdError = child[2];
    si.lpAttributeList = attrs;
    PROCESS_INFORMATION pi;
    if (CreateProcessW(shell, line, NULL, NULL, TRUE, EXTENDED_STARTUPINFO_PRESENT, NULL, NULL, &si.StartupInfo, &pi)) {
        CloseHandle(pi.hThread);
        proc = pi.hProcess;
    } else {
        e = GetLastError();
    }
done:
    if (attrs) {
        DeleteProcThreadAttributeList(attrs);
        free(attrs);
    }
    for (int i = 0; i < 3; i++) {
        if (child[i]) CloseHandle(child[i]);
    }
    free(line);
    free(wcmd);
    if (!proc) vx_os_win_fail(e);
    return proc;
}

// Waits for [proc], closes it and returns its exit status, or -1.
VX_FN int64_t vx_os_win_reap(HANDLE proc) {
    DWORD code = 0;
    bool ok = WaitForSingleObject(proc, INFINITE) == WAIT_OBJECT_0 && GetExitCodeProcess(proc, &code);
    CloseHandle(proc);
    return ok ? (int64_t)code : -1;
}

// Runs [cmd] with the shell; returns its exit status, or -1 if it couldn't
// start.
VX_FN int64_t vx_os_run(const char *cmd) {
    fflush(stdout);
    HANDLE proc = vx_os_win_start(cmd, NULL);
    if (!proc) return -1;
    int64_t status = vx_os_win_reap(proc);
    if (status == -1) vx_errno = EIO;
    return status;
}

// Runs [cmd] with the shell and returns what it printed, with each \r\n
// read as \n as from popen(); its exit status is left in
// vx_os_last_status.
VX_FN const char *vx_os_output(const char *cmd) {
    fflush(stdout);
    HANDLE rd, wr;
    if (!CreatePipe(&rd, &wr, NULL, 0)) {
        vx_os_win_fail(GetLastError());
        return NULL;
    }
    HANDLE proc = vx_os_win_start(cmd, wr);
    CloseHandle(wr);
    if (!proc) {
        CloseHandle(rd);
        return NULL;
    }
    size_t cap = 4096, len = 0;
    char *buf = vx_alloc_atomic(cap);
    for (;;) {
        DWORD n = 0;
        if (!ReadFile(rd, buf + len, (DWORD)(cap - len - 1), &n, NULL) || n == 0) break;
        len += n;
        if (cap - len < 2) {
            buf = vx_realloc(buf, cap * 2, 1); // gc: atomic: text
            cap *= 2;
        }
    }
    CloseHandle(rd);
    size_t j = 0;
    for (size_t i = 0; i < len; i++) {
        if (buf[i] == '\r' && i + 1 < len && buf[i + 1] == '\n') continue;
        buf[j++] = buf[i];
    }
    buf[j] = 0;
    vx_os_last_status = vx_os_win_reap(proc);
    return buf;
}
#else
// Runs [cmd] with the shell; returns its exit status, or -1 if it couldn't
// start.
VX_FN int64_t vx_os_run(const char *cmd) {
#ifdef VX_IOS
    (void)cmd;
    vx_errno = VX_NO_SPAWN;
    return -1;
#else
    fflush(stdout);
    int status = system(cmd);
    if (status == -1) { vx_errno = errno; return -1; }
    return vx_os_status(status);
#endif
}

// Runs [cmd] with the shell and returns what it printed; its exit status
// is left in vx_os_last_status.
VX_FN const char *vx_os_output(const char *cmd) {
#ifdef VX_IOS
    (void)cmd;
    vx_errno = VX_NO_SPAWN;
    return NULL;
#endif
    fflush(stdout);
    FILE *p = popen(cmd, "r");
    if (!p) { vx_errno = errno; return NULL; }
    size_t cap = 4096, len = 0, n;
    char *buf = vx_alloc_atomic(cap);
    while ((n = fread(buf + len, 1, cap - len - 1, p)) > 0) {
        len += n;
        if (cap - len < 2) {
            buf = vx_realloc(buf, cap * 2, 1); // gc: atomic: text
            cap *= 2;
        }
    }
    buf[len] = 0;
    int status = pclose(p);
    vx_os_last_status = status == -1 ? -1 : vx_os_status(status);
    return buf;
}
#endif

VX_FN int64_t vx_os_status_of_last(void) { return vx_os_last_status; }

// --- Regular expressions ---
//
// The engine behind vex:regex. A pattern is parsed into a tree, compiled
// to a program, and run by a backtracking matcher that remembers which
// (instruction, position) pairs already failed, so matching takes time
// proportional to the program's size times the text's length. Matches
// prefer the leftmost start, then the first alternative, as in Perl.

enum { VX_RN_CHAR, VX_RN_ANY, VX_RN_CLASS, VX_RN_BOL, VX_RN_EOL, VX_RN_WORDB, VX_RN_NWORDB,
       VX_RN_GROUP, VX_RN_CAT, VX_RN_ALT, VX_RN_REPEAT, VX_RN_EMPTY };

enum { VX_RE_CHAR, VX_RE_ANY, VX_RE_CLASS, VX_RE_BOL, VX_RE_EOL, VX_RE_WORDB, VX_RE_NWORDB,
       VX_RE_SPLIT, VX_RE_JMP, VX_RE_SAVE, VX_RE_MATCH };

// The most a counted repeat may ask for, and the longest program.
#define VX_RE_MAX_REPEAT 1000
#define VX_RE_MAX_PROG 100000

typedef struct {
    int kind;
    int a, b;          // children; for a class, its first range and count
    int min, max;      // repeat counts, max -1 for no limit; a group's number, -1 if it captures nothing
    bool greedy, neg;
    uint32_t c;
} vx_re_node;

typedef struct {
    uint8_t op;
    bool neg;
    int32_t x, y;      // jump targets; a class's first range and count; a save's slot
    uint32_t c;
} vx_re_inst;

typedef struct {
    vx_re_inst *code;
    int n, cap;
    uint32_t *ranges;  // pairs of lowest and highest code point
    int nranges;
    int groups;        // capturing groups, not counting the whole match
    char **names;      // the name of each group from 1, or NULL
    bool icase;
} vx_re_prog;

typedef struct {
    const char *p;
    int64_t n, i;
    vx_re_node *nodes;
    int nn, ncap;
    uint32_t *ranges;
    int nr, rcap;
    int groups;
    char **names;
    int names_cap;
    bool icase;
    bool failed;
    char err[200];
} vx_re_parser;

VX_DATA VX_TLS char vx_re_err[256];

// Returns the character index of byte [i] of the pattern, for messages.
VX_FN int64_t vx_re_column(vx_re_parser *ps, int64_t i) {
    vx_str s = {ps->p, ps->n};
    int64_t col = 0;
    for (int64_t b = 0; b < i && b < ps->n; b += vx_utf8_width(s, b)) col++;
    return col;
}

VX_FN int vx_re_fail(vx_re_parser *ps, int64_t at, const char *fmt, ...) {
    if (ps->failed) return -1;
    ps->failed = true;
    char msg[160];
    va_list ap;
    va_start(ap, fmt);
    vsnprintf(msg, sizeof msg, fmt, ap);
    va_end(ap);
    snprintf(ps->err, sizeof ps->err, "%s at character %" PRId64, msg, vx_re_column(ps, at));
    return -1;
}

VX_FN int vx_re_node_new(vx_re_parser *ps, int kind) {
    if (ps->nn == ps->ncap) {
        ps->ncap = ps->ncap ? ps->ncap * 2 : 32;
        ps->nodes = realloc(ps->nodes, (size_t)ps->ncap * sizeof(vx_re_node));
        if (!ps->nodes) abort();
    }
    ps->nodes[ps->nn] = (vx_re_node){.kind = kind, .a = -1, .b = -1, .min = -1, .max = -1, .greedy = true};
    return ps->nn++;
}

VX_FN int vx_re_pair(vx_re_parser *ps, int kind, int a, int b) {
    if (a < 0) return b;
    if (b < 0) return a;
    int n = vx_re_node_new(ps, kind);
    ps->nodes[n].a = a;
    ps->nodes[n].b = b;
    return n;
}

VX_FN void vx_re_range(vx_re_parser *ps, uint32_t lo, uint32_t hi) {
    if (ps->nr + 2 > ps->rcap) {
        ps->rcap = ps->rcap ? ps->rcap * 2 : 32;
        ps->ranges = realloc(ps->ranges, (size_t)ps->rcap * sizeof(uint32_t));
        if (!ps->ranges) abort();
    }
    ps->ranges[ps->nr++] = lo;
    ps->ranges[ps->nr++] = hi;
}

// Returns the code point at byte [*i] of the pattern and moves past it.
VX_FN uint32_t vx_re_decode(const char *p, int64_t n, int64_t *i) {
    vx_str s = {p, n};
    int64_t w = vx_utf8_width(s, *i);
    unsigned char c = (unsigned char)p[*i];
    uint32_t cp = c;
    if (w == 2) cp = c & 0x1F;
    else if (w == 3) cp = c & 0x0F;
    else if (w == 4) cp = c & 0x07;
    for (int64_t k = 1; k < w; k++) cp = (cp << 6) | ((unsigned char)p[*i + k] & 0x3F);
    *i += w;
    return cp;
}

// Adds the ranges of the class escape [c] (d, w or s, in either case),
// negated for the capital letters inside a bracket class.
VX_FN void vx_re_class_escape(vx_re_parser *ps, char c) {
    switch (c | 0x20) {
    case 'd':
        vx_re_range(ps, '0', '9');
        break;
    case 'w':
        vx_re_range(ps, '0', '9');
        vx_re_range(ps, 'A', 'Z');
        vx_re_range(ps, '_', '_');
        vx_re_range(ps, 'a', 'z');
        break;
    case 's':
        vx_re_range(ps, '\t', '\r');
        vx_re_range(ps, ' ', ' ');
        break;
    }
}

// Adds the complement of the ranges from [start] on, which are sorted.
VX_FN void vx_re_complement(vx_re_parser *ps, int start) {
    int end = ps->nr;
    uint32_t next = 0;
    for (int k = start; k < end; k += 2) {
        if (ps->ranges[k] > next) vx_re_range(ps, next, ps->ranges[k] - 1);
        next = ps->ranges[k + 1] + 1;
    }
    vx_re_range(ps, next, 0x10FFFF);
    memmove(ps->ranges + start, ps->ranges + end, (size_t)(ps->nr - end) * sizeof(uint32_t)); // gc: atomic: malloc ranges
    ps->nr -= end - start;
}

// Reads the escape after a backslash at [*i] that stands for one
// character, or returns false for an unknown one.
VX_FN bool vx_re_char_escape(vx_re_parser *ps, uint32_t *out) {
    char c = ps->p[ps->i];
    static const char map[][2] = {{'n', '\n'}, {'t', '\t'}, {'r', '\r'}, {'f', '\f'}, {'v', '\v'}, {'0', 0}};
    for (size_t k = 0; k < sizeof map / sizeof map[0]; k++) {
        if (map[k][0] == c) {
            *out = (uint32_t)map[k][1];
            ps->i++;
            return true;
        }
    }
    if ((unsigned char)c < 0x80 && !isalnum((unsigned char)c)) {
        *out = (uint32_t)c;
        ps->i++;
        return true;
    }
    return false;
}

// Parses a bracket class; [*i] is just past the [.
VX_FN int vx_re_parse_class(vx_re_parser *ps) {
    int64_t open = ps->i - 1;
    bool neg = false;
    if (ps->i < ps->n && ps->p[ps->i] == '^') {
        neg = true;
        ps->i++;
    }
    int start = ps->nr;
    bool first = true;
    for (;;) {
        if (ps->i >= ps->n) return vx_re_fail(ps, open, "missing ] to close the class");
        char c = ps->p[ps->i];
        if (c == ']' && !first) {
            ps->i++;
            break;
        }
        first = false;
        uint32_t lo;
        if (c == '\\') {
            ps->i++;
            if (ps->i >= ps->n) return vx_re_fail(ps, ps->i - 1, "the pattern ends after \\");
            char e = ps->p[ps->i];
            if (strchr("dwsDWS", e)) {
                ps->i++;
                if (e >= 'a') {
                    vx_re_class_escape(ps, e);
                } else {
                    int sub = ps->nr;
                    vx_re_class_escape(ps, e);
                    vx_re_complement(ps, sub);
                }
                continue;
            }
            if (!vx_re_char_escape(ps, &lo)) return vx_re_fail(ps, ps->i - 1, "unknown escape \\%c", e);
        } else {
            lo = vx_re_decode(ps->p, ps->n, &ps->i);
        }
        uint32_t hi = lo;
        if (ps->i + 1 < ps->n && ps->p[ps->i] == '-' && ps->p[ps->i + 1] != ']') {
            int64_t dash = ps->i;
            ps->i++;
            if (ps->p[ps->i] == '\\') {
                ps->i++;
                if (ps->i >= ps->n || !vx_re_char_escape(ps, &hi)) return vx_re_fail(ps, dash, "a range must end in a single character");
            } else {
                hi = vx_re_decode(ps->p, ps->n, &ps->i);
            }
            if (hi < lo) return vx_re_fail(ps, dash, "the range ends before it starts");
        }
        vx_re_range(ps, lo, hi);
        if (ps->icase) {
            uint32_t a = lo < 'A' ? 'A' : lo, b = hi > 'Z' ? 'Z' : hi;
            if (a <= b) vx_re_range(ps, a + 32, b + 32);
            a = lo < 'a' ? 'a' : lo, b = hi > 'z' ? 'z' : hi;
            if (a <= b) vx_re_range(ps, a - 32, b - 32);
        }
    }
    // Sort and merge the ranges, so the class can be complemented and
    // searched in order.
    int count = (ps->nr - start) / 2;
    uint32_t *r = ps->ranges + start;
    for (int x = 1; x < count; x++) {
        uint32_t lo = r[2 * x], hi = r[2 * x + 1];
        int y = x - 1;
        while (y >= 0 && r[2 * y] > lo) {
            r[2 * y + 2] = r[2 * y];
            r[2 * y + 3] = r[2 * y + 1];
            y--;
        }
        r[2 * y + 2] = lo;
        r[2 * y + 3] = hi;
    }
    int m = 0;
    for (int x = 0; x < count; x++) {
        if (m > 0 && r[2 * x] <= r[2 * m - 1] + 1) {
            if (r[2 * x + 1] > r[2 * m - 1]) r[2 * m - 1] = r[2 * x + 1];
        } else {
            r[2 * m] = r[2 * x];
            r[2 * m + 1] = r[2 * x + 1];
            m++;
        }
    }
    ps->nr = start + 2 * m;
    if (neg) vx_re_complement(ps, start);
    int node = vx_re_node_new(ps, VX_RN_CLASS);
    ps->nodes[node].a = start;
    ps->nodes[node].b = (ps->nr - start) / 2;
    return node;
}

VX_FN int vx_re_parse_alt(vx_re_parser *ps, int depth);

// Reads a whole number at [*i] for a repeat count; -1 when there is none.
VX_FN int vx_re_count(vx_re_parser *ps) {
    if (ps->i >= ps->n || !isdigit((unsigned char)ps->p[ps->i])) return -1;
    int v = 0;
    while (ps->i < ps->n && isdigit((unsigned char)ps->p[ps->i])) {
        if (v <= VX_RE_MAX_REPEAT) v = v * 10 + (ps->p[ps->i] - '0');
        ps->i++;
    }
    return v;
}

VX_FN int vx_re_parse_atom(vx_re_parser *ps, int depth) {
    int64_t at = ps->i;
    char c = ps->p[ps->i];
    switch (c) {
    case '(': {
        ps->i++;
        int group = -1;
        if (ps->i < ps->n && ps->p[ps->i] == '?') {
            if (ps->i + 1 < ps->n && ps->p[ps->i + 1] == ':') {
                ps->i += 2;
            } else if (ps->i + 1 < ps->n && ps->p[ps->i + 1] == '<') {
                ps->i += 2;
                int64_t name = ps->i;
                while (ps->i < ps->n && (isalnum((unsigned char)ps->p[ps->i]) || ps->p[ps->i] == '_')) ps->i++;
                if (ps->i == name || isdigit((unsigned char)ps->p[name])) return vx_re_fail(ps, name, "a group name must start with a letter or _");
                if (ps->i >= ps->n || ps->p[ps->i] != '>') return vx_re_fail(ps, ps->i, "missing > after the group name");
                size_t len = (size_t)(ps->i - name);
                for (int g = 0; g < ps->groups; g++) {
                    if (ps->names[g] && strlen(ps->names[g]) == len && memcmp(ps->names[g], ps->p + name, len) == 0) {
                        return vx_re_fail(ps, name, "the group name '%.*s' is used twice", (int)len, ps->p + name);
                    }
                }
                group = ps->groups++;
                if (ps->groups > ps->names_cap) {
                    ps->names_cap = ps->names_cap ? ps->names_cap * 2 : 8;
                    ps->names = realloc(ps->names, (size_t)ps->names_cap * sizeof(char *));
                    if (!ps->names) abort();
                }
                ps->names[group] = strndup(ps->p + name, len);
                ps->i++;
            } else {
                return vx_re_fail(ps, ps->i, "unknown group kind; use (?:...) or (?<name>...)");
            }
        } else {
            group = ps->groups++;
            if (ps->groups > ps->names_cap) {
                ps->names_cap = ps->names_cap ? ps->names_cap * 2 : 8;
                ps->names = realloc(ps->names, (size_t)ps->names_cap * sizeof(char *));
                if (!ps->names) abort();
            }
            ps->names[group] = NULL;
        }
        int inner = vx_re_parse_alt(ps, depth + 1);
        if (ps->failed) return -1;
        if (ps->i >= ps->n || ps->p[ps->i] != ')') return vx_re_fail(ps, at, "missing ) to close the group");
        ps->i++;
        int node = vx_re_node_new(ps, VX_RN_GROUP);
        ps->nodes[node].a = inner;
        ps->nodes[node].min = group < 0 ? -1 : group + 1;
        return node;
    }
    case ')':
        return vx_re_fail(ps, at, "unmatched )");
    case '[':
        ps->i++;
        return vx_re_parse_class(ps);
    case '.':
        ps->i++;
        return vx_re_node_new(ps, VX_RN_ANY);
    case '^':
        ps->i++;
        return vx_re_node_new(ps, VX_RN_BOL);
    case '$':
        ps->i++;
        return vx_re_node_new(ps, VX_RN_EOL);
    case '*': case '+': case '?':
        return vx_re_fail(ps, at, "nothing to repeat before %c", c);
    case '{':
        return vx_re_fail(ps, at, "nothing to repeat before {; write \\{ for a brace");
    case '\\': {
        ps->i++;
        if (ps->i >= ps->n) return vx_re_fail(ps, at, "the pattern ends after \\");
        char e = ps->p[ps->i];
        if (e == 'b' || e == 'B') {
            ps->i++;
            return vx_re_node_new(ps, e == 'b' ? VX_RN_WORDB : VX_RN_NWORDB);
        }
        if (strchr("dwsDWS", e)) {
            ps->i++;
            int start = ps->nr;
            vx_re_class_escape(ps, e);
            if (e < 'a') vx_re_complement(ps, start);
            int node = vx_re_node_new(ps, VX_RN_CLASS);
            ps->nodes[node].a = start;
            ps->nodes[node].b = (ps->nr - start) / 2;
            return node;
        }
        uint32_t cp;
        if (!vx_re_char_escape(ps, &cp)) return vx_re_fail(ps, at, "unknown escape \\%c", e);
        int node = vx_re_node_new(ps, VX_RN_CHAR);
        ps->nodes[node].c = cp;
        return node;
    }
    default: {
        int node = vx_re_node_new(ps, VX_RN_CHAR);
        ps->nodes[node].c = vx_re_decode(ps->p, ps->n, &ps->i);
        return node;
    }
    }
}

// Parses an atom and the repeat after it, if any.
VX_FN int vx_re_parse_repeat(vx_re_parser *ps, int depth) {
    int atom = vx_re_parse_atom(ps, depth);
    if (ps->failed || ps->i >= ps->n) return atom;
    int64_t at = ps->i;
    char c = ps->p[ps->i];
    int min, max;
    if (c == '*') min = 0, max = -1;
    else if (c == '+') min = 1, max = -1;
    else if (c == '?') min = 0, max = 1;
    else if (c == '{') {
        ps->i++;
        min = vx_re_count(ps);
        if (min < 0) return vx_re_fail(ps, at, "expected a count after {; write \\{ for a brace");
        max = min;
        if (ps->i < ps->n && ps->p[ps->i] == ',') {
            ps->i++;
            max = vx_re_count(ps);
        }
        if (ps->i >= ps->n || ps->p[ps->i] != '}') return vx_re_fail(ps, at, "missing } to close the repeat count");
        if (min > VX_RE_MAX_REPEAT || max > VX_RE_MAX_REPEAT) return vx_re_fail(ps, at, "repeat counts can be at most %d", VX_RE_MAX_REPEAT);
        if (max >= 0 && max < min) return vx_re_fail(ps, at, "the repeat count {%d,%d} has its largest first", min, max);
    } else {
        return atom;
    }
    ps->i++;
    int kind = ps->nodes[atom].kind;
    if (kind == VX_RN_BOL || kind == VX_RN_EOL || kind == VX_RN_WORDB || kind == VX_RN_NWORDB) {
        return vx_re_fail(ps, at, "an anchor can't be repeated");
    }
    bool greedy = true;
    if (ps->i < ps->n && ps->p[ps->i] == '?') {
        greedy = false;
        ps->i++;
    }
    if (ps->i < ps->n && strchr("*+?{", ps->p[ps->i])) {
        return vx_re_fail(ps, ps->i, "a repeat can't follow another; put the first in (?:...)");
    }
    int node = vx_re_node_new(ps, VX_RN_REPEAT);
    ps->nodes[node].a = atom;
    ps->nodes[node].min = min;
    ps->nodes[node].max = max;
    ps->nodes[node].greedy = greedy;
    return node;
}

VX_FN int vx_re_parse_cat(vx_re_parser *ps, int depth) {
    int left = -1;
    while (!ps->failed && ps->i < ps->n && ps->p[ps->i] != '|' && !(ps->p[ps->i] == ')' && depth > 0)) {
        left = vx_re_pair(ps, VX_RN_CAT, left, vx_re_parse_repeat(ps, depth));
    }
    return left < 0 ? vx_re_node_new(ps, VX_RN_EMPTY) : left;
}

VX_FN int vx_re_parse_alt(vx_re_parser *ps, int depth) {
    if (depth > 200) return vx_re_fail(ps, ps->i, "groups are nested too deeply");
    int left = vx_re_parse_cat(ps, depth);
    while (!ps->failed && ps->i < ps->n && ps->p[ps->i] == '|') {
        ps->i++;
        int right = vx_re_parse_cat(ps, depth);
        int n = vx_re_node_new(ps, VX_RN_ALT);
        ps->nodes[n].a = left;
        ps->nodes[n].b = right;
        left = n;
    }
    return left;
}

VX_FN int vx_re_emit(vx_re_prog *p, vx_re_inst in) {
    if (p->n == p->cap) {
        p->cap = p->cap ? p->cap * 2 : 64;
        p->code = realloc(p->code, (size_t)p->cap * sizeof(vx_re_inst));
        if (!p->code) abort();
    }
    p->code[p->n] = in;
    return p->n++;
}

// Writes the program for node [k]; false when it grows too long.
VX_FN bool vx_re_gen(vx_re_parser *ps, vx_re_prog *p, int k) {
    if (p->n > VX_RE_MAX_PROG) return false;
    vx_re_node *nd = &ps->nodes[k];
    switch (nd->kind) {
    case VX_RN_CHAR:
        vx_re_emit(p, (vx_re_inst){.op = VX_RE_CHAR, .c = ps->icase && nd->c >= 'A' && nd->c <= 'Z' ? nd->c + 32 : nd->c});
        return true;
    case VX_RN_ANY: vx_re_emit(p, (vx_re_inst){.op = VX_RE_ANY}); return true;
    case VX_RN_CLASS: vx_re_emit(p, (vx_re_inst){.op = VX_RE_CLASS, .x = nd->a, .y = nd->b}); return true;
    case VX_RN_BOL: vx_re_emit(p, (vx_re_inst){.op = VX_RE_BOL}); return true;
    case VX_RN_EOL: vx_re_emit(p, (vx_re_inst){.op = VX_RE_EOL}); return true;
    case VX_RN_WORDB: vx_re_emit(p, (vx_re_inst){.op = VX_RE_WORDB}); return true;
    case VX_RN_NWORDB: vx_re_emit(p, (vx_re_inst){.op = VX_RE_NWORDB}); return true;
    case VX_RN_EMPTY: return true;
    case VX_RN_GROUP:
        if (nd->min >= 0) vx_re_emit(p, (vx_re_inst){.op = VX_RE_SAVE, .x = 2 * nd->min});
        if (!vx_re_gen(ps, p, nd->a)) return false;
        if (nd->min >= 0) vx_re_emit(p, (vx_re_inst){.op = VX_RE_SAVE, .x = 2 * nd->min + 1});
        return true;
    case VX_RN_CAT: case VX_RN_ALT: {
        // Chains nest to the left; they are walked in a loop, so a long
        // pattern doesn't recurse deeply.
        int kind = nd->kind, count = 0;
        for (int at = k; ps->nodes[at].kind == kind; at = ps->nodes[at].a) count++;
        int *parts = malloc((size_t)(count + 1) * sizeof(int));
        if (!parts) abort();
        int at = k;
        for (int x = count; x > 0; x--) {
            parts[x] = ps->nodes[at].b;
            at = ps->nodes[at].a;
        }
        parts[0] = at;
        bool ok = true;
        if (kind == VX_RN_CAT) {
            for (int x = 0; x <= count && ok; x++) ok = vx_re_gen(ps, p, parts[x]);
        } else {
            int *jumps = malloc((size_t)count * sizeof(int) + 1);
            if (!jumps) abort();
            for (int x = 0; x < count && ok; x++) {
                int split = vx_re_emit(p, (vx_re_inst){.op = VX_RE_SPLIT});
                p->code[split].x = p->n;
                ok = vx_re_gen(ps, p, parts[x]);
                jumps[x] = vx_re_emit(p, (vx_re_inst){.op = VX_RE_JMP});
                p->code[split].y = p->n;
            }
            if (ok) ok = vx_re_gen(ps, p, parts[count]);
            if (ok) {
                for (int x = 0; x < count; x++) p->code[jumps[x]].x = p->n;
            }
            free(jumps);
        }
        free(parts);
        return ok;
    }
    case VX_RN_REPEAT: {
        int min = nd->min, max = nd->max, child = nd->a;
        bool greedy = nd->greedy;
        for (int r = 0; r < min; r++) {
            if (!vx_re_gen(ps, p, child)) return false;
        }
        if (max < 0) {
            int loop = vx_re_emit(p, (vx_re_inst){.op = VX_RE_SPLIT});
            if (!vx_re_gen(ps, p, child)) return false;
            vx_re_emit(p, (vx_re_inst){.op = VX_RE_JMP, .x = loop});
            p->code[loop].x = greedy ? loop + 1 : p->n;
            p->code[loop].y = greedy ? p->n : loop + 1;
            return true;
        }
        int optional = max - min;
        int *splits = malloc((size_t)(optional > 0 ? optional : 1) * sizeof(int));
        if (!splits) abort();
        for (int r = 0; r < optional; r++) {
            splits[r] = vx_re_emit(p, (vx_re_inst){.op = VX_RE_SPLIT});
            if (!vx_re_gen(ps, p, child)) {
                free(splits);
                return false;
            }
        }
        // Each optional copy may end the repeat.
        for (int r = 0; r < optional; r++) {
            p->code[splits[r]].x = greedy ? splits[r] + 1 : p->n;
            p->code[splits[r]].y = greedy ? p->n : splits[r] + 1;
        }
        free(splits);
        return true;
    }
    }
    return true;
}

VX_FN void vx_re_prog_free(vx_re_prog *p) {
    if (!p) return;
    for (int g = 0; g < p->groups; g++) free(p->names[g]);
    free(p->names);
    free(p->code);
    free(p->ranges);
    free(p);
}

// Compiles [pattern], or returns NULL with the reason in vx_re_err.
VX_FN vx_re_prog *vx_re_build(vx_str pattern) {
    vx_re_parser ps = {.p = pattern.ptr, .n = pattern.len};
    if (ps.n >= 4 && memcmp(ps.p, "(?i)", 4) == 0) {
        ps.icase = true;
        ps.i = 4;
    }
    int root = vx_re_parse_alt(&ps, 0);
    if (!ps.failed && ps.i < ps.n) vx_re_fail(&ps, ps.i, "unmatched )");
    vx_re_prog *p = calloc(1, sizeof(vx_re_prog));
    if (!p) abort();
    p->groups = ps.groups;
    p->names = ps.names;
    p->icase = ps.icase;
    if (!ps.failed && !vx_re_gen(&ps, p, root)) {
        snprintf(ps.err, sizeof ps.err, "the pattern is too large; repeat counts multiply its size");
        ps.failed = true;
    }
    if (ps.failed) {
        snprintf(vx_re_err, sizeof vx_re_err, "%s", ps.err);
        free(ps.nodes);
        free(ps.ranges);
        vx_re_prog_free(p);
        return NULL;
    }
    vx_re_emit(p, (vx_re_inst){.op = VX_RE_MATCH});
    p->ranges = ps.ranges;
    p->nranges = ps.nr;
    free(ps.nodes);
    return p;
}

// Recently used programs, by pattern, so a Regex needn't own C memory.
#define VX_RE_CACHE 16
typedef struct {
    char *pattern;
    int64_t len;
    vx_re_prog *prog;
    uint64_t used;
} vx_re_entry;
VX_DATA VX_TLS vx_re_entry vx_re_cache[VX_RE_CACHE];
VX_DATA VX_TLS uint64_t vx_re_clock;

// Returns the program for [pattern], compiling it if it isn't cached.
VX_FN vx_re_prog *vx_re_get(vx_str pattern) {
    vx_re_entry *slot = &vx_re_cache[0];
    for (int k = 0; k < VX_RE_CACHE; k++) {
        vx_re_entry *e = &vx_re_cache[k];
        if (e->prog && e->len == pattern.len && memcmp(e->pattern, pattern.ptr, (size_t)pattern.len) == 0) {
            e->used = ++vx_re_clock;
            return e->prog;
        }
        if (!e->prog || e->used < slot->used) slot = e;
    }
    vx_re_prog *p = vx_re_build(pattern);
    if (!p) return NULL;
    free(slot->pattern);
    vx_re_prog_free(slot->prog);
    slot->pattern = malloc((size_t)pattern.len + 1);
    if (!slot->pattern) abort();
    memcpy(slot->pattern, pattern.ptr, (size_t)pattern.len); // gc: atomic: malloc text
    slot->len = pattern.len;
    slot->prog = p;
    slot->used = ++vx_re_clock;
    return p;
}

// Compiles [pattern] and returns its number of groups, or -1 with the
// reason in vx_re_error.
VX_FN int64_t vx_re_compile(vx_str pattern) {
    vx_re_prog *p = vx_re_get(pattern);
    return p ? p->groups : -1;
}

VX_FN vx_str vx_re_error(void) { return vx_str_from_c(vx_re_err); }

// Returns the name of group [g] of [pattern], counting from 1, or a
// string with a null pointer for a group without one.
VX_FN vx_str vx_re_name(vx_str pattern, int64_t g) {
    vx_re_prog *p = vx_re_get(pattern);
    if (!p || g < 1 || g > p->groups || !p->names[g - 1]) return (vx_str){NULL, 0};
    return vx_str_from_c(p->names[g - 1]);
}

// Which (instruction, position) pairs the current search has tried: a
// row of bits for each text position, valid when its generation is the
// current one, so a new search clears only the rows it reaches.
VX_DATA VX_TLS uint8_t *vx_re_bits;
VX_DATA VX_TLS uint32_t *vx_re_gens;
VX_DATA VX_TLS size_t vx_re_bits_cap, vx_re_gens_cap, vx_re_row_bytes;
VX_DATA VX_TLS uint32_t vx_re_gen_now;

// The jobs left to try: a position to try an instruction at, or a slot
// to restore when backtracking past the save that set it.
typedef struct { int32_t pc, slot; int64_t pos; } vx_re_job;
VX_DATA VX_TLS vx_re_job *vx_re_stack;
VX_DATA VX_TLS size_t vx_re_stack_cap;

// The slots of the last match: two byte offsets per group, -1 when unset.
VX_DATA VX_TLS int64_t *vx_re_caps;
VX_DATA VX_TLS size_t vx_re_caps_cap;

// Prepares the memory of tried pairs for a search of [rows] positions
// with a program of [prog_len] instructions.
VX_FN void vx_re_memo(size_t rows, int prog_len) {
    size_t row_bytes = ((size_t)prog_len + 7) / 8;
    size_t need = rows * row_bytes;
    // A buffer left large by a long text is given back.
    if (need > vx_re_bits_cap || (vx_re_bits_cap > ((size_t)64 << 20) && need < vx_re_bits_cap / 4)) {
        free(vx_re_bits);
        vx_re_bits = malloc(need);
        if (!vx_re_bits) abort();
        vx_re_bits_cap = need;
    }
    if (row_bytes != vx_re_row_bytes || rows > vx_re_gens_cap) {
        if (rows > vx_re_gens_cap) {
            free(vx_re_gens);
            vx_re_gens = malloc(rows * sizeof(uint32_t));
            if (!vx_re_gens) abort();
            vx_re_gens_cap = rows;
        }
        memset(vx_re_gens, 0, vx_re_gens_cap * sizeof(uint32_t)); // gc: atomic: malloc table
        vx_re_row_bytes = row_bytes;
        vx_re_gen_now = 0;
    }
    if (++vx_re_gen_now == 0) {
        memset(vx_re_gens, 0, vx_re_gens_cap * sizeof(uint32_t)); // gc: atomic: malloc table
        vx_re_gen_now = 1;
    }
}

// Marks instruction [pc] at [pos] as tried, and reports whether it was.
VX_FN inline bool vx_re_seen(int32_t pc, int64_t pos) {
    uint8_t *row = vx_re_bits + (size_t)pos * vx_re_row_bytes;
    if (vx_re_gens[pos] != vx_re_gen_now) {
        memset(row, 0, vx_re_row_bytes); // gc: atomic: malloc table
        vx_re_gens[pos] = vx_re_gen_now;
    }
    uint8_t bit = (uint8_t)(1u << (pc & 7));
    if (row[pc >> 3] & bit) return true;
    row[pc >> 3] |= bit;
    return false;
}

VX_FN inline void vx_re_push(int32_t pc, int32_t slot, int64_t pos, size_t *len) {
    if (*len == vx_re_stack_cap) {
        vx_re_stack_cap = vx_re_stack_cap ? vx_re_stack_cap * 2 : 256;
        vx_re_stack = realloc(vx_re_stack, vx_re_stack_cap * sizeof(vx_re_job));
        if (!vx_re_stack) abort();
    }
    vx_re_stack[(*len)++] = (vx_re_job){pc, slot, pos};
}

VX_FN inline bool vx_re_word(const char *s, int64_t n, int64_t i) {
    if (i < 0 || i >= n) return false;
    unsigned char c = (unsigned char)s[i];
    return isalnum(c) || c == '_';
}

VX_FN bool vx_re_in_class(const vx_re_prog *p, const vx_re_inst *in, uint32_t cp) {
    const uint32_t *r = p->ranges + in->x;
    for (int k = 0; k < in->y; k++) {
        if (cp < r[2 * k]) return false;
        if (cp <= r[2 * k + 1]) return true;
    }
    return false;
}

// Tries to match [p] starting at byte [start] of [text]. With [whole],
// the match must also reach the end of the text.
VX_FN bool vx_re_run(const vx_re_prog *p, vx_str text, int64_t start, bool whole) {
    const char *s = text.ptr;
    int64_t n = text.len;
    size_t len = 0;
    vx_re_push(0, -1, start, &len);
    while (len > 0) {
        vx_re_job job = vx_re_stack[--len];
        if (job.slot >= 0) {
            vx_re_caps[job.slot] = job.pos;
            continue;
        }
        int32_t pc = job.pc;
        int64_t pos = job.pos;
        for (;;) {
            if (vx_re_seen(pc, pos)) break;
            const vx_re_inst *in = &p->code[pc];
            bool ok = false;
            switch (in->op) {
            case VX_RE_CHAR: case VX_RE_ANY: case VX_RE_CLASS: {
                if (pos >= n) break;
                int64_t at = pos;
                uint32_t cp = vx_re_decode(s, n, &at);
                if (in->op == VX_RE_ANY) ok = cp != '\n';
                else if (in->op == VX_RE_CHAR) ok = (p->icase && cp >= 'A' && cp <= 'Z' ? cp + 32 : cp) == in->c;
                else ok = vx_re_in_class(p, in, cp);
                if (ok) {
                    pos = at;
                    pc++;
                }
                break;
            }
            case VX_RE_BOL: ok = pos == 0; pc++; break;
            case VX_RE_EOL: ok = pos == n; pc++; break;
            case VX_RE_WORDB: ok = vx_re_word(s, n, pos - 1) != vx_re_word(s, n, pos); pc++; break;
            case VX_RE_NWORDB: ok = vx_re_word(s, n, pos - 1) == vx_re_word(s, n, pos); pc++; break;
            case VX_RE_JMP: ok = true; pc = in->x; break;
            case VX_RE_SPLIT:
                vx_re_push(in->y, -1, pos, &len);
                ok = true;
                pc = in->x;
                break;
            case VX_RE_SAVE:
                vx_re_push(0, in->x, vx_re_caps[in->x], &len);
                vx_re_caps[in->x] = pos;
                ok = true;
                pc++;
                break;
            case VX_RE_MATCH:
                if (whole && pos != n) break;
                vx_re_caps[0] = start;
                vx_re_caps[1] = pos;
                return true;
            }
            if (!ok) break;
        }
    }
    return false;
}

// The last byte offset turned into a character index, so the next one in
// the same text counts on from there.
VX_DATA VX_TLS const char *vx_re_index_text;
VX_DATA VX_TLS int64_t vx_re_index_byte, vx_re_index_char;

// Returns the character index of byte [b] of [text].
VX_FN int64_t vx_re_chars(vx_str text, int64_t b) {
    int64_t i = 0, c = 0;
    if (text.ptr == vx_re_index_text && b >= vx_re_index_byte) {
        i = vx_re_index_byte;
        c = vx_re_index_char;
    }
    for (; i < b && i < text.len; i += vx_utf8_width(text, i)) c++;
    vx_re_index_text = text.ptr;
    vx_re_index_byte = i;
    vx_re_index_char = c;
    return c;
}

// Forgets the character index kept for vx_re_chars, before a new text.
VX_FN void vx_re_reset(void) { vx_re_index_text = NULL; }

// Searches [text] for [pattern] from byte [from], keeping the groups of
// the match for vx_re_cap. With [whole], the match must cover the text
// from [from] to the end.
VX_FN bool vx_re_exec(vx_str pattern, vx_str text, int64_t from, bool whole) {
    vx_re_prog *p = vx_re_get(pattern);
    if (!p || from < 0 || from > text.len) return false;
    size_t slots = 2 * ((size_t)p->groups + 1);
    if (slots > vx_re_caps_cap) {
        vx_re_caps = realloc(vx_re_caps, slots * sizeof(int64_t));
        if (!vx_re_caps) abort();
        vx_re_caps_cap = slots;
    }
    for (size_t k = 0; k < slots; k++) vx_re_caps[k] = -1;
    if (from == 0) vx_re_reset();
    vx_re_memo((size_t)text.len + 1, p->n);
    bool anchored = p->code[0].op == VX_RE_BOL;
    for (int64_t at = from; at <= text.len; at += at < text.len ? vx_utf8_width(text, at) : 1) {
        if (vx_re_run(p, text, at, whole)) return true;
        if (whole || anchored) break;
    }
    return false;
}

// Returns slot [k] of the last match: the start of group k/2 for even k,
// its end for odd k, as a byte offset, or -1 when it took no part.
VX_FN int64_t vx_re_cap(int64_t k) {
    return k >= 0 && (size_t)k < vx_re_caps_cap ? vx_re_caps[k] : -1;
}

// Returns bytes [a] to [b] of [text].
VX_FN vx_str vx_re_slice(vx_str text, int64_t a, int64_t b) {
    if (a < 0 || b > text.len || b < a) return VX_LIT("");
    return vx_str_new(text.ptr + a, b - a);
}

// Returns the byte after the character at byte [b] of [text], or -1 at
// the end.
VX_FN int64_t vx_re_next(vx_str text, int64_t b) {
    return b < text.len ? b + vx_utf8_width(text, b) : -1;
}

// Returns the length of [text] in bytes.
VX_FN int64_t vx_re_bytes(vx_str text) { return text.len; }

// --- Async ---

// Switches from the running stack to [to], saving the callee-saved
// registers on the running stack and its stack pointer in [save]. A task
// starts in vx_task_boot, with the task in a callee-saved register.
void vx_ctx_switch(void **save, void *to);
VX_PUB void vx_task_main(vx_task *t);

#if defined(__aarch64__)
VX_ASM(
    ".text\n"
    ".p2align 2\n"
    ".globl " VX_SYM("vx_ctx_switch") "\n"
    VX_SYM("vx_ctx_switch") ":\n"
    "    sub sp, sp, #160\n"
    "    stp x19, x20, [sp, #0]\n"
    "    stp x21, x22, [sp, #16]\n"
    "    stp x23, x24, [sp, #32]\n"
    "    stp x25, x26, [sp, #48]\n"
    "    stp x27, x28, [sp, #64]\n"
    "    stp x29, x30, [sp, #80]\n"
    "    stp d8, d9, [sp, #96]\n"
    "    stp d10, d11, [sp, #112]\n"
    "    stp d12, d13, [sp, #128]\n"
    "    stp d14, d15, [sp, #144]\n"
    "    mov x2, sp\n"
    "    str x2, [x0]\n"
    "    mov sp, x1\n"
    "    ldp x19, x20, [sp, #0]\n"
    "    ldp x21, x22, [sp, #16]\n"
    "    ldp x23, x24, [sp, #32]\n"
    "    ldp x25, x26, [sp, #48]\n"
    "    ldp x27, x28, [sp, #64]\n"
    "    ldp x29, x30, [sp, #80]\n"
    "    ldp d8, d9, [sp, #96]\n"
    "    ldp d10, d11, [sp, #112]\n"
    "    ldp d12, d13, [sp, #128]\n"
    "    ldp d14, d15, [sp, #144]\n"
    "    add sp, sp, #160\n"
    "    ret\n"
    ".p2align 2\n"
    VX_SYM("vx_task_boot") ":\n"
    "    mov x0, x19\n"
    "    bl " VX_SYM("vx_task_main") "\n"
    "    brk #0\n");
#define VX_FRAME 160
#define VX_FRAME_TASK 0   // x19
#define VX_FRAME_RET 88   // x30
#elif defined(__x86_64__) && defined(_WIN32)
// The Windows x64 convention also keeps rdi, rsi and xmm6 to xmm15, and
// the thread information block holds the bounds of the running stack:
// its base, its limit and where its memory starts.
VX_ASM(
    ".text\n"
    ".globl " VX_SYM("vx_ctx_switch") "\n"
    VX_SYM("vx_ctx_switch") ":\n"
    "    pushq %rbp\n"
    "    pushq %rbx\n"
    "    pushq %rdi\n"
    "    pushq %rsi\n"
    "    pushq %r12\n"
    "    pushq %r13\n"
    "    pushq %r14\n"
    "    pushq %r15\n"
    "    pushq %gs:0x08\n"
    "    pushq %gs:0x10\n"
    "    pushq %gs:0x1478\n"
    "    subq $160, %rsp\n"
    "    movaps %xmm6, 0(%rsp)\n"
    "    movaps %xmm7, 16(%rsp)\n"
    "    movaps %xmm8, 32(%rsp)\n"
    "    movaps %xmm9, 48(%rsp)\n"
    "    movaps %xmm10, 64(%rsp)\n"
    "    movaps %xmm11, 80(%rsp)\n"
    "    movaps %xmm12, 96(%rsp)\n"
    "    movaps %xmm13, 112(%rsp)\n"
    "    movaps %xmm14, 128(%rsp)\n"
    "    movaps %xmm15, 144(%rsp)\n"
    "    movq %rsp, (%rcx)\n"
    "    movq %rdx, %rsp\n"
    "    movaps 0(%rsp), %xmm6\n"
    "    movaps 16(%rsp), %xmm7\n"
    "    movaps 32(%rsp), %xmm8\n"
    "    movaps 48(%rsp), %xmm9\n"
    "    movaps 64(%rsp), %xmm10\n"
    "    movaps 80(%rsp), %xmm11\n"
    "    movaps 96(%rsp), %xmm12\n"
    "    movaps 112(%rsp), %xmm13\n"
    "    movaps 128(%rsp), %xmm14\n"
    "    movaps 144(%rsp), %xmm15\n"
    "    addq $160, %rsp\n"
    "    popq %gs:0x1478\n"
    "    popq %gs:0x10\n"
    "    popq %gs:0x08\n"
    "    popq %r15\n"
    "    popq %r14\n"
    "    popq %r13\n"
    "    popq %r12\n"
    "    popq %rsi\n"
    "    popq %rdi\n"
    "    popq %rbx\n"
    "    popq %rbp\n"
    "    ret\n"
    VX_SYM("vx_task_boot") ":\n"
    "    movq %r12, %rcx\n"
    "    subq $32, %rsp\n"   // the space a callee may use for its arguments
    "    call " VX_SYM("vx_task_main") "\n"
    "    ud2\n");
#define VX_FRAME 256      // ten xmm registers, the stack bounds, eight registers and the return address
#define VX_FRAME_TIB 160  // where the stack's memory starts, its limit and its base
#define VX_FRAME_TASK 208 // r12
#define VX_FRAME_RET 248
#elif defined(__x86_64__)
VX_ASM(
    ".text\n"
    ".globl " VX_SYM("vx_ctx_switch") "\n"
    VX_SYM("vx_ctx_switch") ":\n"
    "    pushq %rbp\n"
    "    pushq %rbx\n"
    "    pushq %r12\n"
    "    pushq %r13\n"
    "    pushq %r14\n"
    "    pushq %r15\n"
    "    movq %rsp, (%rdi)\n"
    "    movq %rsi, %rsp\n"
    "    popq %r15\n"
    "    popq %r14\n"
    "    popq %r13\n"
    "    popq %r12\n"
    "    popq %rbx\n"
    "    popq %rbp\n"
    "    ret\n"
    VX_SYM("vx_task_boot") ":\n"
    "    movq %r12, %rdi\n"
    "    call " VX_SYM("vx_task_main") "\n"
    "    ud2\n");
#define VX_FRAME 56       // six registers and the return address
#define VX_FRAME_TASK 24  // r12
#define VX_FRAME_RET 48
#elif defined(__arm__) && defined(__thumb__) && !defined(__thumb2__)
// ARMv6-M, such as the Cortex-M0+ of the RP2040: Thumb only, no floating
// point registers, and push and pop reach r8 to r11 only through r0 to r7.
// r3 pads the frame to 8 bytes, as the procedure call standard keeps sp.
VX_ASM(
    ".text\n"
    ".syntax unified\n"
    ".thumb\n"
    ".p2align 2\n"
    ".globl vx_ctx_switch\n"
    ".type vx_ctx_switch, %function\n"
    ".thumb_func\n"
    "vx_ctx_switch:\n"
    "    push {r3-r7, lr}\n"
    "    mov r2, r8\n"
    "    mov r3, r9\n"
    "    mov r4, r10\n"
    "    mov r5, r11\n"
    "    push {r2-r5}\n"
    "    mov r2, sp\n"
    "    str r2, [r0]\n"
    "    mov sp, r1\n"
    "    pop {r2-r5}\n"
    "    mov r8, r2\n"
    "    mov r9, r3\n"
    "    mov r10, r4\n"
    "    mov r11, r5\n"
    "    pop {r3-r7, pc}\n"
    ".size vx_ctx_switch, . - vx_ctx_switch\n"
    ".p2align 2\n"
    ".type vx_task_boot, %function\n"
    ".thumb_func\n"
    "vx_task_boot:\n"
    "    mov r0, r4\n"
    "    bl vx_task_main\n"
    "    udf #0\n"
    ".size vx_task_boot, . - vx_task_boot\n");
#define VX_FRAME 40       // r8 to r11, then r3 to r7 and lr
#define VX_FRAME_TASK 20  // r4
#define VX_FRAME_RET 36   // lr
#elif defined(__arm__)
// Android's softfp ABI passes floats in core registers, but its CPUs have
// the floating point unit whose d8 to d15 are saved below.
#if !defined(__ARM_PCS_VFP) && !defined(__ARM_FP)
#error "32-bit ARM programs need a floating point unit"
#endif
// ARM mode, whichever mode the C around it is compiled in: the symbols
// are typed as functions, so the linker turns calls from Thumb code into
// blx, and bx returns to the caller in its own mode. r3 pads the frame to
// 8 bytes, as the procedure call standard keeps sp.
#ifdef __thumb__
#define VX_ARM_MODE ".thumb\n"
#else
#define VX_ARM_MODE ".arm\n"
#endif
VX_ASM(
    ".text\n"
    ".syntax unified\n"
    ".arm\n"
    ".p2align 2\n"
    ".globl vx_ctx_switch\n"
    ".type vx_ctx_switch, %function\n"
    "vx_ctx_switch:\n"
    "    push {r3-r11, lr}\n"
    "    vpush {d8-d15}\n"
    "    mov r2, sp\n"
    "    str r2, [r0]\n"
    "    mov sp, r1\n"
    "    vpop {d8-d15}\n"
    "    pop {r3-r11, lr}\n"
    "    bx lr\n"
    ".size vx_ctx_switch, . - vx_ctx_switch\n"
    ".p2align 2\n"
    ".type vx_task_boot, %function\n"
    "vx_task_boot:\n"
    "    mov r0, r4\n"
    "    bl vx_task_main\n"
    "    udf #0\n"
    ".size vx_task_boot, . - vx_task_boot\n"
    VX_ARM_MODE);
#define VX_FRAME 104      // d8 to d15, then r3 to r11 and lr
#define VX_FRAME_TASK 68  // r4
#define VX_FRAME_RET 100  // lr
#else
#error "async functions need an arm64, x86-64 or 32-bit ARM CPU"
#endif

void vx_task_boot(void);

#ifndef __has_feature
#define __has_feature(x) 0
#endif
#if defined(__SANITIZE_ADDRESS__) || __has_feature(address_sanitizer)
#define VX_ASAN 1
// Tasks switch stacks, which fake stacks don't follow, and the collector
// owns the heap, so leak reports would only list its memory.
VX_PUB const char *__asan_default_options(void) { return "detect_stack_use_after_return=0:detect_leaks=0"; }
void __sanitizer_start_switch_fiber(void **fake_stack_save, const void *bottom, size_t size);
void __sanitizer_finish_switch_fiber(void *fake_stack_save, const void **bottom_old, size_t *size_old);
void __asan_unpoison_memory_region(const volatile void *addr, size_t size);
#endif

#ifdef _WIN32
// Returns a new task stack of [size] bytes, starting with VX_STACK_GUARD,
// or NULL.
VX_FN char *vx_stack_new(size_t size) {
    char *p = VirtualAlloc(NULL, size, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    DWORD old;
    if (p) VirtualProtect(p + VX_STACK_GUARD - VX_GUARD_PAGE, VX_GUARD_PAGE, PAGE_READWRITE | PAGE_GUARD, &old);
    return p;
}

VX_FN void vx_stack_free(char *p, size_t size) {
    (void)size;
    VirtualFree(p, 0, MEM_RELEASE);
}
#elif defined(VX_FREESTANDING)
// Returns a new task stack of [size] bytes from the arena, starting with
// its canary, or NULL.
VX_FN char *vx_stack_new(size_t size) {
    char *p = malloc(size);
    if (p) *(uint32_t *)p = VX_CANARY;
    return p;
}

VX_FN void vx_stack_free(char *p, size_t size) {
    (void)size;
    free(p);
}
#else
// Returns a new task stack of [size] bytes, starting with a guard page,
// or NULL.
VX_FN char *vx_stack_new(size_t size) {
    char *p = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANON, -1, 0);
    if (p == MAP_FAILED) return NULL;
    mprotect(p, VX_STACK_GUARD, PROT_NONE);
    return p;
}

VX_FN void vx_stack_free(char *p, size_t size) { munmap(p, size); }
#endif

// Stacks of finished tasks, kept for new ones.
VX_DATA VX_TLS char *vx_spare_stacks[64];
VX_DATA VX_TLS int vx_spare_len;

// Stops the program when a task would switch during a thread-stack call:
// a callback C made during the call runs on the thread's stack, below the
// frames of the suspended main task, so it can't suspend there.
__attribute__((noinline, cold, noreturn))
VX_FN void vx_tstack_fatal(void) {
    fflush(stdout);
    fputs("error: a callback C called during a thread-stack call tried to await or start a task; such callbacks must finish without suspending\n", stderr);
    vx_logcat_drain();
    _Exit(1);
}

// Switches from the running task to [to] without publishing it, as a
// generator's resume and yield do: its body runs for the task that asks
// for values, which stays shown.
static inline __attribute__((always_inline)) void vx_switch_quiet(vx_task *to, bool ending) {
    if (__builtin_expect(vx_tstack_cur != NULL, 0)) vx_tstack_fatal();
    vx_task *from = vx_cur;
#ifdef VX_FREESTANDING
    if (from->stack ? *(uint32_t *)from->stack != VX_CANARY : !vx_mcu_stack_ok()) {
        vx_overflow_report(from->stack != NULL);
        _exit(1);
    }
    vx_mcu_sp_limit = to->stack ? (uintptr_t)to->stack + VX_MCU_SP_ROOM : vx_mcu_main_limit;
#endif
    vx_cur = to;
#ifdef VX_TRACES
    from->frames = vx_top;
    vx_top = to->frames;
#endif
    vx_stack_base = to->top;
#ifdef VX_ASAN
    __sanitizer_start_switch_fiber(ending ? NULL : &from->asan_fake, to->asan_bottom, to->asan_size);
#else
    (void)ending;
#endif
    vx_ctx_switch(&from->sp, to->sp);
#ifdef VX_ASAN
    __sanitizer_finish_switch_fiber(from->asan_fake, NULL, NULL);
#endif
}

// Switches from the running task to [to], which runs until it switches
// back. [ending] is set when the running task has finished.
VX_FN void vx_switch(vx_task *to, bool ending) {
    vx_task_publish(to);
    vx_switch_quiet(to, ending);
}

// --- Thread-stack calls ---
//
// vx_tstack_switch moves to the thread's own stack at [vx_tstack_call.to],
// keeping the task's stack pointer in [vx_tstack_call.save], calls
// [vx_tstack_call.run] with the call, then comes back to the task's stack.
// On Windows it also gives the thread information block the thread's
// stack bounds for the call.
void vx_tstack_switch(vx_tstack_call *c);

#if defined(VX_FREESTANDING)
#elif defined(__aarch64__)
VX_ASM(
    ".text\n"
    ".p2align 2\n"
    ".globl " VX_SYM("vx_tstack_switch") "\n"
    VX_SYM("vx_tstack_switch") ":\n"
    "    stp x29, x30, [sp, #-32]!\n"
    "    mov x29, sp\n"
    "    str x19, [sp, #16]\n"
    "    mov x19, sp\n"
    "    str x19, [x0, #16]\n"
    "    ldr x16, [x0, #0]\n"
    "    ldr x17, [x0, #8]\n"
    "    mov sp, x17\n"
    "    blr x16\n"
    "    mov sp, x19\n"
    "    ldr x19, [sp, #16]\n"
    "    ldp x29, x30, [sp], #32\n"
    "    ret\n");
#elif defined(__x86_64__) && defined(_WIN32)
VX_ASM(
    ".text\n"
    ".globl " VX_SYM("vx_tstack_switch") "\n"
    VX_SYM("vx_tstack_switch") ":\n"
    "    pushq %rbp\n"
    "    movq %rsp, %rbp\n"
    "    pushq %rbx\n"
    "    pushq %gs:0x08\n"
    "    pushq %gs:0x10\n"
    "    pushq %gs:0x1478\n"
    "    movq %rsp, 16(%rcx)\n"
    "    movq %rsp, %rbx\n"
    "    movq 40(%rcx), %rax\n"
    "    movq %rax, %gs:0x1478\n"
    "    movq 48(%rcx), %rax\n"
    "    movq %rax, %gs:0x10\n"
    "    movq 56(%rcx), %rax\n"
    "    movq %rax, %gs:0x08\n"
    "    movq 8(%rcx), %rsp\n"
    "    subq $32, %rsp\n"   // the space a callee may use for its arguments
    "    call *(%rcx)\n"
    "    movq %rbx, %rsp\n"
    "    popq %gs:0x1478\n"
    "    popq %gs:0x10\n"
    "    popq %gs:0x08\n"
    "    popq %rbx\n"
    "    popq %rbp\n"
    "    ret\n");
#elif defined(__x86_64__)
VX_ASM(
    ".text\n"
    ".globl " VX_SYM("vx_tstack_switch") "\n"
    VX_SYM("vx_tstack_switch") ":\n"
    "    pushq %rbp\n"
    "    movq %rsp, %rbp\n"
    "    pushq %rbx\n"
    "    subq $8, %rsp\n"
    "    movq %rsp, 16(%rdi)\n"
    "    movq %rsp, %rbx\n"
    "    movq 8(%rdi), %rsp\n"
    "    call *(%rdi)\n"
    "    movq %rbx, %rsp\n"
    "    addq $8, %rsp\n"
    "    popq %rbx\n"
    "    popq %rbp\n"
    "    ret\n");
#elif defined(__arm__)
VX_ASM(
    ".text\n"
    ".syntax unified\n"
    ".arm\n"
    ".p2align 2\n"
    ".globl vx_tstack_switch\n"
    ".type vx_tstack_switch, %function\n"
    "vx_tstack_switch:\n"
    "    push {r4, r5, r11, lr}\n"
    "    mov r4, sp\n"
    "    str r4, [r0, #8]\n"
    "    ldr r5, [r0, #0]\n"
    "    ldr r1, [r0, #4]\n"
    "    mov sp, r1\n"
    "    blx r5\n"
    "    mov sp, r4\n"
    "    pop {r4, r5, r11, lr}\n"
    "    bx lr\n"
    ".size vx_tstack_switch, . - vx_tstack_switch\n"
    VX_ARM_MODE);
#endif

// Runs the thread-stack call [c] on the thread's stack.
VX_FN void vx_tstack_run(vx_tstack_call *c) {
#ifdef VX_ASAN
    __sanitizer_finish_switch_fiber(NULL, &c->asan_bottom, &c->asan_size);
#endif
    c->fn(c->arg);
#ifdef VX_ASAN
    __sanitizer_start_switch_fiber(NULL, c->asan_bottom, c->asan_size);
#endif
}

// Calls [fn] with [arg] on the thread's own stack, the one the operating
// system gave the thread, for C that checks the stack pointer against the
// thread's stack bounds, such as Android's JNI. Code already on that
// stack, the main task's or a thread-stack call's, calls [fn] directly.
// A task's frames on the thread's stack start below the main task's,
// which is suspended while the task runs.
VX_FN void vx_on_thread_stack(void (*fn)(void *), void *arg) {
#ifdef VX_FREESTANDING
    fn(arg);
#else
    if (!vx_cur || vx_cur == &vx_main_task || vx_tstack_cur) {
        fn(arg);
        return;
    }
    vx_tstack_call c = {.run = vx_tstack_run, .fn = fn, .arg = arg};
    // Past any red zone below the main task's saved registers.
    c.to = (void *)(((uintptr_t)vx_main_task.sp - 256) & ~(uintptr_t)15);
#ifdef VX_FRAME_TIB
    memcpy(c.tib, (char *)vx_main_task.sp + VX_FRAME_TIB, sizeof c.tib); // gc: atomic: stack
#endif
    char *base = vx_stack_base;
    vx_stack_base = vx_main_task.top;
    vx_tstack_cur = &c;
#ifdef VX_ASAN
    __sanitizer_start_switch_fiber(&c.asan_fake, vx_main_task.asan_bottom, vx_main_task.asan_size);
#endif
    vx_tstack_switch(&c);
#ifdef VX_ASAN
    __sanitizer_finish_switch_fiber(c.asan_fake, NULL, NULL);
#endif
    vx_tstack_cur = NULL;
    vx_stack_base = base;
#endif
}

// A task scope: tasks launched from it aren't children of the task that
// launched them, so they outlive its cancellation, and are cancelled
// together by the scope instead. Its tasks are linked through their own
// fields, so it allocates nothing per task.
typedef struct vx_scope {
    vx_task *head;            // the live tasks; not traced, as tasks aren't on the heap
    struct vx_future *idle;   // settled once no task is left, while join waits
    bool cancelled;
} vx_scope;

// The scope the next task started by [vx_go_f] is launched in.
VX_DATA VX_TLS vx_scope *vx_launch_scope;

VX_FN void vx_scope_link(vx_scope *s, vx_task *t) {
    t->scope = s;
    t->scope_prev = NULL;
    t->scope_next = s->head;
    if (s->head) s->head->scope_prev = t;
    s->head = t;
}

VX_FN void vx_future_done(struct vx_future *f, const void *value);

// Takes [t] out of its scope, waking those waiting for the scope to empty.
VX_FN void vx_scope_unlink(vx_task *t) {
    vx_scope *s = t->scope;
    if (t->scope_prev) t->scope_prev->scope_next = t->scope_next;
    else s->head = t->scope_next;
    if (t->scope_next) t->scope_next->scope_prev = t->scope_prev;
    t->scope = NULL;
    if (!s->head && s->idle) {
        struct vx_future *idle = s->idle;
        s->idle = NULL;
        vx_future_done(idle, NULL);
    }
}

// Makes [t] the newest child of [p].
VX_FN void vx_task_adopt(vx_task *p, vx_task *t) {
    t->parent = p;
    t->kid_prev = NULL;
    t->kid_next = p->kids;
    if (p->kids) p->kids->kid_prev = t;
    p->kids = t;
}

// Returns the oldest live child of [t], or NULL.
VX_FN vx_task *vx_task_oldest(vx_task *t) {
    vx_task *c = t->kids;
    while (c && c->kid_next) c = c->kid_next;
    return c;
}

VX_FN void vx_task_free(vx_task *t) {
    if (t->slot) {
        vx_task *last = vx_tasks[--vx_tasks_len];
        vx_tasks[t->slot - 1] = last;
        last->slot = t->slot;
        t->slot = 0;
    }
    // Its children now belong to its own parent, in its place among the
    // parent's. Those of a scope's task join the scope, which can still
    // cancel and wait for them.
    vx_task *p = t->parent;
    for (vx_task *c = t->kids; c; c = c->kid_next) {
        c->parent = p;
        if (t->scope && !c->scope) vx_scope_link(t->scope, c);
    }
    if (p) {
        vx_task *first = t->kids ? t->kids : t->kid_next, *last = t->kids;
        while (last && last->kid_next) last = last->kid_next;
        if (last) {
            last->kid_next = t->kid_next;
            if (t->kid_next) t->kid_next->kid_prev = last;
        }
        if (first) first->kid_prev = t->kid_prev;
        if (t->kid_prev) t->kid_prev->kid_next = first;
        else p->kids = first;
    } else {
        for (vx_task *c = t->kids, *next; c; c = next) {
            next = c->kid_next;
            c->kid_prev = c->kid_next = NULL;
        }
    }
    t->kids = t->kid_prev = t->kid_next = NULL;
    t->parent = NULL;
    if (t->scope) vx_scope_unlink(t);
    if (vx_spare_len < 64) {
#ifdef VX_ASAN
        // Frames that ended without returning leave their redzones behind.
        __asan_unpoison_memory_region(t->asan_bottom, t->asan_size);
#endif
        vx_spare_stacks[vx_spare_len++] = t->stack;
    } else {
        vx_stack_free(t->stack, t->size);
    }
    free(t);
}

// Runs task [t] until it waits or finishes, then returns.
VX_FN void vx_resume(vx_task *t) {
    vx_task *self = vx_cur;
    t->caller = self;
    vx_switch(t, false);
    vx_cur = self;
    vx_task_publish(self);
    vx_stack_base = self->top;
    if (t->done) vx_task_free(t);
}

// Returns from the running task to the one that resumed it, until it is
// resumed again.
VX_FN void vx_suspend(void) {
    vx_switch(vx_cur->caller, false);
}

// Runs the body of generator task [t] until it yields or finishes.
VX_FN void vx_gen_resume(vx_task *t) {
    vx_task *self = vx_cur;
    t->caller = self;
    vx_switch_quiet(t, false);
    vx_cur = self;
    vx_stack_base = self->top;
    if (t->done) vx_task_free(t);
}

__attribute__((noreturn)) VX_FN void vx_task_end(vx_task *t);

VX_PUB void vx_task_main(vx_task *t) {
#ifdef VX_ASAN
    const void *bottom;
    size_t size;
    __sanitizer_finish_switch_fiber(NULL, &bottom, &size);
    // The first task started tells the bounds of the program's own stack.
    if (vx_main_task.asan_size == 0 && t->caller == &vx_main_task) {
        vx_main_task.asan_bottom = bottom;
        vx_main_task.asan_size = size;
    }
#endif
    t->entry(t->arg);
    vx_task_end(t);
}

VX_FN void vx_future_own(struct vx_future *f, vx_task *t);

VX_DATA VX_TLS uint64_t vx_task_ids;

// Returns a task that will run [entry] with [arg] when first resumed.
VX_FN vx_task *vx_task_make(void (*entry)(void *), void *arg) {
    vx_task *t = calloc(1, sizeof(vx_task));
    if (!t) vx_out_of_memory();
    t->id = ++vx_task_ids;
    t->turn_id = vx_turn_id_next();
    t->size = VX_TASK_STACK;
    if (vx_spare_len > 0) {
        t->stack = vx_spare_stacks[--vx_spare_len];
    } else {
        t->stack = vx_stack_new(t->size);
        if (!t->stack) vx_out_of_memory();
    }
    t->top = (char *)(((uintptr_t)(t->stack + t->size)) & ~(uintptr_t)15);
    t->asan_bottom = t->stack + VX_STACK_GUARD;
    t->asan_size = t->size - VX_STACK_GUARD;
    t->entry = entry;
    t->arg = arg;
#if defined(__x86_64__)
    char *sp = t->top - 16 - VX_FRAME;   // 8 mod 16, so vx_task_boot calls with an aligned stack
#else
    char *sp = t->top - VX_FRAME;
#endif
    memset(sp, 0, VX_FRAME); // gc: atomic: a task stack
    *(void **)(sp + VX_FRAME_TASK) = t;
    *(void **)(sp + VX_FRAME_RET) = (void *)vx_task_boot;
#ifdef VX_FRAME_TIB
    void **tib = (void **)(sp + VX_FRAME_TIB);
    tib[0] = t->stack;
    tib[1] = t->stack + VX_STACK_GUARD;
    tib[2] = t->stack + t->size;
#endif
    t->sp = sp;
    return t;
}

VX_FN void vx_future_settle(struct vx_future *f, int32_t state);

// Starts a task that runs [entry] with [arg] and settles [f], which may be
// NULL, and runs it until it first waits. It is a child of the running
// task, unless [vx_launch_scope] names a scope to launch it in; in a
// cancelled scope it doesn't start, and [f] is cancelled.
VX_FN void vx_go_f(void (*entry)(void *), void *arg, struct vx_future *f) {
    vx_scope *s = vx_launch_scope;
    vx_launch_scope = NULL;
    if (s && s->cancelled) {
        if (f) vx_future_settle(f, 3);
        return;
    }
    vx_task *t = vx_task_make(entry, arg);
    if (s) vx_scope_link(s, t);
    else if (vx_cur) vx_task_adopt(vx_cur, t);
#ifdef VX_TRACES
    if (vx_top) {
        t->origin = vx_top->name;
        t->origin_line = vx_top->line;
    }
#endif
    t->future = f;
    if (f) vx_future_own(f, t);
    if (vx_tasks_len == vx_tasks_cap) vx_tasks = vx_grow(vx_tasks, &vx_tasks_cap, sizeof(vx_task *));
    vx_tasks[vx_tasks_len++] = t;
    t->slot = vx_tasks_len;
    vx_resume(t);
}

VX_FN void vx_go(void (*entry)(void *), void *arg) { vx_go_f(entry, arg, NULL); }

// A future: the result of async work, filled in once it is done. The
// value of [size] bytes follows the header.
typedef struct vx_future {
    int32_t state;            // 0 while pending, 1 when done, 2 when it failed, 3 when cancelled
    vx_task *waiters;
    vx_task *task;            // the task that settles it, while it runs
    void *err;
    void *chan;               // the channel it waits on for a message, while it does
    uint64_t owner;           // the id of the task that asked the channel
    size_t timer;             // one more than the index of its timer in the heap, or 0
    int64_t size;
    _Alignas(16) char value[];
} vx_future;

VX_FN void vx_future_own(struct vx_future *f, vx_task *t) { f->task = t; }

// Returns a pending future of a value of [size] bytes laid out as [mask].
VX_FN vx_future *vx_future_new(int64_t size, uint64_t mask) {
    size_t n = sizeof(vx_future) + (size_t)size;
    vx_future *f = vx_alloc_obj(n, n > 512 ? ~(uint64_t)0 : VX_FIELD(vx_future, err, 1) | VX_SH(mask, offsetof(vx_future, value)));
    f->size = size;
    return f;
}

// Tasks ready to run, in order.
VX_DATA VX_TLS vx_task *vx_ready_head, *vx_ready_tail;

VX_FN void vx_ready(vx_task *t) {
    t->next = NULL;
    if (vx_ready_tail) {
        vx_ready_tail->next = t;
    } else {
        vx_ready_head = t;
    }
    vx_ready_tail = t;
}

VX_FN void vx_future_settle(vx_future *f, int32_t state) {
    if (f->state != 0) return;
    f->state = state;
    vx_task *w = f->waiters;
    f->waiters = NULL;
    // Waiters run in the order they started waiting.
    vx_task *rev = NULL;
    while (w) {
        vx_task *n = w->next;
        w->next = rev;
        rev = w;
        w = n;
    }
    while (rev) {
        vx_task *n = rev->next;
        rev->waiting = NULL;
        vx_ready(rev);
        rev = n;
    }
}

// Completes [f] with the [f->size] bytes at [value].
VX_FN void vx_future_done(vx_future *f, const void *value) {
    if (f->state != 0) return;
    vx_pre_write(f);
    // A future with no value is completed with NULL.
    if (f->size > 0 && value) memcpy((char *)f + offsetof(vx_future, value), value, (size_t)f->size);
    vx_remember(f);
    vx_future_settle(f, 1);
}

VX_FN void vx_future_fail(vx_future *f, void *err) {
    if (f->state != 0) return;
    vx_pre_write(f);
    f->err = err;
    vx_remember(f);
    vx_future_settle(f, 2);
}

// Futures waiting for a message from another isolate. They are kept
// alive until it arrives.
VX_DATA VX_TLS vx_future **vx_remote;
VX_DATA VX_TLS size_t vx_remote_len, vx_remote_cap;

VX_FN void vx_remote_add(vx_future *f) {
    if (vx_remote_len == vx_remote_cap) vx_remote = vx_grow(vx_remote, &vx_remote_cap, sizeof(vx_future *));
    vx_remote[vx_remote_len++] = f;
}

// Takes [f] off the futures waiting for a message, returning whether it
// was there.
VX_FN bool vx_remote_remove(vx_future *f) {
    for (size_t i = 0; i < vx_remote_len; i++) {
        if (vx_remote[i] == f) {
            vx_remote[i] = vx_remote[--vx_remote_len];
            return true;
        }
    }
    return false;
}

// Cancelled futures whose message is still to come. They are kept alive
// until it arrives, but don't keep the isolate's loop running.
VX_DATA VX_TLS vx_future **vx_orphans;
VX_DATA VX_TLS size_t vx_orphans_len, vx_orphans_cap;

VX_FN void vx_orphan_add(vx_future *f) {
    if (vx_orphans_len == vx_orphans_cap) vx_orphans = vx_grow(vx_orphans, &vx_orphans_cap, sizeof(vx_future *));
    vx_orphans[vx_orphans_len++] = f;
}

VX_FN void vx_orphan_remove(vx_future *f) {
    for (size_t i = 0; i < vx_orphans_len; i++) {
        if (vx_orphans[i] == f) {
            vx_orphans[i] = vx_orphans[--vx_orphans_len];
            return;
        }
    }
}

VX_FN void vx_timer_remove(vx_future *f);
VX_FN void vx_cancel(vx_future *f);
VX_FN bool vx_chan_unwait(void *c, vx_future *f);
VX_FN void vx_chan_unref(void *c);
VX_FN bool vx_drain(void);

// Cancels task [t] alone, as [vx_task_cancel] does, returning false when
// it was already cancelled or done.
VX_FN bool vx_task_cancel_one(vx_task *t) {
    if (t->cancelled || t->done) return false;
    t->cancelled = true;
    if (t->future) vx_future_settle(t->future, 3);
    if (t->waiting) {
        vx_task **p = &t->waiting->waiters;
        while (*p && *p != t) p = &(*p)->next;
        if (*p) *p = t->next;
        t->waiting = NULL;
        vx_ready(t);
    } else if (t->parked) {
        *t->parked = NULL;
        t->parked = NULL;
        vx_ready(t);
    }
    // The channel receives it asked for are cancelled with it, so their
    // messages go to other receivers.
    for (size_t i = 0; i < vx_remote_len;) {
        vx_future *f = vx_remote[i];
        if (f->chan && f->owner == t->id && f->state == 0) {
            vx_cancel(f);
            continue;
        }
        i++;
    }
    return true;
}

// Cancels task [t] and the tasks it started: its future is cancelled now,
// and the task stops at its next await. A waiting task wakes to stop. The
// tasks under it are cancelled each before its children, oldest first,
// walking the tree rather than nesting a call per level. A task already
// cancelled keeps the tasks it started since.
VX_FN void vx_task_cancel(vx_task *t) {
    if (!vx_task_cancel_one(t)) return;
    vx_task *c = vx_task_oldest(t);
    while (c) {
        if (vx_task_cancel_one(c) && c->kids) {
            c = vx_task_oldest(c);
            continue;
        }
        while (c != t && !c->kid_prev) c = c->parent;
        if (c == t) break;
        c = c->kid_prev;
    }
}

// Cancels [f]: the task settling it stops, and so does every task waiting
// for it. Settled futures don't change.
VX_FN void vx_cancel(vx_future *f) {
    if (f->state != 0) return;
    if (f->task) {
        vx_task_cancel(f->task);
        return;
    }
    vx_timer_remove(f);
    vx_future_settle(f, 3);
    // A message already on its way still names [f], which is kept until
    // it arrives; a receive taken back from its channel gets none.
    if (!vx_remote_remove(f)) return;
    if (f->chan && vx_chan_unwait(f->chan, f)) {
        vx_chan_unref(f->chan);
        f->chan = NULL;
        return;
    }
    vx_orphan_add(f);
    // A channel posts under its lock, so its message is already here, and
    // goes back to the channel now.
    if (f->chan) vx_drain();
}

// Returns a new task scope, with no tasks.
VX_FN void *vx_scope_new(void) {
    return vx_alloc_obj(sizeof(vx_scope), VX_FIELD(vx_scope, idle, 1));
}

// Starts the function value [fn] with [spawn], its spawner, as a task of
// the scope [s], and returns its future.
VX_FN vx_future *vx_scope_launch(vx_scope *s, vx_future *(*spawn)(vx_fn), vx_fn fn) {
    vx_launch_scope = s;
    vx_future *f = spawn(fn);
    vx_launch_scope = NULL;
    return f;
}

// Cancels every live task of the scope [p], and every task launched in it
// from now on.
VX_FN void vx_scope_cancel(void *p) {
    vx_scope *s = p;
    s->cancelled = true;
    // The oldest is last, and they stop in the order they were launched.
    vx_task *t = s->head;
    while (t && t->scope_next) t = t->scope_next;
    for (; t; t = t->scope_prev) vx_task_cancel(t);
}

VX_FN bool vx_scope_cancelled(void *p) { return ((vx_scope *)p)->cancelled; }

// Returns how many tasks of the scope [p] haven't finished.
VX_FN int64_t vx_scope_count(void *p) {
    int64_t n = 0;
    for (vx_task *t = ((vx_scope *)p)->head; t; t = t->scope_next) n++;
    return n;
}

// Reports whether the running task belongs to the scope [p], or was
// started by a task that does.
VX_FN bool vx_scope_inside(void *p) {
    for (vx_task *t = vx_cur; t; t = t->parent) {
        if (t->scope == p) return true;
    }
    return false;
}

// Returns a future that completes once the scope [p] has no live tasks.
VX_FN vx_future *vx_scope_idle(void *p) {
    vx_scope *s = p;
    if (s->idle) return s->idle;
    vx_future *f = vx_future_new(0, 0);
    if (!s->head) {
        vx_future_done(f, NULL);
        return f;
    }
    vx_pre_write(s);
    s->idle = f;
    vx_remember(s);
    return f;
}

// Finishes the running task [t], which never runs again.
__attribute__((noreturn))
VX_FN void vx_task_end(vx_task *t) {
    if (t->future) t->future->task = NULL;
    t->done = true;
    vx_switch(t->caller, true);
    __builtin_unreachable();
}

// Stops the running task, abandoning its stack, after cancelling the
// tasks it started.
__attribute__((noreturn))
VX_FN void vx_stop(void) {
    vx_task *t = vx_cur;
    t->cancelled = false;
    vx_task_cancel(t);
    vx_task_end(t);
}

// Marks the running task as stopped, as [vx_stop] does, but returns, so
// that generated code unwinds, running its deferred blocks. The task ends
// once its function returns.
VX_FN void vx_unwind(void) {
    if (!vx_cur->cancelled) vx_task_cancel(vx_cur);
}

// Waits until [f] is settled in any way, letting other tasks run
// meanwhile. Returns false, without waiting, once the task is cancelled.
VX_FN bool vx_wait_until(vx_future *f) {
    for (;;) {
        if (vx_cur->cancelled) return false;
        if (f->state != 0) return true;
        if (vx_cur == &vx_main_task) {
            fflush(stdout);
            fputs("error: await outside a task\n", stderr);
            exit(1);
        }
        vx_cur->waiting = f;
        vx_cur->next = f->waiters;
        f->waiters = vx_cur;
        vx_suspend();
    }
}

// Waits until [f] is settled in any way, letting other tasks run
// meanwhile. A cancelled task stops here.
VX_FN void vx_wait_settled(vx_future *f) {
    if (!vx_wait_until(f)) vx_stop();
}

VX_FN void vx_awaited_cancelled(void) {
    if (vx_cur == &vx_main_task) {
        fflush(stdout);
        fputs("error: awaited a cancelled task\n", stderr);
        exit(1);
    }
}

// Waits until [f] is settled, letting other tasks run meanwhile, and
// returns its error, or NULL when it is done. A cancelled task stops here,
// and so does one whose future was cancelled.
VX_FN void *vx_await(vx_future *f) {
    vx_wait_settled(f);
    if (f->state == 3) {
        vx_awaited_cancelled();
        vx_stop();
    }
    return f->state == 2 ? f->err : NULL;
}

// Like [vx_await], for an await in generated code: a cancelled task, and
// one whose future was cancelled, returns NULL with vx_cur->cancelled set
// and unwinds. A future that already settled gives its result even in a
// cancelled task, for an await in a deferred block.
VX_FN void *vx_await_user(vx_future *f) {
    if (f->state == 0 && !vx_wait_until(f)) return NULL;
    if (f->state == 3) {
        vx_awaited_cancelled();
        vx_unwind();
        return NULL;
    }
    return f->state == 2 ? f->err : NULL;
}

// Timers waiting to complete their futures: a min-heap on when each is
// due, with those due together in the order they were set.
typedef struct {
    int64_t at;
    uint64_t seq;
    vx_future *future;
} vx_timer;

VX_DATA VX_TLS vx_timer *vx_timers;
VX_DATA VX_TLS size_t vx_timers_len, vx_timers_cap;
VX_DATA VX_TLS uint64_t vx_timer_seq;

VX_FN bool vx_timer_before(const vx_timer *a, const vx_timer *b) {
    return a->at < b->at || (a->at == b->at && a->seq < b->seq);
}

// Puts [t] at index [i] of the heap, noting the index in its future.
VX_FN void vx_timer_place(size_t i, vx_timer t) {
    vx_timers[i] = t;
    t.future->timer = i + 1;
}

// Moves [t], to go at index [i], up the heap as far as it belongs.
VX_FN void vx_timer_up(size_t i, vx_timer t) {
    while (i > 0 && vx_timer_before(&t, &vx_timers[(i - 1) / 2])) {
        vx_timer_place(i, vx_timers[(i - 1) / 2]);
        i = (i - 1) / 2;
    }
    vx_timer_place(i, t);
}

// Moves [t], to go at index [i], down the heap as far as it belongs.
VX_FN void vx_timer_down(size_t i, vx_timer t) {
    size_t n = vx_timers_len;
    for (;;) {
        size_t c = 2 * i + 1;
        if (c >= n) break;
        if (c + 1 < n && vx_timer_before(&vx_timers[c + 1], &vx_timers[c])) c++;
        if (!vx_timer_before(&vx_timers[c], &t)) break;
        vx_timer_place(i, vx_timers[c]);
        i = c;
    }
    vx_timer_place(i, t);
}

VX_FN void vx_timer_push(vx_timer t) {
    if (vx_timers_len == vx_timers_cap) vx_timers = vx_grow(vx_timers, &vx_timers_cap, sizeof(vx_timer));
    vx_timer_up(vx_timers_len++, t);
}

// Takes the timer at index [i] off the heap and returns it.
VX_FN vx_timer vx_timer_take(size_t i) {
    vx_timer t = vx_timers[i], last = vx_timers[--vx_timers_len];
    t.future->timer = 0;
    if (i < vx_timers_len) {
        if (i > 0 && vx_timer_before(&last, &vx_timers[(i - 1) / 2])) vx_timer_up(i, last);
        else vx_timer_down(i, last);
    }
    return t;
}

// Takes the timer of [f] off the heap, if it has one.
VX_FN void vx_timer_remove(vx_future *f) {
    if (f->timer) vx_timer_take(f->timer - 1);
}

VX_FN vx_timer vx_timer_pop(void) { return vx_timer_take(0); }

// --- Generators ---

// The iterator of a generator. Its body runs as a task from the first
// call of next, and pauses at each yield. Unlike other tasks, a paused
// generator isn't a root: its stack is scanned only while the iterator
// is reachable, and the collector frees it once the iterator isn't.
typedef struct vx_gen {
    const void *vx_t;         // its descriptor, as an Iterator<T>
    void *src;                // the Iterable that made it, which holds the arguments
    void (*entry)(void *);
    vx_task *task;            // NULL before the first next and after the body ends
    void *out;                // where yield stores the value, while next runs
    size_t slot;              // its place in vx_gens, while it has a task
    int line;                 // the generator function's, for errors
    bool done, running, scanned;
    bool closing;             // set once a loop left it early, so its body unwinds
} vx_gen;

VX_DATA VX_TLS vx_gen **vx_gens;
VX_DATA VX_TLS size_t vx_gens_len, vx_gens_cap;

// Stacks cost far more than the iterators that hold them, so a collection
// also runs once the generators with stacks have doubled since the last.
VX_DATA VX_TLS size_t vx_gens_next VX_INIT(64);

VX_FN vx_gen *vx_gen_new(void *src, void (*entry)(void *), const void *desc, int line) {
    vx_gen *g = vx_alloc_obj(sizeof(vx_gen), VX_FIELD(vx_gen, src, 1) | VX_FIELD(vx_gen, out, 1));
    g->vx_t = desc;
    g->src = src;
    g->entry = entry;
    g->line = line;
    return g;
}

VX_FN void vx_gen_forget(vx_gen *g) {
    vx_gen *last = vx_gens[--vx_gens_len];
    vx_gens[g->slot] = last;
    last->slot = g->slot;
    g->task = NULL;
}

VX_FN void vx_gen_main(void *p) {
    vx_gen *g = p;
    g->entry(g);
    g->done = true;
    vx_gen_forget(g);
}

// Runs the body of [g] until it yields a value into [out], returning true,
// or ends, returning false.
VX_FN bool vx_gen_next(vx_gen *g, void *out) {
    if (g->done) return false;
    if (g->running) vx_fail(g->line, "a generator can't ask itself for its next value");
    if (!g->task) {
        if (vx_gens_len >= vx_gens_next) {
            vx_collect();
            vx_gens_next = vx_gens_len * 2 > 64 ? vx_gens_len * 2 : 64;
        }
        g->task = vx_task_make(vx_gen_main, g);
        g->task->gen = true;
        if (vx_gens_len == vx_gens_cap) vx_gens = vx_grow(vx_gens, &vx_gens_cap, sizeof(vx_gen *));
        g->slot = vx_gens_len;
        vx_gens[vx_gens_len++] = g;
    }
    g->out = out;
    g->running = true;
    vx_gen_resume(g->task);
    g->running = false;
    return !g->done;
}

// Gives the generator's caller the value that its body stored in out.
VX_FN void vx_gen_yield(void) { vx_switch_quiet(vx_cur->caller, false); }

// Ends the iterator [it], which a for loop leaves, if it is a generator
// paused at a yield: its body unwinds from there, running its deferred
// blocks.
VX_FN void vx_gen_close(void *it) {
    for (size_t i = 0; i < vx_gens_len; i++) {
        vx_gen *g = vx_gens[i];
        if (g != it) continue;
        if (g->running || g->done) return;
        g->closing = true;
        g->running = true;
        vx_gen_resume(g->task);
        g->running = false;
        return;
    }
}

VX_FN bool vx_is_marked(const void *p) {
    char *start;
    size_t size;
    bool marked, atomic;
    return vx_object_at((uintptr_t)p, &start, &size, &marked, &atomic) && marked;
}

// Scans the stacks of the paused generators whose iterators are marked,
// and what they reach, until no more are found.
VX_FN void vx_gens_mark(void) {
    for (bool more = true; more;) {
        more = false;
        for (size_t i = 0; i < vx_gens_len; i++) {
            vx_gen *g = vx_gens[i];
            if (g->scanned || !vx_is_marked(g)) continue;
            g->scanned = more = true;
            if (g->task != vx_cur) vx_mark_range(g->task->sp, g->task->top);
            vx_mark_gray();
        }
    }
}

// Frees the stacks of the generators whose iterators are garbage.
VX_FN void vx_gens_sweep(void) {
    for (size_t i = vx_gens_len; i-- > 0;) {
        vx_gen *g = vx_gens[i];
        if (g->scanned) {
            g->scanned = false;
            continue;
        }
        vx_task *t = g->task;
        vx_gen_forget(g);
        vx_task_free(t);
    }
}

// Futures waiting for a file descriptor to be ready, such as the line of
// a GPIO pin, a serial port or a socket. On Windows only sockets can be
// waited for.
typedef struct {
    int64_t fd;
    short events;
    vx_future *future;
} vx_fd_waiter;

VX_DATA VX_TLS vx_fd_waiter *vx_fd_waiters;
VX_DATA VX_TLS size_t vx_fd_waiters_len, vx_fd_waiters_cap;

VX_FN void vx_sig_mark(void);

VX_FN void vx_async_mark(void) {
    vx_sig_mark();
    for (size_t i = 0; i < vx_tasks_len; i++) {
        if (vx_tasks[i]->scope) vx_mark_range((const char *)&vx_tasks[i]->scope, (const char *)(&vx_tasks[i]->scope + 1));
    }
    for (size_t i = 0; i < vx_timers_len; i++) vx_mark_range((const char *)&vx_timers[i].future, (const char *)(&vx_timers[i].future + 1));
    if (vx_remote) vx_mark_range((const char *)vx_remote, (const char *)(vx_remote + vx_remote_len));
    for (size_t i = 0; i < vx_fd_waiters_len; i++) vx_mark_range((const char *)&vx_fd_waiters[i].future, (const char *)(&vx_fd_waiters[i].future + 1));
    if (vx_orphans) vx_mark_range((const char *)vx_orphans, (const char *)(vx_orphans + vx_orphans_len));
}

#ifdef _WIN32
// The WSAPOLLFD of <winsock2.h>, which can't be included after
// <windows.h>, and its POLLRDNORM and POLLWRNORM.
typedef struct {
    uintptr_t fd;
    short events, revents;
} vx_wsapollfd;
#define VX_POLLIN 0x0100
#define VX_POLLOUT 0x0010
#else
#define VX_POLLIN POLLIN
#define VX_POLLOUT POLLOUT
#endif

// Returns a future that completes once [fd] can be read, or written when
// [write] is set, while other tasks keep running. It must be awaited at
// once: a future that no task waits for when the loop polls is dropped,
// which is how a cancelled reader stops waiting. On Windows [fd] is a
// socket.
VX_FN vx_future *vx_fd_wait(int64_t fd, bool write) {
    vx_future *f = vx_future_new(0, 0);
    if (vx_fd_waiters_len == vx_fd_waiters_cap) vx_fd_waiters = vx_grow(vx_fd_waiters, &vx_fd_waiters_cap, sizeof(vx_fd_waiter));
    vx_fd_waiters[vx_fd_waiters_len++] = (vx_fd_waiter){fd, write ? VX_POLLOUT : VX_POLLIN, f};
    return f;
}

// Completes the futures of every task waiting for [fd] and stops watching
// it. It is called just before [fd] is closed: the system may give the
// same number to the next descriptor opened, and a waiter left behind
// would then watch that one instead. The woken tasks find their handle
// closed.
VX_FN void vx_fd_closed(int64_t fd) {
    size_t kept = 0;
    for (size_t i = 0; i < vx_fd_waiters_len; i++) {
        if (vx_fd_waiters[i].fd == fd) {
            vx_future_settle(vx_fd_waiters[i].future, 1);
        } else {
            vx_fd_waiters[kept++] = vx_fd_waiters[i];
        }
    }
    vx_fd_waiters_len = kept;
}

// --- Signals ---
//
// os.onSignal and os.signals catch SIGINT, SIGTERM and SIGHUP, which
// Windows stands in for with console events. The system's handler only
// notes the signal and wakes the main isolate's loop, which runs the
// handlers as tasks: through a pipe the loop polls elsewhere, and by
// signalling the inbox from the console's own thread on Windows.

// The signals Vex code can catch, by os.Signal: interrupt, terminate and
// hangup.
#define VX_SIGNALS 3

// A handler registered with os.onSignal: the function C calls and its
// closure's context.
typedef struct {
    void (*cb)(void *);
    void *ctx;
} vx_sig_handler;

// The handlers of each signal, oldest first.
VX_DATA vx_sig_handler *vx_sig_handlers[VX_SIGNALS];
VX_DATA size_t vx_sig_handlers_len[VX_SIGNALS], vx_sig_handlers_cap[VX_SIGNALS];

// The futures os.signals streams wait on for each signal, whether a
// stream was made for it, and how many of the signals came while none
// waited, for streams to take next.
VX_DATA vx_future **vx_sig_waiters[VX_SIGNALS];
VX_DATA size_t vx_sig_waiters_len[VX_SIGNALS], vx_sig_waiters_cap[VX_SIGNALS];
VX_DATA bool vx_sig_streamed[VX_SIGNALS];
VX_DATA int64_t vx_sig_queued[VX_SIGNALS];

// Set for each signal caught, and for any, by the system's handler, which
// may run on any thread.
VX_DATA volatile sig_atomic_t vx_sig_got[VX_SIGNALS], vx_sig_any;

// Set once a signal is caught: the system's handler is installed, and on
// the main thread, whose loop runs the handlers.
VX_DATA bool vx_sig_caught[VX_SIGNALS];
VX_DATA VX_TLS bool vx_sig_here;

// Set by a library's vex_start: the host owns the process's signals.
VX_DATA bool vx_is_library;

#if !defined(_WIN32) && !defined(VX_FREESTANDING)
// The pipe the system's handler writes a byte to, waking the loop's poll.
VX_DATA int vx_sig_pipe[2] VX_INIT({-1, -1});
#endif

// Marks the futures of the streams waiting for signals.
VX_FN void vx_sig_mark(void) {
    if (!vx_sig_here) return;
    for (int i = 0; i < VX_SIGNALS; i++) {
        if (vx_sig_waiters_len[i] > 0) vx_mark_range((const char *)vx_sig_waiters[i], (const char *)(vx_sig_waiters[i] + vx_sig_waiters_len[i]));
    }
}

// Reports whether this thread's loop must wake for signals: it is the
// main thread and catches one.
VX_FN inline bool vx_sig_watching(void) { return vx_sig_here; }

// Runs the handler [arg], a malloc'd copy, as a task.
VX_FN void vx_sig_run(void *arg) {
    vx_sig_handler h = *(vx_sig_handler *)arg;
    free(arg);
    h.cb(h.ctx);
}

// Runs the handlers of the signals caught since the last call, each in
// its own task, the newest first, and completes the futures of the
// streams waiting for them.
VX_FN void vx_sig_dispatch(void) {
    if (!vx_sig_here || !vx_sig_any) return;
    vx_sig_any = 0;
#if !defined(_WIN32) && !defined(VX_FREESTANDING)
    char buf[64];
    while (read(vx_sig_pipe[0], buf, sizeof buf) > 0) {}
#endif
    for (int i = 0; i < VX_SIGNALS; i++) {
        if (!vx_sig_got[i]) continue;
        vx_sig_got[i] = 0;
        size_t woken = 0;
        for (size_t j = 0; j < vx_sig_waiters_len[i]; j++) {
            vx_future *f = vx_sig_waiters[i][j];
            if (f->state == 0 && f->waiters) {
                vx_future_settle(f, 1);
                woken++;
            }
        }
        vx_sig_waiters_len[i] = 0;
        if (woken == 0 && vx_sig_streamed[i]) vx_sig_queued[i]++;
        for (size_t j = vx_sig_handlers_len[i]; j > 0; j--) {
            vx_sig_handler *h = malloc(sizeof *h);
            if (!h) vx_out_of_memory();
            *h = vx_sig_handlers[i][j - 1];
            vx_go(vx_sig_run, h);
        }
    }
}

// Reports whether a task waits for a signal, which keeps the loop running
// as a timer does.
VX_FN bool vx_sig_waiting(void) {
    if (!vx_sig_here) return false;
    for (int i = 0; i < VX_SIGNALS; i++) {
        size_t n = 0;
        for (size_t j = 0; j < vx_sig_waiters_len[i]; j++) {
            vx_future *f = vx_sig_waiters[i][j];
            if (f->state == 0 && f->waiters) vx_sig_waiters[i][n++] = f;
        }
        vx_sig_waiters_len[i] = n;
        if (n > 0) return true;
    }
    return false;
}

#ifdef _WIN32
// WSAPoll, once found.
VX_DATA int (WINAPI *vx_wsapoll)(vx_wsapollfd *, unsigned long, int);
#endif

// Waits up to [ms] milliseconds, or without end for -1, until one of the
// descriptors being waited for is ready, and completes the futures of
// those that are. An error or hang-up counts as ready, so the reader sees
// it.
VX_FN void vx_fd_poll(int ms) {
    size_t n = 0;
    for (size_t i = 0; i < vx_fd_waiters_len; i++) {
        vx_future *f = vx_fd_waiters[i].future;
        if (f->state == 0 && f->waiters) vx_fd_waiters[n++] = vx_fd_waiters[i];
    }
    vx_fd_waiters_len = n;
#if !defined(_WIN32) && !defined(VX_FREESTANDING)
    // The signal pipe goes last, so a signal ends the wait.
    size_t sig = vx_sig_watching() ? 1 : 0;
#else
    size_t sig = 0;
#endif
    if (n + sig == 0) return;
#ifdef _WIN32
    // WSAPoll comes from ws2_32.dll, which only programs that use sockets
    // load. Without it nothing can be waited for, so every wait completes.
    if (!vx_wsapoll) {
        HMODULE ws = GetModuleHandleA("ws2_32.dll");
        if (ws) vx_wsapoll = (int (WINAPI *)(vx_wsapollfd *, unsigned long, int))(void (*)(void))GetProcAddress(ws, "WSAPoll");
    }
    vx_wsapollfd *fds = malloc(n * sizeof(vx_wsapollfd));
    if (!fds) vx_out_of_memory();
    for (size_t i = 0; i < n; i++) fds[i] = (vx_wsapollfd){(uintptr_t)vx_fd_waiters[i].fd, vx_fd_waiters[i].events, 0};
    int ready = vx_wsapoll ? vx_wsapoll(fds, (unsigned long)n, ms) : 0;
    if (!vx_wsapoll || ready < 0) {
        for (size_t i = 0; i < n; i++) fds[i].revents = 1;
        ready = 1;
    }
#else
    struct pollfd *fds = malloc((n + sig) * sizeof(struct pollfd));
    if (!fds) vx_out_of_memory();
    for (size_t i = 0; i < n; i++) fds[i] = (struct pollfd){(int)vx_fd_waiters[i].fd, vx_fd_waiters[i].events, 0};
#ifndef VX_FREESTANDING
    if (sig) fds[n] = (struct pollfd){vx_sig_pipe[0], POLLIN, 0};
#endif
    int ready = poll(fds, (nfds_t)(n + sig), ms);
#endif
    if (ready > 0) {
        size_t kept = 0;
        for (size_t i = 0; i < n; i++) {
            if (fds[i].revents) {
                vx_future_settle(vx_fd_waiters[i].future, 1);
            } else {
                vx_fd_waiters[kept++] = vx_fd_waiters[i];
            }
        }
        vx_fd_waiters_len = kept;
    }
    free(fds);
}

#ifdef VX_FREESTANDING
// Reads the 32-bit memory-mapped register at [address], for vex:mmio, which
// waits for interrupts through [vx_fd_wait]: a microcontroller's `poll`
// takes interrupt numbers for descriptors.
VX_FN inline int64_t vx_mmio_read32(int64_t address) {
    return *(volatile uint32_t *)(uintptr_t)address;
}

// Writes the low 32 bits of [value] to the register at [address].
VX_FN inline void vx_mmio_write32(int64_t address, int64_t value) {
    *(volatile uint32_t *)(uintptr_t)address = (uint32_t)value;
}
#endif

// Returns a future that completes after [ms] milliseconds.
VX_FN vx_future *vx_sleep(int64_t ms) {
    vx_future *f = vx_future_new(0, 0);
    // A wait too long to count in nanoseconds waits as long as it can.
    int64_t now = vx_time_ns(), at;
    if (ms <= 0) at = now;
    else if (ms > (INT64_MAX - now) / 1000000) at = INT64_MAX;
    else at = now + ms * 1000000;
    vx_timer_push((vx_timer){at, vx_timer_seq++, f});
    return f;
}

// Reports whether the running code is outside async code: on the main
// task, or in generators that code there asked for values.
VX_FN bool vx_outside_tasks(void) {
    vx_task *t = vx_cur;
    while (t->gen) t = t->caller;
    return t == &vx_main_task;
}

VX_FN int64_t vx_poll(void);

// --- Stopping a library ---
//
// vex_stop ends the program a library runs: it sets [vx_stopping], each
// isolate's thread leaves its event loop at its next wait, and the thread
// that called vex_start frees everything once they have ended.

// The inbox of the thread that called vex_start, or NULL in a program.
struct vx_inbox;
VX_DATA struct vx_inbox *vx_lib_inbox;
// The calls into Vex that the host made on this thread and that haven't
// returned: vex_start's main, vex_poll and exported functions.
VX_DATA VX_TLS int vx_lib_depth;
// Set by vex_stop until the program has ended.
VX_DATA bool vx_stopping;
// Where an isolate's thread goes to end its isolate, when vex_stop asks.
VX_DATA VX_TLS jmp_buf *vx_iso_exit;

// Ends the running isolate once vex_stop asks, when it runs on its own
// thread's stack; elsewhere it ends at a later check.
VX_FN inline void vx_stop_check(void) {
    if (__builtin_expect(__atomic_load_n(&vx_stopping, __ATOMIC_ACQUIRE), 0) && vx_iso_exit && vx_cur == &vx_main_task) longjmp(*vx_iso_exit, 1);
}

// Counts a call the host makes into Vex on this thread, until the
// variable [vx_lib_leave] cleans up goes out of scope.
VX_FN inline int vx_lib_enter(void) { return ++vx_lib_depth; }
VX_FN inline void vx_lib_leave(int *depth) { (void)depth; vx_lib_depth--; }
#define VX_LIB_CALL(name) vx_entry_check(name); __attribute__((cleanup(vx_lib_leave), unused)) int vx_lib_call_ = vx_lib_enter()

// Starts a library's program on the calling thread, as vex_start does,
// when an exported function is called before the host started it. A
// library defines it.
VX_PFN void vx_lib_autostart(const char *name);
// Set once a library's program has started, by vex_start or lazily, and
// kept after vex_stop, so only the first start is lazy.
VX_DATA bool vx_lib_ran;
// Counts a call of an exported function of a library, starting the
// program first if it never ran; a thread that runs Vex pays one test.
#define VX_LIB_EXPORT(name) if (__builtin_expect(!vx_self, 0)) vx_lib_autostart(name); VX_LIB_CALL(name)

// Starts a test clock at [unix] seconds after 1970-01-01 UTC, for
// time.testClock. Timers already set keep the time left until they are
// due. Returns 0, or 1 when one is already running, 2 outside `vex test`
// and 3 when [unix] is out of range.
VX_FN int64_t vx_clock_start(int64_t start_unix) {
#ifdef VX_TEST_CLOCK
    if (vx_clock_on) return 1;
    if (start_unix < 0 || start_unix > INT64_MAX / 2000000000) return 3;
    int64_t real = vx_time_ns();
    vx_clock_ns = start_unix * 1000000000;
    for (size_t i = 0; i < vx_timers_len; i++) {
        int64_t left = vx_timers[i].at - real;
        vx_timers[i].at = left > INT64_MAX - vx_clock_ns ? INT64_MAX : vx_clock_ns + (left < 0 ? 0 : left);
    }
    // Timers already due now fall due together, in the order they were set.
    for (size_t i = vx_timers_len / 2; i-- > 0;) vx_timer_down(i, vx_timers[i]);
    vx_clock_on = true;
    return 0;
#else
    (void)start_unix;
    return 2;
#endif
}

// Moves the test clock [ms] milliseconds forward, completing each timer
// due by then in order and running the tasks it wakes before the next.
// Returns 0, or 1 inside async code and 2 when no test clock is running.
VX_FN int64_t vx_clock_advance(int64_t ms) {
#ifdef VX_TEST_CLOCK
    if (!vx_clock_on) return 2;
    if (!vx_outside_tasks()) return 1;
    int64_t target = ms > (INT64_MAX - vx_clock_ns) / 1000000 ? INT64_MAX : vx_clock_ns + ms * 1000000;
    for (;;) {
        vx_poll();
        if (vx_timers_len == 0 || vx_timers[0].at > target) break;
        vx_clock_ns = vx_timers[0].at;
    }
    vx_clock_ns = target;
    vx_poll();
    return 0;
#else
    (void)ms;
    return 2;
#endif
}

// Runs ready tasks as vx_poll does, until nothing more can run now or
// [vx_time_ns] reaches [deadline], checked after each task runs to its
// next wait. At least one task runs, so a deadline already past still
// makes progress. Tasks it leaves stay in order. Returns 0 while tasks
// are left ready, otherwise what vx_poll returns.
VX_FN int64_t vx_poll_until_in(int64_t deadline);

VX_FN int64_t vx_poll_until(int64_t deadline) {
    if (!vx_outside_tasks()) return 0;
#if !defined(VX_FREESTANDING) && !defined(_WIN32)
    vx_sched_depth++;
    vx_task_publish(vx_cur);
    int64_t r = vx_poll_until_in(deadline);
    vx_sched_depth--;
    vx_task_publish(vx_cur);
    return r;
#else
    return vx_poll_until_in(deadline);
#endif
}

VX_FN int64_t vx_poll_until_in(int64_t deadline) {
    bool bounded = deadline != INT64_MAX;
    // A backlog of ready tasks may outlast the deadline, so a bounded poll
    // takes the ready descriptors first, which keeps their waiters from
    // waiting until the backlog is gone.
    if (bounded && vx_fd_waiters_len > 0) vx_fd_poll(0);
    for (;;) {
        vx_stop_check();
        if (vx_sig_any) vx_sig_dispatch();
        vx_drain();
        int64_t now = vx_time_ns();
        while (vx_timers_len > 0 && vx_timers[0].at <= now) vx_future_settle(vx_timer_pop().future, 1);
        if (!vx_ready_head && vx_fd_waiters_len > 0) vx_fd_poll(0);
        if (!vx_ready_head) break;
        vx_task *t = vx_ready_head;
        vx_ready_head = t->next;
        if (!vx_ready_head) vx_ready_tail = NULL;
        vx_resume(t);
        if (bounded && vx_ready_head && vx_time_ns() >= deadline) return 0;
    }
    // While only other isolates, files or C threads can wake it, ask to be
    // polled again soon.
    if (vx_timers_len == 0) return vx_remote_len > 0 || vx_fd_waiters_len > 0 || vx_listeners > 0 || vx_sig_waiting() ? 10 : -1;
    int64_t wait = vx_timers[0].at - vx_time_ns();
    return wait <= 0 ? 0 : wait / 1000000 + (wait % 1000000 != 0);
}

// Runs every task that is ready, and completes the timers that are due,
// until nothing more can run now. Returns the milliseconds until the next
// timer, or -1 when nothing is pending. Platform code with its own run
// loop calls it as vex_poll.
VX_FN int64_t vx_poll(void) { return vx_poll_until(INT64_MAX); }

VX_FN void vx_idle(void);

// Runs tasks and timers until nothing is pending, and while C may still
// call an async fn callback. Once no task is alive, timers left behind,
// such as those of cancelled tasks, can wake nothing.
VX_FN void vx_loop(void) {
    while (vx_poll() >= 0 && (vx_tasks_len > 0 || vx_remote_len > 0 || vx_listeners > 0)) vx_idle();
}

// Runs the loop for an async main whose future is [f], stopping as soon
// as main fails so that its error isn't held back by tasks still pending.
VX_FN void vx_loop_main(vx_future *f) {
    while (f->state != 2 && vx_poll() >= 0 && f->state != 2 && (vx_tasks_len > 0 || vx_remote_len > 0 || vx_listeners > 0)) vx_idle();
}

// Runs tasks and timers until [f] is settled, for `run` in code that isn't
// async, and returns its error, or NULL.
VX_FN void *vx_run(vx_future *f, int line) {
    if (!vx_outside_tasks()) vx_fail(line, "run can't be used inside async code; use await");
    while (f->state == 0) {
        if (vx_poll() < 0 && f->state == 0) vx_fail(line, "run: the future can never complete, since nothing is left to run");
        if (f->state == 0) vx_idle();
    }
    if (f->state == 3) vx_fail(line, "run: the future was cancelled");
    return f->state == 2 ? f->err : NULL;
}

// --- Streams ---
//
// A stream hands values to one reader in the same isolate. A controller
// adds them whenever it likes. A stream function runs as a task, started
// by the first read, that pauses at each yield until its value is taken.

typedef struct {
    vx_list *queue;          // values not read yet
    bool closed;             // set once no more values will come
    void (*entry)(void *);   // the body of a stream function, or NULL
    void *arg;
    bool started;            // set once the body's task was started
    struct vx_future *done;  // settled when the body's task ends
    vx_task *reader;         // the task waiting for a value
    vx_task *producer;       // the body's task, while it waits at a yield
} vx_stream;

// Returns a stream of values of [esz] bytes laid out as [mask].
VX_FN vx_stream *vx_stream_new(int64_t esz, uint64_t mask) {
    vx_stream *s = vx_alloc_obj(sizeof(vx_stream), VX_FIELD(vx_stream, queue, 1) | VX_FIELD(vx_stream, arg, 1) | VX_FIELD(vx_stream, done, 1));
    vx_list *queue = vx_list_new(esz, mask, 0, NULL);
    vx_pre_write(s);
    s->queue = queue;
    vx_remember(s);
    return s;
}

// Makes [s] the stream of a stream function, whose body [entry] runs with
// [arg] once the stream is first read.
VX_FN void vx_stream_start(vx_stream *s, void (*entry)(void *), void *arg) {
    vx_future *done = vx_future_new(0, 0);
    vx_pre_write(s);
    s->entry = entry;
    s->arg = arg;
    s->done = done;
    vx_remember(s);
}

// Keeps the running task in [slot] until another wakes it.
VX_FN void vx_stream_park(vx_task **slot) {
    *slot = vx_cur;
    vx_cur->parked = slot;
    vx_suspend();
}

// Wakes the task kept in [slot], if any.
VX_FN void vx_stream_wake(vx_task **slot) {
    vx_task *t = *slot;
    if (!t) return;
    *slot = NULL;
    t->parked = NULL;
    vx_ready(t);
}

// Adds [value] for the reader of [s], the stream of a controller.
VX_FN void vx_stream_add(vx_stream *s, const void *value, int line) {
    if (s->closed) vx_fail(line, "add() on a closed StreamController");
    vx_list_push(s->queue, value);
    vx_stream_wake(&s->reader);
}

// Ends [s] once the values already added are read.
VX_FN void vx_stream_close(vx_stream *s) {
    s->closed = true;
    vx_stream_wake(&s->reader);
}

// Gives [value] from the body of a stream function, and waits until the
// reader has taken it, or the task is cancelled and unwinds.
VX_FN void vx_stream_yield(vx_stream *s, const void *value) {
    vx_list_push(s->queue, value);
    vx_stream_wake(&s->reader);
    while (s->queue->len > 0 && !vx_cur->cancelled) vx_stream_park(&s->producer);
}

// Takes the next value of [s] into [out], waiting for it. Returns false
// once the stream has ended, or once the task is cancelled and unwinds.
VX_FN bool vx_stream_next(vx_stream *s, void *out, int line) {
    for (;;) {
        if (vx_cur->cancelled) return false;
        if (s->queue->len > 0) {
            int64_t esz = s->queue->esz;
            memcpy(out, s->queue->data, (size_t)esz); // gc: atomic: out is the caller's local
            vx_pre_write_range(s->queue->data, 0, (size_t)(s->queue->len * esz));
            memmove(s->queue->data, s->queue->data + esz, (size_t)((s->queue->len - 1) * esz));
            s->queue->len--;
            vx_stream_wake(&s->producer);
            return true;
        }
        if (s->closed) return false;
        if (s->entry && !s->started) {
            s->started = true;
            vx_go_f(s->entry, s->arg, s->done);
            continue;
        }
        if (vx_cur == &vx_main_task) {
            fflush(stdout);
            fputs("error: for await outside a task\n", stderr);
            exit(1);
        }
        if (s->reader) vx_fail(line, "two loops are reading the same stream; a stream has one reader");
        vx_stream_park(&s->reader);
    }
}

// Stops reading [s] when a for await loop ends: a stream function that
// is still running is cancelled, and the loop waits until its body has
// unwound, so its defers run before the code after the loop, as a
// generator's do.
VX_FN void vx_stream_stop(vx_stream *s) {
    if (!s->entry || s->closed) return;
    s->closed = true;
    s->started = true;
    vx_task *body = s->done->task;
    vx_cancel(s->done);
    if (!body || body == vx_cur || vx_cur == &vx_main_task) return;
    // The body's end closes the stream, which wakes the reader.
    while (s->done->task) vx_stream_park(&s->reader);
}

// The work of [vx_first] for one of its futures.
typedef struct {
    vx_future *out;
    vx_future *in;
} vx_first_arg;

VX_FN void vx_first_task(void *p) {
    vx_first_arg *a = p;
    vx_wait_settled(a->in);
    vx_future_settle(a->out, 1);
}

// Returns a future that is done once [x] or [y] is settled in any way.
VX_FN vx_future *vx_first(vx_future *x, vx_future *y) {
    vx_future *out = vx_future_new(0, 0);
    vx_future *in[2] = {x, y};
    for (int i = 0; i < 2 && out->state == 0; i++) {
        vx_first_arg *a = vx_alloc_obj(sizeof(vx_first_arg), VX_ONES(sizeof(vx_first_arg)));
        vx_pre_write(a);
        *a = (vx_first_arg){out, in[i]};
        vx_remember(a);
        vx_go(vx_first_task, a);
    }
    return out;
}

// The work of `all`: waits for each future in turn and collects their
// values, failing at the first error.
typedef struct {
    vx_future *result;
    vx_list *futures;
    int64_t esz;
    uint64_t mask;
} vx_all_arg;

VX_FN void vx_all_task(void *p) {
    vx_all_arg *a = p;
    vx_list *values = a->esz > 0 ? vx_list_new(a->esz, a->mask, 0, NULL) : NULL;
    for (int64_t i = 0; i < a->futures->len; i++) {
        vx_future *f = ((vx_future **)a->futures->data)[i];
        void *err = vx_await(f);
        if (err) {
            vx_future_fail(a->result, err);
            return;
        }
        if (values) vx_list_push(values, f->value);
    }
    vx_future_done(a->result, &values);
}

VX_FN vx_future *vx_all(vx_list *futures, int64_t esz, uint64_t mask) {
    vx_all_arg *a = vx_alloc_obj(sizeof(vx_all_arg), VX_FIELD(vx_all_arg, result, 1) | VX_FIELD(vx_all_arg, futures, 1));
    vx_future *result = vx_future_new(esz > 0 ? (int64_t)sizeof(vx_list *) : 0, 1);
    vx_pre_write(a);
    *a = (vx_all_arg){result, futures, esz, mask};
    vx_remember(a);
    vx_go_f(vx_all_task, a, a->result);
    return a->result;
}

// The work of `any` for one of its futures: settles the shared result with
// that future's outcome, unless another settled it first.
typedef struct {
    vx_future *result;
    vx_future *future;
} vx_any_arg;

VX_FN void vx_any_task(void *p) {
    vx_any_arg *a = p;
    void *err = vx_await(a->future);
    if (a->result->state != 0) return;
    if (err) {
        vx_future_fail(a->result, err);
    } else {
        vx_future_done(a->result, a->future->value);
    }
}

VX_FN vx_future *vx_any(vx_list *futures, int64_t esz, uint64_t mask, int line) {
    // With no futures, nothing could ever settle the result.
    if (futures->len == 0) vx_fail(line, "any() needs at least one future");
    vx_future *result = vx_future_new(esz, mask);
    for (int64_t i = 0; i < futures->len && result->state == 0; i++) {
        vx_any_arg *a = vx_alloc_obj(sizeof(vx_any_arg), VX_ONES(sizeof(vx_any_arg)));
        vx_pre_write(a);
        *a = (vx_any_arg){result, ((vx_future **)futures->data)[i]};
        vx_remember(a);
        vx_go(vx_any_task, a);
    }
    return result;
}

// --- Threads ---
//
// The locks and condition variables of isolates and channels: pthreads,
// or their Win32 counterparts.

#ifdef _WIN32
typedef SRWLOCK vx_mutex;
typedef CONDITION_VARIABLE vx_cond;
#define VX_MUTEX_INIT SRWLOCK_INIT
#define vx_mutex_init(m) InitializeSRWLock(m)
#define vx_mutex_destroy(m) ((void)(m))
#define vx_mutex_lock(m) AcquireSRWLockExclusive(m)
#define vx_mutex_unlock(m) ReleaseSRWLockExclusive(m)
#define vx_cond_init(c) InitializeConditionVariable(c)
#define vx_cond_destroy(c) ((void)(c))
#define vx_cond_wait(c, m) SleepConditionVariableSRW(c, m, INFINITE, 0)
#define vx_cond_signal(c) WakeConditionVariable(c)
#define vx_cond_broadcast(c) WakeAllConditionVariable(c)

// Waits on [c] for at most [ns] nanoseconds, up to a day.
VX_FN void vx_cond_wait_ns(vx_cond *c, vx_mutex *m, int64_t ns) {
    SleepConditionVariableSRW(c, m, (DWORD)((ns + 999999) / 1000000), 0);
}
#elif defined(VX_FREESTANDING)
// One thread and no isolates: nothing else takes a lock, and waiting is
// sleeping until an interrupt.
typedef int vx_mutex;
typedef int vx_cond;
#define VX_MUTEX_INIT 0
#define vx_mutex_init(m) ((void)(m))
#define vx_mutex_destroy(m) ((void)(m))
#define vx_mutex_lock(m) ((void)(m))
#define vx_mutex_unlock(m) ((void)(m))
#define vx_cond_init(c) ((void)(c))
#define vx_cond_destroy(c) ((void)(c))
#define vx_cond_wait(c, m) vx_board_wait(UINT64_MAX)
#define vx_cond_signal(c) ((void)(c))
#define vx_cond_broadcast(c) ((void)(c))

VX_FN void vx_cond_wait_ns(vx_cond *c, vx_mutex *m, int64_t ns) {
    (void)c;
    (void)m;
    vx_board_wait(vx_board_micros() + (uint64_t)(ns / 1000));
}
#else
typedef pthread_mutex_t vx_mutex;
typedef pthread_cond_t vx_cond;
#define VX_MUTEX_INIT PTHREAD_MUTEX_INITIALIZER
#define vx_mutex_init(m) pthread_mutex_init(m, NULL)
#define vx_mutex_destroy(m) pthread_mutex_destroy(m)
#define vx_mutex_lock(m) pthread_mutex_lock(m)
#define vx_mutex_unlock(m) pthread_mutex_unlock(m)
#define vx_cond_init(c) pthread_cond_init(c, NULL)
#define vx_cond_destroy(c) pthread_cond_destroy(c)
#define vx_cond_wait(c, m) pthread_cond_wait(c, m)
#define vx_cond_signal(c) pthread_cond_signal(c)
#define vx_cond_broadcast(c) pthread_cond_broadcast(c)

// Waits on [c] for at most [ns] nanoseconds, up to a day.
VX_FN void vx_cond_wait_ns(vx_cond *c, vx_mutex *m, int64_t ns) {
    struct timespec ts;
    clock_gettime(CLOCK_REALTIME, &ts);
    ns += (int64_t)ts.tv_nsec;
    ts.tv_sec += (time_t)(ns / 1000000000);
    ts.tv_nsec = (long)(ns % 1000000000);
    pthread_cond_timedwait(c, m, &ts);
}
#endif

// --- Isolates ---
//
// An isolate is a thread with its own heap, collector and event loop, so
// none of them need locks. Values pass between isolates as messages: the
// sender encodes them into bytes, and the receiver decodes them into its
// own heap.

typedef struct vx_enc vx_enc;

// Writes the contents of an object whose writing was put off.
typedef void (*vx_enc_body)(vx_enc *, void *);

// A message being encoded. Objects sent before in the same message are
// written as back references, so sharing and cycles survive the copy.
// [chans] lists the channels it holds a reference to. An object that
// holds other objects writes its contents later, in [work] order, so a
// long chain of objects doesn't nest calls; [vx_dec] reads them back in
// the same order.
struct vx_enc {
    char *buf;
    size_t len, cap;
    struct { const void *p; int64_t id; } *seen;
    size_t seen_len, seen_cap;
    void **chans;
    size_t chans_len, chans_cap;
    struct { void *p; vx_enc_body fn; } *work;
    size_t work_head, work_len, work_cap;
    bool draining;
};

// The bytes before a message's contents: how many channels it holds and
// where, after the contents, their list starts.
#define VX_MSG_HEAD 16

VX_FN void vx_enc_put(vx_enc *e, const void *p, size_t n) {
    if (!e->buf) {
        e->cap = n + 64 + VX_MSG_HEAD;
        e->buf = malloc(e->cap);
        if (!e->buf) vx_out_of_memory();
        e->len = VX_MSG_HEAD;
    }
    if (e->len + n > e->cap) {
        e->cap = e->cap * 2 > e->len + n ? e->cap * 2 : e->len + n + 64;
        e->buf = realloc(e->buf, e->cap);
        if (!e->buf) vx_out_of_memory();
    }
    memcpy(e->buf + e->len, p, n); // gc: atomic: malloc message
    e->len += n;
}

VX_FN void vx_enc_i64(vx_enc *e, int64_t v) { vx_enc_put(e, &v, 8); }

VX_FN void vx_enc_str(vx_enc *e, vx_str s) {
    vx_enc_i64(e, s.len);
    vx_enc_put(e, s.ptr, (size_t)s.len);
}

// Returns the id of object [p] when it was written before; otherwise
// remembers it under a new id and returns 0.
VX_FN int64_t vx_enc_find(vx_enc *e, const void *p) {
    if ((e->seen_len + 1) * 2 > e->seen_cap) {
        size_t old_cap = e->seen_cap;
        void *old = e->seen;
        e->seen_cap = old_cap ? old_cap * 2 : 64;
        e->seen = calloc(e->seen_cap, sizeof(*e->seen));
        if (!e->seen) vx_out_of_memory();
        for (size_t i = 0; i < old_cap; i++) {
            const void *q = ((__typeof__(e->seen))old)[i].p;
            if (!q) continue;
            size_t j = (size_t)vx_mix((uint64_t)(uintptr_t)q) & (e->seen_cap - 1);
            while (e->seen[j].p) j = (j + 1) & (e->seen_cap - 1);
            e->seen[j] = ((__typeof__(e->seen))old)[i];
        }
        free(old);
    }
    size_t j = (size_t)vx_mix((uint64_t)(uintptr_t)p) & (e->seen_cap - 1);
    for (; e->seen[j].p; j = (j + 1) & (e->seen_cap - 1)) {
        if (e->seen[j].p == p) return e->seen[j].id;
    }
    e->seen[j].p = p;
    e->seen[j].id = (int64_t)++e->seen_len;
    return 0;
}

// Writes a reference to object [p] and returns true when it was sent
// before; otherwise writes 0, remembers it, and returns false, so the
// caller writes its contents.
VX_FN bool vx_enc_ref(vx_enc *e, const void *p) {
    int64_t id = vx_enc_find(e, p);
    vx_enc_i64(e, id);
    return id != 0;
}

// Puts off writing the contents of object [p] with [fn]. Outside of
// another object's contents, writes everything put off until none is left.
VX_FN void vx_enc_defer(vx_enc *e, void *p, vx_enc_body fn) {
    if (e->work_len == e->work_cap) {
        if (e->work_head > e->work_cap / 2) {
            e->work_len -= e->work_head;
            memmove(e->work, e->work + e->work_head, e->work_len * sizeof(*e->work)); // gc: atomic: malloc work list
            e->work_head = 0;
        } else {
            e->work = vx_grow(e->work, &e->work_cap, sizeof(*e->work));
        }
    }
    e->work[e->work_len].p = p;
    e->work[e->work_len].fn = fn;
    e->work_len++;
    if (e->draining) return;
    e->draining = true;
    while (e->work_head < e->work_len) {
        size_t i = e->work_head++;
        e->work[i].fn(e, e->work[i].p);
    }
    free(e->work);
    e->work = NULL;
    e->work_head = e->work_len = e->work_cap = 0;
    e->draining = false;
}

// Ends encoding and returns the message, which the caller frees with
// [vx_msg_free] once read, or with [vx_msg_drop] unread.
VX_FN char *vx_enc_done(vx_enc *e) {
    free(e->seen);
    int64_t head[2] = {(int64_t)e->chans_len, 0};
    if (!e->buf) {
        e->buf = malloc(VX_MSG_HEAD);
        if (!e->buf) vx_out_of_memory();
        e->len = e->cap = VX_MSG_HEAD;
    }
    head[1] = (int64_t)e->len;
    if (e->chans_len) vx_enc_put(e, e->chans, e->chans_len * sizeof(void *));
    free(e->chans);
    memcpy(e->buf, head, sizeof head); // gc: atomic: malloc message
    return e->buf + VX_MSG_HEAD;
}

// The channel count in the head of a message that moves a heap rather
// than holding encoded bytes; see [vx_move_result].
#define VX_MSG_MOVED -1

// Reports whether the message [m] moves a heap.
VX_FN bool vx_msg_moved(const char *m) {
    int64_t chans;
    memcpy(&chans, m - VX_MSG_HEAD, sizeof chans); // gc: atomic: stack
    return chans == VX_MSG_MOVED;
}

VX_FN void vx_moved_free(char *m, bool drop);

// Frees the message [m], or does nothing for NULL, once it has been read,
// so the channels it held belong to the values read.
VX_FN void vx_msg_free(char *m) {
    if (!m) return;
    if (vx_msg_moved(m)) vx_moved_free(m, false);
    else free(m - VX_MSG_HEAD);
}

VX_FN void vx_chan_unref(void *c);

// Frees the message [m] that will never be read, or does nothing for
// NULL, dropping the references of the channels it holds.
VX_FN void vx_msg_drop(char *m) {
    if (!m) return;
    if (vx_msg_moved(m)) {
        vx_moved_free(m, true);
        return;
    }
    char *base = m - VX_MSG_HEAD;
    int64_t head[2];
    memcpy(head, base, sizeof head); // gc: atomic: stack
    for (int64_t i = 0; i < head[0]; i++) {
        void *c;
        memcpy(&c, base + head[1] + i * (int64_t)sizeof c, sizeof c); // gc: atomic: stack
        vx_chan_unref(c);
    }
    free(base);
}

typedef struct vx_dec vx_dec;

// Reads the contents of an object made before them.
typedef void (*vx_dec_body)(vx_dec *, void *);

// A message being decoded. [objs] lists the objects made so far, for back
// references; it is in the collected heap, reachable from the stack.
// [work] lists, by index in [objs], the objects whose contents come later,
// in the order [vx_enc] wrote them. [pend] holds the entries of maps and
// sets, three slots each (the map, the entry, the function that adds it),
// whose keys hold objects still to be read, so their hashes come out
// right once everything is read.
struct vx_dec {
    const char *p;
    void **objs;
    int64_t len, cap;
    struct { int64_t id; vx_dec_body fn; } *work;
    size_t work_head, work_len, work_cap;
    bool draining;
    void **pend;
    int64_t pend_len, pend_cap;
};

VX_FN void vx_dec_get(vx_dec *d, void *out, size_t n) {
    memcpy(out, d->p, n); // gc: atomic: numbers and Bytes
    d->p += n;
}

VX_FN int64_t vx_dec_i64(vx_dec *d) {
    int64_t v;
    vx_dec_get(d, &v, 8);
    return v;
}

VX_FN vx_str vx_dec_str(vx_dec *d) {
    int64_t n = vx_dec_i64(d);
    vx_str s = vx_str_new(d->p, n);
    d->p += n;
    return s;
}

// Returns the object a back reference names, or NULL when a new object
// follows.
VX_FN void *vx_dec_ref(vx_dec *d) {
    int64_t id = vx_dec_i64(d);
    return id ? d->objs[id - 1] : NULL;
}

// Records the new object [o], before its contents are decoded.
VX_FN void vx_dec_obj(vx_dec *d, void *o) {
    if (d->len == d->cap) {
        int64_t cap = d->cap ? d->cap * 2 : 16;
        void **objs = vx_alloc((size_t)cap * sizeof(void *));
        if (d->len) memcpy(objs, d->objs, (size_t)d->len * sizeof(void *)); // gc: atomic: the copy is new
        d->objs = objs;
        d->cap = cap;
    }
    vx_pre_write(d->objs);
    d->objs[d->len++] = o;
    vx_remember(d->objs);
}

// Adds the entry [cell] to the map or set [m] with [add] once the whole
// value is read.
VX_FN void vx_dec_pend(vx_dec *d, void *m, void *cell, void (*add)(void *, void *)) {
    if (d->pend_len + 3 > d->pend_cap) {
        int64_t cap = d->pend_cap ? d->pend_cap * 2 : 48;
        void **pend = vx_alloc((size_t)cap * sizeof(void *));
        if (d->pend_len) memcpy(pend, d->pend, (size_t)d->pend_len * sizeof(void *)); // gc: atomic: the copy is new
        d->pend = pend;
        d->pend_cap = cap;
    }
    vx_pre_write(d->pend);
    d->pend[d->pend_len++] = m;
    d->pend[d->pend_len++] = cell;
    d->pend[d->pend_len++] = (void *)add;
    vx_remember(d->pend);
}

// Puts off reading the contents of the object recorded last with [fn].
// Outside of another object's contents, reads everything put off until
// none is left, then adds the entries put off. Maps read later are inside
// those read earlier, so the entries go in a map at a time from the last,
// each map's in their order.
VX_FN void vx_dec_defer(vx_dec *d, vx_dec_body fn) {
    if (d->work_len == d->work_cap) {
        if (d->work_head > d->work_cap / 2) {
            d->work_len -= d->work_head;
            memmove(d->work, d->work + d->work_head, d->work_len * sizeof(*d->work)); // gc: atomic: malloc work list
            d->work_head = 0;
        } else {
            d->work = vx_grow(d->work, &d->work_cap, sizeof(*d->work));
        }
    }
    d->work[d->work_len].id = d->len - 1;
    d->work[d->work_len].fn = fn;
    d->work_len++;
    if (d->draining) return;
    d->draining = true;
    while (d->work_head < d->work_len) {
        size_t i = d->work_head++;
        d->work[i].fn(d, d->objs[d->work[i].id]);
    }
    free(d->work);
    d->work = NULL;
    d->work_head = d->work_len = d->work_cap = 0;
    for (int64_t end = d->pend_len; end > 0;) {
        int64_t start = end - 3;
        while (start > 0 && d->pend[start - 3] == d->pend[end - 3]) start -= 3;
        for (int64_t i = start; i < end; i += 3) ((void (*)(void *, void *))d->pend[i + 2])(d->pend[i], d->pend[i + 1]);
        end = start;
    }
    d->pend = NULL;
    d->pend_len = d->pend_cap = 0;
    d->draining = false;
}

// --- Snapshots ---
//
// `vex:runtime/reload` writes a value graph into bytes that another build
// of the program reads back: a header ("VXSN", the format version and the
// root type's shape), then the value. Numbers are little-endian. Each
// object is written once, as 0, its type's shape and its contents; later
// uses are its 1-based id. Values that can't leave the runtime set [fail].

#define VX_SNAP_VERSION 1

// A snapshot being written.
typedef struct {
    vx_enc e;
    bool fail;
} vx_snp;

VX_FN void vx_snp_u64(vx_snp *s, uint64_t v) {
    unsigned char b[8];
    for (int i = 0; i < 8; i++) b[i] = (unsigned char)(v >> (8 * i));
    vx_enc_put(&s->e, b, 8);
}

VX_FN void vx_snp_u8(vx_snp *s, uint8_t v) { vx_enc_put(&s->e, &v, 1); }

VX_FN void vx_snp_f64(vx_snp *s, double v) {
    uint64_t u;
    memcpy(&u, &v, 8); // gc: atomic: stack
    vx_snp_u64(s, u);
}

VX_FN void vx_snp_str(vx_snp *s, vx_str v) {
    vx_snp_u64(s, (uint64_t)v.len);
    vx_enc_put(&s->e, v.ptr, (size_t)v.len);
}

// Writes the header for a root value of shape [shape].
VX_FN void vx_snp_begin(vx_snp *s, uint64_t shape) {
    vx_enc_put(&s->e, "VXSN", 4);
    uint32_t v = VX_SNAP_VERSION;
    unsigned char b[4] = {(unsigned char)v, (unsigned char)(v >> 8), (unsigned char)(v >> 16), (unsigned char)(v >> 24)};
    vx_enc_put(&s->e, b, 4);
    vx_snp_u64(s, shape);
}

// Writes a reference to object [p] of shape [shape] and returns true when
// it was written before; otherwise writes 0 and the shape and returns
// false, so the caller writes its contents.
VX_FN bool vx_snp_ref(vx_snp *s, const void *p, uint64_t shape) {
    int64_t id = vx_enc_find(&s->e, p);
    vx_snp_u64(s, (uint64_t)id);
    if (id) return true;
    vx_snp_u64(s, shape);
    return false;
}

// Ends the snapshot and returns its bytes, or NULL when it failed.
VX_FN vx_list *vx_snp_done(vx_snp *s) {
    free(s->e.seen);
    free(s->e.chans);
    vx_list *b = s->fail || !s->e.buf ? NULL : vx_bytes_new((int64_t)(s->e.len - VX_MSG_HEAD), s->e.buf + VX_MSG_HEAD);
    free(s->e.buf);
    return b;
}

// A snapshot being read. [objs] lists the objects made so far, in the
// collected heap and reachable from the stack, and [shapes] their shapes,
// which back references must match.
typedef struct {
    const unsigned char *p, *end;
    void **objs;
    uint64_t *shapes;
    int64_t len, cap;
    bool fail;
} vx_rst;

// Reports whether [n] more bytes can be read, failing otherwise.
VX_FN bool vx_rst_need(vx_rst *r, uint64_t n) {
    if (r->fail || (uint64_t)(r->end - r->p) < n) {
        r->fail = true;
        return false;
    }
    return true;
}

VX_FN uint64_t vx_rst_u64(vx_rst *r) {
    if (!vx_rst_need(r, 8)) return 0;
    uint64_t v = 0;
    for (int i = 0; i < 8; i++) v |= (uint64_t)r->p[i] << (8 * i);
    r->p += 8;
    return v;
}

VX_FN uint8_t vx_rst_u8(vx_rst *r) {
    if (!vx_rst_need(r, 1)) return 0;
    return *r->p++;
}

VX_FN bool vx_rst_bool(vx_rst *r) {
    uint8_t v = vx_rst_u8(r);
    if (v > 1) r->fail = true;
    return v == 1;
}

VX_FN double vx_rst_f64(vx_rst *r) {
    uint64_t u = vx_rst_u64(r);
    double v;
    memcpy(&v, &u, 8); // gc: atomic: stack
    return v;
}

VX_FN vx_str vx_rst_str(vx_rst *r) {
    uint64_t n = vx_rst_u64(r);
    if (!vx_rst_need(r, n)) return VX_LIT("");
    vx_str s = vx_str_new((const char *)r->p, (int64_t)n);
    r->p += n;
    return s;
}

// Reads a count of items each taking at least [min] bytes, failing when
// the rest of the snapshot can't hold them.
VX_FN int64_t vx_rst_count(vx_rst *r, uint64_t min) {
    uint64_t n = vx_rst_u64(r);
    if (n > INT32_MAX || (min && n > (uint64_t)(r->end - r->p) / min)) r->fail = true;
    return r->fail ? 0 : (int64_t)n;
}

// Reads a reference to an object of shape [shape]: returns the object a
// back reference names, or NULL with [fresh] set when a new object
// follows. Fails on an unknown id or a different shape.
VX_FN void *vx_rst_ref(vx_rst *r, uint64_t shape, bool *fresh) {
    *fresh = false;
    uint64_t id = vx_rst_u64(r);
    if (r->fail) return NULL;
    if (id == 0) {
        if (vx_rst_u64(r) != shape) r->fail = true;
        *fresh = !r->fail;
        return NULL;
    }
    if (id > (uint64_t)r->len || r->shapes[id - 1] != shape) {
        r->fail = true;
        return NULL;
    }
    return r->objs[id - 1];
}

// Records the new object [o] of shape [shape], before its contents are
// read.
VX_FN void vx_rst_obj(vx_rst *r, void *o, uint64_t shape) {
    if (r->len == r->cap) {
        int64_t cap = r->cap ? r->cap * 2 : 16;
        void **objs = vx_alloc((size_t)cap * sizeof(void *));
        if (r->len) memcpy(objs, r->objs, (size_t)r->len * sizeof(void *)); // gc: atomic: the copy is new
        r->objs = objs;
        r->shapes = realloc(r->shapes, (size_t)cap * sizeof(uint64_t));
        if (!r->shapes) vx_out_of_memory();
        r->cap = cap;
    }
    r->shapes[r->len] = shape;
    vx_pre_write(r->objs);
    r->objs[r->len++] = o;
    vx_remember(r->objs);
}

// Starts reading [b], checking its header against the root shape [shape].
VX_FN bool vx_rst_begin(vx_rst *r, vx_list *b, uint64_t shape) {
    r->p = (const unsigned char *)b->data;
    r->end = r->p + b->len;
    if (!vx_rst_need(r, 8) || memcmp(r->p, "VXSN", 4) != 0) return r->fail = true, false;
    uint32_t v = (uint32_t)r->p[4] | (uint32_t)r->p[5] << 8 | (uint32_t)r->p[6] << 16 | (uint32_t)r->p[7] << 24;
    r->p += 8;
    if (v != VX_SNAP_VERSION || vx_rst_u64(r) != shape) r->fail = true;
    return !r->fail;
}

// Ends reading, reporting whether every byte was read without a failure.
VX_FN bool vx_rst_done(vx_rst *r) {
    free(r->shapes);
    return !r->fail && r->p == r->end;
}

// A message to an isolate: what completes future [f]. [fill] decodes
// [buf] into the future's value, or into its error when [failed]; with no
// [buf] the value is all zero, which is nil for an optional.
typedef struct vx_msg {
    struct vx_msg *next;
    vx_future *f;
    char *buf;
    void (*fill)(const char *, void *);
    bool failed;
    // For a call that C made to a callback from another thread, or for
    // releasing its context: what runs, with the context and [buf].
    void (*run)(void *, char *);
    void *ctx;
} vx_msg;

typedef struct vx_inbox {
    vx_mutex mu;
    vx_cond cv;
    vx_msg *head, *tail;
    // Set once a host sleeps on vex_wake_fd, with what to signal when a
    // message arrives.
    bool waking;
    int wake;
} vx_inbox;

VX_FN void vx_wake_note(vx_inbox *to);

// The inbox of the running isolate.
VX_DATA VX_TLS vx_inbox *vx_self;

VX_FN vx_inbox *vx_inbox_new(void) {
    vx_inbox *in = calloc(1, sizeof(vx_inbox));
    if (!in) vx_out_of_memory();
    vx_mutex_init(&in->mu);
    vx_cond_init(&in->cv);
    return in;
}

// The inbox of the main isolate, whose loop runs signal handlers.
VX_DATA vx_inbox *vx_main_box;

VX_FN void vx_inbox_init(void) { vx_main_box = vx_self = vx_inbox_new(); }

VX_FN void vx_post(vx_inbox *to, vx_future *f, char *buf, void (*fill)(const char *, void *), bool failed) {
    vx_msg *m = malloc(sizeof(vx_msg));
    if (!m) vx_out_of_memory();
    *m = (vx_msg){NULL, f, buf, fill, failed, NULL, NULL};
    vx_mutex_lock(&to->mu);
    if (to->tail) {
        to->tail->next = m;
    } else {
        to->head = m;
    }
    to->tail = m;
    vx_cond_signal(&to->cv);
    vx_wake_note(to);
    vx_mutex_unlock(&to->mu);
}

VX_FN void vx_chan_return(void *c, char *buf);

// --- Callbacks ---

// A closure handed to C as a callback's context. It stays alive, since C
// may keep it, until C passes it to vex_release.
typedef struct {
    vx_fn fn;
    vx_inbox *owner;          // of the isolate that made it
    bool queued;              // an async fn, whose calls are queued
} vx_cb_ctx;

// Returns a context for passing closure [f] to C, kept alive until C
// passes it to vex_release. When [queued] is set, the calls C makes are
// queued onto this isolate's event loop, which waits for them meanwhile.
__attribute__((unused))
VX_FN void *vx_keep_fn(vx_fn f, bool queued) {
    vx_cb_ctx *c = vx_alloc_obj(sizeof(vx_cb_ctx), VX_FIELD(vx_cb_ctx, fn, VX_PM_FN));
    c->fn = f;
    c->owner = vx_self;
    c->queued = queued;
    vx_listeners += queued;
    for (size_t i = 0; i < vx_kept_len; i++) {
        if (!vx_kept[i]) {
            vx_kept[i] = c;
            return c;
        }
    }
    if (vx_kept_len == vx_kept_cap) vx_kept = vx_grow(vx_kept, &vx_kept_cap, sizeof(void *));
    vx_kept[vx_kept_len++] = c;
    return c;
}

// Returns the closure of the context [ctx], for a call C makes on the
// thread of the isolate that owns it; another thread stops the program.
__attribute__((unused))
VX_FN vx_fn vx_cb_fn(void *ctx) {
    vx_cb_ctx *c = ctx;
    if (c->owner != vx_self) {
        fputs("error: C called a callback from a thread of its own; declare the parameter as async fn to queue its calls\n", stderr);
        _Exit(1);
    }
    return c->fn;
}

// Queues, onto the isolate owning the context [ctx], a call of [run] with
// [buf], a copy of what C passed, which the isolate frees. Any thread may
// call it, and none of it touches the heap.
__attribute__((unused))
VX_FN void vx_cb_post(void *ctx, void (*run)(void *, char *), char *buf) {
    vx_cb_ctx *c = ctx;
    vx_msg *m = calloc(1, sizeof(vx_msg));
    if (!m) vx_out_of_memory();
    m->buf = buf;
    m->run = run;
    m->ctx = ctx;
    vx_mutex_lock(&c->owner->mu);
    if (c->owner->tail) {
        c->owner->tail->next = m;
    } else {
        c->owner->head = m;
    }
    c->owner->tail = m;
    vx_cond_signal(&c->owner->cv);
    vx_wake_note(c->owner);
    vx_mutex_unlock(&c->owner->mu);
}

// Returns a copy of [n] bytes at [p] in memory of its own, for a queued
// call, or NULL for NULL.
__attribute__((unused))
VX_FN char *vx_cb_copy(const void *p, size_t n) {
    if (!p) return NULL;
    char *q = malloc(n ? n : 1);
    if (!q) vx_out_of_memory();
    memcpy(q, p, n); // gc: atomic: malloc copy
    return q;
}

VX_FN void vx_cb_forget(void *ctx, char *buf) {
    (void)buf;
    for (size_t i = 0; i < vx_kept_len; i++) {
        if (vx_kept[i] == ctx) {
            vx_kept[i] = NULL;
            vx_listeners -= ((vx_cb_ctx *)ctx)->queued;
            return;
        }
    }
}

// Lets the collector free the callback context [ctx] once C no longer
// needs it, and the event loop stop waiting for its calls. C code declares
// it as void vex_release(void *ctx), and may call it from any thread.
VX_PUB void vex_release(void *ctx) {
    vx_cb_ctx *c = ctx;
    if (c->owner == vx_self) vx_cb_forget(ctx, NULL);
    else vx_cb_post(ctx, vx_cb_forget, NULL);
}

// Adds the closure behind [cb] and [ctx] to this isolate's fatal error
// hooks.
__attribute__((unused))
VX_FN void vx_os_on_fatal(vx_fatal_fn cb, void *ctx) {
    if (vx_fatal_hooks_len == vx_fatal_hooks_cap) vx_fatal_hooks = vx_grow(vx_fatal_hooks, &vx_fatal_hooks_cap, sizeof(vx_fatal_hook));
    vx_fatal_hooks[vx_fatal_hooks_len++] = (vx_fatal_hook){cb, ctx};
}

#if defined(_WIN32)
// Notes a console event as the signal it stands for: Ctrl-C and
// Ctrl-Break as interrupt, closing the console as terminate. It runs on a
// thread of its own, so it can wake the main isolate's loop directly.
VX_FN BOOL WINAPI vx_sig_console(DWORD type) {
    int i = type == CTRL_C_EVENT || type == CTRL_BREAK_EVENT ? 0 : type == CTRL_CLOSE_EVENT ? 1 : -1;
    if (i < 0 || !vx_sig_caught[i]) return FALSE;
    vx_sig_got[i] = 1;
    vx_sig_any = 1;
    vx_mutex_lock(&vx_main_box->mu);
    vx_cond_signal(&vx_main_box->cv);
    vx_mutex_unlock(&vx_main_box->mu);
    // Windows ends the program once this returns from a close event, or
    // after a few seconds, so it waits for the handlers to exit instead.
    if (type == CTRL_CLOSE_EVENT) Sleep(INFINITE);
    return TRUE;
}
#elif !defined(VX_FREESTANDING)
static const int vx_sig_numbers[VX_SIGNALS] = {SIGINT, SIGTERM, SIGHUP};

// The system's handler: notes the signal and wakes the loop.
VX_FN void vx_sig_note(int sig) {
    int saved = errno;
    for (int i = 0; i < VX_SIGNALS; i++) {
        if (vx_sig_numbers[i] == sig) vx_sig_got[i] = 1;
    }
    vx_sig_any = 1;
    char b = 0;
    ssize_t n = write(vx_sig_pipe[1], &b, 1);
    (void)n;
    errno = saved;
}
#endif

// Set once the console's control handler is installed.
VX_DATA bool vx_sig_installed;

// Starts catching signal [i] of os.Signal on the main isolate, in place
// of the default, which ends the program. Returns 0, 1 on another isolate
// and 2 in a library.
VX_FN int64_t vx_sig_catch(int64_t i) {
    if (vx_is_library) return 2;
    if (vx_self != vx_main_box) return 1;
    vx_sig_here = true;
    if (i < 0 || i >= VX_SIGNALS || vx_sig_caught[i]) return 0;
#if defined(VX_FREESTANDING)
    // A board has no signals. Naming sigaction, which nothing defines
    // there, makes the build fail with a message saying so.
    sigaction(0, NULL, NULL);
#elif defined(_WIN32)
    if (!vx_sig_installed) vx_sig_installed = SetConsoleCtrlHandler(vx_sig_console, TRUE);
#else
    if (vx_sig_pipe[0] < 0) {
        if (pipe(vx_sig_pipe) != 0) vx_fail(0, "can't catch signals: %s", strerror(errno));
        for (int k = 0; k < 2; k++) {
            fcntl(vx_sig_pipe[k], F_SETFL, fcntl(vx_sig_pipe[k], F_GETFL) | O_NONBLOCK);
            fcntl(vx_sig_pipe[k], F_SETFD, FD_CLOEXEC);
        }
    }
    struct sigaction sa;
    memset(&sa, 0, sizeof sa); // gc: atomic: stack
    sa.sa_handler = vx_sig_note;
    sa.sa_flags = SA_RESTART;
    sigemptyset(&sa.sa_mask);
    sigaction(vx_sig_numbers[i], &sa, NULL);
#endif
    vx_sig_caught[i] = true;
    return 0;
}

// Adds the closure behind [cb] and [ctx] to the handlers of signal [sig],
// for os.onSignal. Returns as [vx_sig_catch] does.
__attribute__((unused))
VX_FN int64_t vx_os_on_signal(int64_t sig, void (*cb)(void *), void *ctx) {
    int64_t r = vx_sig_catch(sig);
    if (r != 0 || sig < 0 || sig >= VX_SIGNALS) return r;
    if (vx_sig_handlers_len[sig] == vx_sig_handlers_cap[sig]) vx_sig_handlers[sig] = vx_grow(vx_sig_handlers[sig], &vx_sig_handlers_cap[sig], sizeof(vx_sig_handler));
    vx_sig_handlers[sig][vx_sig_handlers_len[sig]++] = (vx_sig_handler){cb, ctx};
    return 0;
}

// Starts catching signal [sig] for os.signals. Returns as [vx_sig_catch]
// does.
__attribute__((unused))
VX_FN int64_t vx_os_watch_signal(int64_t sig) {
    int64_t r = vx_sig_catch(sig);
    if (r == 0 && sig >= 0 && sig < VX_SIGNALS) vx_sig_streamed[sig] = true;
    return r;
}

// Returns a future that completes at the next signal [sig], or at once
// for one that came while no stream waited.
__attribute__((unused))
VX_FN vx_future *vx_os_next_signal(int64_t sig) {
    vx_future *f = vx_future_new(0, 0);
    if (sig < 0 || sig >= VX_SIGNALS) return f;
    if (vx_sig_queued[sig] > 0) {
        vx_sig_queued[sig]--;
        vx_future_settle(f, 1);
        return f;
    }
    if (vx_sig_waiters_len[sig] == vx_sig_waiters_cap[sig]) vx_sig_waiters[sig] = vx_grow(vx_sig_waiters[sig], &vx_sig_waiters_cap[sig], sizeof(vx_future *));
    vx_sig_waiters[sig][vx_sig_waiters_len[sig]++] = f;
    return f;
}

// Completes the futures of the messages that have arrived. Returns
// whether there were any.
VX_FN bool vx_drain(void) {
    if (!vx_self) return false;
    vx_mutex_lock(&vx_self->mu);
    vx_msg *m = vx_self->head;
    vx_self->head = vx_self->tail = NULL;
    vx_mutex_unlock(&vx_self->mu);
    bool any = m != NULL;
    while (m) {
        vx_msg *next = m->next;
        if (m->run) {
            m->run(m->ctx, m->buf);
            free(m->buf);
            free(m);
            m = next;
            continue;
        }
        bool read = false;
        if (m->f->state != 0) {
            // A cancelled receive gives its message back to the channel.
            if (m->f->chan) {
                if (m->buf) vx_chan_return(m->f->chan, m->buf);
                m->buf = NULL;
                vx_chan_unref(m->f->chan);
                m->f->chan = NULL;
            }
            vx_orphan_remove(m->f);
        } else {
            if (m->failed) {
                void *err = NULL;
                m->fill(m->buf, &err);
                read = true;
                vx_future_fail(m->f, err);
            } else {
                if (m->buf && m->fill) {
                    m->fill(m->buf, m->f->value);
                    read = true;
                } else if (m->f->size > 0) {
                    vx_pre_write(m->f->value);
                    memset(m->f->value, 0, (size_t)m->f->size);
                }
                vx_future_settle(m->f, 1);
            }
            vx_remote_remove(m->f);
            if (m->f->chan) {
                vx_chan_unref(m->f->chan);
                m->f->chan = NULL;
            }
        }
        if (read) {
            vx_msg_free(m->buf);
        } else {
            vx_msg_drop(m->buf);
        }
        free(m);
        m = next;
    }
    return any;
}

// Waits until the next timer is due or a message arrives, after vx_poll
// found nothing to run.
VX_FN void vx_idle(void) {
    vx_stop_check();
#ifdef VX_TEST_CLOCK
    // With nothing outside the isolate left to wake it, a test clock jumps
    // to the next timer instead of waiting.
    if (vx_clock_on && vx_timers_len > 0 && vx_fd_waiters_len == 0 && vx_remote_len == 0 && vx_listeners == 0) {
        if (vx_timers[0].at > vx_clock_ns) vx_clock_ns = vx_timers[0].at;
        return;
    }
#endif
#if !defined(_WIN32) && !defined(VX_FREESTANDING)
    // A signal wakes poll through its pipe, and nothing else wakes the
    // condition variable's wait, so a loop catching signals polls.
    bool sig_poll = vx_sig_watching();
#else
    bool sig_poll = false;
#endif
    if (vx_fd_waiters_len > 0 || sig_poll) {
        // poll can't see messages from other isolates or C threads, so it
        // wakes every 10 ms while one may come. Nor can WSAPoll see a
        // console event.
        int64_t ms = -1;
        if (vx_timers_len > 0) {
            int64_t wait = vx_timers[0].at - vx_time_ns();
            ms = wait <= 0 ? 0 : wait / 1000000 + (wait % 1000000 != 0);
            if (ms > 86400000) ms = 86400000;
        }
#ifdef _WIN32
        bool console = vx_sig_watching();
#else
        bool console = false;
#endif
        if ((vx_remote_len > 0 || vx_listeners > 0 || console) && (ms < 0 || ms > 10)) ms = 10;
        // An isolate of a library looks for vex_stop at least every 100 ms.
        if (vx_lib_inbox && vx_iso_exit && (ms < 0 || ms > 100)) ms = 100;
        vx_mutex_lock(&vx_self->mu);
        bool pending = vx_self->head != NULL || vx_sig_any;
        vx_mutex_unlock(&vx_self->mu);
        vx_fd_poll(pending ? 0 : (int)ms);
        return;
    }
    vx_mutex_lock(&vx_self->mu);
    // vex_stop sets the flag before it takes the lock to wake the isolate.
    if (!vx_self->head && !vx_sig_any && !(vx_iso_exit && __atomic_load_n(&vx_stopping, __ATOMIC_ACQUIRE))) {
        if (vx_timers_len > 0) {
            int64_t wait = vx_timers[0].at - vx_time_ns();
            // Very long waits wake once a day, which keeps the deadline
            // arithmetic in range.
            if (wait > 86400 * (int64_t)1000000000) wait = 86400 * (int64_t)1000000000;
            if (wait > 0) vx_cond_wait_ns(&vx_self->cv, &vx_self->mu, wait);
        } else if (vx_remote_len > 0 || vx_listeners > 0 || vx_sig_waiting()) {
            vx_cond_wait(&vx_self->cv, &vx_self->mu);
        }
    }
    vx_mutex_unlock(&vx_self->mu);
    vx_stop_check();
}

// Frees the heap of the running thread, and what its isolate holds
// outside it, when the isolate ends or vex_stop ends the program. C
// pointers that values still own are released first.
VX_FN void vx_heap_free(void) {
    for (size_t i = 0; i < vx_res_cap; i++) {
        vx_res *r = vx_res_tab[i];
        if (r && r->ptr) {
            void *ptr = r->ptr;
            r->ptr = NULL;
            r->release(ptr);
        }
    }
    vx_res_run();
    free(vx_res_tab);
    free(vx_res_queue);
    vx_res_tab = NULL;
    vx_res_queue = NULL;
    vx_res_cap = vx_res_len = vx_res_queue_len = vx_res_queue_cap = 0;
    // Tasks that never finished, such as those of an isolate vex_stop
    // ended, and generators left part way.
    for (size_t i = 0; i < vx_tasks_len + vx_gens_len; i++) {
        vx_task *t = i < vx_tasks_len ? vx_tasks[i] : vx_gens[i - vx_tasks_len]->task;
        if (!t) continue;
#ifdef VX_ASAN
        __asan_unpoison_memory_region(t->asan_bottom, t->asan_size);
#endif
        vx_stack_free(t->stack, t->size);
        free(t);
    }
    free(vx_gens);
    vx_gens = NULL;
    vx_gens_len = vx_gens_cap = 0;
    for (int i = 0; i < VX_RE_CACHE; i++) {
        free(vx_re_cache[i].pattern);
        vx_re_prog_free(vx_re_cache[i].prog);
        vx_re_cache[i] = (vx_re_entry){0};
    }
    free(vx_re_bits);
    free(vx_re_gens);
    free(vx_re_stack);
    free(vx_re_caps);
    vx_re_bits = NULL;
    vx_re_gens = NULL;
    vx_re_stack = NULL;
    vx_re_caps = NULL;
    vx_re_bits_cap = vx_re_gens_cap = vx_re_row_bytes = vx_re_stack_cap = vx_re_caps_cap = 0;
    free(vx_fatal_hooks);
    vx_fatal_hooks = NULL;
    vx_fatal_hooks_len = vx_fatal_hooks_cap = 0;
    vx_verify_free();
    free(vx_h.rem);
    for (size_t i = 0; i < vx_pages_len; i++) free(vx_pages[i]);
    for (size_t i = 0; i < vx_h.chunks_len; i++) vx_os_free(vx_h.chunks[i], VX_CHUNK);
    free(vx_h.chunks);
    for (size_t i = 0; i < vx_larges_len; i++) vx_large_free(vx_larges[i]);
    free(vx_pages);
    free(vx_page_table);
    free(vx_larges);
    free(vx_gray);
    free(vx_kept);
    free(vx_tasks);
    free(vx_timers);
    free(vx_remote);
    free(vx_fd_waiters);
    free(vx_orphans);
    free(vx_repr_set);
    if (vx_h.mixed_len > 0) free(vx_h.mixed);
    for (int i = 0; i < vx_spare_len; i++) vx_stack_free(vx_spare_stacks[i], VX_TASK_STACK);
    vx_h = (vx_heap){.gc_next = VX_GC_MIN, .lo = UINTPTR_MAX, .mixed = (vx_mixed *)vx_no_mixed};
    vx_kept = NULL;
    vx_tasks = NULL;
    vx_timers = NULL;
    vx_remote = NULL;
    vx_fd_waiters = NULL;
    vx_orphans = NULL;
    vx_repr_set = NULL;
    vx_kept_len = vx_kept_cap = vx_tasks_len = vx_tasks_cap = vx_timers_len = vx_timers_cap = 0;
    vx_remote_len = vx_remote_cap = vx_fd_waiters_len = vx_fd_waiters_cap = 0;
    vx_orphans_len = vx_orphans_cap = vx_repr_cap = vx_repr_count = 0;
    vx_spare_len = 0;
}

// Frees inbox [in] and the messages still in it, once no thread can post
// to it. With [release], the messages drop the channels they hold; vex_stop
// frees the channels itself.
VX_FN void vx_inbox_free(vx_inbox *in, bool release) {
    for (vx_msg *m = in->head, *next; m; m = next) {
        next = m->next;
        if (m->run) {
            free(m->buf);
        } else if (release) {
            vx_msg_drop(m->buf);
        } else {
            vx_msg_free(m->buf);
        }
        free(m);
    }
    vx_mutex_destroy(&in->mu);
    vx_cond_destroy(&in->cv);
    free(in);
}

// An isolate's thread, which vex_stop waits for, or which the next
// isolate started joins once it has ended.
typedef struct vx_iso {
    struct vx_iso *next;
#ifdef _WIN32
    HANDLE thread;
#else
    pthread_t thread;
#endif
    // Its inbox, while it runs, and after it ended while vex_stop runs.
    vx_inbox *inbox;
    bool done;
} vx_iso;

// The isolates' threads and every channel, guarded by [vx_isos_mu].
VX_DATA vx_iso *vx_isos;
VX_DATA vx_mutex vx_isos_mu VX_INIT(VX_MUTEX_INIT);

// Waits for the thread of [iso] to end and frees its record.
VX_FN void vx_iso_join(vx_iso *iso) {
#ifdef _WIN32
    WaitForSingleObject(iso->thread, INFINITE);
    CloseHandle(iso->thread);
#elif !defined(VX_FREESTANDING)
    pthread_join(iso->thread, NULL);
#endif
    free(iso);
}

#define VX_ISOLATE_STACK ((size_t)8 << 20)

// What a new isolate runs: [entry] decodes its work from [buf] and does
// it, completing future [f] of isolate [parent] when there is one.
typedef void (*vx_isolate_entry)(vx_dec *, vx_inbox *, vx_future *);

typedef struct {
    vx_isolate_entry entry;
    char *buf;
    vx_inbox *parent;
    vx_future *f;
    vx_iso *iso;
} vx_start;

__attribute__((noinline))
VX_FN void vx_isolate_body(vx_start *s) {
    vx_dec d = {.p = s->buf};
    s->entry(&d, s->parent, s->f);
    vx_loop();
    // Messages still to come for cancelled futures name this isolate's
    // inbox and heap, which stay until they arrive.
    while (vx_orphans_len > 0) {
        vx_mutex_lock(&vx_self->mu);
        while (!vx_self->head && !__atomic_load_n(&vx_stopping, __ATOMIC_ACQUIRE)) vx_cond_wait(&vx_self->cv, &vx_self->mu);
        vx_mutex_unlock(&vx_self->mu);
        vx_stop_check();
        vx_drain();
    }
}

VX_FN void *vx_isolate_main(void *p) {
    vx_start s = *(vx_start *)p;
    free(p);
    char base;
    vx_gc_thread_init(&base);
#ifdef _WIN32
    vx_stack_reserve();
#else
    vx_stack_limit = VX_ISOLATE_STACK;
    stack_t old_alt;
    void *alt = vx_signal_stack(&old_alt);
#endif
#if !defined(_WIN32) && !defined(VX_FREESTANDING)
    vx_quit_register();
#endif
    vx_self = vx_inbox_new();
    if (s.iso) {
        vx_mutex_lock(&vx_isos_mu);
        s.iso->inbox = vx_self;
        vx_mutex_unlock(&vx_isos_mu);
    }
    jmp_buf exit_to;
    if (!setjmp(exit_to)) {
        vx_iso_exit = &exit_to;
        vx_isolate_body(&s);
    }
    vx_iso_exit = NULL;
#if !defined(_WIN32) && !defined(VX_FREESTANDING)
    // A dump must not read the tasks freed below.
    vx_quit_unregister();
#endif
    vx_cur = &vx_main_task;
    vx_msg_free(s.buf);
    vx_heap_free();
    // While vex_stop runs, other isolates may still post to the inbox, so
    // vex_stop frees it once they have all ended.
    if (s.iso) vx_mutex_lock(&vx_isos_mu);
    bool keep = s.iso && __atomic_load_n(&vx_stopping, __ATOMIC_ACQUIRE);
    if (!keep) vx_inbox_free(vx_self, true);
    if (s.iso) {
        s.iso->done = true;
        if (!keep) s.iso->inbox = NULL;
        vx_mutex_unlock(&vx_isos_mu);
    }
#ifndef _WIN32
    if (alt) {
        // Sanitizers free the stack they installed when the thread ends,
        // so theirs goes back first.
        sigaltstack(&old_alt, NULL);
        free(alt);
    }
#endif
    return NULL;
}

#ifdef _WIN32
VX_FN unsigned __stdcall vx_isolate_thread(void *p) {
    vx_isolate_main(p);
    return 0;
}
#endif

VX_FN void vx_isolate_start(vx_isolate_entry entry, vx_enc *e, vx_future *f) {
    vx_start *s = malloc(sizeof(vx_start));
    if (!s) vx_out_of_memory();
    // A library keeps its isolates' threads for vex_stop to join, so it
    // can be unloaded; a program's threads detach, as the process ends
    // with them.
    vx_iso *iso = NULL;
    if (vx_lib_inbox) {
        iso = calloc(1, sizeof(vx_iso));
        if (!iso) vx_out_of_memory();
    }
    *s = (vx_start){entry, vx_enc_done(e), vx_self, f, iso};
    vx_mutex_lock(&vx_isos_mu);
    if (__atomic_load_n(&vx_stopping, __ATOMIC_ACQUIRE)) {
        // The program is ending; this isolate ends at its next wait.
        vx_mutex_unlock(&vx_isos_mu);
        vx_msg_drop(s->buf);
        free(s);
        free(iso);
        return;
    }
    // Threads of isolates that have ended are joined here, so they don't
    // pile up.
    for (vx_iso **p = &vx_isos; *p;) {
        vx_iso *old = *p;
        if (old->done) {
            *p = old->next;
            vx_iso_join(old);
        } else {
            p = &old->next;
        }
    }
#ifdef _WIN32
    HANDLE t = (HANDLE)_beginthreadex(NULL, (unsigned)VX_ISOLATE_STACK, vx_isolate_thread, s, STACK_SIZE_PARAM_IS_A_RESERVATION, NULL);
    bool started = t != NULL;
    if (iso) iso->thread = t;
    else if (t) CloseHandle(t);
#else
    pthread_attr_t attr;
    pthread_attr_init(&attr);
    pthread_attr_setstacksize(&attr, VX_ISOLATE_STACK);
    if (!iso) pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
    pthread_t t;
    bool started = pthread_create(&t, &attr, vx_isolate_main, s) == 0;
    pthread_attr_destroy(&attr);
    if (iso) iso->thread = t;
#endif
    if (started && iso) {
        iso->next = vx_isos;
        vx_isos = iso;
    } else {
        free(iso);
    }
    vx_mutex_unlock(&vx_isos_mu);
    if (!started) {
        fflush(stdout);
        fputs("error: can't start another isolate: the system has no threads left\n", stderr);
        exit(1);
    }
}

// Starts an isolate for isolate.run, and returns the future of its result.
VX_FN vx_future *vx_isolate_run(vx_isolate_entry entry, vx_enc *e, int64_t size, uint64_t mask) {
    vx_future *f = vx_future_new(size, mask);
    vx_remote_add(f);
    vx_isolate_start(entry, e, f);
    return f;
}

// --- Channels ---
//
// A channel is shared by every isolate that has it, so it lives outside
// the collected heaps and counts its references: one for each isolate's
// value of it, each copy of it encoded in a message, and each receive
// waiting on it. Messages wait in it encoded.

typedef struct vx_queued {
    struct vx_queued *next;
    char *buf;
} vx_queued;

typedef struct vx_waiter {
    struct vx_waiter *next;
    vx_inbox *to;
    vx_future *f;
    void (*fill)(const char *, void *);
} vx_waiter;

typedef struct vx_chan_core {
    vx_mutex mu;
    vx_cond cv;
    vx_queued *head, *tail;
    vx_waiter *waiters, *waiters_tail;
    bool closed;
    int64_t refs;
    struct vx_chan_core *prev, *next;  // in [vx_chans]
} vx_chan_core;

// An isolate's value of a channel: a [vx_res] owning one reference to
// its [vx_chan_core], which the collector drops once the value is
// unreachable.
typedef vx_res vx_chan;

// Every channel still referenced, guarded by [vx_isos_mu]; vex_stop
// frees those left.
VX_DATA vx_chan_core *vx_chans;

VX_FN void vx_chan_ref(vx_chan_core *c) { __atomic_add_fetch(&c->refs, 1, __ATOMIC_RELAXED); }

// Frees [c] and the messages waiting in it. With [release], the messages
// drop the channels they hold; vex_stop frees the channels itself.
VX_FN void vx_chan_free(vx_chan_core *c, bool release) {
    while (c->head) {
        vx_queued *q = c->head;
        c->head = q->next;
        if (release) {
            vx_msg_drop(q->buf);
        } else {
            vx_msg_free(q->buf);
        }
        free(q);
    }
    for (vx_waiter *w = c->waiters, *wn; w; w = wn) {
        wn = w->next;
        free(w);
    }
    vx_mutex_destroy(&c->mu);
    vx_cond_destroy(&c->cv);
    free(c);
}

// Drops a reference to the channel [p], freeing it with the last.
VX_FN void vx_chan_unref(void *p) {
    vx_chan_core *c = p;
    if (__atomic_sub_fetch(&c->refs, 1, __ATOMIC_ACQ_REL) != 0) return;
    vx_mutex_lock(&vx_isos_mu);
    if (c->prev) {
        c->prev->next = c->next;
    } else {
        vx_chans = c->next;
    }
    if (c->next) c->next->prev = c->prev;
    vx_mutex_unlock(&vx_isos_mu);
    vx_chan_free(c, true);
}

// Returns the running isolate's value of the channel [c], taking over a
// reference the caller holds; one the isolate has already keeps its own,
// so the caller's is dropped.
VX_FN vx_chan *vx_chan_adopt(vx_chan_core *c) {
    size_t i = vx_res_find(c);
    if (i != SIZE_MAX) {
        vx_chan_unref(c);
        return vx_res_tab[i];
    }
    // As large as the channel, so the channel's memory paces collections.
    vx_res *r = vx_alloc_atomic(sizeof(vx_chan_core) > sizeof(vx_res) ? sizeof(vx_chan_core) : sizeof(vx_res));
    r->ptr = c;
    r->release = vx_chan_unref;
    r->name = "Channel";
    vx_res_put(r);
    return r;
}

VX_FN vx_chan *vx_chan_new(void) {
    vx_chan_core *c = calloc(1, sizeof(vx_chan_core));
    if (!c) vx_out_of_memory();
    vx_mutex_init(&c->mu);
    vx_cond_init(&c->cv);
    c->refs = 1;
    vx_mutex_lock(&vx_isos_mu);
    c->next = vx_chans;
    if (vx_chans) vx_chans->prev = c;
    vx_chans = c;
    vx_mutex_unlock(&vx_isos_mu);
    return vx_chan_adopt(c);
}

// Encodes the channel value [v], whose copy holds a reference of its own.
VX_FN void vx_enc_chan(vx_enc *e, vx_chan *v) {
    vx_chan_core *c = v ? v->ptr : NULL;
    if (c) {
        vx_chan_ref(c);
        if (e->chans_len == e->chans_cap) {
            e->chans_cap = e->chans_cap ? e->chans_cap * 2 : 4;
            e->chans = realloc(e->chans, e->chans_cap * sizeof(void *));
            if (!e->chans) vx_out_of_memory();
        }
        e->chans[e->chans_len++] = c;
    }
    vx_enc_put(e, &c, sizeof c);
}

// Decodes a channel value that [vx_enc_chan] encoded.
VX_FN vx_chan *vx_dec_chan(vx_dec *d) {
    vx_chan_core *c;
    vx_dec_get(d, &c, sizeof c);
    return c ? vx_chan_adopt(c) : NULL;
}

// --- Moving results ---
//
// An isolate started by isolate.run ends once it returns, so its result
// needn't be copied, as Dart's Isolate.exit does. The worker runs a major
// collection with the result as its only root and hands its pages, chunks
// and large objects to the waiting isolate, which adopts them as old,
// marked objects. They point only at each other and at static data, so
// they need no entries in the remembered set, and adopting them costs time
// per page rather than per object. Strings move with the bytes after
// them, so text keeps the NUL that lets C borrow it.
//
// A worker with work still pending, such as tasks or callbacks, keeps its
// heap and copies the result, as does a result that reaches an object
// outside the worker's heap (a constant the main isolate built) or a map
// keyed by channels. VEX_ISOLATE_COPY=1 copies every result, for
// comparing the two.

// A bit of the mark byte set on objects a walk has visited.
#define VX_VISITED 4

// A channel value in a result that moves: where it is, and the channel,
// whose reference the message holds until the receiver adopts it.
typedef struct {
    void **slot;
    vx_chan_core *core;
} vx_moved_chan;

typedef struct vx_mover vx_mover;

// Walks the contents of an object whose walk was put off.
typedef void (*vx_mov_body)(vx_mover *, void *);

// A walk over a result about to move, done by the generated mov_
// functions. [fail] is set when the result has to be copied instead. The
// contents of objects are walked later, from [work], so a long chain of
// objects doesn't nest calls.
struct vx_mover {
    bool fail;
    vx_moved_chan *chans;
    size_t chans_len, chans_cap;
    struct { void *p; vx_mov_body fn; } *work;
    size_t work_len, work_cap;
    bool draining;
};

// Puts off walking the contents of object [p] with [fn]. Outside of
// another object's contents, walks everything put off until none is left
// or the walk fails.
VX_FN void vx_mov_defer(vx_mover *w, void *p, vx_mov_body fn) {
    if (w->work_len == w->work_cap) w->work = vx_grow(w->work, &w->work_cap, sizeof(*w->work));
    w->work[w->work_len].p = p;
    w->work[w->work_len].fn = fn;
    w->work_len++;
    if (w->draining) return;
    w->draining = true;
    while (w->work_len > 0 && !w->fail) {
        w->work_len--;
        w->work[w->work_len].fn(w, w->work[w->work_len].p);
    }
    free(w->work);
    w->work = NULL;
    w->work_len = w->work_cap = 0;
    w->draining = false;
}

// A heap on its way to another isolate, and the result it holds.
typedef struct {
    vx_page **pages;
    size_t pages_len;
    char **chunks;
    size_t chunks_len;
    vx_large **larges;
    size_t larges_len;
    size_t bytes;             // in live objects
    size_t committed;         // of pages and large objects held from the system
    vx_moved_chan *chans;
    size_t chans_len;
    bool adopted;
    size_t size;
    _Alignas(16) char value[];
} vx_moved;

// Reports whether the object starting at [p] is still to be walked, and
// marks it visited. An object that isn't one the collection kept in this
// heap, such as a constant of the main isolate, can't move.
VX_FN bool vx_mov_obj(vx_mover *w, const void *p) {
    if (w->fail) return false;
    uintptr_t a = (uintptr_t)p;
    if (a >= vx_lo && a < vx_hi) {
        vx_page *pg = vx_page_of(a);
        if (pg && pg->size) {
            size_t i = (size_t)(((uint64_t)(a - (uintptr_t)pg->start) * pg->recip) >> 32);
            if (i < pg->count && pg->start + i * pg->size == (const char *)p && (pg->marks[i] & 1)) {
                if (pg->marks[i] & VX_VISITED) return false;
                pg->marks[i] |= VX_VISITED;
                return true;
            }
        } else if (!pg) {
            vx_large *l = vx_large_of(a);
            if (l && (const char *)(l + 1) == (const char *)p && (l->mark & 1)) {
                if (l->mark & VX_VISITED) return false;
                l->mark |= VX_VISITED;
                return true;
            }
        }
    }
    w->fail = true;
    return false;
}

// Walks the list [l], returning whether its elements are to be walked. A
// frozen list is thawed with the capacity of its storage, since a copy
// can be changed.
VX_FN bool vx_mov_list(vx_mover *w, vx_list *l) {
    if (!vx_mov_obj(w, l)) return false;
    char *start;
    size_t size;
    bool marked, atomic;
    if (!vx_object_at((uintptr_t)l->data, &start, &size, &marked, &atomic) || !marked) {
        w->fail = true;
        return false;
    }
    if (l->cap == VX_CAP_FROZEN) {
        size_t room = (size_t)(start + size - l->data);
        if (l->esz <= 0 || (int64_t)(room / (size_t)l->esz) < l->len) {
            w->fail = true;
            return false;
        }
        l->cap = (int64_t)(room / (size_t)l->esz);
    }
    return true;
}

// Walks the map or set [m], returning whether its entries are to be
// walked. A frozen one is thawed, since a copy can be changed.
VX_FN bool vx_mov_map(vx_mover *w, vx_map *m) {
    if (!vx_mov_obj(w, m)) return false;
    m->frozen = 0;
    return true;
}

// Notes the channel value at [slot], taking a reference to its channel
// for the receiver, which puts its own value of the channel there.
VX_FN void vx_mov_chan(vx_mover *w, void *slot) {
    vx_chan *v = *(vx_chan **)slot;
    if (!v || w->fail) return;
    vx_chan_core *c = v->ptr;
    if (!c) {
        w->fail = true;
        return;
    }
    vx_chan_ref(c);
    if (w->chans_len == w->chans_cap) w->chans = vx_grow(w->chans, &w->chans_cap, sizeof(vx_moved_chan));
    w->chans[w->chans_len++] = (vx_moved_chan){slot, c};
}

// Clears the marks a walk set.
VX_FN void vx_mov_unvisit(void) {
    for (size_t p = 0; p < vx_pages_len; p++) {
        vx_page *pg = vx_pages[p];
        if (!pg->size) continue;
        for (uint32_t i = 0; i < pg->count; i++) pg->marks[i] &= (uint8_t)~VX_VISITED;
    }
    for (size_t i = 0; i < vx_larges_len; i++) vx_larges[i]->mark &= ~(uint32_t)VX_VISITED;
}

// Returns the index of the chunk holding [p] among the [n] sorted
// [chunks].
VX_FN size_t vx_chunk_index(char **chunks, size_t n, const char *p) {
    size_t lo = 0, hi = n;
    while (lo < hi) {
        size_t mid = lo + (hi - lo) / 2;
        if ((uintptr_t)chunks[mid] <= (uintptr_t)p) lo = mid + 1;
        else hi = mid;
    }
    return lo - 1;
}

// Gives back to the system the memory of the large object [l], which no
// heap counts.
VX_FN void vx_large_unmap(vx_large *l) {
    size_t total = sizeof(vx_large) + l->size;
    if (total >= VX_LARGE_OS) vx_os_free((char *)l, total);
    else free(l);
}

// Moves the pages, chunks and large objects of this heap, just collected,
// into [mv], and leaves the heap empty. Chunks holding no objects go back
// to the system, and the empty pages of the others are released.
VX_FN void vx_moved_take(vx_moved *mv) {
    size_t nc = vx_h.chunks_len;
    char **chunks = vx_h.chunks;
    if (nc > 1) qsort(chunks, nc, sizeof(char *), vx_uintptr_cmp);
    bool *used = calloc(nc + 1, 1);
    mv->pages = malloc((vx_pages_len + 1) * sizeof(vx_page *));
    mv->chunks = malloc((nc + 1) * sizeof(char *));
    if (!used || !mv->pages || !mv->chunks) vx_out_of_memory();
    for (size_t p = 0; p < vx_pages_len; p++) {
        if (vx_pages[p]->size) used[vx_chunk_index(chunks, nc, vx_pages[p]->start)] = true;
    }
    for (size_t p = 0; p < vx_pages_len; p++) {
        vx_page *pg = vx_pages[p];
        if (!used[vx_chunk_index(chunks, nc, pg->start)]) {
            if (!pg->released) vx_committed(0, VX_PAGE_SIZE);
            free(pg);
            continue;
        }
        if (pg->size) {
            mv->bytes += (size_t)pg->live * pg->size;
            mv->committed += VX_PAGE_SIZE;
            vx_committed(0, VX_PAGE_SIZE);
        } else if (!pg->released) {
            vx_os_release(pg->start, VX_PAGE_SIZE);
            pg->released = true;
            vx_committed(0, VX_PAGE_SIZE);
        }
        pg->kind = NULL;
        mv->pages[mv->pages_len++] = pg;
    }
    for (size_t c = 0; c < nc; c++) {
        if (used[c]) mv->chunks[mv->chunks_len++] = chunks[c];
        else vx_os_free(chunks[c], VX_CHUNK);
    }
    free(used);
    free(chunks);
    mv->larges = vx_larges;
    mv->larges_len = vx_larges_len;
    for (size_t i = 0; i < vx_larges_len; i++) {
        size_t total = sizeof(vx_large) + vx_larges[i]->size;
        mv->bytes += vx_larges[i]->size;
        mv->committed += total;
        vx_committed(0, total);
    }
    free(vx_pages);
    free(vx_page_table);
    vx_pages = NULL;
    vx_page_table = NULL;
    vx_larges = NULL;
    vx_h.chunks = NULL;
    vx_h.chunk = vx_h.chunk_end = NULL;
    vx_pages_len = vx_pages_cap = vx_page_table_cap = vx_larges_len = vx_larges_cap = vx_h.larges_sorted = 0;
    vx_h.chunks_len = vx_h.chunks_cap = 0;
    for (size_t c = 0; c < VX_CLASSES; c++) {
        for (int a = 0; a < 2; a++) vx_h.kinds[a][c] = (vx_kind){NULL, NULL, NULL, NULL};
    }
    if (vx_h.mixed_len > 0) {
        for (size_t i = 0; i < VX_MIXED; i++) vx_h.mixed[i].kind = (vx_kind){NULL, NULL, NULL, NULL};
    }
    vx_heap_bytes = vx_h.gc_base = vx_h.page_scan = 0;
    vx_h.rem_len = vx_h.rem_done = 0;
    vx_h.rem_holder = NULL;
    vx_lo = UINTPTR_MAX;
    vx_hi = 0;
    // The copies are of the heap just given away; the buffers stay.
    vx_verify_pages_len = vx_verify_larges_len = 0;
}

VX_FN void vx_moved_fill(const char *buf, void *out);

// Sends [value], the [size] bytes isolate.run's worker gives back, or its
// error when [failed], to future [f] of the isolate whose inbox is [to] by
// handing over this isolate's heap, which it must not use again. [walk],
// when the value holds lists, maps, objects or channels, walks it. Returns
// false when the value has to be copied; by then the walk may have thawed
// its frozen collections and cleared its lazy fields, which the copy would
// do anyway.
VX_ANY_FN
VX_FN bool vx_move_result(vx_inbox *to, vx_future *f, const void *value, size_t size, bool failed, void (*walk)(vx_mover *, void *)) {
#ifdef VX_FREESTANDING
    (void)to;
    (void)f;
    (void)value;
    (void)size;
    (void)failed;
    (void)walk;
    return false;
#else
    if (vx_move_off || vx_gc_held || !vx_stack_base || vx_tasks_len > 0 || vx_remote_len > 0 || vx_orphans_len > 0 ||
        vx_listeners > 0 || vx_sig_waiting()) return false;
    // C may still call a callback it was given, even from a release
    // function, and the collection below keeps nothing but the result.
    for (size_t i = 0; i < vx_kept_len; i++) {
        if (vx_kept[i]) return false;
    }
    char *base = malloc(VX_MSG_HEAD + sizeof(vx_moved) + size);
    if (!base) vx_out_of_memory();
    int64_t head[2] = {VX_MSG_MOVED, 0};
    memcpy(base, head, sizeof head); // gc: atomic: malloc message
    vx_moved *mv = (vx_moved *)(base + VX_MSG_HEAD);
    memset(mv, 0, sizeof *mv); // gc: atomic: malloc message
    mv->size = size;
    memcpy(mv->value, value, size); // gc: atomic: malloc message
    vx_only_lo = mv->value;
    vx_only_hi = mv->value + size;
    vx_collect_full();
    vx_only_lo = vx_only_hi = NULL;
    // A generator the result still reaches keeps a stack of this isolate.
    vx_mover w = {0};
    w.fail = vx_gens_len > 0;
    if (walk && !w.fail) walk(&w, mv->value);
    vx_mov_unvisit();
    if (w.fail) {
        for (size_t i = 0; i < w.chans_len; i++) vx_chan_unref(w.chans[i].core);
        free(w.chans);
        free(base);
        return false;
    }
    // The C pointers values own are released as at the isolate's end; a
    // channel the result holds keeps the reference the walk took.
    for (size_t i = 0; i < vx_res_cap; i++) {
        vx_res *r = vx_res_tab[i];
        if (r && r->ptr) {
            void *p = r->ptr;
            r->ptr = NULL;
            r->release(p);
        }
    }
    free(vx_res_tab);
    vx_res_tab = NULL;
    vx_res_cap = vx_res_len = 0;
    // No task is left to wait for them.
    for (size_t i = 0; i < vx_timers_len; i++) vx_timers[i].future->timer = 0;
    vx_timers_len = vx_fd_waiters_len = 0;
    vx_moved_take(mv);
    mv->chans = w.chans;
    mv->chans_len = w.chans_len;
    vx_post(to, f, (char *)mv, vx_moved_fill, failed);
    return true;
#endif
}

// Copies the old objects of the pages from [first] on and of the large
// objects from [first_large] on, adopted from an isolate that ended, so
// that VEX_GC_VERIFY checks the writes to them too.
VX_FN void vx_verify_adopt(size_t first, size_t first_large) {
    vx_verify_reserve(vx_pages_len, vx_verify_larges_len + (vx_larges_len - first_large));
    for (size_t p = vx_verify_pages_len; p < vx_pages_len; p++) vx_verify_pages[p] = NULL;
    vx_verify_pages_len = vx_pages_len;
    for (size_t p = first; p < vx_pages_len; p++) vx_verify_copy_page(p);
    for (size_t i = first_large; i < vx_larges_len; i++) vx_verify_copy_large(vx_larges[i]);
}

// Adopts the heap that [buf], a moved message, carries, writes its result
// to [out], and puts this isolate's values of the channels it holds in
// place. Nothing is allocated until the result is in [out], where the
// collector finds it.
VX_FN void vx_moved_fill(const char *buf, void *out) {
    vx_moved *mv = (vx_moved *)buf;
    size_t first = vx_pages_len, first_large = vx_larges_len;
    for (size_t i = 0; i < mv->pages_len; i++) {
        vx_page *pg = mv->pages[i];
        if (pg->size) {
            // The page joins this heap's kind of its class and layout,
            // which treats every word as a pointer when its mixed layouts
            // are full.
            uint64_t mask = pg->mask;
            uint32_t period = pg->period;
            pg->kind = vx_kind_get(&vx_h, vx_class_of[pg->size / 16], &mask, &period);
            pg->mask = mask;
            pg->period = period;
            // Swept at the next collection, as if it had just allocated.
            pg->free = NULL;
            pg->next_free = NULL;
            pg->queued = false;
            pg->touched = true;
        }
        vx_page_add(pg);
    }
    for (size_t i = 0; i < mv->chunks_len; i++) {
        if (vx_h.chunks_len == vx_h.chunks_cap) vx_h.chunks = vx_grow(vx_h.chunks, &vx_h.chunks_cap, sizeof(char *));
        vx_h.chunks[vx_h.chunks_len++] = mv->chunks[i];
    }
    for (size_t i = 0; i < mv->larges_len; i++) {
        vx_large *l = mv->larges[i];
        if (vx_larges_len == vx_larges_cap) vx_larges = vx_grow(vx_larges, &vx_larges_cap, sizeof(vx_large *));
        vx_larges[vx_larges_len++] = l;
        vx_bounds((uintptr_t)(l + 1), (uintptr_t)(l + 1) + l->size);
    }
    // The adopted objects are old: they count as if the last collection
    // had kept them.
    vx_heap_bytes += mv->bytes;
    vx_h.gc_base += mv->bytes;
    vx_gc_next += mv->bytes;
    vx_h.adopted = true;
    vx_committed(mv->committed, 0);
    if (vx_h.page_scan > first) vx_h.page_scan = first;
    if (vx_gc_verify) vx_verify_adopt(first, first_large);
    free(mv->pages);
    free(mv->chunks);
    free(mv->larges);
    mv->pages = NULL;
    mv->chunks = NULL;
    mv->larges = NULL;
    mv->pages_len = mv->chunks_len = mv->larges_len = 0;
    mv->adopted = true;
    vx_pre_write(out);
    memcpy(out, mv->value, mv->size);
    vx_remember(out);
    for (size_t i = 0; i < mv->chans_len; i++) {
        char *slot = (char *)mv->chans[i].slot;
        if (slot >= mv->value && slot < mv->value + mv->size) slot = (char *)out + (slot - mv->value);
        vx_chan *v = vx_chan_adopt(mv->chans[i].core);
        vx_pre_write(slot);
        *(vx_chan **)slot = v;
        vx_remember(slot);
    }
    mv->chans_len = 0;
    // Under VEX_GC_STRESS a collection follows at once, while the result
    // is reachable only through [out].
    if (vx_gc_stress) vx_collect();
}

// Frees the moved message [m]. A heap that wasn't adopted goes back to the
// system, and with [drop] so do the references to the channels it holds.
VX_FN void vx_moved_free(char *m, bool drop) {
    vx_moved *mv = (vx_moved *)m;
    for (size_t i = 0; i < mv->pages_len; i++) free(mv->pages[i]);
    for (size_t i = 0; i < mv->chunks_len; i++) vx_os_free(mv->chunks[i], VX_CHUNK);
    for (size_t i = 0; i < mv->larges_len; i++) vx_large_unmap(mv->larges[i]);
    if (drop) {
        for (size_t i = 0; i < mv->chans_len; i++) vx_chan_unref(mv->chans[i].core);
    }
    free(mv->pages);
    free(mv->chunks);
    free(mv->larges);
    free(mv->chans);
    free(m - VX_MSG_HEAD);
}

VX_FN void vx_chan_send(vx_chan *h, vx_enc *e, int line) {
    vx_chan_core *c = h->ptr;
    char *buf = vx_enc_done(e);
    vx_mutex_lock(&c->mu);
    if (c->closed) {
        vx_mutex_unlock(&c->mu);
        vx_msg_drop(buf);
        vx_fail(line, "send on a closed channel");
    }
    vx_waiter *w = c->waiters;
    if (w) {
        c->waiters = w->next;
        if (!c->waiters) c->waiters_tail = NULL;
        vx_post(w->to, w->f, buf, w->fill, false);
        free(w);
    } else {
        vx_queued *q = malloc(sizeof(vx_queued));
        if (!q) vx_out_of_memory();
        *q = (vx_queued){NULL, buf};
        if (c->tail) {
            c->tail->next = q;
        } else {
            c->head = q;
        }
        c->tail = q;
        vx_cond_signal(&c->cv);
    }
    vx_mutex_unlock(&c->mu);
}

// Takes the receive of future [f] off channel [p], returning false when a
// message is already on its way to it.
VX_FN bool vx_chan_unwait(void *p, vx_future *f) {
    vx_chan_core *c = p;
    vx_mutex_lock(&c->mu);
    vx_waiter *prev = NULL, *w = c->waiters;
    while (w && w->f != f) {
        prev = w;
        w = w->next;
    }
    if (w) {
        if (prev) {
            prev->next = w->next;
        } else {
            c->waiters = w->next;
        }
        if (c->waiters_tail == w) c->waiters_tail = prev;
        free(w);
    }
    vx_mutex_unlock(&c->mu);
    return w != NULL;
}

// Gives the message [buf], sent to a receive that was cancelled, back to
// channel [p] as its next message.
VX_FN void vx_chan_return(void *p, char *buf) {
    vx_chan_core *c = p;
    vx_mutex_lock(&c->mu);
    vx_waiter *w = c->waiters;
    if (w) {
        c->waiters = w->next;
        if (!c->waiters) c->waiters_tail = NULL;
        vx_post(w->to, w->f, buf, w->fill, false);
        free(w);
    } else {
        vx_queued *q = malloc(sizeof(vx_queued));
        if (!q) vx_out_of_memory();
        *q = (vx_queued){c->head, buf};
        c->head = q;
        if (!c->tail) c->tail = q;
        vx_cond_signal(&c->cv);
    }
    vx_mutex_unlock(&c->mu);
}

// Takes the oldest waiting message; the channel is locked.
VX_FN char *vx_chan_take(vx_chan_core *c) {
    vx_queued *q = c->head;
    c->head = q->next;
    if (!c->head) c->tail = NULL;
    char *buf = q->buf;
    free(q);
    return buf;
}

// Returns a future of the next message as an optional of [size] bytes,
// which [fill] decodes; it is nil once the channel is closed and empty.
VX_FN vx_future *vx_chan_receive(vx_chan *h, void (*fill)(const char *, void *), int64_t size, uint64_t mask) {
    // The allocation may collect: vx_res_sweep queues the release of the
    // channels it finds unreachable, and vx_res_run runs it after the
    // collection, still inside vx_future_new. [h] is kept to the end so
    // the isolate's reference outlives every use of [c].
    vx_future *f = vx_future_new(size, mask);
    vx_chan_core *c = h->ptr;
    vx_mutex_lock(&c->mu);
    if (c->head) {
        char *buf = vx_chan_take(c);
        vx_mutex_unlock(&c->mu);
        fill(buf, f->value);
        vx_msg_free(buf);
        vx_future_settle(f, 1);
    } else if (c->closed) {
        vx_mutex_unlock(&c->mu);
        vx_future_settle(f, 1);
    } else {
        vx_waiter *w = malloc(sizeof(vx_waiter));
        if (!w) vx_out_of_memory();
        *w = (vx_waiter){NULL, vx_self, f, fill};
        vx_chan_ref(c);
        f->chan = c;
        f->owner = vx_cur->id;
        if (c->waiters_tail) {
            c->waiters_tail->next = w;
        } else {
            c->waiters = w;
        }
        c->waiters_tail = w;
        vx_remote_add(f);
        vx_mutex_unlock(&c->mu);
    }
    VX_KEEP(h);
    return f;
}

// Blocks the thread until a message arrives, and returns it, or NULL once
// the channel is closed and empty, or once vex_stop ends the program.
VX_FN char *vx_chan_receive_sync(vx_chan *h) {
    vx_chan_core *c = h->ptr;
    vx_mutex_lock(&c->mu);
    while (!c->head && !c->closed && !__atomic_load_n(&vx_stopping, __ATOMIC_ACQUIRE)) vx_cond_wait(&c->cv, &c->mu);
    char *buf = c->head ? vx_chan_take(c) : NULL;
    vx_mutex_unlock(&c->mu);
    return buf;
}

VX_FN void vx_chan_close(vx_chan *h) {
    vx_chan_core *c = h->ptr;
    vx_mutex_lock(&c->mu);
    if (!c->closed) {
        c->closed = true;
        for (vx_waiter *w = c->waiters, *next; w; w = next) {
            next = w->next;
            vx_post(w->to, w->f, NULL, NULL, false);
            free(w);
        }
        c->waiters = c->waiters_tail = NULL;
        vx_cond_broadcast(&c->cv);
    }
    vx_mutex_unlock(&c->mu);
}

// --- Libraries ---
//
// A program built as a library has no C main. The host calls vex_start
// once, on the thread that runs Vex code from then on, and then vex_poll
// from its own run loop.

#if defined(__linux__) && !defined(VX_FREESTANDING)
int pthread_getattr_np(pthread_t thread, pthread_attr_t *attr);
#endif

// Returns the top of the running thread's stack, the end it grows down
// from, or [fallback] where the system doesn't tell it. The collector
// scans from there, so C may enter Vex code from frames deeper or
// shallower than the one that called vex_start.
VX_FN void *vx_thread_stack_top(void *fallback) {
#if defined(__APPLE__)
    (void)fallback;
    return pthread_get_stackaddr_np(pthread_self());
#elif defined(__linux__) && !defined(VX_FREESTANDING)
    pthread_attr_t attr;
    void *lo;
    size_t size;
    if (pthread_getattr_np(pthread_self(), &attr) != 0) return fallback;
    int err = pthread_attr_getstack(&attr, &lo, &size);
    pthread_attr_destroy(&attr);
    return err == 0 ? (char *)lo + size : fallback;
#else
    return fallback;
#endif
}

// Set once Windows is prepared for a library.
VX_DATA bool vx_windows_ready;

// --- One runtime per process ---
//
// Every library exports vex_is_running. vex_start looks for it in the
// other images the process has loaded and stops when another Vex runtime
// already runs, since two would each keep their own heap, loop and
// globals. A stopped one, such as the build hot reload replaced, doesn't
// count.

// Reports whether the program runs: vex_start, or the first call of an
// exported function, started it and vex_stop hasn't ended it.
VX_PUB bool vex_is_running(void) { return vx_started; }

#if !defined(VX_FREESTANDING)
#ifndef _WIN32
#include <dlfcn.h>
#endif
#ifdef __APPLE__
#include <mach-o/dyld.h>
#elif defined(__linux__)
#include <link.h>
#endif

// Returns the base of the image that holds [addr], or NULL.
VX_FN void *vx_image_base(void *addr) {
#ifdef _WIN32
    HMODULE mod;
    if (GetModuleHandleExA(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, (LPCSTR)addr, &mod)) return (void *)mod;
    return NULL;
#else
    Dl_info info;
    return dladdr(addr, &info) ? info.dli_fbase : NULL;
#endif
}

// Writes the path of the image that holds [addr] to [buf].
VX_FN void vx_image_name(void *addr, char *buf, size_t cap) {
    snprintf(buf, cap, "(unknown)");
#ifdef _WIN32
    HMODULE mod;
    if (GetModuleHandleExA(GET_MODULE_HANDLE_EX_FLAG_FROM_ADDRESS | GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, (LPCSTR)addr, &mod)) {
        DWORD n = GetModuleFileNameA(mod, buf, (DWORD)cap);
        if (n == 0 || n >= cap) snprintf(buf, cap, "(unknown)");
    }
#else
    Dl_info info;
    if (dladdr(addr, &info) && info.dli_fname) snprintf(buf, cap, "%s", info.dli_fname);
#endif
}

VX_FN void vx_check_only_runtime(void);

// Returns an address in this library's own image. The runtime refers to
// its own hidden function directly, where the address of an exported one
// may come through the global offset table and so from another library.
VX_FN void *vx_own_image(void) { return vx_image_base((void *)vx_check_only_runtime); }

// Reports whether [sym], a vex_is_running some image exports, belongs to
// another image whose runtime runs, writing that image's path to [other].
VX_FN bool vx_other_runtime(void *sym, void *self, char *other, size_t cap) {
    if (!sym || vx_image_base(sym) == self || !((bool (*)(void))sym)()) return false;
    vx_image_name(sym, other, cap);
    return true;
}

#if defined(__linux__) && !defined(_WIN32)
// The names of the shared objects loaded, gathered before any is opened.
typedef struct {
    char **names;
    size_t len, cap;
} vx_image_list;

VX_FN int vx_list_image(struct dl_phdr_info *info, size_t size, void *data) {
    (void)size;
    vx_image_list *l = (vx_image_list *)data;
    if (!info->dlpi_name || !info->dlpi_name[0]) return 0;
    if (l->len == l->cap) {
        size_t cap = l->cap ? l->cap * 2 : 64;
        char **names = (char **)realloc(l->names, cap * sizeof *names);
        if (!names) return 1;
        l->names = names;
        l->cap = cap;
    }
    l->names[l->len] = strdup(info->dlpi_name);
    if (l->names[l->len]) l->len++;
    return 0;
}
#endif

// Stops the process when another Vex runtime in it already runs, naming
// both libraries.
VX_FN void vx_check_only_runtime(void) {
    char other[1024];
    bool found = false;
    void *self_base = vx_own_image();
#ifdef _WIN32
    typedef BOOL(WINAPI * enum_modules)(HANDLE, HMODULE *, DWORD, LPDWORD);
    enum_modules list = (enum_modules)(void *)GetProcAddress(GetModuleHandleA("kernel32.dll"), "K32EnumProcessModules");
    HMODULE mods[1024];
    DWORD size = 0;
    if (list && list(GetCurrentProcess(), mods, sizeof mods, &size)) {
        size_t n = size / sizeof mods[0];
        if (n > 1024) n = 1024;
        for (size_t i = 0; i < n && !found; i++) found = vx_other_runtime((void *)GetProcAddress(mods[i], "vex_is_running"), self_base, other, sizeof other);
    }
#elif defined(__APPLE__)
    uint32_t n = _dyld_image_count();
    for (uint32_t i = 0; i < n && !found; i++) {
        const char *name = _dyld_get_image_name(i);
        // The system's own libraries hold no Vex code.
        if (!name || strncmp(name, "/usr/lib/", 9) == 0 || strncmp(name, "/System/", 8) == 0 || strstr(name, "/RuntimeRoot/")) continue;
        void *h = dlopen(name, RTLD_NOLOAD | RTLD_LAZY | RTLD_LOCAL);
        if (!h) continue;
        found = vx_other_runtime(dlsym(h, "vex_is_running"), self_base, other, sizeof other);
        dlclose(h);
    }
#elif defined(__linux__)
    // The program's handle finds what it and its global libraries export.
    void *h = dlopen(NULL, RTLD_LAZY);
    if (h) {
        found = vx_other_runtime(dlsym(h, "vex_is_running"), self_base, other, sizeof other);
        dlclose(h);
    }
    vx_image_list l = {0};
    dl_iterate_phdr(vx_list_image, &l);
    for (size_t i = 0; i < l.len; i++) {
        if (!found && (h = dlopen(l.names[i], RTLD_NOLOAD | RTLD_LAZY | RTLD_LOCAL))) {
            found = vx_other_runtime(dlsym(h, "vex_is_running"), self_base, other, sizeof other);
            dlclose(h);
        }
        free(l.names[i]);
    }
    free(l.names);
#endif
    if (!found) return;
    char self[1024];
    vx_image_name((void *)vx_check_only_runtime, self, sizeof self);
    fflush(stdout);
    fprintf(stderr, "error: the Vex library %s can't start, since the Vex library %s already runs in this process; a process runs one Vex runtime, so build the Vex code of both into one library, or call vex_stop on the other first\n", self, other);
    vx_logcat_drain();
    _Exit(1);
}
#else
VX_FN void vx_check_only_runtime(void) {}
#endif

// Prepares the runtime of a library on the thread calling vex_start. A
// host owns the process, so its fault handlers are left alone.
__attribute__((noinline, unused))
VX_FN void vx_lib_init(void) {
    vx_logcat_start();
    if (vx_started) {
        fputs("error: vex_start was called while the program runs, started by an earlier vex_start or the first call of an exported function; call vex_stop before starting again\n", stderr);
        vx_logcat_drain();
        _Exit(1);
    }
    vx_check_only_runtime();
#ifdef _WIN32
    // Once per load of the library, since vex_stop leaves it be.
    if (!vx_windows_ready) vx_windows_init();
    vx_windows_ready = true;
#endif
    char here;
    vx_gc_init(vx_thread_stack_top(&here));
    vx_inbox_init();
    vx_lib_inbox = vx_self;
    vx_is_library = true;
    vx_started = true;
    __atomic_store_n(&vx_lib_ran, true, __ATOMIC_RELEASE);
}

// Stops the program when C calls [name], an exported function or one of
// the runtime's, before vex_start or on a thread that doesn't run Vex.
__attribute__((unused))
VX_FN void vx_entry_check(const char *name) {
    if (vx_self) return;
    fflush(stdout);
    if (!vx_started && __atomic_load_n(&vx_lib_ran, __ATOMIC_ACQUIRE)) {
        fprintf(stderr, "error: %s was called after vex_stop ended the program; call vex_start before calling into it again\n", name);
    } else if (!vx_started) {
        fprintf(stderr, "error: %s was called before vex_start\n", name);
    } else {
        fprintf(stderr, "error: %s was called from a thread that doesn't run Vex; call it on the thread that started the program, or from code Vex called\n", name);
    }
    _Exit(1);
}

// --- Waking a host's run loop ---
//
// vex_wake_fd gives a host one descriptor to sleep on in place of the
// loop's own wait. It becomes readable when a message reaches the inbox
// from another thread, a descriptor the loop waits for is ready, or the
// next timer is due. On Apple systems it is a kqueue with a user event for
// messages; on Linux and Android an epoll descriptor holding an eventfd
// for messages and a timerfd for timers. vex_poll drains it.

#if (defined(__APPLE__) || defined(__linux__)) && !defined(VX_FREESTANDING)
#define VX_WAKE 1
#ifdef __APPLE__
#include <sys/event.h>
#else
#include <sys/epoll.h>
#include <sys/eventfd.h>
#include <sys/timerfd.h>
#endif
#include <fcntl.h>
#endif

#ifdef VX_WAKE
// The descriptor vex_wake_fd gave, and on Linux the timerfd in it.
VX_DATA VX_TLS int vx_wake_main, vx_wake_timer;
// Set while a timer is armed in it.
VX_DATA VX_TLS bool vx_wake_timed;
// Set when a descriptor the loop waits for couldn't be added, such as a
// regular file, so vex_poll still asks to be called again soon.
VX_DATA VX_TLS bool vx_wake_blind;
// The descriptors added to it, and what each is waited for.
VX_DATA VX_TLS vx_fd_waiter *vx_wake_fds;
VX_DATA VX_TLS size_t vx_wake_fds_len, vx_wake_fds_cap;
#endif

// Makes the descriptor of inbox [to] readable, if a host sleeps on one.
// The inbox is locked.
VX_FN void vx_wake_note(vx_inbox *to) {
#ifdef VX_WAKE
    if (!to->waking) return;
#ifdef __APPLE__
    struct kevent ev;
    EV_SET(&ev, 1, EVFILT_USER, 0, NOTE_TRIGGER, 0, NULL);
    kevent(to->wake, &ev, 1, NULL, 0, NULL);
#else
    uint64_t one = 1;
    ssize_t n = write(to->wake, &one, sizeof one);
    (void)n;
#endif
#else
    (void)to;
#endif
}

// Clears the descriptor of the running isolate's inbox, before vex_poll
// looks for work, so what arrives after makes it readable again.
VX_FN void vx_wake_drain(void) {
#ifdef VX_WAKE
    if (!vx_self->waking) return;
#ifdef __APPLE__
    // Taking the events clears the user event and ends the timer; the
    // descriptors stay ready until their waiters read them.
    struct kevent evs[64];
    struct timespec zero = {0, 0};
    for (int i = 0; i < 4 && kevent(vx_wake_main, NULL, 0, evs, 64, &zero) == 64; i++) {}
#else
    uint64_t n;
    ssize_t r = read(vx_self->wake, &n, sizeof n);
    r = read(vx_wake_timer, &n, sizeof n);
    (void)r;
#endif
#endif
}

#ifdef VX_WAKE
// Adds the descriptors the loop waits for to the wake descriptor, in
// place of those added before, unless they are the same.
VX_FN void vx_wake_watch(void) {
    bool same = vx_wake_fds_len == vx_fd_waiters_len;
    for (size_t i = 0; same && i < vx_fd_waiters_len; i++) {
        same = vx_wake_fds[i].fd == vx_fd_waiters[i].fd && vx_wake_fds[i].events == vx_fd_waiters[i].events;
    }
    if (same) return;
    size_t old = vx_wake_fds_len, n = vx_fd_waiters_len;
    vx_wake_blind = false;
#ifdef __APPLE__
    // Every change reports its own result, so a descriptor already closed
    // doesn't stop the others.
    struct kevent *ch = malloc((old + n + 1) * sizeof(struct kevent));
    if (!ch) vx_out_of_memory();
    int k = 0;
    for (size_t i = 0; i < old; i++) {
        EV_SET(&ch[k++], (uintptr_t)vx_wake_fds[i].fd, vx_wake_fds[i].events == VX_POLLOUT ? EVFILT_WRITE : EVFILT_READ, EV_DELETE | EV_RECEIPT, 0, 0, NULL);
    }
    for (size_t i = 0; i < n; i++) {
        EV_SET(&ch[k++], (uintptr_t)vx_fd_waiters[i].fd, vx_fd_waiters[i].events == VX_POLLOUT ? EVFILT_WRITE : EVFILT_READ, EV_ADD | EV_RECEIPT, 0, 0, NULL);
    }
    int got = k > 0 ? kevent(vx_wake_main, ch, k, ch, k, NULL) : 0;
    for (int i = 0; i < got; i++) {
        if ((ch[i].flags & EV_ERROR) && ch[i].data != 0 && (size_t)i >= old) vx_wake_blind = true;
    }
    free(ch);
#else
    for (size_t i = 0; i < old; i++) epoll_ctl(vx_wake_main, EPOLL_CTL_DEL, (int)vx_wake_fds[i].fd, NULL);
    for (size_t i = 0; i < n; i++) {
        int64_t fd = vx_fd_waiters[i].fd;
        bool seen = false;
        for (size_t j = 0; j < i && !seen; j++) seen = vx_fd_waiters[j].fd == fd;
        if (seen) continue;
        struct epoll_event e = {.data.fd = (int)fd};
        for (size_t j = i; j < n; j++) {
            if (vx_fd_waiters[j].fd == fd) e.events |= vx_fd_waiters[j].events == VX_POLLOUT ? EPOLLOUT : EPOLLIN;
        }
        if (epoll_ctl(vx_wake_main, EPOLL_CTL_ADD, (int)fd, &e) != 0) vx_wake_blind = true;
    }
#endif
    if (n > vx_wake_fds_cap) {
        free(vx_wake_fds);
        vx_wake_fds = malloc(n * sizeof(vx_fd_waiter));
        if (!vx_wake_fds) vx_out_of_memory();
        vx_wake_fds_cap = n;
    }
    for (size_t i = 0; i < n; i++) vx_wake_fds[i] = (vx_fd_waiter){vx_fd_waiters[i].fd, vx_fd_waiters[i].events, NULL};
    vx_wake_fds_len = n;
}
#endif

// Sets the wake descriptor up for what vex_poll left pending, [ms] being
// the milliseconds until the next timer, and returns what vex_poll
// returns: -1 rather than a short poll when only the descriptor can bring
// more work.
VX_FN int64_t vx_wake_arm(int64_t ms) {
#ifdef VX_WAKE
    if (!vx_self->waking) return ms;
    vx_wake_watch();
    bool timed = vx_timers_len > 0;
    // Very long waits wake once a day, as the loop's own wait does.
    int64_t at = ms < 0 ? 0 : ms > 86400000 ? 86400000 : ms;
#ifdef __APPLE__
    if (timed || vx_wake_timed) {
        struct kevent ev;
        EV_SET(&ev, 1, EVFILT_TIMER, timed ? EV_ADD | EV_ONESHOT : EV_DELETE, 0, at, NULL);
        kevent(vx_wake_main, &ev, 1, NULL, 0, NULL);
    }
#else
    if (timed || vx_wake_timed) {
        struct itimerspec it = {0};
        if (timed) {
            it.it_value.tv_sec = at / 1000;
            // A zero time would disarm the timer instead.
            it.it_value.tv_nsec = at % 1000 * 1000000 + (at == 0);
        }
        timerfd_settime(vx_wake_timer, 0, &it, NULL);
    }
#endif
    vx_wake_timed = timed;
    if (!timed && !vx_wake_blind) return -1;
#endif
    return ms;
}

// Returns a descriptor that becomes readable whenever vex_poll has work
// that didn't come from the calling thread, or -1 where there is none,
// such as on Windows. Hosts sleep on it with a dispatch read source on
// Apple systems (a CFFileDescriptor never fires for a kqueue), ALooper or
// poll, then call vex_poll, which drains it.
VX_PUB int vex_wake_fd(void) {
    vx_entry_check("vex_wake_fd");
#ifdef VX_WAKE
    if (vx_self->waking) return vx_wake_main;
    int note;
#ifdef __APPLE__
    int kq = kqueue();
    if (kq < 0) return -1;
    fcntl(kq, F_SETFD, FD_CLOEXEC);
    struct kevent ev;
    EV_SET(&ev, 1, EVFILT_USER, EV_ADD | EV_CLEAR, 0, 0, NULL);
    if (kevent(kq, &ev, 1, NULL, 0, NULL) < 0) {
        close(kq);
        return -1;
    }
    vx_wake_main = note = kq;
#else
    int ep = epoll_create1(EPOLL_CLOEXEC);
    int efd = eventfd(0, EFD_NONBLOCK | EFD_CLOEXEC);
    int tfd = timerfd_create(CLOCK_MONOTONIC, TFD_NONBLOCK | TFD_CLOEXEC);
    struct epoll_event e = {.events = EPOLLIN};
    bool ok = ep >= 0 && efd >= 0 && tfd >= 0;
    if (ok) {
        e.data.fd = efd;
        ok = epoll_ctl(ep, EPOLL_CTL_ADD, efd, &e) == 0;
    }
    if (ok) {
        e.data.fd = tfd;
        ok = epoll_ctl(ep, EPOLL_CTL_ADD, tfd, &e) == 0;
    }
    if (!ok) {
        if (ep >= 0) close(ep);
        if (efd >= 0) close(efd);
        if (tfd >= 0) close(tfd);
        return -1;
    }
    vx_wake_main = ep;
    vx_wake_timer = tfd;
    note = efd;
#endif
    vx_mutex_lock(&vx_self->mu);
    vx_self->wake = note;
    vx_self->waking = true;
    if (vx_self->head) vx_wake_note(vx_self);
    vx_mutex_unlock(&vx_self->mu);
    int64_t ms = -1;
    if (vx_timers_len > 0) {
        int64_t wait = vx_timers[0].at - vx_time_ns();
        ms = wait <= 0 ? 0 : wait / 1000000 + (wait % 1000000 != 0);
    }
    vx_wake_arm(ms);
    return vx_wake_main;
#else
    return -1;
#endif
}

// Reports the error of an async main that failed, set by a library whose
// main may throw.
VX_DATA void (*vx_main_uncaught)(void *err);

// Runs what is ready, until [deadline] for vex_poll_until, for a host's
// run loop. [name] is the entry point the host called.
VX_FN int64_t vx_host_poll(const char *name, int64_t deadline) {
    vx_entry_check(name);
    // A call from inside a task, through C that async code called, would
    // run nothing and spin its caller, so it stops the program instead.
    if (!vx_outside_tasks()) {
        vx_test_mark();
        fflush(stdout);
        fprintf(stderr, "error: %s called from async code; call it from the platform's run loop\n", name);
        exit(1);
    }
    vx_wake_drain();
    vx_lib_depth++;
    int64_t ms = vx_poll_until(deadline);
    if (vx_main_future && vx_main_future->state == 2) vx_main_uncaught(vx_main_future->err);
    vx_lib_depth--;
    if (vx_ready_head) {
#ifdef VX_WAKE
        // Keeps the descriptor readable while tasks are left ready.
        int64_t next = -1;
        if (vx_timers_len > 0) {
            int64_t wait = vx_timers[0].at - vx_time_ns();
            next = wait <= 0 ? 0 : wait / 1000000 + (wait % 1000000 != 0);
        }
        vx_wake_arm(next);
        vx_mutex_lock(&vx_self->mu);
        vx_wake_note(vx_self);
        vx_mutex_unlock(&vx_self->mu);
#endif
        return 0;
    }
    return vx_wake_arm(ms);
}

// Runs everything that is ready, as vx_poll does, for a host's run loop.
VX_PUB int64_t vex_poll(void) { return vx_host_poll("vex_poll", INT64_MAX); }

// Runs ready tasks, due timers and delivered results until nothing more is
// ready or [vex_now_ns] reaches [deadline_ns], checked between tasks, for
// a host that polls once a frame. Returns 0 while work is left ready,
// otherwise what vex_poll returns.
VX_PUB int64_t vex_poll_until(int64_t deadline_ns) { return vx_host_poll("vex_poll_until", deadline_ns); }

// Returns the clock vex_poll_until's deadline is measured on, in
// nanoseconds from a fixed point in the past: CLOCK_MONOTONIC, or the
// performance counter on Windows.
VX_PUB int64_t vex_now_ns(void) { return vx_time_ns(); }

// Ends the program a library runs, so the host may unload the library or
// call vex_start again: stops every isolate at its next wait and joins its
// thread, drops the timers and tasks still pending, closes vex_wake_fd's
// descriptor and frees the heaps, channels and the runtime's own memory.
// The host calls it on the thread that called vex_start, outside any call
// into Vex.
VX_PUB void vex_stop(void) {
    vx_entry_check("vex_stop");
    if (vx_self != vx_lib_inbox || vx_lib_depth > 0) {
        vx_fatal("vex_stop was called from Vex code; call it from the host once its calls into Vex have returned", 0, false, NULL, false);
    }
    vx_mutex_lock(&vx_isos_mu);
    __atomic_store_n(&vx_stopping, true, __ATOMIC_RELEASE);
    // Each wait checks the flag under the lock it waits with, so taking
    // that lock here wakes a thread that is waiting, or about to.
    for (vx_iso *iso = vx_isos; iso; iso = iso->next) {
        if (iso->done || !iso->inbox) continue;
        vx_mutex_lock(&iso->inbox->mu);
        vx_cond_broadcast(&iso->inbox->cv);
        vx_mutex_unlock(&iso->inbox->mu);
    }
    for (vx_chan_core *c = vx_chans; c; c = c->next) {
        vx_mutex_lock(&c->mu);
        vx_cond_broadcast(&c->cv);
        vx_mutex_unlock(&c->mu);
    }
    vx_iso *isos = vx_isos;
    vx_isos = NULL;
    vx_mutex_unlock(&vx_isos_mu);
    // No new isolate starts now; join every thread, then free the inboxes
    // that ending isolates could still post to.
    for (vx_iso *iso = isos; iso; iso = iso->next) {
#ifdef _WIN32
        WaitForSingleObject(iso->thread, INFINITE);
        CloseHandle(iso->thread);
#elif !defined(VX_FREESTANDING)
        pthread_join(iso->thread, NULL);
#endif
    }
    for (vx_iso *iso = isos, *next; iso; iso = next) {
        next = iso->next;
        if (iso->inbox) vx_inbox_free(iso->inbox, true);
        free(iso);
    }
#ifdef VX_WAKE
    if (vx_self->waking) {
        close(vx_wake_main);
#ifndef __APPLE__
        close(vx_self->wake);
        close(vx_wake_timer);
#endif
    }
    free(vx_wake_fds);
    vx_wake_fds = NULL;
    vx_wake_fds_len = vx_wake_fds_cap = 0;
    vx_wake_main = vx_wake_timer = 0;
    vx_wake_timed = vx_wake_blind = false;
#endif
    vx_heap_free();
    // Channels still referenced by messages that were never received, or
    // by receives left waiting.
    for (vx_chan_core *c = vx_chans, *next; c; c = next) {
        next = c->next;
        vx_chan_free(c, false);
    }
    vx_chans = NULL;
    vx_inbox_free(vx_self, false);
    vx_self = vx_lib_inbox = NULL;
    vx_is_library = false;
    vx_main_task = (vx_task){0};
    vx_cur = NULL;
    vx_task_publish(NULL);
    vx_top = NULL;
    vx_ready_head = vx_ready_tail = NULL;
    vx_task_ids = vx_timer_seq = 0;
    vx_gens_next = 64;
    vx_listeners = 0;
    vx_main_future = NULL;
    vx_main_uncaught = NULL;
    vx_thrown = NULL;
    vx_fs_entries = NULL;
    vx_fs_entry_count = 0;
    vx_roots_lo = NULL;
    vx_roots_parts = NULL;
    vx_roots_len = 0;
    vx_vars_lo = NULL;
    vx_vars_parts = NULL;
    vx_vars_len = 0;
    vx_stack_base = NULL;
#ifdef VX_TEST_CLOCK
    vx_clock_on = false;
#endif
    __atomic_store_n(&vx_stopping, false, __ATOMIC_RELEASE);
    vx_started = false;
}

// Collects garbage now if the heap is far enough along to its next
// collection and the pause is predicted to end before [deadline_ns] on
// vex_now_ns's clock, for a host with idle time before its next frame.
// Returns 1 if it collected, else 0. The host calls it on the thread that
// called vex_start, as it does vex_poll.
VX_PUB int vex_collect_idle(int64_t deadline_ns) {
    VX_LIB_CALL("vex_collect_idle");
    return vx_collect_idle(deadline_ns);
}

VX_FN int64_t vx_cores(void) {
#ifdef _WIN32
    long n = (long)GetActiveProcessorCount(ALL_PROCESSOR_GROUPS);
#else
    long n = sysconf(_SC_NPROCESSORS_ONLN);
#endif
    return n > 0 ? n : 1;
}

#ifdef _WIN32
// Runs test [i] of [fns] in a child process, which shares [*marked], and
// returns its exit status, -1 when it can't start, or -2 when it runs
// longer than [secs] seconds and is stopped.
VX_FN int64_t vx_test_child(int i, HANDLE marked, int64_t secs) {
    char spec[64];
    snprintf(spec, sizeof spec, "%d:%llu", i, (unsigned long long)(uintptr_t)marked);
    SetEnvironmentVariableA("VEX_TEST_CHILD", spec);
    STARTUPINFOW si = {.cb = sizeof si, .dwFlags = STARTF_USESTDHANDLES};
    si.hStdInput = GetStdHandle(STD_INPUT_HANDLE);
    si.hStdOutput = GetStdHandle(STD_OUTPUT_HANDLE);
    si.hStdError = GetStdHandle(STD_ERROR_HANDLE);
    PROCESS_INFORMATION pi;
    wchar_t exe[32768];
    DWORD len = GetModuleFileNameW(NULL, exe, 32768);
    bool started = len > 0 && len < 32768 && CreateProcessW(exe, GetCommandLineW(), NULL, NULL, TRUE, 0, NULL, NULL, &si, &pi);
    SetEnvironmentVariableA("VEX_TEST_CHILD", NULL);
    if (!started) return -1;
    DWORD code = 1;
    DWORD ms = secs >= 4000000 ? INFINITE : (DWORD)(secs * 1000);
    bool late = WaitForSingleObject(pi.hProcess, ms) == WAIT_TIMEOUT;
    if (late) {
        TerminateProcess(pi.hProcess, 1);
        WaitForSingleObject(pi.hProcess, INFINITE);
    }
    GetExitCodeProcess(pi.hProcess, &code);
    CloseHandle(pi.hThread);
    CloseHandle(pi.hProcess);
    return late ? -2 : (int64_t)code;
}
#else
// Waits for the test in child process [pid] to end, storing how in
// [status], and returns false when it runs longer than [secs] seconds and
// is stopped, after it has had a chance to print its stacks.
VX_FN bool vx_test_wait(pid_t pid, int *status, int64_t secs) {
    int64_t deadline = vx_time_ns() + secs * 1000000000;
    long nap = 1000000;
    for (;;) {
        pid_t done = waitpid(pid, status, WNOHANG);
        if (done == pid || (done < 0 && errno != EINTR)) return true;
        if (vx_time_ns() >= deadline) {
#ifdef SIGQUIT
            // The test prints its stacks on SIGQUIT and ends; one that
            // can't is killed two seconds later.
            kill(pid, SIGQUIT);
            int64_t grace = vx_time_ns() + 2000000000;
            while (vx_time_ns() < grace) {
                if (waitpid(pid, status, WNOHANG) == pid) return false;
                struct timespec poll = {0, 10000000};
                nanosleep(&poll, NULL);
            }
#endif
            kill(pid, SIGKILL);
            while (waitpid(pid, status, 0) < 0 && errno == EINTR) {}
            return false;
        }
        struct timespec ts = {0, nap};
        nanosleep(&ts, NULL);
        if (nap < 20000000) nap *= 2;
    }
}
#endif

// The values of `vex:testing`, read by the running test.
__attribute__((unused))
VX_FN bool vx_testing_update(void) { return vx_test_update; }
__attribute__((unused))
VX_FN const char *vx_testing_name(void) { return vx_test_name ? vx_test_name : ""; }
__attribute__((unused))
VX_FN const char *vx_testing_file(void) { return vx_test_file ? vx_test_file : ""; }

VX_FN int vx_test_all(int n, const char *const names[], const char *const files[], void (*const fns[])(void), const char *const fatals[], const char *const skips[], const char *filter, int64_t secs, bool here);

// Runs the [n] tests [fns], named [names] and declared in the files
// [files], whose names contain the text given as the program's first
// argument, and prints a summary. [fatals] holds, for each test, the text
// of the fatal error it expects, or NULL; it is NULL when no test expects
// one. [skips] holds, for each test, why it is skipped, or NULL; it is
// NULL when no test is. A test that runs longer than the seconds
// given as the second argument, 30 by default, fails. A third argument of
// 1 sets `testing.updateSnapshots`. Returns the exit status: 1 when a test
// failed.
VX_FN int vx_test_run(int n, const char *const names[], const char *const files[], void (*const fns[])(void), const char *const fatals[], const char *const skips[]) {
    const char *filter = vx_argc > 1 ? vx_argv[1] : "";
    int64_t secs = vx_argc > 2 ? atoll(vx_argv[2]) : 0;
    if (secs <= 0) secs = 30;
    vx_test_update = vx_argc > 3 && strcmp(vx_argv[3], "1") == 0;
    if (getenv("VEX_TEST_INLINE")) {
        // Under a debugger each test runs in this process, so that
        // breakpoints inside it are hit; with no watch there is no time limit.
        return vx_test_all(n, names, files, fns, fatals, skips, filter, secs, true);
    }
#ifdef _WIN32
    const char *child = getenv("VEX_TEST_CHILD");
    if (child) {
        int i = atoi(child);
        HANDLE h = (HANDLE)(uintptr_t)strtoull(strchr(child, ':') + 1, NULL, 10);
        vx_test_marked = MapViewOfFile(h, FILE_MAP_ALL_ACCESS, 0, 0, 2 * sizeof(int));
        if (!vx_test_marked || i < 0 || i >= n) return 1;
        vx_out_open = vx_test_marked + 1;
        vx_test_name = names[i];
        vx_test_file = files[i];
        vx_test_fatal = fatals ? fatals[i] : NULL;
        fns[i]();
        vx_loop();
        vx_test_fatal_missed();
        fflush(stdout);
        _exit(*vx_test_marked ? 1 : 0);
    }
#endif
    return vx_test_all(n, names, files, fns, fatals, skips, filter, secs, false);
}

// When a test running in the process itself passes its time, in
// [vx_time_ns] nanoseconds, or 0 while none runs.
VX_DATA int64_t vx_test_deadline;
VX_DATA int64_t vx_test_secs;

// Watches the tests run in the process itself, ending the run when one
// passes its deadline, since nothing else can stop it.
#ifdef _WIN32
VX_FN unsigned __stdcall vx_test_watch(void *arg) {
#else
VX_FN void *vx_test_watch(void *arg) {
#endif
    (void)arg;
    for (;;) {
#ifdef _WIN32
        Sleep(50);
#else
        struct timespec ts = {0, 50000000};
        nanosleep(&ts, NULL);
#endif
        int64_t at = __atomic_load_n(&vx_test_deadline, __ATOMIC_RELAXED);
        if (at == 0 || vx_time_ns() < at) continue;
        vx_end_line();
        if (!*vx_test_marked && vx_test_name) printf("\u2717 %s\n", vx_test_name);
        printf("  timed out after %lld second%s; the tests after it didn't run\n", (long long)vx_test_secs, vx_test_secs == 1 ? "" : "s");
        fflush(stdout);
        _exit(1);
    }
    return 0;
}

// Starts the watch of [vx_test_watch], returning false when it can't.
VX_FN bool vx_test_watch_start(void) {
#ifdef _WIN32
    HANDLE t = (HANDLE)_beginthreadex(NULL, 0, vx_test_watch, NULL, 0, NULL);
    if (!t) return false;
    CloseHandle(t);
    return true;
#elif defined(VX_FREESTANDING)
    return false;
#else
    pthread_t t;
    if (pthread_create(&t, NULL, vx_test_watch, NULL) != 0) return false;
    pthread_detach(t);
    return true;
#endif
}

// Runs the tests as [vx_test_run] does, for the vex_test_main of a test
// library, reading vex test's flags from the host's [vx_argv]. A host
// can't count on fork, so the tests run one after another in this
// process. Returns the exit status: 1 when a test failed, 2 for bad
// arguments.
VX_FN int vx_test_main_run(int n, const char *const names[], const char *const files[], void (*const fns[])(void), const char *const fatals[], const char *const skips[]) {
    const char *filter = "";
    int64_t secs = 30;
    for (int i = 1; i < vx_argc; i++) {
        const char *a = vx_argv[i];
        if (a[0] != '-') goto usage;
        const char *name = a + 1 + (a[1] == '-');
        const char *eq = strchr(name, '=');
        size_t len = eq ? (size_t)(eq - name) : strlen(name);
        if (len == 16 && strncmp(name, "update-snapshots", len) == 0 && !eq) {
            vx_test_update = true;
            continue;
        }
        bool is_filter = len == 6 && strncmp(name, "filter", len) == 0;
        bool is_timeout = len == 7 && strncmp(name, "timeout", len) == 0;
        if (!is_filter && !is_timeout) goto usage;
        const char *value = eq ? eq + 1 : (i + 1 < vx_argc ? vx_argv[++i] : NULL);
        if (!value) goto usage;
        if (is_filter) {
            filter = value;
            continue;
        }
        char *end;
        secs = strtoll(value, &end, 10);
        if (*end || secs <= 0) goto usage;
    }
    vx_test_secs = secs;
    if (!vx_test_watch_start()) {
        fputs("error: can't start the thread that times tests\n", stderr);
        return 1;
    }
    return vx_test_all(n, names, files, fns, fatals, skips, filter, secs, true);
usage:
    fflush(stdout);
    fputs("usage: vex_test_main [-filter text] [-timeout seconds] [--update-snapshots]\n", stderr);
    return 2;
}

// The failure marks of the tests run in this process.
VX_DATA int vx_test_here_marked[2];

// Runs the tests [fns] whose names contain [filter], each in a child
// process, or one after another in this one when [here] is set, failing
// one that runs longer than [secs] seconds, and prints a summary. A test
// that expects a fatal error, by [fatals], is skipped when [here] is set,
// since the error would end the run, and one with a reason in [skips] is
// always skipped. Returns the exit status: 1 when a
// test failed.
VX_FN int vx_test_all(int n, const char *const names[], const char *const files[], void (*const fns[])(void), const char *const fatals[], const char *const skips[], const char *filter, int64_t secs, bool here) {
#ifdef _WIN32
    HANDLE shared = NULL;
#endif
    if (here) {
        vx_test_marked = vx_test_here_marked;
    } else {
#ifdef _WIN32
        SECURITY_ATTRIBUTES inherit = {.nLength = sizeof inherit, .bInheritHandle = TRUE};
        shared = CreateFileMappingW(INVALID_HANDLE_VALUE, &inherit, PAGE_READWRITE, 0, 2 * sizeof(int), NULL);
        vx_test_marked = shared ? MapViewOfFile(shared, FILE_MAP_ALL_ACCESS, 0, 0, 2 * sizeof(int)) : NULL;
        if (!vx_test_marked) vx_out_of_memory();
#else
        vx_test_marked = mmap(NULL, 2 * sizeof(int), PROT_READ | PROT_WRITE, MAP_SHARED | MAP_ANON, -1, 0);
        if (vx_test_marked == MAP_FAILED) vx_out_of_memory();
#endif
    }
    vx_out_open = vx_test_marked + 1;
    int ran = 0, failed = 0, skipped = 0;
    for (int i = 0; i < n; i++) {
        if (!strstr(names[i], filter)) continue;
        ran++;
        if (skips && skips[i]) {
            skipped++;
            printf("- %s (skipped: %s)\n", names[i], skips[i]);
            continue;
        }
        if (here && fatals && fatals[i]) {
            skipped++;
            printf("- %s (skipped: it expects a fatal error, which would end this process)\n", names[i]);
            continue;
        }
        vx_test_marked[0] = vx_test_marked[1] = 0;
        fflush(stdout);
        fflush(stderr);
        if (here) {
            vx_test_name = names[i];
            vx_test_file = files[i];
            __atomic_store_n(&vx_test_deadline, vx_time_ns() + secs * 1000000000, __ATOMIC_RELAXED);
            fns[i]();
            vx_loop();
            __atomic_store_n(&vx_test_deadline, 0, __ATOMIC_RELAXED);
            vx_test_name = NULL;
#ifdef VX_TEST_CLOCK
            vx_clock_on = false;
#endif
            vx_end_line();
            if (*vx_test_marked) {
                failed++;
            } else {
                printf("\u2713 %s\n", names[i]);
            }
            continue;
        }
#ifdef _WIN32
        int64_t code = vx_test_child(i, shared, secs);
        if (code == -2) {
            // The text a stopped test printed last was still in its buffer.
            vx_set_open(0);
            failed++;
            if (!*vx_test_marked) printf("\u2717 %s\n", names[i]);
            printf("  timed out after %lld second%s\n", (long long)secs, secs == 1 ? "" : "s");
            continue;
        }
        if (code < 0) {
            fprintf(stderr, "error: can't start the test: Windows error %lu\n", GetLastError());
            return 1;
        }
        vx_end_line();
        if (code == 0 && !*vx_test_marked) {
            printf("\u2713 %s\n", names[i]);
            continue;
        }
        failed++;
        if (!*vx_test_marked) {
            printf("\u2717 %s\n", names[i]);
            if (code >= 0xC0000000) {
                printf("  crashed with exception 0x%08llX\n", (unsigned long long)code);
            } else {
                printf("  stopped with exit status %lld\n", (long long)code);
            }
        }
#else
        pid_t pid = fork();
        if (pid < 0) {
            perror("fork");
            return 1;
        }
        if (pid == 0) {
            vx_test_name = names[i];
            vx_test_file = files[i];
            vx_test_fatal = fatals ? fatals[i] : NULL;
            fns[i]();
            vx_loop();
            vx_test_fatal_missed();
            fflush(stdout);
            _exit(*vx_test_marked ? 1 : 0);
        }
        int status = 0;
        if (!vx_test_wait(pid, &status, secs)) {
            // The text a stopped test printed last was still in its buffer.
            vx_set_open(0);
            failed++;
            if (!*vx_test_marked) printf("\u2717 %s\n", names[i]);
            printf("  timed out after %lld second%s\n", (long long)secs, secs == 1 ? "" : "s");
            continue;
        }
        vx_end_line();
        if (WIFEXITED(status) && WEXITSTATUS(status) == 0 && !*vx_test_marked) {
            printf("\u2713 %s\n", names[i]);
            continue;
        }
        failed++;
        if (!*vx_test_marked) {
            printf("\u2717 %s\n", names[i]);
            if (WIFSIGNALED(status)) {
                printf("  crashed with signal %d\n", WTERMSIG(status));
            } else {
                printf("  stopped with exit status %d\n", WEXITSTATUS(status));
            }
        }
#endif
    }
    if (ran == 0) {
        printf(*filter ? "no tests match '%s'\n" : "no tests\n", filter);
        return *filter ? 1 : 0;
    }
    if (skipped > 0) {
        printf("\n%d %s: %d passed, %d failed, %d skipped\n", ran, ran == 1 ? "test" : "tests", ran - failed - skipped, failed, skipped);
    } else {
        printf("\n%d %s: %d passed, %d failed\n", ran, ran == 1 ? "test" : "tests", ran - failed, failed);
    }
    return failed > 0;
}
