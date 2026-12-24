#!/bin/sh
# Checks tools/ci/changes.sh on known diffs.
here=$(dirname "$0")
failed=0
check() {
	want=$1
	shift
	got=$(printf '%s\n' "$@" | "$here/changes.sh")
	if [ "$got" != "$want" ]; then
		echo "FAIL: $* -> $got, want $want"
		failed=1
	fi
}
check false README.md
check false docs/design/soak.md CONTRIBUTING.md
check false demo/x.gif qa/notes.txt assets/logo.png bench/run.sh
check false editors/vscode/README.md
check true docs/SYNTAX.md
check true docs/design/api.schema.json
check true .github/workflows/ci.yml
check true compiler/codegen/extern.go
check true README.md tests/run/x.vx
check true examples/hello.vx
check true editors/vscode/src/extension.ts
check false ""
[ "$failed" = 0 ] && echo "changes.sh: all cases pass"
exit "$failed"
