import * as vscode from "vscode";
import { LanguageClient, LanguageClientOptions, ServerOptions } from "vscode-languageclient/node";
import { showMissingVex, vexEnv, vexPath } from "./vex";

/** Starts and stops the language server, `vex lsp`. */
export class Server implements vscode.Disposable {
  private client: LanguageClient | undefined;
  private readonly output = vscode.window.createOutputChannel("Vex Language Server", { log: true });

  /** Starts the server unless the `vex.server.enabled` setting turns it off. */
  async start(): Promise<void> {
    if (!vscode.workspace.isTrusted || this.client) return;
    if (!vscode.workspace.getConfiguration("vex").get<boolean>("server.enabled", true)) return;
    const vex = vexPath();
    // No transport is set, since a stdio transport would add a --stdio argument that `vex lsp` rejects.
    const serverOptions: ServerOptions = { command: vex, args: ["lsp"], options: { env: vexEnv() } };
    const clientOptions: LanguageClientOptions = {
      documentSelector: [
        { scheme: "file", language: "vex" },
        { scheme: "untitled", language: "vex" },
      ],
      outputChannel: this.output,
      synchronize: {
        fileEvents: vscode.workspace.createFileSystemWatcher("**/{*.vx,package.toml}"),
      },
    };
    this.client = new LanguageClient("vex", "Vex Language Server", serverOptions, clientOptions);
    try {
      await this.client.start();
    } catch (err) {
      this.client = undefined;
      await showMissingVex(err instanceof Error ? err.message : String(err));
    }
  }

  /** Stops the server if it runs. */
  async stop(): Promise<void> {
    const client = this.client;
    this.client = undefined;
    if (client) await client.stop().catch(() => undefined);
  }

  /** Stops the server and starts it again, picking up changed settings. */
  async restart(): Promise<void> {
    await this.stop();
    await this.start();
  }

  /** The client of the running server, if it runs. */
  get languageClient(): LanguageClient | undefined {
    return this.client;
  }

  /** Reports whether the running server lists a file's declarations itself. */
  get hasOutline(): boolean {
    return Boolean(this.client?.initializeResult?.capabilities.documentSymbolProvider);
  }

  /** Shows what the server logged. */
  showOutput(): void {
    this.output.show();
  }

  dispose(): void {
    void this.stop();
    this.output.dispose();
  }
}
