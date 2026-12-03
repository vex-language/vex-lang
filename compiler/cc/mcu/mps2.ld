/* The MPS2 AN385 under QEMU, limited to the RP2040's 264 KB of RAM so a
   program that fits here fits there. */
MEMORY
{
    FLASH (rx) : ORIGIN = 0x00000000, LENGTH = 2M
    RAM (rwx) : ORIGIN = 0x20000000, LENGTH = 264K
}

INCLUDE vexmcu.ld
