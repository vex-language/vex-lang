// The board of the MPS2 AN385 that QEMU emulates (qemu-system-arm -M
// mps2-an385), standing in for a Cortex-M0+ in tests: a 25 MHz clock,
// SysTick for time, the debugger's semihosting for output and exit, and
// the FPGA's two LEDs as pins 0 and 1. Linked with mps2.ld, which gives
// the program the RP2040's 264 KB of RAM.

#include "vexmcu.h"

int main(int argc, char **argv);
void vx_mcu_stack_init(void);

extern uint32_t __data_load[], __data_start[], __data_end[], __bss_start[], __bss_end[], __stack_top[];

#define VX_REG(addr) (*(volatile uint32_t *)(addr))
#define SYST_CSR VX_REG(0xE000E010)
#define SYST_RVR VX_REG(0xE000E014)
#define SYST_CVR VX_REG(0xE000E018)
#define FPGAIO_LED VX_REG(0x40028000)

#define VX_CPU_HZ 25000000u
#define VX_TICKS_PER_MS (VX_CPU_HZ / 1000)

static volatile uint32_t vx_ms;

// Calls the debugger with semihosting operation [op].
static int vx_semihost(int op, void *arg) {
    register int r0 __asm__("r0") = op;
    register void *r1 __asm__("r1") = arg;
    __asm__ volatile("bkpt 0xab" : "+r"(r0) : "r"(r1) : "memory");
    return r0;
}

static int vx_out_handle = -1, vx_err_handle = -1;

static int vx_open_tt(int mode) {
    uint32_t args[3] = {(uint32_t)":tt", (uint32_t)mode, 3};
    return vx_semihost(0x01, args);
}

void vx_board_init(void) {
    SYST_RVR = VX_TICKS_PER_MS - 1;
    SYST_CVR = 0;
    SYST_CSR = 7;   // the processor clock, with the interrupt, enabled
    vx_out_handle = vx_open_tt(4);
    vx_err_handle = vx_open_tt(8);
}

// Standard error goes to the debugger's standard error, so tests can tell
// the two apart.
void vx_board_write(int fd, const char *p, size_t n) {
    int h = fd == 2 ? vx_err_handle : vx_out_handle;
    if (h < 0 || n == 0) return;
    uint32_t args[3] = {(uint32_t)h, (uint32_t)p, (uint32_t)n};
    vx_semihost(0x05, args);
}

uint64_t vx_board_micros(void) {
    uint32_t ms, ticks;
    do {
        ms = vx_ms;
        ticks = VX_TICKS_PER_MS - 1 - SYST_CVR;
    } while (ms != vx_ms);
    return (uint64_t)ms * 1000 + ticks / (VX_TICKS_PER_MS / 1000);
}

// Returns a seed for `vex:random` from the host's clock, which semihosting
// reports in seconds, and the board's microseconds; the board has no
// random source of its own.
uint64_t vx_board_random_seed(void) {
    uint64_t seed = (uint64_t)(uint32_t)vx_semihost(0x11, NULL); // SYS_TIME
    return seed << 32 ^ vx_board_micros();
}

void vx_board_wait(uint64_t until_us) {
    if (vx_board_micros() < until_us) __asm__ volatile("wfi");
}

void vx_board_exit(int code) {
    uint32_t args[2] = {0x20026, (uint32_t)code};   // ADP_Stopped_ApplicationExit
    vx_semihost(0x20, args);
    for (;;) __asm__ volatile("wfi");
}

// --- Pins ---

static void vx_bad_pin(int64_t pin) {
    fprintf(stderr, "error: pin %lld isn't on this board; it has pins 0 and 1, its LEDs\n", (long long)pin);
    exit(1);
}

void vx_board_gpio_output(int64_t pin) {
    if (pin < 0 || pin > 1) vx_bad_pin(pin);
}

void vx_board_gpio_write(int64_t pin, bool on) {
    if (pin < 0 || pin > 1) vx_bad_pin(pin);
    if (on) FPGAIO_LED |= 1u << pin;
    else FPGAIO_LED &= ~(1u << pin);
}

bool vx_board_gpio_read(int64_t pin) {
    if (pin < 0 || pin > 1) vx_bad_pin(pin);
    return FPGAIO_LED >> pin & 1;
}

// --- Interrupts ---

const uint32_t vx_board_irqs = 0xffffffff;

// The board's peripherals are acknowledged by the code that waits for them.
__attribute__((no_instrument_function)) bool vx_board_irq_ack(int irq) {
    (void)irq;
    return false;
}

// --- Startup ---

void vx_systick(void) { vx_ms++; }

void vx_fault(void) {
    static const char msg[] = "error: the program crashed (hard fault)\n";
    vx_board_write(2, msg, sizeof msg - 1);
    vx_board_exit(1);
}

void vx_reset(void) {
    for (uint32_t *s = __data_load, *d = __data_start; d < __data_end;) *d++ = *s++;
    for (uint32_t *d = __bss_start; d < __bss_end;) *d++ = 0;
    vx_mcu_stack_init();
    vx_board_init();
    exit(main(0, NULL));
}

__attribute__((section(".vectors"), used))
static void *const vx_vectors[16 + 32] = {
    __stack_top, vx_reset, vx_fault, vx_fault, vx_fault, vx_fault, vx_fault, 0,
    0, 0, 0, vx_fault, vx_fault, 0, vx_fault, vx_systick,
    [16 ... 16 + 31] = vx_irq,
};
