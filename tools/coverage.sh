#!/bin/sh
# Measures the statement coverage of the compiler's core packages from the
# unit tests and the end-to-end tests together, and writes the report to
# docs/coverage/report.md. The profile goes to $VEX_COVERAGE_DIR (default
# $TMPDIR/vex-coverage).
set -eu
cd "$(dirname "$0")/.."

pkgs=./compiler/types,./compiler/codegen,./compiler/parser,./compiler/lexer
out=${VEX_COVERAGE_DIR:-${TMPDIR:-/tmp}/vex-coverage}
mkdir -p "$out"

go test -count=1 -timeout 60m -coverpkg="$pkgs" -coverprofile="$out/all.out" \
	./compiler/types ./compiler/codegen ./compiler/parser ./compiler/lexer ./tests \
	> "$out/test.txt" 2>&1 || { tail -40 "$out/test.txt"; exit 1; }

# A block reached by any test package counts once.
summary=$(awk -F'[: ]' 'NR > 1 {
	key = $1 ":" $2
	if (!(key in stmts)) { stmts[key] = $3; file[key] = $1 }
	if ($4 > 0) hit[key] = 1
} END {
	for (k in stmts) {
		n = split(file[k], parts, "/"); pkg = parts[n - 1]
		total[pkg] += stmts[k]; all += stmts[k]
		if (k in hit) { covered[pkg] += stmts[k]; allc += stmts[k] }
	}
	for (p in total) printf "| %s | %d | %d | %.1f%% |\n", p, total[p], covered[p], 100 * covered[p] / total[p]
	printf "| all four | %d | %d | %.1f%% |\n", all, allc, 100 * allc / all
}' "$out/all.out")
summary=$(echo "$summary" | grep -v "^| all four" | sort; echo "$summary" | grep "^| all four")

commit=$(git rev-parse --short HEAD)
{
	echo "# Compiler coverage"
	echo
	echo "Statement coverage of the type checker, code generator, parser and lexer,"
	echo "counting the unit tests and the end-to-end tests in tests/ together."
	echo "The release bar is 85% for each package. Made by tools/coverage.sh at"
	echo "commit $commit; run it again to update this file."
	echo
	echo "| Package | Statements | Covered | Coverage |"
	echo "|---|---|---|---|"
	echo "$summary"
} > docs/coverage/report.md
cat docs/coverage/report.md
