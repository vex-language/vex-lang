// The second stage boot of the RP2040, which boot2.c holds assembled.
// The boot ROM copies these 256 bytes from flash to SRAM, checks their
// CRC and runs them. They set the flash interface up for execute in place
// with the 03h read command, which every serial flash chip answers, then
// start the program from the vector table that follows them.
//
//   clang --target=thumbv6m-none-eabi -c boot2.S -o boot2.o
//   llvm-objcopy -O binary boot2.o boot2.bin

    .syntax unified
    .cpu cortex-m0plus
    .thumb
    .section .text
    .global _boot2
    .type _boot2, %function
    .thumb_func
_boot2:
    push {lr}
    ldr r3, =0x18000000      // XIP_SSI
    movs r1, #0
    str r1, [r3, #0x08]      // SSIENR: off while it is set up
    movs r1, #4
    str r1, [r3, #0x14]      // BAUDR: clk_sys / 4
    ldr r1, =0x001f0300      // CTRLR0: 32-bit frames, EEPROM read mode
    str r1, [r3, #0x00]
    ldr r1, =0x03000218      // SPI_CTRLR0: command 03h, 8-bit command, 24-bit address
    ldr r0, =0x180000f4
    str r1, [r0]
    movs r1, #0
    str r1, [r3, #0x04]      // CTRLR1: one frame a read
    movs r1, #1
    str r1, [r3, #0x08]      // SSIENR: on
    pop {r0}
    cmp r0, #0
    beq 1f
    bx r0                    // called by code that had already started
1:
    ldr r0, =0x10000100      // the vector table after these 256 bytes
    ldr r1, =0xe000ed08      // VTOR
    str r0, [r1]
    ldmia r0, {r0, r1}
    msr msp, r0
    bx r1
    .ltorg
