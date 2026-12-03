#!/bin/sh
# Rebuilds compiler/modules/std/compress/zlib from the upstream release
# its VERSION file names: downloads the archive, checks its SHA-256, and
# writes each source file compressed with gzip -9 -n, plus LICENSE. To
# move to another release, change the URL and checksum in VERSION first.
# To compare the vendored files with upstream, run it and `git status`, or
# compare `gzip -dc <file>.gz` with the archive's file.
#
#   tools/zlib.sh [archive]
set -eu

dir=$(cd "$(dirname "$0")/.." && pwd)/compiler/modules/std/compress/zlib
url=$(sed -n 's/.*from \(https:[^ ]*\).*/\1/p' "$dir/VERSION")
sum=$(sed -n 's/^SHA-256 of the archive: //p' "$dir/VERSION")
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

if [ $# -ge 1 ]; then
	cp "$1" "$tmp/zlib.tar.gz"
else
	echo "Downloading $url"
	curl -fsSL -o "$tmp/zlib.tar.gz" "$url"
fi
got=$(shasum -a 256 "$tmp/zlib.tar.gz" | cut -d' ' -f1)
[ "$got" = "$sum" ] || { echo "error: SHA-256 is $got, VERSION says $sum" >&2; exit 1; }
tar -xzf "$tmp/zlib.tar.gz" -C "$tmp"
src=$(echo "$tmp"/zlib-*)

files="adler32.c crc32.c crc32.h deflate.c deflate.h gzguts.h inffast.c inffast.h inffixed.h inflate.c inflate.h inftrees.c inftrees.h trees.c trees.h zconf.h zlib.h zutil.c zutil.h"
find "$dir" -name '*.gz' -exec rm {} +
for f in $files; do
	gzip -9 -n -c "$src/$f" >"$dir/$f.gz"
done
cp "$src/LICENSE" "$dir/LICENSE"
