#!/bin/sh
# Lists every diagnostic the compiler can report that no case in
# tests/errors reaches, and exits 1 if there is any.
set -eu
cd "$(dirname "$0")/.."
exec go run ./tools/diagcov "$@"
