const vscode = require("vscode");
const path = require("path");
const { execFileSync } = require("child_process");

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function until(probe, ms = 60000) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    const v = await probe();
    if (v) return v;
    await sleep(250);
  }
  throw new Error("timed out");
}
const shot = (name) => execFileSync("import", ["-window", "root", path.join(process.env.SHOTS, name)]);

exports.run = async function run() {
  const root = vscode.workspace.workspaceFolders[0].uri.fsPath;
  const main = await vscode.workspace.openTextDocument(path.join(root, "main.vx"));
  const editor = await vscode.window.showTextDocument(main);
  await vscode.commands.executeCommand("workbench.action.closeSidebar");
  await vscode.commands.executeCommand("workbench.action.closePanel");
  await until(async () => {
    const h = await vscode.commands.executeCommand("vscode.executeInlayHintProvider", main.uri, new vscode.Range(0, 0, main.lineCount, 0));
    return h && h.length > 0;
  });
  await editor.edit((e) => e.insert(main.lineAt(16).range.end, '\n    let total: int = "three"'));
  await until(() => vscode.languages.getDiagnostics(main.uri).length > 0);
  await vscode.commands.executeCommand("workbench.actions.view.problems");
  await vscode.window.showTextDocument(main);
  editor.selection = new vscode.Selection(14, 14, 14, 14);
  await sleep(1500);
  await vscode.commands.executeCommand("editor.action.showHover");
  await sleep(3000);
  shot("screenshot-editor.png");
  await vscode.commands.executeCommand("undo");
  await main.save();
  await vscode.commands.executeCommand("workbench.action.closePanel");

  vscode.debug.addBreakpoints([new vscode.SourceBreakpoint(new vscode.Location(main.uri, new vscode.Position(15, 0)))]);
  await vscode.debug.startDebugging(vscode.workspace.workspaceFolders[0], { type: "vex", request: "launch", name: "Debug main", program: root });
  const session = await until(() => vscode.debug.activeDebugSession);
  await until(async () => {
    try {
      const threads = await session.customRequest("threads");
      for (const t of threads.threads) {
        const stack = await session.customRequest("stackTrace", { threadId: t.id });
        if (stack.stackFrames.some((f) => f.source && f.source.path && f.source.path.endsWith("main.vx"))) return true;
      }
    } catch {
      return false;
    }
    return false;
  }, 120000);
  await vscode.commands.executeCommand("workbench.view.debug");
  await sleep(4000);
  shot("screenshot-debug.png");
  await vscode.debug.stopDebugging(session);
};
