#!/bin/sh
# Reads changed paths, one per line, and prints true when any of them
# needs the full CI: everything but docs, Markdown, demos, QA notes,
# assets and benchmarks. Tests read docs/SYNTAX.md, docs/design/*.json,
# examples/ and editors/, so those count as code, and so does .github/.
code=false
while IFS= read -r path; do
	[ -n "$path" ] || continue
	case $path in
	.github/*) code=true ;;
	docs/SYNTAX.md | docs/design/*.json) code=true ;;
	docs/* | demo/* | qa/* | assets/* | bench/*) ;;
	*.md) ;;
	*) code=true ;;
	esac
done
echo "$code"
