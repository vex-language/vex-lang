/* The sections of a microcontroller program, for a board's MEMORY with
   FLASH and RAM. The main stack sits above the static data, so a heap
   too large for the RAM fails to link. */
ENTRY(vx_reset)

__stack_size = DEFINED(__stack_size) ? __stack_size : 8K;

SECTIONS
{
    .text : {
        KEEP(*(.boot2))
        . = ALIGN(256);
        KEEP(*(.vectors))
        *(.text*)
        *(.rodata*)
        . = ALIGN(4);
    } > FLASH
    .ARM.exidx : { *(.ARM.exidx*) } > FLASH
    .data : {
        __data_start = .;
        *(.data*)
        . = ALIGN(4);
        __data_end = .;
    } > RAM AT > FLASH
    __data_load = LOADADDR(.data);
    .bss (NOLOAD) : {
        __bss_start = .;
        *(.bss*)
        *(COMMON)
        . = ALIGN(4);
        __bss_end = .;
    } > RAM
    .stack (NOLOAD) : {
        . = ALIGN(8);
        __stack_limit = .;
        . += __stack_size;
        __stack_top = .;
    } > RAM
}
