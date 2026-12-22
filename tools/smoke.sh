#!/bin/sh
# Smoke-tests a Vex SDK the way a new user meets it: installs it into an
# empty VEX_HOME with empty caches, then creates, tests, builds and runs
# projects with it. Prints "ok <step>" or "FAIL <step>" with the reason and
# the output of each step, and exits 1 if any step failed.
#
#   tools/smoke.sh <sdk-archive | sdk-folder>
#
# The archive is a .tar.xz or .zip built by tools/sdk/build.sh; the folder
# is an unpacked vex-sdk (or its parent). Nothing outside a scratch folder is
# read or written: HOME, VEX_HOME, VEX_CACHE and the XDG and temp folders
# (on Windows also the profile and AppData folders) all point into it, and
# it is removed on exit. On Windows it runs in Git Bash.
set -u

[ $# -eq 1 ] || { echo "usage: $0 <sdk-archive | sdk-folder>" >&2; exit 2; }
[ -e "$1" ] || { echo "smoke: $1 doesn't exist" >&2; exit 2; }
src=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")

root=$(mktemp -d "${TMPDIR:-/tmp}/vex-smoke.XXXXXX") || exit 2
trap 'rm -rf "$root"' EXIT
trap 'exit 130' INT TERM

# The Android SDK is found from the real home, before HOME moves.
if [ -z "${ANDROID_HOME:-}${ANDROID_SDK_ROOT:-}${ANDROID_NDK_HOME:-}${ANDROID_NDK_ROOT:-}" ]; then
	for d in "$HOME/Library/Android/sdk" "$HOME/Android/Sdk"; do
		[ -d "$d" ] && export ANDROID_HOME="$d" && break
	done
fi

home=$root/home
mkdir -p "$home/.cache" "$home/.config" "$home/.local/share" "$root/tmp" "$root/work"
export HOME="$home"
export VEX_HOME="$home/sdk"
export VEX_CACHE="$home/vex-cache"
export XDG_CACHE_HOME="$home/.cache"
export XDG_CONFIG_HOME="$home/.config"
export XDG_DATA_HOME="$home/.local/share"
export TMPDIR="$root/tmp"
unset CC VEX_CFLAGS VEX_FLAGS

system=/usr/bin:/bin:/usr/sbin:/sbin
case $(uname -s) in
MINGW* | MSYS* | CYGWIN*)
	exe=.exe
	system=/usr/bin:/bin:/c/Windows/System32:/c/Windows
	# Native programs look here rather than at HOME and TMPDIR.
	mkdir -p "$home/AppData/Roaming" "$home/AppData/Local"
	USERPROFILE=$(cygpath -w "$home")
	APPDATA=$(cygpath -w "$home/AppData/Roaming")
	LOCALAPPDATA=$(cygpath -w "$home/AppData/Local")
	TMP=$(cygpath -w "$root/tmp")
	TEMP=$TMP
	export USERPROFILE APPDATA LOCALAPPDATA TMP TEMP
	;;
*) exe= ;;
esac

sdk=$VEX_HOME/vex-sdk
# The same PATH a fresh shell has after install.sh, plus the system folders.
PATH=$sdk/bin:$system
export PATH

failed=0
total=0

# Runs the function [$2...] as step [$1] and prints its verdict. A step
# explains a failure on stderr; its output is shown only when it fails.
step() {
	name=$1
	shift
	total=$((total + 1))
	out=$("$@" 2>&1)
	rc=$?
	if [ "$rc" -eq 0 ]; then
		echo "ok $name"
		return
	fi
	failed=$((failed + 1))
	echo "FAIL $name"
	if [ -n "$out" ]; then
		printf '%s\n' "$out" | sed 's/^/    /'
	else
		echo "    (the step failed with exit code $rc and printed no reason)"
	fi
}

die() {
	echo "smoke: $*" >&2
	exit 1
}

# Fails unless the file [$1] holds the text [$2].
has() {
	grep -qF -- "$2" "$1" || die "expected '$2' in the output:" "$(cat "$1")"
}

# Fails if the file [$1] looks like a crash.
no_crash() {
	if grep -qE 'panic:|goroutine [0-9]+ \[|SIGSEGV|Segmentation fault|runtime error' "$1"; then
		die "crashed:" "$(cat "$1")"
	fi
}

install_sdk() {
	unpack=$root/unpack
	mkdir -p "$unpack" "$VEX_HOME"
	if [ -d "$src" ]; then
		if [ -x "$src/bin/vex$exe" ]; then
			mkdir "$unpack/vex-sdk"
			cp -R "$src/." "$unpack/vex-sdk/" || die "can't copy $src"
		elif [ -x "$src/vex-sdk/bin/vex$exe" ]; then
			cp -R "$src/vex-sdk" "$unpack/" || die "can't copy $src/vex-sdk"
		else
			die "$src holds no bin/vex$exe or vex-sdk/bin/vex$exe"
		fi
	else
		case $src in
		*.zip) unzip -q "$src" -d "$unpack" || die "can't unpack $src" ;;
		*.tar.xz) tar -xJf "$src" -C "$unpack" || die "can't unpack $src" ;;
		*) die "$src is neither a .tar.xz, a .zip nor a folder" ;;
		esac
	fi
	[ -x "$unpack/vex-sdk/bin/vex$exe" ] || die "the archive doesn't hold vex-sdk/bin/vex$exe"
	mv "$unpack/vex-sdk" "$sdk" || die "can't move the SDK into $VEX_HOME"
	vex version >/dev/null 2>&1 || die "vex doesn't run: $(vex version 2>&1)"
}

check_version() {
	vex version >"$root/out" 2>&1 || die "vex version exited with $?: $(cat "$root/out")"
	[ -s "$root/out" ] || die "vex version printed nothing"
	want=$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' "$sdk/version" | head -n 1)
	[ -n "$want" ] || die "can't read the version from $sdk/version"
	has "$root/out" "$want"
}

new_hello() {
	cd "$root/work" || exit 1
	vex new hello >"$root/out" 2>&1 || die "vex new hello failed: $(cat "$root/out")"
	[ -f hello/main.vx ] || die "vex new hello didn't create hello/main.vx"
}

run_hello() {
	cd "$root/work/hello" || exit 1
	vex run >"$root/out" 2>&1 || die "vex run failed: $(cat "$root/out")"
	has "$root/out" "Hello, world!"
}

test_hello() {
	cd "$root/work/hello" || exit 1
	vex test >"$root/out" 2>&1 || die "vex test failed: $(cat "$root/out")"
	has "$root/out" "1 passed, 0 failed"
}

build_hello() {
	cd "$root/work/hello" || exit 1
	vex build >"$root/out" 2>&1 || die "vex build failed: $(cat "$root/out")"
	[ -x "hello$exe" ] || die "vex build wrote no hello$exe"
	"./hello$exe" >"$root/out" 2>&1 || die "the built binary exited with $?: $(cat "$root/out")"
	has "$root/out" "Hello, world!"
}

# Prints why a phone target can't be built here, or nothing when it can.
ios_sim_missing() {
	[ "$(uname -s)" = Darwin ] || { echo "not macOS"; return; }
	xcrun --sdk iphonesimulator --show-sdk-path >/dev/null 2>&1 || echo "no iOS simulator SDK (xcrun --sdk iphonesimulator)"
}

android_missing() {
	for ndk in "${ANDROID_NDK_HOME:-}" "${ANDROID_NDK_ROOT:-}" "${ANDROID_HOME:-}/ndk/"* "${ANDROID_SDK_ROOT:-}/ndk/"*; do
		[ -n "$ndk" ] && [ -d "$ndk/toolchains/llvm" ] && return
	done
	echo "no Android NDK found"
}

build_ios_sim() {
	cd "$root/work/hello" || exit 1
	t=ios-sim-arm64
	[ "$(uname -m)" = arm64 ] || t=ios-sim-x64
	vex build --archive --target $t -o hello-ios-sim.a >"$root/out" 2>&1 || die "vex build --archive --target $t failed: $(cat "$root/out")"
	[ -f hello-ios-sim.a ] || die "vex build --archive --target $t wrote no hello-ios-sim.a"
	lipo -info hello-ios-sim.a >"$root/out" 2>&1 || die "hello-ios-sim.a isn't a library: $(cat "$root/out")"
}

build_android() {
	cd "$root/work/hello" || exit 1
	vex build --target android-arm64 -o hello-android >"$root/out" 2>&1 || die "vex build --target android-arm64 failed: $(cat "$root/out")"
	[ -f hello-android ] || die "vex build --target android-arm64 wrote no hello-android"
	file hello-android | grep -q "ELF 64-bit.*aarch64\|ARM aarch64" || die "hello-android isn't an arm64 ELF: $(file hello-android)"
}

new_lib() {
	cd "$root/work" || exit 1
	vex new --lib mylib >"$root/out" 2>&1 || die "vex new --lib failed: $(cat "$root/out")"
	[ -f mylib/mylib.vx ] || die "vex new --lib didn't create mylib/mylib.vx"
}

test_lib() {
	cd "$root/work/mylib" || exit 1
	vex test >"$root/out" 2>&1 || die "vex test failed: $(cat "$root/out")"
	has "$root/out" "1 passed, 0 failed"
}

check_lib() {
	cd "$root/work/mylib" || exit 1
	vex check >"$root/out" 2>&1 || die "vex check failed: $(cat "$root/out")"
}

new_app_without_ui() {
	cd "$root/work" || exit 1
	if vex new --app myapp >"$root/out" 2>&1; then
		die "vex new --app succeeded without the UI extension: $(cat "$root/out")"
	fi
	no_crash "$root/out"
	[ -s "$root/out" ] || die "vex new --app failed without saying why"
	has "$root/out" "Vex UI"
	[ ! -e myapp ] || die "vex new --app left a myapp folder behind"
}

clean_hello() {
	cd "$root/work/hello" || exit 1
	vex clean >"$root/out" 2>&1 || die "vex clean failed: $(cat "$root/out")"
	no_crash "$root/out"
}

doctor() {
	cd "$root/work" || exit 1
	vex doctor >"$root/out" 2>&1 || die "vex doctor exited with $?: $(cat "$root/out")"
	no_crash "$root/out"
}

fmt_check() {
	cd "$root/work" || exit 1
	vex fmt --check hello mylib >"$root/out" 2>&1 || die "vex fmt --check exited with $?: $(cat "$root/out")"
}

echo "== smoke: $src"
step "install" install_sdk
if [ "$failed" -ne 0 ]; then
	echo "smoke: install failed; skipping the other steps" >&2
	exit 1
fi
step "version" check_version
step "new hello" new_hello
step "run hello" run_hello
step "test hello" test_hello
step "build hello and run it" build_hello
why=$(ios_sim_missing)
if [ -z "$why" ]; then step "build hello as an ios-sim library" build_ios_sim; else echo "skip build hello as an ios-sim library: $why"; fi
why=$(android_missing)
if [ -z "$why" ]; then step "build hello for android-arm64" build_android; else echo "skip build hello for android-arm64: $why"; fi
step "new --lib mylib" new_lib
step "test mylib" test_lib
step "check mylib" check_lib
step "new --app without the UI extension" new_app_without_ui
step "clean" clean_hello
step "doctor" doctor
step "fmt --check" fmt_check

if [ "$failed" -ne 0 ]; then
	echo "smoke: $failed of $total steps failed" >&2
	exit 1
fi
echo "smoke: all $total steps passed"
