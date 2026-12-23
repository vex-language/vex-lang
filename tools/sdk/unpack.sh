#!/bin/sh
# Unpacks the SDK archive $1 into the folder $2. A .zip is unpacked with
# unzip, or bsdtar (Windows 10 and later ship it as tar.exe) or 7z when
# unzip is missing, as it is in windows-latest's Git Bash.
#
#   tools/sdk/unpack.sh <archive> <dir>
set -eu

[ $# -eq 2 ] || { echo "usage: $0 <archive> <dir>" >&2; exit 2; }
case $1 in
*.zip) ;;
*) exec tar -xJf "$1" -C "$2" ;;
esac
if command -v unzip >/dev/null 2>&1; then
	exec unzip -q "$1" -d "$2"
fi
# GNU tar can't read a .zip, so only a tar that reports bsdtar counts.
for t in bsdtar /c/Windows/System32/tar.exe tar; do
	if "$t" --version 2>/dev/null | grep -q bsdtar; then
		exec "$t" -xf "$1" -C "$2"
	fi
done
out=$2
# Git Bash leaves a path glued to -o unconverted for a Windows 7z.
if command -v cygpath >/dev/null 2>&1; then
	out=$(cygpath -w "$2")
fi
for z in 7z 7za 7zz; do
	if command -v "$z" >/dev/null 2>&1; then
		"$z" x -y -bd -o"$out" "$1" >/dev/null
		exit
	fi
done
echo "error: unpacking $1 needs unzip, bsdtar or 7z on PATH" >&2
exit 1
