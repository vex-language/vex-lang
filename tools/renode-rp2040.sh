#!/bin/sh
# Runs a program built with `vex build --target rp2040` on an emulated
# Raspberry Pi Pico for a few seconds of virtual time and prints what it
# writes to UART0. It needs Renode (https://renode.io) and the RP2040
# models of github.com/matgla/Renode_RP2040 (MIT), which it clones into
# <models dir> when missing. The models' PIO is left out: it needs a native
# library that isn't built for every system, and Vex doesn't use it.
#
# Each <time>:<pin>=<0|1> after the seconds drives an input pin to a level
# at that many seconds of virtual time, in order, such as 1.5:15=0 to press
# a button between GP15 and ground.
#
#   RENODE=/path/to/renode tools/renode-rp2040.sh <program.elf> <models dir> [seconds [time:pin=level ...]]
set -eu

[ $# -ge 2 ] || { echo "usage: $0 <program.elf> <models dir> [seconds [time:pin=level ...]]" >&2; exit 2; }
renode=${RENODE:-renode}
commit=2c8c124d51e78472f3b45ad2e363cec0c1859818
elf=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
models=$2
seconds=${3:-3}
shift 2
[ $# -gt 0 ] && shift

if [ ! -d "$models/.git" ]; then
	git clone -q https://github.com/matgla/Renode_RP2040.git "$models"
	git -C "$models" checkout -q "$commit"
fi
models=$(cd "$models" && pwd)
awk '/^piocpu[01]:/ { skip = 1 } skip && /^$/ { skip = 0; next } !skip' "$models/cores/rp2040.repl" > "$models/cores/rp2040_nopio.repl"
grep -v -e 'pio/rp2040_pio.cs' -e 'PioSimPathExtension' -e 'piosim_path' "$models/cores/initialize_peripherals_source.resc" > "$models/cores/init_nopio.resc"
sed 's#../cores/rp2040.repl#../cores/rp2040_nopio.repl#' "$models/boards/raspberry_pico.repl" > "$models/boards/pico_nopio.repl"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cat > "$work/run.resc" <<RESC
path add @$models
\$machine_name="pico"
\$platform_file=@$models/boards/pico_nopio.repl
include @$models/cores/init_nopio.resc
machine LoadPlatformDescription \$platform_file
sysbus LoadELF @$models/bootroms/rp2040/b2.elf
sysbus LoadELF @$elf
sysbus.cpu0 VectorTableOffset 0x00000000
sysbus.cpu1 VectorTableOffset 0x00000000
uart0 CreateFileBackend @$work/uart.txt true
RESC
# Runs up to each change of a pin, makes it, then runs to the end.
printf '%s\n' "$@" | awk -F'[:=]' -v end="$seconds" '
	NF == 3 {
		if ($1 > now) printf "emulation RunFor \"%.6f\"\n", $1 - now
		if ($1 > now) now = $1
		printf "sysbus.gpio OnGPIO %d %s\n", $2, ($3 == "1" ? "true" : "false")
	}
	END {
		if (end > now) printf "emulation RunFor \"%.6f\"\n", end - now
		print "quit"
	}' >> "$work/run.resc"
if ! "$renode" --disable-gui --console --plain -e "include @$work/run.resc" > "$work/renode.log" 2>&1; then
	cat "$work/renode.log" >&2
	exit 1
fi
if grep -q '\[ERROR\]' "$work/renode.log"; then
	grep '\[ERROR\]' "$work/renode.log" >&2
	exit 1
fi
tr -d '\r' < "$work/uart.txt"
