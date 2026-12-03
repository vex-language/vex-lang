import assert from "node:assert/strict";
import { test } from "node:test";
import { splitArgs } from "../../out/args.js";
import { codeLines, findMains, outline } from "../../out/outline.js";

/** Returns the outline as indented lines of `kind name`. */
function show(items, indent = "") {
  return items.flatMap((i) => [`${indent}${i.kind} ${i.name}`, ...show(i.children, indent + "  ")]);
}

test("blanks comments and strings", () => {
  assert.deepEqual(codeLines('let s = "a { b" // {\n/* { */ fn f() {}'), ['let s = "     " ', "        fn f() {}"]);
});

test("outlines declarations", () => {
  const src = [
    "const limit = 3",
    "var visits = 0",
    "typedef Names = [string]",
    "pub struct User: Equatable {",
    "    let id: int",
    "    name: string",
    "    age = 18",
    "    static const root = 0",
    "    init {",
    "        age = 1",
    "    }",
    "    fn greet() {",
    "        let local = 1",
    "    }",
    "    get label -> string => name",
    "    operator ==(other: User) -> bool => id == other.id",
    "}",
    "enum Shape {",
    "    circle(radius: float)",
    "    empty",
    "    fn area() -> float => 0.0",
    "}",
    "enum Light { red, yellow, green }",
    "sealed interface Node {",
    "    fn size() -> int",
    "}",
    "extension type UserId(value: int) {",
    "    fn isAdmin() -> bool => value < 100",
    "}",
    "extension<T: Comparable> [T] {",
    "    fn top() -> T? => nil",
    "}",
    "async fn main() throws {",
    "    let x = match y {",
    "        1 => 2",
    "    }",
    "}",
    'test "works" {',
    "}",
  ].join("\n");
  assert.deepEqual(show(outline(src, ["works"])), [
    "constant limit",
    "variable visits",
    "typedef Names",
    "struct User",
    "  field id",
    "  field name",
    "  field age",
    "  constant root",
    "  constructor init",
    "  method greet",
    "  property label",
    "  operator operator ==",
    "enum Shape",
    "  case circle",
    "  case empty",
    "  method area",
    "enum Light",
    "  case red",
    "  case yellow",
    "  case green",
    "interface Node",
    "  method size",
    "extension UserId",
    "  method isAdmin",
    "extension <T: Comparable> [T]",
    "  method top",
    "function main",
    "test works",
  ]);
  const user = outline(src)[3];
  assert.equal(user.line, 3);
  assert.equal(user.endLine, 16);
  assert.equal(user.column, 11);
});

test("finds main", () => {
  const src = ["struct A {", "    fn main() {}", "}", "// fn main() {}", "async fn main() throws {", "}"].join("\n");
  assert.deepEqual(findMains(src), [{ line: 4, column: 0 }]);
});

test("splits arguments", () => {
  assert.deepEqual(splitArgs(`a "b c" 'd e' --f=1  "g\\"h"`), ["a", "b c", "d e", "--f=1", 'g"h']);
});
