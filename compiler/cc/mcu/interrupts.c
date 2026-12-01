// Interrupts of microcontroller builds, shared by the boards.
//
// Every peripheral interrupt of a board's vector table runs [vx_irq],
// which acknowledges it, records it in [vx_irq_fired] and returns: it never
// runs Vex code or allocates, since the collector isn't reentrant. Waking
// from the interrupt, the event loop's `poll` finds the bit and completes
// the futures of the tasks that wait for it, which run as other tasks do.
// The descriptors `poll` is given are tokens from [vx_irq_token].

#include "vexmcu.h"

#define VX_NVIC_ISER (*(volatile uint32_t *)0xe000e100)
#define VX_NVIC_ICER (*(volatile uint32_t *)0xe000e180)
#define VX_NVIC_ICPR (*(volatile uint32_t *)0xe000e280)

// The interrupts that fired since a wait last took them, one bit each.
static volatile uint32_t vx_irq_fired;

// How many times each interrupt fired, wrapping around.
static volatile uint32_t vx_irq_count[32];

// Turns interrupts off and returns whether they were on.
__attribute__((no_instrument_function)) static uint32_t vx_irq_lock(void) {
    uint32_t primask;
    __asm__ volatile("mrs %0, primask\n cpsid i" : "=r"(primask) : : "memory");
    return primask;
}

__attribute__((no_instrument_function)) static void vx_irq_unlock(uint32_t primask) {
    __asm__ volatile("msr primask, %0" : : "r"(primask) : "memory");
}

// The interrupt runs on the stack of whichever task it interrupts, below
// the limit the stack check would compare with during a switch, so it isn't
// instrumented.
__attribute__((no_instrument_function)) void vx_irq(void) {
    uint32_t ipsr;
    __asm__ volatile("mrs %0, ipsr" : "=r"(ipsr));
    uint32_t n = (ipsr & 0x3f) - 16;
    // Masked, a level-triggered interrupt can't fire again before code
    // has cleared its cause; waiting for it unmasks it.
    if (!vx_board_irq_ack((int)n)) VX_NVIC_ICER = 1u << n;
    vx_irq_fired |= 1u << n;
    vx_irq_count[n]++;
}

// Reports whether code may wait for interrupt [n] on this board.
bool vx_irq_valid(int64_t n) {
    return n >= 0 && n < 32 && (vx_board_irqs >> n & 1);
}

void vx_irq_enable(int64_t n) { VX_NVIC_ISER = 1u << n; }

void vx_irq_disable(int64_t n) { VX_NVIC_ICER = 1u << n; }

bool vx_irq_enabled(int64_t n) { return VX_NVIC_ISER >> n & 1; }

// Reports whether interrupt [n] fired since the last call, and forgets it.
bool vx_irq_take(int64_t n) {
    uint32_t saved = vx_irq_lock();
    bool fired = vx_irq_fired >> n & 1;
    vx_irq_fired &= ~(1u << n);
    vx_irq_unlock(saved);
    return fired;
}

// Returns the descriptor that `poll` finds ready once interrupt [n] fires
// again: [n] in the low 5 bits, and above them the low 26 bits of the
// number of times it fired so far. Each waiting task has its own, so a
// firing wakes them all, whichever then takes it.
int64_t vx_irq_token(int64_t n) {
    return (int64_t)((vx_irq_count[n] & 0x3ffffff) << 5 | (uint32_t)n);
}

// Forgets that interrupt [n] fired, and clears it in the NVIC if it is
// pending there.
void vx_irq_clear(int64_t n) {
    uint32_t saved = vx_irq_lock();
    VX_NVIC_ICPR = 1u << n;
    vx_irq_fired &= ~(1u << n);
    vx_irq_unlock(saved);
}

// Waits up to [ms] milliseconds, or without end for -1, until one of the
// interrupts of the tokens in [fds] has fired since its token was made.
// Interrupts are off between looking and sleeping, so one that fires in
// between still wakes the core.
int poll(struct pollfd *fds, nfds_t n, int ms) {
    uint64_t until = ms < 0 ? UINT64_MAX : vx_board_micros() + (uint64_t)ms * 1000;
    for (;;) {
        uint32_t saved = vx_irq_lock();
        int ready = 0;
        for (nfds_t i = 0; i < n; i++) {
            uint32_t token = (uint32_t)fds[i].fd;
            bool on = (vx_irq_count[token & 31] & 0x3ffffff) != token >> 5;
            fds[i].revents = on ? POLLIN : 0;
            ready += on;
        }
        if (ready > 0 || ms == 0 || vx_board_micros() >= until) {
            vx_irq_unlock(saved);
            return ready;
        }
        vx_board_wait(until);
        vx_irq_unlock(saved);
    }
}
