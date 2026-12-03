#!/bin/sh
# Adds to each Linux SDK archive the sysroots of the others, so the SDK
# for one processor cross builds for the rest: the other archive's musl and
# libcrypto sysroot, with its compiler-rt builtins in usr/lib, goes to
# toolchain/sysroots/<target>. The archives are rewritten in place. Needs
# GNU tar and xz.
#
#   tools/sdk/add-sysroots.sh <archive> <archive>...
set -eu

[ $# -ge 2 ] || { echo "usage: $0 <archive> <archive>..." >&2; exit 2; }
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

i=0
for archive in "$@"; do
	i=$((i + 1))
	mkdir "$work/$i"
	tar -xJf "$archive" -C "$work/$i"
	sed -n 's/.*"target": "\(linux-[^"]*\)".*/\1/p' "$work/$i/vex-sdk/version" >"$work/$i/target"
	[ -s "$work/$i/target" ] || { echo "error: $archive isn't a Linux SDK" >&2; exit 1; }
done

i=0
for archive in "$@"; do
	i=$((i + 1))
	sdk=$work/$i/vex-sdk
	j=0
	for _ in "$@"; do
		j=$((j + 1))
		[ "$j" = "$i" ] && continue
		target=$(cat "$work/$j/target")
		from=$work/$j/vex-sdk/toolchain
		dest=$sdk/toolchain/sysroots/$target
		mkdir -p "$sdk/toolchain/sysroots"
		cp -R "$from/sysroot" "$dest"
		cp "$from"/lib/clang/*/lib/*-unknown-linux-musl/libclang_rt.builtins.a "$dest/usr/lib/"
		echo "Added the $target sysroot to $(basename "$archive") ($(du -sh "$dest" | cut -f1))"
	done
	(cd "$work/$i" && tar --owner=0 --group=0 --numeric-owner -cf - vex-sdk | xz -9 -T0) >"$archive.part"
	mv "$archive.part" "$archive"
	echo "Wrote $archive ($(du -h "$archive" | cut -f1))"
done
