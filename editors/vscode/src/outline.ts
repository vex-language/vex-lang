/** The kinds of declaration shown in the outline. */
export type OutlineKind =
  | "struct"
  | "enum"
  | "interface"
  | "extension"
  | "typedef"
  | "function"
  | "method"
  | "operator"
  | "property"
  | "constructor"
  | "field"
  | "case"
  | "constant"
  | "variable"
  | "test";

/** A declaration found in a source file, with the declarations inside it. */
export interface OutlineItem {
  name: string;
  kind: OutlineKind;
  /** What is shown next to the name, such as `async` or `extern`. */
  detail: string;
  /** The zero-based line and column of the name. */
  line: number;
  column: number;
  /** The zero-based line the declaration ends on. */
  endLine: number;
  children: OutlineItem[];
}

/**
 * Returns the lines of [text] with comments and the contents of strings
 * replaced by spaces, so that columns stay where they are.
 */
export function codeLines(text: string): string[] {
  const out: string[] = [];
  let commentDepth = 0;
  let inTriple = false;
  for (const line of text.split(/\r?\n/)) {
    let code = "";
    for (let i = 0; i < line.length; i++) {
      const rest = line.slice(i);
      if (inTriple) {
        if (rest.startsWith('"""') && line[i - 1] !== "\\") {
          inTriple = false;
          code += '"""';
          i += 2;
        } else {
          code += " ";
        }
      } else if (commentDepth > 0) {
        if (rest.startsWith("/*")) {
          commentDepth++;
          code += "  ";
          i++;
        } else if (rest.startsWith("*/")) {
          commentDepth--;
          code += "  ";
          i++;
        } else {
          code += " ";
        }
      } else if (rest.startsWith("//")) {
        break;
      } else if (rest.startsWith("/*")) {
        commentDepth++;
        code += "  ";
        i++;
      } else if (rest.startsWith('"""')) {
        inTriple = true;
        code += '"""';
        i += 2;
      } else if (line[i] === '"') {
        const raw = line[i - 1] === "r";
        code += '"';
        for (i++; i < line.length && line[i] !== '"'; i++) {
          if (line[i] === "\\" && !raw) {
            code += " ";
            i++;
          }
          code += " ";
        }
        if (i < line.length) code += '"';
      } else {
        code += line[i];
      }
    }
    out.push(code);
  }
  return out;
}

const ident = "[A-Za-z_][A-Za-z0-9_]*";
const modifiers = "(?:(?:pub|static|async|export|extern|sealed|private\\(set\\))\\s+)*";

const container = new RegExp(
  `^(\\s*)(${modifiers})(struct|enum|interface|union|extension\\s+type|extension)\\b\\s*(.*)$`,
);
const typedefDecl = new RegExp(`^(\\s*)${modifiers}typedef\\s+(${ident})`);
const externType = new RegExp(`^(\\s*)(?:pub\\s+)?extern\\s+type\\s+(${ident})`);
const fnDecl = new RegExp(`^(\\s*)(${modifiers})fn\\s+(${ident})`);
const operatorDecl = /^(\s*)(?:pub\s+)?operator\s*(\[\]=?|[-+*/%<>=!&|^~]+)/;
const accessorDecl = new RegExp(`^(\\s*)${modifiers}(get|set)\\s+(${ident})`);
const initDecl = /^(\s*)init\s*\{/;
const valueDecl = new RegExp(`^(\\s*)(${modifiers})(const|let|var)\\s+(${ident})`);
const testDecl = /^(\s*)test\s+"/;
const fieldDecl = new RegExp(`^(\\s*)${modifiers}(?:let\\s+)?(${ident})\\s*(?::|=(?!=))`);
const caseDecl = new RegExp(`^(\\s*)(${ident})\\s*(?:\\(|=|,|$)`);

/** A container being read, and the brace depth its members are at. */
interface Open {
  item: OutlineItem;
  kind: "struct" | "enum" | "interface" | "extension";
  depth: number;
}

/** Returns the name of a struct, enum, interface or extension from what follows its keyword. */
function containerName(rest: string): string {
  let nesting = 0;
  let end = rest.length;
  for (let i = 0; i < rest.length; i++) {
    const c = rest[i];
    if (c === "<" || c === "[") nesting++;
    else if (c === ">" || c === "]") nesting--;
    else if (c === "{" || (c === ":" && nesting === 0)) {
      end = i;
      break;
    }
  }
  // An extension type names its value in parentheses, which aren't part of the name.
  return rest.slice(0, end).replace(/\(.*$/, "").trim();
}

/**
 * Returns the declarations of [text] as a tree: types with their members,
 * functions, constants, variables and tests.
 *
 * [testNames] gives the names of the file's tests in order, since their
 * strings are blanked in the lines this reads.
 */
export function outline(text: string, testNames: string[] = []): OutlineItem[] {
  const lines = codeLines(text);
  const roots: OutlineItem[] = [];
  const open: Open[] = [];
  // Declarations whose closing brace hasn't been seen, with the depth they opened at.
  const pending: { item: OutlineItem; depth: number }[] = [];
  let depth = 0;
  let testIndex = 0;

  lines.forEach((line, n) => {
    const top = open[open.length - 1];
    const memberDepth = top ? top.depth : 0;
    const atMember = depth === memberDepth;
    let made: OutlineItem | undefined;
    let opens: Open["kind"] | undefined;

    const add = (name: string, kind: OutlineKind, column: number, detail = ""): OutlineItem => {
      const item: OutlineItem = { name, kind, detail, line: n, column, endLine: n, children: [] };
      (top ? top.item.children : roots).push(item);
      return item;
    };

    if (atMember && line.trim() !== "") {
      let m: RegExpExecArray | null;
      if ((m = container.exec(line))) {
        const keyword = m[3].replace(/\s+/g, " ");
        const name = containerName(m[4]) || keyword;
        const column = Math.max(line.indexOf(name, m[1].length + m[2].length + m[3].length), 0);
        const kind: Open["kind"] =
          keyword === "enum" ? "enum" : keyword === "interface" ? "interface" : keyword.startsWith("extension") ? "extension" : "struct";
        const detail = [m[2].trim(), keyword === "struct" || keyword === "enum" || keyword === "interface" ? "" : keyword]
          .filter((s) => s !== "")
          .join(" ");
        made = add(name, kind, column, detail);
        opens = kind;
      } else if ((m = typedefDecl.exec(line))) {
        made = add(m[2], "typedef", line.indexOf(m[2], m[1].length));
      } else if ((m = externType.exec(line))) {
        made = add(m[2], "struct", line.indexOf(m[2], m[1].length), "extern type");
      } else if ((m = fnDecl.exec(line))) {
        const column = line.indexOf(m[3], m[1].length + m[2].length + 2);
        made = add(m[3], top ? "method" : "function", column, m[2].trim());
      } else if ((m = operatorDecl.exec(line))) {
        made = add(`operator ${m[2]}`, "operator", line.indexOf("operator"));
      } else if ((m = accessorDecl.exec(line))) {
        made = add(m[3], "property", line.lastIndexOf(m[3], m[0].length), m[2]);
      } else if (top && (m = initDecl.exec(line))) {
        made = add("init", "constructor", m[1].length);
      } else if ((m = valueDecl.exec(line))) {
        const column = line.lastIndexOf(m[4], m[0].length);
        made = add(m[4], m[3] === "const" ? "constant" : top ? "field" : "variable", column, m[2].trim());
      } else if (!top && testDecl.test(line)) {
        const name = testNames[testIndex++] ?? "test";
        made = add(name, "test", line.indexOf("test"));
      } else if (top?.kind === "enum" && (m = caseDecl.exec(line))) {
        // Cases can share a line: enum Light { red, yellow, green }.
        const body = line.replace(/\([^)]*\)/g, "");
        for (const part of body.split(",")) {
          const c = new RegExp(`^\\s*(${ident})\\s*(?:=.*)?$`).exec(part);
          if (c) made = add(c[1], "case", line.indexOf(c[1]));
        }
      } else if (top && top.kind !== "enum" && (m = fieldDecl.exec(line))) {
        made = add(m[2], "field", line.indexOf(m[2], m[1].length));
      }
    }

    // Cases written on the line that opens the enum.
    if (opens === "enum" && made) {
      const brace = line.indexOf("{");
      const close = line.lastIndexOf("}");
      if (brace >= 0 && close > brace) {
        for (const part of line.slice(brace + 1, close).replace(/\([^)]*\)/g, "").split(",")) {
          const c = new RegExp(`^\\s*(${ident})\\s*(?:=.*)?$`).exec(part);
          if (c) {
            made.children.push({
              name: c[1],
              kind: "case",
              detail: "",
              line: n,
              column: line.indexOf(c[1], brace),
              endLine: n,
              children: [],
            });
          }
        }
      }
    }

    const before = depth;
    for (const ch of line) {
      if (ch === "{" || ch === "(" || ch === "[") depth++;
      else if (ch === "}" || ch === ")" || ch === "]") depth = Math.max(depth - 1, 0);
    }
    if (made && depth > before) {
      pending.push({ item: made, depth: before });
      if (opens) open.push({ item: made, kind: opens, depth: before + 1 });
    }
    while (pending.length > 0 && depth <= pending[pending.length - 1].depth) {
      const done = pending.pop()!;
      done.item.endLine = n;
      if (open.length > 0 && open[open.length - 1].item === done.item) open.pop();
    }
  });

  const last = Math.max(lines.length - 1, 0);
  for (const p of pending) p.item.endLine = last;
  return roots;
}

/** Returns the zero-based line and column of the `fn` of each top-level `main` in [text]. */
export function findMains(text: string): { line: number; column: number }[] {
  const mains: { line: number; column: number }[] = [];
  let depth = 0;
  codeLines(text).forEach((line, n) => {
    if (depth === 0) {
      const m = /^(\s*)(?:pub\s+)?(?:async\s+)?fn\s+main\s*\(/.exec(line);
      if (m) mains.push({ line: n, column: m[1].length });
    }
    for (const ch of line) {
      if (ch === "{" || ch === "(" || ch === "[") depth++;
      else if (ch === "}" || ch === ")" || ch === "]") depth = Math.max(depth - 1, 0);
    }
  });
  return mains;
}
