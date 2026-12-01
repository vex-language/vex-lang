import assert from "node:assert/strict";
import { test } from "node:test";
import { findTests, parseResults, unescape } from "../../out/testParse.js";

test("finds test blocks", () => {
  const src = [
    'test "adds two" {',
    "    expect(1 + 1 == 2)",
    "}",
    "",
    "/* test \"commented\" { }",
    '   test "still commented" { } */',
    'let s = """',
    'test "in a string" { }',
    '    """',
    '    test "quoted \\"name\\" \\u{1F600}" throws {',
    "}",
    'let t = "/*" // test "x" { }',
    'test "after" { }',
  ].join("\n");
  assert.deepEqual(findTests(src), [
    { name: "adds two", line: 0, column: 0 },
    { name: 'quoted "name" \u{1F600}', line: 9, column: 4 },
    { name: "after", line: 12, column: 0 },
  ]);
});

test("unescapes names", () => {
  assert.equal(unescape("a\\tb\\\\c\\{d\\}"), "a\tb\\c{d}");
});

test("parses vex test output", () => {
  const out = [
    "hello from adds",
    "✓ adds two",
    '✗ fails "quoted"',
    "  t_test.vx:6: expect(1 == 2)",
    "    nope",
    "    left:  1",
    "    right: 2",
    "✗ crash",
    "error: index 5 is out of range for a list of length 1",
    " --> t_test.vx:11",
    '  at test "crash" (t_test.vx:11)',
    "printed by next",
    "✓ next",
    "",
    "4 tests: 2 passed, 2 failed",
  ].join("\r\n");
  assert.deepEqual(parseResults(out), [
    { name: "adds two", passed: true, output: ["hello from adds"] },
    {
      name: 'fails "quoted"',
      passed: false,
      output: ["  t_test.vx:6: expect(1 == 2)", "    nope", "    left:  1", "    right: 2"],
      location: { file: "t_test.vx", line: 6 },
    },
    {
      name: "crash",
      passed: false,
      output: [
        "error: index 5 is out of range for a list of length 1",
        " --> t_test.vx:11",
        '  at test "crash" (t_test.vx:11)',
      ],
      location: { file: "t_test.vx", line: 11 },
    },
    { name: "next", passed: true, output: ["printed by next"] },
  ]);
});
