#!/bin/sh
# Builds the vex command into bin/.
set -eu

cd "$(dirname "$0")"

# Unreleased builds are numbered by their commit count, so constraints such
# as vex = ">=0.1.0-dev.269" can order them.
base=0.1.0-dev
if count=$(git rev-list --count HEAD 2>/dev/null); then
	base=$base.$count
fi
rev=$(git rev-parse --short HEAD 2>/dev/null || echo unknown)
if [ -n "$(git status --porcelain 2>/dev/null)" ]; then
	rev="$rev-dirty"
fi

exe=bin/vex$(go env GOEXE)
mkdir -p bin
go build -trimpath -ldflags "-s -w -X github.com/vex-language/vex-lang/compiler/modules.release=$base+$rev" -o "$exe" ./cmd/vex
echo "Built $exe ($("$exe" version))"
