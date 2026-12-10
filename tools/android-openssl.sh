#!/bin/sh
# Builds OpenSSL's static libcrypto and libssl for an Android target with
# the NDK, trimmed to what vex:net and vex:crypto use, into <dir>/usr, for
# `vex build --target android-arm64 --sysroot <dir>` or the SDK's
# toolchain/sysroots/<target>.
#
#   tools/android-openssl.sh <android-arm64|android-armv7|android-x64> <dir>
#
# The NDK is found through $ANDROID_NDK_HOME, then $ANDROID_NDK_ROOT. The
# download is kept in $VEX_CACHE (default ~/.cache/vex).
set -eu

# The OpenSSL release the SDK pins, with its SHA-256.
eval "$(grep '^OPENSSL_[A-Z0-9]*=' "$(dirname "$0")/sdk/build.sh")"
# The lowest API level the NDK builds for (MinAndroidAPI), so the libraries
# link into programs built with any --min-os.
API=21

[ $# -eq 2 ] || { echo "usage: $0 <android-arm64|android-armv7|android-x64> <dir>" >&2; exit 2; }
case $1 in
android-arm64) config=android-arm64 ;;
android-armv7) config=android-arm ;;
android-x64) config=android-x86_64 ;;
*) echo "error: unknown target $1" >&2; exit 2 ;;
esac
ndk=${ANDROID_NDK_HOME:-${ANDROID_NDK_ROOT:-}}
[ -d "$ndk" ] || { echo "error: name the Android NDK with \$ANDROID_NDK_HOME" >&2; exit 1; }
bin=$(echo "$ndk"/toolchains/llvm/prebuilt/*/bin)
[ -x "$bin/clang" ] || { echo "error: no clang in $bin" >&2; exit 1; }

sha256() {
	if command -v sha256sum >/dev/null; then sha256sum "$1" | cut -d' ' -f1; else shasum -a 256 "$1" | cut -d' ' -f1; fi
}
cache=${VEX_CACHE:-$HOME/.cache/vex}
mkdir -p "$cache" "$2"
dest=$(cd "$2" && pwd)
tarball=$cache/openssl-$OPENSSL_VERSION.tar.gz
if [ ! -f "$tarball" ] || [ "$(sha256 "$tarball")" != "$OPENSSL_SHA256" ]; then
	curl -fL --retry 3 -o "$tarball.part" "https://github.com/openssl/openssl/releases/download/openssl-$OPENSSL_VERSION/openssl-$OPENSSL_VERSION.tar.gz"
	mv "$tarball.part" "$tarball"
fi
[ "$(sha256 "$tarball")" = "$OPENSSL_SHA256" ] || { echo "error: $tarball has the wrong SHA-256" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tar -xzf "$tarball" -C "$work"
jobs=$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)
(
	cd "$work/openssl-$OPENSSL_VERSION"
	export ANDROID_NDK_ROOT="$ndk" PATH="$bin:$PATH"
	# TLS 1.2 and 1.3 with ECDHE, AES-GCM and ChaCha20-Poly1305 over RSA
	# and ECDSA certificates, plus the digests, HKDF and P-256 of
	# vex:crypto. Everything else is left out to keep apps small.
	./Configure "$config" -D__ANDROID_API__=$API -Os -ffunction-sections -fdata-sections \
		-fno-unwind-tables -fno-asynchronous-unwind-tables \
		no-shared no-module no-dso no-engine no-async no-afalgeng no-tests no-docs \
		no-apps no-deprecated no-legacy no-comp no-dtls no-srp no-psk no-ssl3 \
		no-quic no-srtp no-ct no-ocsp no-cms no-ts no-ui-console no-gost no-dsa no-dh \
		no-aria no-bf no-camellia no-cast no-des no-idea no-md4 no-mdc2 no-ocb \
		no-rc2 no-rc4 no-rc5 no-rmd160 no-seed no-siphash no-sm2 no-sm3 no-sm4 \
		no-whirlpool no-scrypt no-multiblock no-ml-dsa no-slh-dsa no-argon2 no-blake2 \
		no-siv no-ec2m no-rfc3779 no-http no-ssl-trace no-filenames no-uplink no-dgram \
		no-thread-pool no-default-thread-pool no-integrity-only-ciphers no-tls-deprecated-ec \
		--prefix="$dest/usr" --libdir=lib --openssldir=/system/etc/security >/dev/null
	make -j"$jobs" build_libs >/dev/null
	make install_dev >/dev/null
)
rm -rf "$dest/usr/lib/pkgconfig" "$dest/usr/lib/cmake"
cp "$work/openssl-$OPENSSL_VERSION/LICENSE.txt" "$dest/usr/OPENSSL-LICENSE.txt"
for f in usr/lib/libcrypto.a usr/lib/libssl.a usr/include/openssl/evp.h usr/include/openssl/ssl.h; do
	[ -f "$dest/$f" ] || { echo "error: the build left out $f" >&2; exit 1; }
done
echo "Built OpenSSL $OPENSSL_VERSION for $1 in $dest ($(du -sh "$dest/usr/lib" | cut -f1) of libraries)"
