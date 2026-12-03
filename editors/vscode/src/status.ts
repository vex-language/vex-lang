import * as vscode from "vscode";
import { vexPath, vexVersion } from "./vex";

/** Shows the Vex version in the status bar while a Vex file is open, and opens the commands when clicked. */
export class VexStatus implements vscode.Disposable {
  private readonly item = vscode.window.createStatusBarItem("vex.status", vscode.StatusBarAlignment.Right, 90);
  private readonly language = vscode.languages.createLanguageStatusItem("vex.sdk", { language: "vex" });
  private readonly disposables: vscode.Disposable[];

  constructor() {
    this.item.name = "Vex";
    this.item.command = "vex.showCommands";
    this.language.name = "Vex SDK";
    this.language.command = { title: "Commands", command: "vex.showCommands" };
    this.disposables = [
      this.item,
      this.language,
      vscode.window.onDidChangeActiveTextEditor(() => this.show()),
    ];
    if (vscode.workspace.isTrusted) void this.refresh();
  }

  /** Reads the version again, after the `vex.path` setting changed. */
  async refresh(): Promise<void> {
    if (!vscode.workspace.isTrusted) return;
    const version = await vexVersion();
    if (version === undefined) {
      this.item.text = "$(warning) Vex";
      this.item.tooltip = "vex wasn't found. Click for commands, or set vex.path.";
      this.item.backgroundColor = new vscode.ThemeColor("statusBarItem.warningBackground");
      this.language.text = "vex not found";
      this.language.detail = "Install Vex or set vex.path";
      this.language.severity = vscode.LanguageStatusSeverity.Warning;
    } else {
      this.item.text = `Vex ${version}`;
      this.item.tooltip = new vscode.MarkdownString(`Vex ${version}\n\n\`${vexPath()}\`\n\nClick for commands.`);
      this.item.backgroundColor = undefined;
      this.language.text = `Vex ${version}`;
      this.language.detail = vexPath();
      this.language.severity = vscode.LanguageStatusSeverity.Information;
    }
    this.show();
  }

  private show(): void {
    if (vscode.window.activeTextEditor?.document.languageId === "vex") this.item.show();
    else this.item.hide();
  }

  dispose(): void {
    for (const d of this.disposables) d.dispose();
  }
}
