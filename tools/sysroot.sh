#!/bin/sh
# Makes a sysroot for cross builds to Linux from Alpine's packages: musl's
# headers and static libraries, compiler-rt's builtins and OpenSSL's
# libcrypto and libssl, for `vex build --target linux-arm64 --sysroot <dir>`.
#
#   tools/sysroot.sh <linux-arm64|linux-armv7|linux-x64> <dir>
set -eu

[ $# -eq 2 ] || { echo "usage: $0 <linux-arm64|linux-armv7|linux-x64> <dir>" >&2; exit 2; }
case $1 in
linux-arm64) arch=aarch64 rt=aarch64 ;;
linux-armv7) arch=armv7 rt=armhf ;;
linux-x64) arch=x86_64 rt=x86_64 ;;
*) echo "error: unknown target $1" >&2; exit 2 ;;
esac
repo=https://dl-cdn.alpinelinux.org/alpine/v3.24/main/$arch
index=$(curl -fsSL "$repo/")
mkdir -p "$2"
for pkg in musl-dev compiler-rt openssl-dev openssl-libs-static; do
	file=$(echo "$index" | grep -o "\"$pkg-[0-9][^\"]*\.apk\"" | tr -d '"' | head -n1)
	[ -n "$file" ] || { echo "error: $pkg not found in $repo" >&2; exit 1; }
	echo "Unpacking $file"
	curl -fsSL -o "$2/$file" "$repo/$file"
	# Alpine's packages carry header fields some tars warn about, so the
	# files are checked below instead.
	tar -xzf "$2/$file" -C "$2" 2>/dev/null || true
	rm "$2/$file"
done
rm -f "$2"/.PKGINFO "$2"/.SIGN.* "$2"/.pre-* "$2"/.post-* "$2"/.trigger
for f in usr/lib/crt1.o usr/lib/libc.a usr/lib/libcrypto.a usr/lib/libssl.a usr/include/openssl/evp.h usr/include/openssl/ssl.h usr/lib/llvm*/lib/clang/*/lib/linux/libclang_rt.builtins-$rt.a; do
	[ -f "$2"/$f ] || { echo "error: unpacking left out $f" >&2; exit 1; }
done
