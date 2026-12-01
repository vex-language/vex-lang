import { execFile } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import * as vscode from "vscode";

/** Returns the `vex` executable from the `vex.path` setting, or `vex` to look it up on the PATH. */
export function vexPath(): string {
  const configured = vscode.workspace.getConfiguration("vex").get<string>("path", "").trim();
  if (configured === "") return "vex";
  if (configured === "~" || configured.startsWith("~/") || configured.startsWith("~\\")) {
    return path.join(os.homedir(), configured.slice(1));
  }
  return configured;
}

/** Reports whether `vex help <command>` succeeds, so that [command] exists in this `vex`. */
export function hasCommand(vex: string, command: string): Promise<boolean> {
  return new Promise((resolve) => {
    execFile(vex, ["help", command], { timeout: 10000 }, (err) => resolve(!err));
  });
}

/** Shows that `vex` couldn't be started, with a button that opens the `vex.path` setting. */
export async function showMissingVex(vex: string, detail?: string): Promise<void> {
  const open = "Open Settings";
  const where = vex === "vex" ? "on the PATH" : `at ${vex}`;
  const choice = await vscode.window.showErrorMessage(
    `Vex: couldn't start vex ${where}${detail ? `: ${detail}` : ""}. Install Vex or set vex.path.`,
    open,
  );
  if (choice === open) {
    await vscode.commands.executeCommand("workbench.action.openSettings", "vex.path");
  }
}

/** Returns the nearest folder at or above [dir] that holds a `package.toml`, if any. */
export function projectRoot(dir: string): string | undefined {
  for (let d = dir; ; ) {
    if (fs.existsSync(path.join(d, "package.toml"))) return d;
    const parent = path.dirname(d);
    if (parent === d) return undefined;
    d = parent;
  }
}

/** Returns what `vex run` and `vex dap` should get for [file]: its project folder, or the file itself. */
export function runTarget(file: string): string {
  return projectRoot(path.dirname(file)) ?? file;
}

/** Returns the Vex document in the active editor, saving it first when it has changes. */
export async function activeVexFile(): Promise<string | undefined> {
  const doc = vscode.window.activeTextEditor?.document;
  if (!doc || doc.languageId !== "vex" || doc.uri.scheme !== "file") {
    void vscode.window.showWarningMessage("Vex: open a .vx file first.");
    return undefined;
  }
  if (doc.isDirty) await doc.save();
  return doc.uri.fsPath;
}
