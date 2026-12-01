/** A `test "name" { }` block found in a source file. */
export interface TestBlock {
  /** The test's name, with escapes such as `\"` resolved, as `vex test` prints it. */
  name: string;
  /** The zero-based line of the `test` keyword. */
  line: number;
  /** The zero-based column of the `test` keyword. */
  column: number;
}

/** The outcome of one test in the output of `vex test`. */
export interface TestResult {
  name: string;
  passed: boolean;
  /** The lines the test printed, and for a failure the lines that explain it. */
  output: string[];
  /** Where the first failure was reported, as written in the output. */
  location?: { file: string; line: number };
}

const testLine = /^(\s*)test\s+"((?:[^"\\]|\\.)*)"/;

/** Returns [s] with the escapes of a Vex string literal resolved. */
export function unescape(s: string): string {
  return s.replace(/\\(u\{([0-9A-Fa-f]{1,8})\}|.)/g, (_m, esc: string, hex: string | undefined) => {
    if (hex !== undefined) return String.fromCodePoint(parseInt(hex, 16));
    switch (esc) {
      case "n":
        return "\n";
      case "t":
        return "\t";
      case "r":
        return "\r";
      case "0":
        return "\0";
      default:
        return esc;
    }
  });
}

/** Returns the test blocks of [text], skipping those inside block comments and multi-line strings. */
export function findTests(text: string): TestBlock[] {
  const tests: TestBlock[] = [];
  let commentDepth = 0;
  let inTriple = false;
  const lines = text.split(/\r?\n/);
  lines.forEach((line, n) => {
    if (commentDepth === 0 && !inTriple) {
      const m = testLine.exec(line);
      if (m) tests.push({ name: unescape(m[2]), line: n, column: m[1].length });
    }
    // Follows comments and strings on this line, so that the next line starts in the right state.
    for (let i = 0; i < line.length; i++) {
      const rest = line.slice(i);
      if (inTriple) {
        if (rest.startsWith('"""') && line[i - 1] !== "\\") {
          inTriple = false;
          i += 2;
        }
      } else if (commentDepth > 0) {
        if (rest.startsWith("/*")) {
          commentDepth++;
          i++;
        } else if (rest.startsWith("*/")) {
          commentDepth--;
          i++;
        }
      } else if (rest.startsWith("//")) {
        break;
      } else if (rest.startsWith("/*")) {
        commentDepth++;
        i++;
      } else if (rest.startsWith('"""')) {
        inTriple = true;
        i += 2;
      } else if (line[i] === '"') {
        const raw = line[i - 1] === "r";
        for (i++; i < line.length && line[i] !== '"'; i++) {
          if (line[i] === "\\" && !raw) i++;
        }
      }
    }
  });
  return tests;
}

const passMark = "✓ ";
const failMark = "✗ ";
const summary = /^\d+ tests?: \d+ passed, \d+ failed$/;
const detail = /^(\s|error:|warning:)/;
const location = /^\s*(?:--> )?(.+?\.vx):(\d+)/;

/**
 * Returns the results in the output of `vex test`.
 *
 * A test's own output comes before its line with the mark, and the lines
 * explaining a failure come after it, indented or as a runtime error.
 */
export function parseResults(output: string): TestResult[] {
  const results: TestResult[] = [];
  let pending: string[] = [];
  let failing: TestResult | undefined;
  for (const line of output.split(/\r?\n/)) {
    if (line.startsWith(passMark)) {
      results.push({ name: line.slice(passMark.length), passed: true, output: trim(pending) });
      pending = [];
      failing = undefined;
    } else if (line.startsWith(failMark)) {
      failing = { name: line.slice(failMark.length), passed: false, output: trim(pending) };
      results.push(failing);
      pending = [];
    } else if (summary.test(line)) {
      failing = undefined;
      pending = [];
    } else if (failing && detail.test(line)) {
      failing.output.push(line);
      if (!failing.location) {
        const m = location.exec(line);
        if (m) failing.location = { file: m[1], line: parseInt(m[2], 10) };
      }
    } else {
      failing = undefined;
      pending.push(line);
    }
  }
  for (const r of results) r.output = trim(r.output);
  return results;
}

/** Returns [lines] without blank lines at either end. */
function trim(lines: string[]): string[] {
  let start = 0;
  let end = lines.length;
  while (start < end && lines[start].trim() === "") start++;
  while (end > start && lines[end - 1].trim() === "") end--;
  return lines.slice(start, end);
}
