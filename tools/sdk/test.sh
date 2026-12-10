#!/bin/sh
# Unpacks an SDK archive into a folder with spaces and checks that it
# builds programs on its own: vex doctor, hello world, a vex:crypto
# program, vex test and cross builds for its bundled sysroots, with
# nothing but the SDK and the system's own folders on PATH.
#
#   tools/sdk/test.sh <archive> <workdir>
set -eu

[ $# -eq 2 ] || { echo "usage: $0 <archive> <workdir>" >&2; exit 2; }
here=$(cd "$(dirname "$0")" && pwd)
archive=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
mkdir -p "$2"
dir=$(cd "$2" && pwd)/"Vex SDK test"
rm -rf "$dir"
mkdir -p "$dir"
case $archive in
*.zip) unzip -q "$archive" -d "$dir" ;;
*) tar -xJf "$archive" -C "$dir" ;;
esac
sdk=$dir/vex-sdk
cp -R "$here/smoke" "$dir/smoke"
cd "$dir/smoke"

case $(uname -s) in
MINGW* | MSYS* | CYGWIN*)
	exe=.exe
	clean=/c/Windows/System32:/c/Windows
	;;
*)
	exe=
	clean=/usr/bin:/bin
	;;
esac

# Runs vex with a clean PATH and no $CC.
vex() {
	env -u CC -u VEX_CFLAGS PATH="$sdk/bin:$clean" "$sdk/bin/vex$exe" "$@"
}

# Fails unless [got] equals [want].
same() {
	if [ "$1" != "$2" ]; then
		printf 'error: %s\ngot:\n%s\nwant:\n%s\n' "$3" "$1" "$2" >&2
		exit 1
	fi
}

echo "== $sdk"
cat "$sdk/version"
vex version
status=0
vex doctor -v >doctor.txt || status=$?
cat doctor.txt
[ "$status" = 0 ] || { echo "error: vex doctor failed" >&2; exit 1; }
if [ -d "$sdk/toolchain/bin" ] && ! grep -q "bundled with the Vex SDK" doctor.txt; then
	echo "error: vex didn't choose the SDK's toolchain" >&2
	exit 1
fi

same "$(vex run hello.vx | tr -d '\r')" "Hello, world!" "hello world"

vex build crypto.vx -o crypto
want='ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad
cf4ab791c62b8d2b2109c90275287816
16'
same "$(env PATH="$clean" ./crypto$exe | tr -d '\r')" "$want" "vex:crypto"
if [ "$(uname -s)" = Linux ] && ldd ./crypto >/dev/null 2>&1; then
	echo "error: the SDK built a dynamic executable" >&2
	exit 1
fi

vex test project | tr -d '\r' | tee test.txt
grep -q "1 test: 1 passed, 0 failed" test.txt

# Cross builds with the sysroots the SDK bundles for other processors,
# and for Android, OpenSSL for each target, built against when an NDK is
# installed.
ndk=${ANDROID_NDK_HOME:-${ANDROID_NDK_LATEST_HOME:-${ANDROID_NDK_ROOT:-}}}
[ -n "$ndk" ] && export ANDROID_NDK_HOME="$ndk"
for target in android-arm64 android-armv7 android-x64; do
	for lib in libssl.a libcrypto.a; do
		[ -f "$sdk/toolchain/sysroots/$target/usr/lib/$lib" ] || { echo "error: the SDK has no $lib for $target" >&2; exit 1; }
	done
done
for sysroot in "$sdk"/toolchain/sysroots/*/; do
	[ -d "$sysroot" ] || continue
	target=$(basename "$sysroot")
	flags=
	ext=
	progs="hello crypto"
	case $target in
	linux-x64) machine=3e00 ;;
	linux-arm64) machine=b700 ;;
	android-*)
		if [ -z "$ndk" ]; then
			echo "No Android NDK: skipping the $target build"
			continue
		fi
		flags=--shared ext=.so progs="crypto https"
		case $target in
		android-arm64) machine=b700 ;;
		android-armv7) machine=2800 ;;
		android-x64) machine=3e00 ;;
		esac
		;;
	*) echo "error: unknown sysroot $target" >&2; exit 1 ;;
	esac
	for prog in $progs; do
		vex build --target "$target" $flags "$prog.vx" -o "$prog-$target$ext"
		same "$(od -An -tx1 -j18 -N2 "$prog-$target$ext" | tr -d ' \n')" "$machine" "the processor of $prog built for $target"
	done
done

echo "SDK works: $(basename "$archive")"
