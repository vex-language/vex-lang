// Checks the shared snippets in editors/snippets/vex.json and writes them to
// out/snippets.json in the format VS Code reads. With --check, only checks.
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const source = join(here, "..", "..", "snippets", "vex.json");
const target = join(here, "..", "out", "snippets.json");

/** Returns the problems found in one line of a snippet body. */
function lineProblems(line) {
  const problems = [];
  // Only $n, ${n} and ${n:text} are allowed, so that every editor can read them.
  let depth = 0;
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (c === "\\") {
      i++;
    } else if (c === "$") {
      const rest = line.slice(i + 1);
      if (/^\d/.test(rest)) continue;
      const m = /^\{(\d+)(:|\})/.exec(rest);
      if (!m) {
        problems.push(`'$' at column ${i + 1} isn't $n, \${n} or \${n:text}`);
        continue;
      }
      if (m[2] === ":") {
        if (depth > 0) problems.push(`placeholder at column ${i + 1} is inside another`);
        depth++;
      }
      i += m[0].length;
    } else if (c === "}" && depth > 0) {
      depth--;
    }
  }
  if (depth !== 0) problems.push("unclosed placeholder");
  if (/^ +/.test(line)) problems.push("indent with tabs, which editors turn into their own indentation");
  return problems;
}

const snippets = JSON.parse(readFileSync(source, "utf8"));
const errors = [];
const prefixes = new Map();
for (const [name, s] of Object.entries(snippets)) {
  for (const key of Object.keys(s)) {
    if (!["prefix", "description", "body"].includes(key)) errors.push(`${name}: unknown key '${key}'`);
  }
  if (typeof s.prefix !== "string" || !/^[a-z][a-z0-9]*$/.test(s.prefix)) {
    errors.push(`${name}: prefix must be lowercase letters and digits`);
  } else if (prefixes.has(s.prefix)) {
    errors.push(`${name}: prefix '${s.prefix}' is also used by '${prefixes.get(s.prefix)}'`);
  } else {
    prefixes.set(s.prefix, name);
  }
  if (typeof s.description !== "string" || s.description === "") errors.push(`${name}: missing description`);
  if (!Array.isArray(s.body) || s.body.length === 0 || s.body.some((l) => typeof l !== "string")) {
    errors.push(`${name}: body must be a list of lines`);
    continue;
  }
  s.body.forEach((line, i) => {
    for (const p of lineProblems(line)) errors.push(`${name}: line ${i + 1}: ${p}`);
  });
}

if (errors.length > 0) {
  for (const e of errors) console.error(`editors/snippets/vex.json: ${e}`);
  process.exit(1);
}
if (!process.argv.includes("--check")) {
  mkdirSync(dirname(target), { recursive: true });
  writeFileSync(target, JSON.stringify(snippets, null, 2) + "\n");
}
console.log(`${Object.keys(snippets).length} snippets`);
