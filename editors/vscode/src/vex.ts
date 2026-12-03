import { execFile } from "node:child_process";
import * as fs from "node:fs";
import * as os from "node:os";
import * as path from "node:path";
import * as vscode from "vscode";

const exeName = process.platform === "win32" ? "vex.exe" : "vex";
let found: string | undefined;

/** Returns [p] with a leading `~` replaced by the home folder. */
function expandHome(p: string): string {
  if (p === "~" || p.startsWith("~/") || p.startsWith("~\\")) return path.join(os.homedir(), p.slice(1));
  return p;
}

/** Returns the folders where installers put `vex`, for editors started without the shell's PATH. */
function installFolders(): string[] {
  const home = os.homedir();
  if (process.platform === "win32") {
    const local = process.env.LOCALAPPDATA ?? path.join(home, "AppData", "Local");
    return [path.join(local, "Programs", "vex", "bin"), path.join(home, "vex", "bin"), path.join(home, "scoop", "shims")];
  }
  return [
    "/opt/homebrew/bin",
    "/usr/local/bin",
    "/home/linuxbrew/.linuxbrew/bin",
    path.join(home, ".vex", "bin"),
    path.join(home, ".local", "bin"),
    path.join(home, "vex", "bin"),
    "/usr/local/vex/bin",
  ];
}

/** Reports whether [file] is a file that can be run. */
function runnable(file: string): boolean {
  try {
    fs.accessSync(file, fs.constants.X_OK);
    return fs.statSync(file).isFile();
  } catch {
    return false;
  }
}

/**
 * Returns the `vex` executable: the `vex.path` setting, or the first `vex`
 * found on the PATH and in the folders installers use, or plain `vex`.
 */
export function vexPath(): string {
  const configured = vscode.workspace.getConfiguration("vex").get<string>("path", "").trim();
  if (configured !== "") {
    const p = expandHome(configured);
    // The setting may name the SDK folder instead of the executable inside it.
    for (const candidate of [path.join(p, "bin", exeName), path.join(p, exeName)]) {
      if (runnable(candidate)) return candidate;
    }
    return p;
  }
  if (found !== undefined) return found;
  const folders = [...(process.env.PATH ?? "").split(path.delimiter), ...installFolders()];
  for (const folder of folders) {
    if (folder === "") continue;
    const candidate = path.join(folder, exeName);
    if (runnable(candidate)) {
      found = candidate;
      return candidate;
    }
  }
  return "vex";
}

/** Forgets the `vex` found earlier, so that the next [vexPath] looks again. */
export function forgetVex(): void {
  found = undefined;
}

/** Returns the environment for `vex`: the editor's own, with the `vex.env` setting on top. */
export function vexEnv(): NodeJS.ProcessEnv {
  const extra = vscode.workspace.getConfiguration("vex").get<Record<string, string>>("env", {});
  return { ...process.env, ...extra };
}

/** The outcome of running `vex` to its end. */
export interface VexOutput {
  /** Whether `vex` started and exited with status 0. */
  ok: boolean;
  stdout: string;
  stderr: string;
  /** Why `vex` couldn't be started, when it couldn't. */
  startError?: string;
}

/** Runs `vex` with [args] in [cwd] and returns what it printed. */
export function execVex(args: string[], cwd?: string, timeout = 120000): Promise<VexOutput> {
  return new Promise((resolve) => {
    execFile(
      vexPath(),
      args,
      { cwd, timeout, env: vexEnv(), maxBuffer: 64 * 1024 * 1024 },
      (err, stdout, stderr) => {
        const missing = err && (err as NodeJS.ErrnoException).code === "ENOENT";
        resolve({ ok: !err, stdout, stderr, startError: missing ? err.message : undefined });
      },
    );
  });
}

/** Reports whether `vex help <command>` succeeds, so that [command] exists in this `vex`. */
export async function hasCommand(command: string): Promise<boolean> {
  return (await execVex(["help", command], undefined, 10000)).ok;
}

/** Returns the version `vex version` prints, such as `0.1.0`, or nothing when `vex` can't be run. */
export async function vexVersion(): Promise<string | undefined> {
  const out = await execVex(["version"], undefined, 10000);
  if (!out.ok) return undefined;
  return out.stdout.trim().replace(/^vex\s+/, "");
}

/** Shows that `vex` couldn't be started, with buttons to install it or to set `vex.path`. */
export async function showMissingVex(detail?: string): Promise<void> {
  const vex = vexPath();
  const install = "Install Vex";
  const settings = "Set vex.path";
  const where = vex === "vex" ? "on the PATH" : `at ${vex}`;
  const choice = await vscode.window.showErrorMessage(
    `Vex: couldn't start vex ${where}${detail ? `: ${detail}` : ""}. Install Vex or set vex.path.`,
    install,
    settings,
  );
  if (choice === install) {
    await vscode.env.openExternal(vscode.Uri.parse("https://vexlang.org/install"));
  } else if (choice === settings) {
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

/**
 * Returns the project a command should work on: the one around [uri] or the
 * active editor, or else the first workspace folder.
 */
export function activeProject(uri?: vscode.Uri): string | undefined {
  const file = uri?.fsPath ?? vscode.window.activeTextEditor?.document.uri.fsPath;
  if (file) {
    const isFolder = fs.existsSync(file) && fs.statSync(file).isDirectory();
    const root = projectRoot(isFolder ? file : path.dirname(file));
    if (root) return root;
  }
  const folder = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
  if (!folder) return undefined;
  return projectRoot(folder) ?? folder;
}
