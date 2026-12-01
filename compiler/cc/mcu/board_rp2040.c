// The RP2040 of the Raspberry Pi Pico: its Cortex-M0+ runs at 125 MHz from
// the 12 MHz crystal, the microsecond timer keeps time and wakes the core,
// UART0 on GP0 (TX) and GP1 (RX) at 115200 baud is the console, GP25 is the
// Pico's LED, and ADC input 4 is the temperature sensor. Linked with
// rp2040.ld after boot2, the 256 bytes the boot ROM runs first.

#include "vexmcu.h"

int main(int argc, char **argv);
void vx_mcu_stack_init(void);

extern uint32_t __data_load[], __data_start[], __data_end[], __bss_start[], __bss_end[], __stack_top[];

#define VX_REG(addr) (*(volatile uint32_t *)(addr))
// Each peripheral register can also be written to set or clear bits.
#define VX_SET(addr) VX_REG((addr) + 0x2000)
#define VX_CLR(addr) VX_REG((addr) + 0x3000)

#define RESETS 0x4000c000
#define RESETS_RESET (RESETS + 0x0)
#define RESETS_DONE (RESETS + 0x8)
#define RESET_ADC (1u << 0)
#define RESET_IO_BANK0 (1u << 5)
#define RESET_PADS_BANK0 (1u << 8)
#define RESET_PLL_SYS (1u << 12)
#define RESET_PLL_USB (1u << 13)
#define RESET_TIMER (1u << 21)
#define RESET_UART0 (1u << 22)

#define CLOCKS 0x40008000
#define CLK_REF_CTRL (CLOCKS + 0x30)
#define CLK_REF_SELECTED (CLOCKS + 0x38)
#define CLK_SYS_CTRL (CLOCKS + 0x3c)
#define CLK_SYS_SELECTED (CLOCKS + 0x44)
#define CLK_PERI_CTRL (CLOCKS + 0x48)
#define CLK_ADC_CTRL (CLOCKS + 0x60)
#define CLK_SYS_RESUS_CTRL (CLOCKS + 0x78)
#define CLK_ENABLE (1u << 11)

#define XOSC 0x40024000
#define XOSC_CTRL (XOSC + 0x00)
#define XOSC_STATUS (XOSC + 0x04)
#define XOSC_STARTUP (XOSC + 0x0c)

#define PLL_SYS 0x40028000
#define PLL_USB 0x4002c000
#define PLL_CS 0x0
#define PLL_PWR 0x4
#define PLL_FBDIV 0x8
#define PLL_PRIM 0xc

#define WATCHDOG_TICK 0x4005802c

#define TIMER 0x40054000
#define TIMER_ALARM0 (TIMER + 0x10)
#define TIMER_RAWH (TIMER + 0x24)
#define TIMER_RAWL (TIMER + 0x28)
#define TIMER_INTR (TIMER + 0x34)
#define TIMER_INTE (TIMER + 0x38)

#define IO_BANK0 0x40014000
#define GPIO_CTRL(n) (IO_BANK0 + 8 * (n) + 4)
#define FUNC_UART 2
#define FUNC_SIO 5

#define SIO 0xd0000000
#define SIO_GPIO_IN (SIO + 0x04)
#define SIO_GPIO_OUT (SIO + 0x10)
#define SIO_GPIO_OUT_SET (SIO + 0x14)
#define SIO_GPIO_OUT_CLR (SIO + 0x18)
#define SIO_GPIO_OE_SET (SIO + 0x24)

#define UART0 0x40034000
#define UART_DR (UART0 + 0x00)
#define UART_FR (UART0 + 0x18)
#define UART_IBRD (UART0 + 0x24)
#define UART_FBRD (UART0 + 0x28)
#define UART_LCR_H (UART0 + 0x2c)
#define UART_CR (UART0 + 0x30)
#define UART_FR_TXFF (1u << 5)
#define UART_FR_BUSY (1u << 3)

#define ADC 0x4004c000
#define ADC_CS (ADC + 0x00)
#define ADC_RESULT (ADC + 0x04)
#define ADC_EN (1u << 0)
#define ADC_TS_EN (1u << 1)
#define ADC_START_ONCE (1u << 2)
#define ADC_READY (1u << 8)

#define ROSC_RANDOMBIT 0x4006001c

#define NVIC_ISER 0xe000e100

static void vx_unreset(uint32_t bits) {
    VX_CLR(RESETS_RESET) = bits;
    while ((VX_REG(RESETS_DONE) & bits) != bits) {}
}

// Starts the PLL at [pll], fed by the 12 MHz crystal: its VCO runs at 12
// MHz * [fbdiv], divided by [div1] and [div2].
static void vx_pll_init(uint32_t pll, uint32_t reset, uint32_t fbdiv, uint32_t div1, uint32_t div2) {
    VX_SET(RESETS_RESET) = reset;
    vx_unreset(reset);
    VX_REG(pll + PLL_CS) = 1;
    VX_REG(pll + PLL_FBDIV) = fbdiv;
    VX_CLR(pll + PLL_PWR) = (1u << 0) | (1u << 5); // powers up the PLL and its VCO
    while (!(VX_REG(pll + PLL_CS) & (1u << 31))) {}
    VX_REG(pll + PLL_PRIM) = (div1 << 16) | (div2 << 12);
    VX_CLR(pll + PLL_PWR) = 1u << 3;               // and its post dividers
}

// Runs the system clock at 125 MHz from PLL_SYS (1500 MHz / 6 / 2) and the
// ADC at 48 MHz from PLL_USB (1200 MHz / 5 / 5), as the Pico's SDK does.
static void vx_clocks_init(void) {
    VX_REG(CLK_SYS_RESUS_CTRL) = 0;
    VX_REG(XOSC_CTRL) = 0xaa0;              // 1 to 15 MHz
    VX_REG(XOSC_STARTUP) = 47;              // about 1 ms
    VX_SET(XOSC_CTRL) = 0xfabu << 12;       // enabled
    while (!(VX_REG(XOSC_STATUS) & (1u << 31))) {}
    VX_REG(CLK_REF_CTRL) = 2;               // the crystal
    while (!(VX_REG(CLK_REF_SELECTED) & (1u << 2))) {}
    VX_REG(CLK_SYS_CTRL) = 0;               // clk_ref while the PLL starts
    while (!(VX_REG(CLK_SYS_SELECTED) & 1u)) {}
    vx_pll_init(PLL_SYS, RESET_PLL_SYS, 125, 6, 2);
    vx_pll_init(PLL_USB, RESET_PLL_USB, 100, 5, 5);
    VX_REG(CLK_SYS_CTRL) = 1;                // the PLL, through the aux mux
    while (!(VX_REG(CLK_SYS_SELECTED) & (1u << 1))) {}
    VX_REG(CLK_PERI_CTRL) = CLK_ENABLE;      // clk_sys
    VX_REG(CLK_ADC_CTRL) = CLK_ENABLE;      // PLL_USB
    VX_REG(WATCHDOG_TICK) = (1u << 9) | 12;  // a microsecond tick for the timer
}

void vx_board_init(void) {
    vx_clocks_init();
    vx_unreset(RESET_IO_BANK0 | RESET_PADS_BANK0 | RESET_UART0 | RESET_TIMER | RESET_ADC);
    VX_REG(GPIO_CTRL(0)) = FUNC_UART;
    VX_REG(GPIO_CTRL(1)) = FUNC_UART;
    // 125 MHz / (16 * 115200) = 67 + 52/64.
    VX_REG(UART_IBRD) = 67;
    VX_REG(UART_FBRD) = 52;
    VX_REG(UART_LCR_H) = (3u << 5) | (1u << 4); // 8 bits, FIFOs on
    VX_REG(UART_CR) = (1u << 0) | (1u << 8) | (1u << 9);
    VX_REG(TIMER_INTE) = 1;
    VX_REG(NVIC_ISER) = 1;                       // TIMER_IRQ_0
}

// Both streams go to the UART, with a carriage return before each new
// line, as serial terminals expect.
void vx_board_write(int fd, const char *p, size_t n) {
    (void)fd;
    for (size_t i = 0; i < n; i++) {
        if (p[i] == '\n') {
            while (VX_REG(UART_FR) & UART_FR_TXFF) {}
            VX_REG(UART_DR) = '\r';
        }
        while (VX_REG(UART_FR) & UART_FR_TXFF) {}
        VX_REG(UART_DR) = (uint8_t)p[i];
    }
}

uint64_t vx_board_micros(void) {
    uint32_t hi, lo;
    do {
        hi = VX_REG(TIMER_RAWH);
        lo = VX_REG(TIMER_RAWL);
    } while (hi != VX_REG(TIMER_RAWH));
    return (uint64_t)hi << 32 | lo;
}

void vx_timer_irq(void) { VX_REG(TIMER_INTR) = 1; }

// --- Interrupts ---

// Every interrupt but TIMER_IRQ_0, whose alarm 0 wakes the event loop.
const uint32_t vx_board_irqs = 0x03fffffe;

#define IO_IRQ_BANK0 13
#define IO_INTR(i) (IO_BANK0 + 0xf0 + 4 * (i))
#define IO_PROC0_INTS(i) (IO_BANK0 + 0x120 + 4 * (i))
#define IO_EDGES 0xccccccccu

// The pins' edges that interrupts recorded and code hasn't taken yet, laid
// out as the INTR registers: four bits a pin, edge low then edge high in
// the upper two.
static volatile uint32_t vx_gpio_edges[4];

// Clears the alarms' flags, and records and clears the pins' edges, so
// neither stays masked. A level interrupt of a pin can only be cleared by
// changing the pin, so it masks IO_IRQ_BANK0.
__attribute__((no_instrument_function)) bool vx_board_irq_ack(int irq) {
    if (irq >= 1 && irq <= 3) {
        VX_REG(TIMER_INTR) = 1u << irq;
        return true;
    }
    if (irq != IO_IRQ_BANK0) return false;
    bool levels = false;
    for (int i = 0; i < 4; i++) {
        uint32_t status = VX_REG(IO_PROC0_INTS(i));
        vx_gpio_edges[i] |= status & IO_EDGES;
        VX_REG(IO_INTR(i)) = status & IO_EDGES;
        levels |= (status & ~IO_EDGES) != 0;
    }
    return !levels;
}

void vx_board_wait(uint64_t until_us) {
    uint64_t now = vx_board_micros();
    if (until_us <= now + 2) return;
    // The alarm compares the low 32 bits, so a longer wait wakes early.
    VX_REG(TIMER_ALARM0) = (uint32_t)(until_us - now > 0x7fffffff ? now + 0x7fffffff : until_us);
    __asm__ volatile("wfi");
}

// There is nothing to return to: the core sleeps once the UART is done.
void vx_board_exit(int code) {
    (void)code;
    while (VX_REG(UART_FR) & UART_FR_BUSY) {}
    __asm__ volatile("cpsid i");
    for (;;) __asm__ volatile("wfi");
}

// --- Pins ---

static void vx_check_pin(int64_t pin) {
    if (pin < 0 || pin > 29) {
        fprintf(stderr, "error: the RP2040 has pins 0 to 29, not %lld\n", (long long)pin);
        exit(1);
    }
}

void vx_board_gpio_output(int64_t pin) {
    vx_check_pin(pin);
    VX_REG(SIO_GPIO_OUT_CLR) = 1u << pin;
    VX_REG(SIO_GPIO_OE_SET) = 1u << pin;
    VX_REG(GPIO_CTRL(pin)) = FUNC_SIO;
}

void vx_board_gpio_write(int64_t pin, bool on) {
    vx_check_pin(pin);
    if (on) VX_REG(SIO_GPIO_OUT_SET) = 1u << pin;
    else VX_REG(SIO_GPIO_OUT_CLR) = 1u << pin;
}

// Reads back what an output pin drives.
bool vx_board_gpio_read(int64_t pin) {
    vx_check_pin(pin);
    return VX_REG(SIO_GPIO_OUT) >> pin & 1;
}

// Returns the edges of [pin] that interrupts recorded since the last call,
// 1 for falling and 2 for rising, and forgets them.
int64_t vx_board_gpio_edges(int64_t pin) {
    vx_check_pin(pin);
    int i = (int)pin / 8, shift = (int)pin % 8 * 4 + 2;
    __asm__ volatile("cpsid i" : : : "memory");
    uint32_t edges = vx_gpio_edges[i] >> shift & 3;
    vx_gpio_edges[i] &= ~(3u << shift);
    __asm__ volatile("cpsie i" : : : "memory");
    return edges;
}

// --- Temperature ---

// Returns the chip's temperature in degrees Celsius, from the sensor on
// ADC input 4: 0.706 V at 27 degrees, falling 1.721 mV a degree, with the
// 3.3 V supply as the reference.
double vx_board_temperature(void) {
    VX_REG(ADC_CS) = ADC_EN | ADC_TS_EN | (4u << 12);
    while (!(VX_REG(ADC_CS) & ADC_READY)) {}
    VX_SET(ADC_CS) = ADC_START_ONCE;
    while (!(VX_REG(ADC_CS) & ADC_READY)) {}
    double volts = (VX_REG(ADC_RESULT) & 0xfff) * 3.3 / 4096;
    return 27 - (volts - 0.706) / 0.001721;
}

// --- Random seed ---

// Returns 64 bits for `vex:random`'s seed, from the ring oscillator's
// random bit mixed with the timer. The oscillator runs apart from the
// system clock, so its bit is noisy, though not uniform; the generator
// mixes the seed before use.
uint64_t vx_board_random_seed(void) {
    uint64_t seed = vx_board_micros();
    for (int i = 0; i < 128; i++) {
        seed = (seed << 1 | seed >> 63) ^ (VX_REG(ROSC_RANDOMBIT) & 1);
        for (volatile int d = 0; d < 4; d++) {}
    }
    return seed;
}

// --- Startup ---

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

static void vx_ignore(void) {}

__attribute__((section(".vectors"), used))
static void *const vx_vectors[16 + 26] = {
    __stack_top, vx_reset, vx_fault, vx_fault, 0, 0, 0, 0,
    0, 0, 0, vx_ignore, 0, 0, vx_ignore, vx_ignore,
    vx_timer_irq,
    [17 ... 16 + 25] = vx_irq,
};
