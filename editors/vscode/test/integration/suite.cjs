const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const os = require("node:os");
const path = require("node:path");
const vscode = require("vscode");

const manifest = require("../../package.json");

/** Waits until [probe] returns something, or fails after [ms]. */
async function until(what, probe, ms = 30000) {
  const end = Date.now() + ms;
  for (;;) {
    const value = await probe();
    if (value) return value;
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`);
    await new Promise((r) => setTimeout(r, 200));
  }
}

function hasVex() {
  try {
    const configured = vscode.workspace.getConfiguration("vex").get("path", "");
    execFileSync(configured || "vex", ["version"], { stdio: "ignore" });
    return true;
  } catch {
    return false;
  }
}

const tests = [];
const test = (name, run, needsVex = false) => tests.push({ name, run, needsVex });

// Every message between the editor and vex dap, so a debugger test that
// fails shows whether the breakpoint was verified and "stopped" was sent.
const dapLog = [];
vscode.debug.registerDebugAdapterTrackerFactory("vex", {
  createDebugAdapterTracker() {
    const at = () => new Date().toISOString().slice(11, 23);
    return {
      onWillReceiveMessage: (m) => dapLog.push(`${at()} -> ${JSON.stringify(m)}`),
      onDidSendMessage: (m) => dapLog.push(`${at()} <- ${JSON.stringify(m)}`),
      onError: (e) => dapLog.push(`${at()} error ${e && e.message}`),
      onExit: (code, signal) => dapLog.push(`${at()} vex dap exited ${code} ${signal ?? ""}`),
    };
  },
});

let root;
let main;
let internals;

test("activates and registers every command", async () => {
  const extension = vscode.extensions.getExtension("vex-language.vex");
  assert.ok(extension, "the extension is installed");
  internals = await extension.activate();
  const registered = new Set(await vscode.commands.getCommands(true));
  for (const c of manifest.contributes.commands) {
    assert.ok(registered.has(c.command), `${c.command} is registered`);
  }
});

test("opens .vx files as Vex", async () => {
  root = vscode.workspace.workspaceFolders[0].uri.fsPath;
  main = await vscode.workspace.openTextDocument(path.join(root, "main.vx"));
  await vscode.window.showTextDocument(main);
  assert.equal(main.languageId, "vex");
});

test("lists the outline", async () => {
  const symbols = await vscode.commands.executeCommand("vscode.executeDocumentSymbolProvider", main.uri);
  const names = symbols.map((s) => s.name);
  assert.deepEqual(names, ["greet", "Counter", "main"]);
  const counter = symbols[1];
  assert.equal(counter.kind, vscode.SymbolKind.Struct);
  assert.deepEqual(counter.children.map((s) => s.name), ["count", "tap"]);
});

test("shows Run, Debug and Run Test links", async () => {
  const lenses = await vscode.commands.executeCommand("vscode.executeCodeLensProvider", main.uri);
  assert.deepEqual(lenses.map((l) => l.command.command), ["vex.run", "vex.debug"]);
  assert.equal(lenses[0].range.start.line, 11);
  const tests = await vscode.workspace.openTextDocument(path.join(root, "main_test.vx"));
  const testLenses = await vscode.commands.executeCommand("vscode.executeCodeLensProvider", tests.uri);
  assert.deepEqual(testLenses.map((l) => l.command.command), ["vex.runTest", "vex.debugTest"]);
  assert.deepEqual(testLenses[0].command.arguments, [tests.uri.fsPath, "greets by name"]);
});

test("provides tasks", async () => {
  const tasks = await vscode.tasks.fetchTasks({ type: "vex" });
  const names = tasks.map((t) => t.name).sort();
  assert.deepEqual(names, ["build", "check", "doc", "fmt", "run", "test"]);
});

test("gets the outline from the language server", async () => {
  assert.equal(internals.serverHasOutline(), true);
  assert.equal(internals.activeProject(), root);
  assert.match(internals.vexPath(), /vex(\.exe)?$/);
  assert.equal(internals.client()?.isRunning(), true);
  const symbols = await vscode.commands.executeCommand("vscode.executeDocumentSymbolProvider", main.uri);
  assert.deepEqual(symbols.map((s) => s.name), ["greet", "Counter", "main"]);
  assert.equal(symbols[1].children[0].detail, "int");
}, true);

test("highlights names by what they are", async () => {
  const legend = await vscode.commands.executeCommand("vscode.provideDocumentSemanticTokensLegend", main.uri);
  const tokens = await until("semantic tokens", async () => {
    const t = await vscode.commands.executeCommand("vscode.provideDocumentSemanticTokens", main.uri);
    return t && t.data.length > 0 ? t : undefined;
  });
  const kinds = new Set();
  for (let i = 0; i < tokens.data.length; i += 5) kinds.add(legend.tokenTypes[tokens.data[i + 3]]);
  for (const kind of ["function", "struct", "property", "method", "parameter", "variable"]) {
    assert.ok(kinds.has(kind), `a ${kind} token is reported, got ${[...kinds]}`);
  }
}, true);

test("shows inferred types as inlay hints", async () => {
  const range = new vscode.Range(0, 0, main.lineCount, 0);
  const hints = await until("inlay hints", async () => {
    const h = await vscode.commands.executeCommand("vscode.executeInlayHintProvider", main.uri, range);
    return h && h.length > 0 ? h : undefined;
  });
  const labels = hints.map((h) => (typeof h.label === "string" ? h.label : h.label.map((p) => p.value).join("")));
  assert.deepEqual(labels, [": string"]);
  assert.equal(hints[0].position.line, 15);
}, true);

test("highlights the uses of a name", async () => {
  const found = await vscode.commands.executeCommand("vscode.executeDocumentHighlights", main.uri, new vscode.Position(12, 9));
  assert.deepEqual(found.map((h) => h.range.start.line), [12, 13]);
}, true);

test("finds symbols of the workspace", async () => {
  const found = await vscode.commands.executeCommand("vscode.executeWorkspaceSymbolProvider", "Counter");
  assert.ok(found.some((s) => s.name === "Counter"), `Counter is found, got ${found.map((s) => s.name)}`);
}, true);

test("hovers with the doc comment", async () => {
  const position = new vscode.Position(14, 13);
  const hovers = await until("hover", async () => {
    const h = await vscode.commands.executeCommand("vscode.executeHoverProvider", main.uri, position);
    return h.length > 0 ? h : undefined;
  });
  const text = hovers.flatMap((h) => h.contents).map((c) => (typeof c === "string" ? c : c.value)).join("\n");
  assert.match(text, /greet/);
  assert.match(text, /Returns a greeting/);
}, true);

test("goes to the definition", async () => {
  const found = await vscode.commands.executeCommand("vscode.executeDefinitionProvider", main.uri, new vscode.Position(14, 13));
  assert.equal(found.length, 1);
  const range = found[0].targetSelectionRange ?? found[0].targetRange ?? found[0].range;
  assert.equal(range.start.line, 1);
}, true);

test("finds the references of a name", async () => {
  const found = await vscode.commands.executeCommand("vscode.executeReferenceProvider", main.uri, new vscode.Position(14, 13));
  const where = found.map((l) => `${l.uri.path.split("/").pop()}:${l.range.start.line}`).sort();
  // The test file calls greet too.
  assert.deepEqual(where, ["main.vx:1", "main.vx:14", "main.vx:15", "main_test.vx:1"]);
}, true);

test("renames a function everywhere", async () => {
  const edit = await vscode.commands.executeCommand("vscode.executeDocumentRenameProvider", main.uri, new vscode.Position(14, 13), "hello");
  const changes = edit.get(main.uri);
  assert.deepEqual(changes.map((c) => c.range.start.line).sort((a, b) => a - b), [1, 14, 15]);
  assert.ok(changes.every((c) => c.newText === "hello"));
}, true);

test("shows the signature of a call", async () => {
  const help = await vscode.commands.executeCommand("vscode.executeSignatureHelpProvider", main.uri, new vscode.Position(14, 18), "(");
  assert.ok(help && help.signatures.length > 0, "a signature is shown");
  assert.match(help.signatures[0].label, /greet\(name: string\)/);
}, true);

test("offers a quick fix", async () => {
  const editor = await vscode.window.showTextDocument(main);
  await editor.edit((e) => e.insert(main.lineAt(15).range.end, '\n    println(gret("x"))'));
  try {
    const diagnostics = await until("the misspelled name", () => {
      const d = vscode.languages.getDiagnostics(main.uri);
      return d.length > 0 ? d : undefined;
    });
    // Only quick fixes, and asked again until the server has analyzed the
    // edit: the editor may offer actions of its own, and answer first.
    const actions = await until("the quick fix", async () => {
      const a = await vscode.commands.executeCommand("vscode.executeCodeActionProvider", main.uri, diagnostics[0].range, vscode.CodeActionKind.QuickFix.value);
      return a && a.some((x) => x.title === "Change to 'greet'") ? a : undefined;
    });
    assert.ok(actions.length > 0);
  } finally {
    await vscode.commands.executeCommand("undo");
    await until("diagnostics to clear", () => vscode.languages.getDiagnostics(main.uri).length === 0);
  }
}, true);

test("offers snippets", async () => {
  const list = await vscode.commands.executeCommand("vscode.executeCompletionItemProvider", main.uri, new vscode.Position(0, 0));
  const snippets = list.items.filter((i) => i.kind === vscode.CompletionItemKind.Snippet);
  const labels = snippets.map((i) => (typeof i.label === "string" ? i.label : i.label.label));
  assert.ok(labels.includes("main"), `main is offered, got ${labels.slice(0, 10)}`);
});

test("completes members", async () => {
  const list = await vscode.commands.executeCommand("vscode.executeCompletionItemProvider", main.uri, new vscode.Position(13, 12), ".");
  const labels = list.items.map((i) => (typeof i.label === "string" ? i.label : i.label.label));
  assert.ok(labels.includes("tap"), `tap is offered, got ${labels.slice(0, 10)}`);
  assert.ok(labels.includes("count"));
}, true);

test("reports errors as you type and clears them", async () => {
  const editor = await vscode.window.showTextDocument(main);
  const line = main.lineAt(12);
  await editor.edit((e) => e.insert(line.range.end, '\n    let wrong: int = "text"'));
  const diagnostics = await until("diagnostics", () => {
    const d = vscode.languages.getDiagnostics(main.uri);
    return d.length > 0 ? d : undefined;
  });
  assert.match(diagnostics[0].message, /expected int, found string/);
  assert.equal(diagnostics[0].range.start.line, 13);
  await vscode.commands.executeCommand("undo");
  await until("diagnostics to clear", () => vscode.languages.getDiagnostics(main.uri).length === 0);
}, true);

test("formats the document", async () => {
  const editor = await vscode.window.showTextDocument(main);
  await editor.edit((e) => e.replace(main.lineAt(13).range, "    counter.tap( )"));
  const edits = await until("formatting edits", async () => {
    const e = await vscode.commands.executeCommand("vscode.executeFormatDocumentProvider", main.uri, { tabSize: 4, insertSpaces: true });
    return e && e.length > 0 ? e : undefined;
  });
  const workspaceEdit = new vscode.WorkspaceEdit();
  workspaceEdit.set(main.uri, edits);
  await vscode.workspace.applyEdit(workspaceEdit);
  assert.equal(main.lineAt(13).text, "    counter.tap()");
  await main.save();
}, true);

test("runs the build task", async () => {
  const tasks = await vscode.tasks.fetchTasks({ type: "vex" });
  const build = tasks.find((t) => t.name === "build");
  const done = new Promise((resolve) => {
    const sub = vscode.tasks.onDidEndTaskProcess((e) => {
      if (e.execution.task.name === "build") {
        sub.dispose();
        resolve(e.exitCode);
      }
    });
  });
  await vscode.tasks.executeTask(build);
  assert.equal(await done, 0);
}, true);

test("runs one test by name", async () => {
  const done = new Promise((resolve) => {
    const sub = vscode.tasks.onDidEndTaskProcess((e) => {
      if (e.execution.task.name === "test greets by name") {
        sub.dispose();
        resolve(e.exitCode);
      }
    });
  });
  await vscode.commands.executeCommand("vex.runTest", path.join(root, "main_test.vx"), "greets by name");
  assert.equal(await done, 0);
}, true);

test("runs the tests of the Testing view", async () => {
  const outcomes = await internals.runAllTests();
  assert.deepEqual(outcomes, { "greets by name": "passed" });
}, true);

test("creates a project", async () => {
  const parent = fs.mkdtempSync(path.join(os.tmpdir(), "vex-new-"));
  try {
    assert.equal(await internals.createProject(parent, "sample", false), undefined);
    for (const name of ["package.toml", "main.vx", "main_test.vx"]) {
      assert.ok(fs.existsSync(path.join(parent, "sample", name)), `${name} was created`);
    }
    assert.match(await internals.createProject(parent, "sample", false), /sample/);
  } finally {
    fs.rmSync(parent, { recursive: true, force: true });
  }
}, true);

test("shows the generated C", async () => {
  await vscode.window.showTextDocument(main);
  await vscode.commands.executeCommand("vex.showGeneratedC");
  const doc = vscode.window.activeTextEditor.document;
  assert.equal(doc.languageId, "c");
  assert.match(doc.getText(), /greet/);
  await vscode.commands.executeCommand("workbench.action.revertAndCloseActiveEditor");
}, true);

test("stops at a breakpoint and shows variables", async () => {
  const location = new vscode.Location(main.uri, new vscode.Position(14, 0));
  vscode.debug.addBreakpoints([new vscode.SourceBreakpoint(location)]);
  const started = await vscode.debug.startDebugging(vscode.workspace.workspaceFolders[0], {
    type: "vex",
    request: "launch",
    name: "test",
    program: root,
  });
  assert.ok(started, "the debug session started");
  const session = await until("the session", () => vscode.debug.activeDebugSession);
  const frame = await until("the breakpoint", async () => {
    try {
      const threads = await session.customRequest("threads");
      for (const t of threads.threads) {
        const stack = await session.customRequest("stackTrace", { threadId: t.id });
        const top = stack.stackFrames.find((f) => f.source && f.source.path && f.source.path.endsWith("main.vx"));
        if (top) return top;
      }
    } catch {
      return undefined;
    }
    return undefined;
  }, 90000);
  assert.equal(frame.line, 15);
  const scopes = await session.customRequest("scopes", { frameId: frame.id });
  const variables = await session.customRequest("variables", { variablesReference: scopes.scopes[0].variablesReference });
  const counter = variables.variables.find((v) => v.name === "counter");
  assert.ok(counter, `counter is shown, got ${variables.variables.map((v) => v.name)}`);
  await vscode.debug.stopDebugging(session);
  vscode.debug.removeBreakpoints(vscode.debug.breakpoints);
}, true);

test("debugs one test", async () => {
  const file = path.join(root, "main_test.vx");
  const location = new vscode.Location(vscode.Uri.file(file), new vscode.Position(1, 0));
  vscode.debug.addBreakpoints([new vscode.SourceBreakpoint(location)]);
  await until("the earlier session to end", () => !vscode.debug.activeDebugSession);
  await vscode.commands.executeCommand("vex.debugTest", file, "greets by name");
  const session = await until("the session", () => {
    const active = vscode.debug.activeDebugSession;
    return active && active.configuration.test !== undefined ? active : undefined;
  });
  const frame = await until("the breakpoint", async () => {
    try {
      const threads = await session.customRequest("threads");
      for (const t of threads.threads) {
        const stack = await session.customRequest("stackTrace", { threadId: t.id });
        const top = stack.stackFrames.find((f) => f.source && f.source.path && f.source.path.endsWith("main_test.vx"));
        if (top) return top;
      }
    } catch {
      return undefined;
    }
    return undefined;
  }, 90000);
  assert.equal(frame.line, 2);
  await vscode.debug.stopDebugging(session);
  vscode.debug.removeBreakpoints(vscode.debug.breakpoints);
}, true);

exports.run = async function run() {
  const vex = hasVex();
  let failed = 0;
  for (const t of tests) {
    if (t.needsVex && !vex) {
      console.log(`- ${t.name} (skipped: vex isn't on the PATH)`);
      continue;
    }
    dapLog.length = 0;
    try {
      await t.run();
      console.log(`✓ ${t.name}`);
    } catch (err) {
      failed++;
      console.log(`✗ ${t.name}\n  ${err && err.stack ? err.stack : err}`);
      if (dapLog.length > 0) {
        // The test polls with threads and stackTrace; those are left out.
        const polls = /"command":"(threads|stackTrace)"/;
        const kept = dapLog.filter((l) => !polls.test(l));
        console.log(`  --- debug adapter messages (${kept.length} of ${dapLog.length}, polls left out)\n  ${kept.join("\n  ")}`);
      }
    }
  }
  if (failed > 0) throw new Error(`${failed} integration test${failed === 1 ? "" : "s"} failed`);
};
