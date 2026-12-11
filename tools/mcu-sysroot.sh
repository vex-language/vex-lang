#!/bin/sh
# Makes the sysroot of microcontroller builds (`vex build --target rp2040`):
# compiler-rt's builtins for ARMv6-M, built from LLVM's sources with the
# clang on PATH (or $CC), since few clang installations ship them. They
# give the Cortex-M0+ the integer division and floating point it lacks.
#
#   tools/mcu-sysroot.sh <dir>
#
# Then build with `--sysroot <dir>` or VEX_SYSROOT_ARMV6M=<dir>.
set -eu

[ $# -eq 1 ] || { echo "usage: $0 <dir>" >&2; exit 2; }
version=19.1.7
cc=${CC:-clang}
ar=${AR:-}
if [ -z "$ar" ]; then
	for c in llvm-ar "$($cc -print-prog-name=llvm-ar)" /opt/homebrew/opt/llvm/bin/llvm-ar /usr/local/opt/llvm/bin/llvm-ar; do
		if command -v "$c" >/dev/null 2>&1; then ar=$c; break; fi
	done
fi
[ -n "$ar" ] || { echo "error: llvm-ar not found; install LLVM or set AR" >&2; exit 1; }

mkdir -p "$1/lib"
out=$(cd "$1" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
echo "Downloading compiler-rt $version"
curl -fsSL --retry 5 --retry-all-errors --retry-delay 10 "https://github.com/llvm/llvm-project/releases/download/llvmorg-$version/compiler-rt-$version.src.tar.xz" | tar -xJf - -C "$work"
src="$work/compiler-rt-$version.src/lib/builtins"
cp "$work/compiler-rt-$version.src/LICENSE.TXT" "$out/lib/LICENSE-compiler-rt.txt"

# The sources CMake picks for armv6m: the generic C ones, less those an
# assembly file replaces, and the EABI helpers.
generic=$(sed -n '/^set(GENERIC_SOURCES$/,/^)/p' "$src/CMakeLists.txt" | grep '\.c$' | tr -d ' ')
eabi=$(sed -n '/^set(arm_EABI_SOURCES$/,/^)/p' "$src/CMakeLists.txt" | grep -E '\.(c|S)$' | tr -d ' ')
asm="arm/divsi3.S arm/udivsi3.S arm/comparesf2.S arm/addsf3.S"
files="$asm $eabi"
for f in $generic; do
	case " $asm " in *" arm/${f%.c}.S "*) continue ;; esac
	files="$files $f"
done

flags="--target=thumbv6m-none-eabi -mcpu=cortex-m0plus -mfloat-abi=soft -Os -ffreestanding -fno-builtin -ffunction-sections -fdata-sections -w"
n=0
for f in $files; do
	o="$work/obj/$(echo "$f" | tr / _).o"
	mkdir -p "$work/obj"
	# Sources for wider types or other systems don't build here and
	# aren't needed.
	if $cc $flags -I"$src" -c "$src/$f" -o "$o" 2>/dev/null; then n=$((n + 1)); fi
done
rm -f "$out/lib/libclang_rt.builtins-armv6m.a"
"$ar" rcs "$out/lib/libclang_rt.builtins-armv6m.a" "$work"/obj/*.o
echo "Built $out/lib/libclang_rt.builtins-armv6m.a from $n files"
