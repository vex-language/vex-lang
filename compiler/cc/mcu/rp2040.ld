/* The RP2040 of the Raspberry Pi Pico: 2 MB of flash, read in place, and
   264 KB of RAM. The boot ROM runs the 256 bytes of boot2 first. */
MEMORY
{
    FLASH (rx) : ORIGIN = 0x10000000, LENGTH = 2M
    RAM (rwx) : ORIGIN = 0x20000000, LENGTH = 264K
}

INCLUDE vexmcu.ld
