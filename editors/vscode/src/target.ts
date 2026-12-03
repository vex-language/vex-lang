import * as fs from "node:fs";
import * as path from "node:path";
import * as vscode from "vscode";
import { isAppProject, vexUiExtension } from "./app";
import { activeProject } from "./vex";

/** Where Run starts the program: this computer, or a board reached over SSH. */
export type RunTarget = { kind: "local" } | { kind: "board"; host: string; system: string };

const stateKey = "vex.runTarget";
const boardsKey = "vex.boards";
const boardSystems = ["linux-arm64", "linux-armv7", "linux-x64"];

/** Returns the board the `[deploy]` section of [project]'s package.toml names, if any. */
export function projectBoard(project: string | undefined): { host: string; system: string } | undefined {
  if (!project) return undefined;
  let text: string;
  try {
    text = fs.readFileSync(path.join(project, "package.toml"), "utf8");
  } catch {
    return undefined;
  }
  const section = /^\s*\[deploy\]\s*$([\s\S]*?)(?=^\s*\[|(?![\s\S]))/m.exec(text);
  if (!section) return undefined;
  const value = (key: string): string | undefined =>
    new RegExp(`^\\s*${key}\\s*=\\s*"([^"]*)"`, "m").exec(section[1])?.[1];
  const host = value("host");
  if (!host) return undefined;
  const dir = value("dir");
  return { host: dir ? `${host}:${dir}` : host, system: value("target") ?? "linux-arm64" };
}

/**
 * Reports whether the Vex UI extension runs the project around [uri] or the
 * active editor, so that this extension leaves its run target and its Run
 * and Debug lenses for `main` out.
 */
export function appRunsElsewhere(uri?: vscode.Uri): boolean {
  return vscode.extensions.getExtension(vexUiExtension) !== undefined && isAppProject(activeProject(uri));
}

/** Keeps the run target of the workspace and shows it in the status bar. */
export class RunTargets implements vscode.Disposable {
  private readonly item = vscode.window.createStatusBarItem("vex.target", vscode.StatusBarAlignment.Right, 89);
  private readonly disposables: vscode.Disposable[];

  constructor(private readonly state: vscode.Memento) {
    this.item.name = "Vex Run Target";
    this.item.command = "vex.selectTarget";
    this.disposables = [
      this.item,
      vscode.window.onDidChangeActiveTextEditor(() => this.show()),
      vscode.extensions.onDidChange(() => this.show()),
    ];
    this.show();
  }

  /** The target Run uses. */
  get current(): RunTarget {
    return this.state.get<RunTarget>(stateKey, { kind: "local" });
  }

  /** Sets the target Run uses. */
  async set(target: RunTarget): Promise<void> {
    await this.state.update(stateKey, target);
    this.show();
  }

  /** Lets the user pick this computer or a board, or add a board. */
  async select(): Promise<void> {
    type Item = vscode.QuickPickItem & { target?: RunTarget; add?: boolean };
    const items: Item[] = [
      { label: "$(device-desktop) This computer", description: "vex run", target: { kind: "local" } },
    ];
    const seen = new Set<string>();
    const board = projectBoard(activeProject());
    const known = [...(board ? [board] : []), ...this.state.get<{ host: string; system: string }[]>(boardsKey, [])];
    for (const b of known) {
      if (seen.has(b.host)) continue;
      seen.add(b.host);
      items.push({
        label: `$(circuit-board) ${b.host}`,
        description: `${b.system}, over SSH${b === board ? ", from package.toml" : ""}`,
        target: { kind: "board", host: b.host, system: b.system },
      });
    }
    items.push({ label: "", kind: vscode.QuickPickItemKind.Separator }, { label: "$(add) Add a board...", add: true });
    const picked = await vscode.window.showQuickPick(items, {
      title: "Vex Run Target",
      placeHolder: "Where Run starts the program",
    });
    if (!picked) return;
    if (picked.target) {
      await this.set(picked.target);
      return;
    }
    const host = await vscode.window.showInputBox({
      title: "Add a Board",
      prompt: "The board, as user@host, with an optional :folder",
      placeHolder: "pi@raspberrypi.local:/home/pi/apps",
      validateInput: (v) => (v.trim() === "" ? "Type the board's address" : undefined),
    });
    if (!host) return;
    const system = await vscode.window.showQuickPick(boardSystems, { title: "The board's system" });
    if (!system) return;
    const added = { host: host.trim(), system };
    const boards = this.state.get<{ host: string; system: string }[]>(boardsKey, []).filter((b) => b.host !== added.host);
    await this.state.update(boardsKey, [...boards, added]);
    await this.set({ kind: "board", ...added });
  }

  private show(): void {
    const t = this.current;
    this.item.text = t.kind === "local" ? "$(device-desktop) This computer" : `$(circuit-board) ${t.host}`;
    this.item.tooltip =
      t.kind === "local"
        ? "Run starts the program on this computer. Click to pick a board."
        : `Run builds for ${t.system}, copies the program to ${t.host} and runs it there. Click to change.`;
    const elsewhere = appRunsElsewhere();
    void vscode.commands.executeCommand("setContext", "vex.appRunsElsewhere", elsewhere);
    if (vscode.window.activeTextEditor?.document.languageId === "vex" && !elsewhere) this.item.show();
    else this.item.hide();
  }

  dispose(): void {
    for (const d of this.disposables) d.dispose();
  }
}
