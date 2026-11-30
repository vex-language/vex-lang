#!/bin/sh
# Sets up simulated devices on Linux for the programs in tests/devices,
# and prints the environment variables that point them at each device as
# NAME=value lines, for $GITHUB_ENV. A device whose kernel module isn't
# available is left out, and its programs skip. Run it as root.
#
#   sudo tools/devsim.sh >> "$GITHUB_ENV"
set -u

# Loads module [1] with the rest as its parameters, installing the
# kernel's extra modules first if it is missing.
load() {
	modprobe "$@" 2>/dev/null && return 0
	if command -v apt-get >/dev/null && [ ! -e /tmp/devsim-extra ]; then
		touch /tmp/devsim-extra
		apt-get install -y -q "linux-modules-extra-$(uname -r)" >&2 || true
	fi
	modprobe "$@" 2>/dev/null
}

# A GPIO chip of 8 lines from gpio-sim, with line 0 named led and line 1
# named button. The simulator's pull files set what inputs read.
gpio() {
	load gpio-sim || { echo "gpio-sim isn't available; GPIO tests skip" >&2; return; }
	mountpoint -q /sys/kernel/config || mount -t configfs none /sys/kernel/config || return
	dev=/sys/kernel/config/gpio-sim/vex
	mkdir -p "$dev/bank0/line0" "$dev/bank0/line1" || return
	echo 8 >"$dev/bank0/num_lines"
	echo vex-sim >"$dev/bank0/label"
	echo led >"$dev/bank0/line0/name"
	echo button >"$dev/bank0/line1/name"
	echo 1 >"$dev/live" || return
	chip=$(cat "$dev/bank0/chip_name")
	sys=/sys/devices/platform/$(cat "$dev/dev_name")/$chip
	chmod 666 "/dev/$chip" "$sys"/sim_gpio*/pull
	echo "VEX_GPIO_SIM_CHIP=/dev/$chip"
	echo "VEX_GPIO_SIM_SYSFS=$sys"
	echo "gpio-sim: /dev/$chip" >&2
}

# An I2C bus from i2c-stub with a chip at 0x50 whose registers keep what
# is written to them.
i2c() {
	load i2c-dev && load i2c-stub chip_addr=0x50 || { echo "i2c-stub isn't available; I2C tests skip" >&2; return; }
	udevadm settle 2>/dev/null || sleep 1
	for d in /sys/class/i2c-dev/i2c-*; do
		if grep -q "SMBus stub" "$d/name" 2>/dev/null; then
			bus=/dev/$(basename "$d")
			chmod 666 "$bus"
			echo "VEX_I2C_STUB_BUS=$bus"
			echo "i2c-stub: $bus" >&2
			return
		fi
	done
	echo "i2c-stub loaded but its bus wasn't found; I2C tests skip" >&2
}

gpio
i2c
