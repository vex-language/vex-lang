import { spawn } from "node:child_process";
import * as path from "node:path";
import * as vscode from "vscode";
import { debugTest } from "./debug";
import { findTests, parseResults, TestResult } from "./testParse";
import { projectRoot, vexEnv, vexPath } from "./vex";

const exclude = "**/{node_modules,.git,build,out}/**";

/** Lists the test blocks of the workspace in the Testing view and runs them with `vex test`. */
export class VexTests implements vscode.Disposable {
  private readonly controller = vscode.tests.createTestController("vex", "Vex Tests");
  private readonly disposables: vscode.Disposable[] = [this.controller];
  // How each test ended in the last run, by name.
  private readonly outcomes = new Map<string, string>();

  constructor() {
    this.controller.resolveHandler = async (item) => {
      if (!item) await this.discover();
    };
    this.controller.refreshHandler = () => this.discover();
    this.controller.createRunProfile(
      "Run",
      vscode.TestRunProfileKind.Run,
      (request, token) => this.run(request, token),
      true,
    );
    this.controller.createRunProfile(
      "Debug",
      vscode.TestRunProfileKind.Debug,
      (request, token) => this.debug(request, token),
      true,
    );

    const watcher = vscode.workspace.createFileSystemWatcher("**/*.vx");
    watcher.onDidCreate((uri) => this.updateFromDisk(uri));
    watcher.onDidChange((uri) => this.updateFromDisk(uri));
    watcher.onDidDelete((uri) => this.controller.items.delete(uri.toString()));
    this.disposables.push(
      watcher,
      vscode.workspace.onDidOpenTextDocument((doc) => this.updateFromDocument(doc)),
      vscode.workspace.onDidChangeTextDocument((e) => this.updateFromDocument(e.document)),
    );
    for (const doc of vscode.workspace.textDocuments) this.updateFromDocument(doc);
  }

  /** Finds the tests of every .vx file in the workspace. */
  private async discover(): Promise<void> {
    const files = await vscode.workspace.findFiles("**/*.vx", exclude);
    await Promise.all(files.map((uri) => this.updateFromDisk(uri)));
  }

  private async updateFromDisk(uri: vscode.Uri): Promise<void> {
    const open = vscode.workspace.textDocuments.find((d) => d.uri.toString() === uri.toString());
    if (open) {
      this.updateFromDocument(open);
      return;
    }
    try {
      const bytes = await vscode.workspace.fs.readFile(uri);
      this.update(uri, new TextDecoder().decode(bytes));
    } catch {
      this.controller.items.delete(uri.toString());
    }
  }

  private updateFromDocument(doc: vscode.TextDocument): void {
    if (doc.languageId === "vex" && doc.uri.scheme === "file") this.update(doc.uri, doc.getText());
  }

  /** Replaces the test items of the file at [uri] with the tests found in [text]. */
  private update(uri: vscode.Uri, text: string): void {
    const tests = findTests(text);
    if (tests.length === 0) {
      this.controller.items.delete(uri.toString());
      return;
    }
    let file = this.controller.items.get(uri.toString());
    if (!file) {
      file = this.controller.createTestItem(uri.toString(), vscode.workspace.asRelativePath(uri), uri);
      this.controller.items.add(file);
    }
    const seen = new Set<string>();
    const children: vscode.TestItem[] = [];
    for (const t of tests) {
      const id = `${uri.toString()}#${t.name}`;
      if (seen.has(id)) continue;
      seen.add(id);
      const item = file.children.get(id) ?? this.controller.createTestItem(id, t.name, uri);
      item.range = new vscode.Range(t.line, t.column, t.line, t.column + 4);
      children.push(item);
    }
    file.children.replace(children);
  }

  /** Runs the tests of [request], one `vex test` per file, or per test when only some of a file's are wanted. */
  private async run(request: vscode.TestRunRequest, token: vscode.CancellationToken): Promise<void> {
    const run = this.controller.createTestRun(request);
    const excluded = new Set((request.exclude ?? []).map((t) => t.id));
    const roots: vscode.TestItem[] = [];
    if (request.include) {
      roots.push(...request.include);
    } else {
      this.controller.items.forEach((item) => roots.push(item));
    }

    const jobs: { uri: vscode.Uri; tests: vscode.TestItem[]; filter?: string }[] = [];
    for (const item of roots) {
      if (excluded.has(item.id) || !item.uri) continue;
      if (item.parent) {
        jobs.push({ uri: item.uri, tests: [item], filter: item.label });
        continue;
      }
      const tests: vscode.TestItem[] = [];
      item.children.forEach((t) => {
        if (!excluded.has(t.id)) tests.push(t);
      });
      if (tests.length === item.children.size) {
        jobs.push({ uri: item.uri, tests });
      } else {
        for (const t of tests) jobs.push({ uri: item.uri, tests: [t], filter: t.label });
      }
    }

    // Several jobs of one project become a single run of the whole project.
    const merged: typeof jobs = [];
    const byProject = new Map<string, (typeof jobs)[number]>();
    for (const job of jobs) {
      const project = projectRoot(path.dirname(job.uri.fsPath));
      const first = project ? byProject.get(project) : undefined;
      if (first) {
        first.tests.push(...job.tests);
        first.filter = undefined;
      } else {
        merged.push(job);
        if (project) byProject.set(project, job);
      }
    }
    jobs.length = 0;
    jobs.push(...merged);

    for (const job of jobs) for (const t of job.tests) run.enqueued(t);
    for (const job of jobs) {
      if (token.isCancellationRequested) break;
      for (const t of job.tests) run.started(t);
      await this.runJob(run, job.uri, job.tests, job.filter, token);
    }
    run.end();
  }

  /** Debugs the tests of [request]: one session per file, or per test when single tests are picked. */
  private async debug(request: vscode.TestRunRequest, token: vscode.CancellationToken): Promise<void> {
    const run = this.controller.createTestRun(request);
    const roots: vscode.TestItem[] = [];
    if (request.include) {
      roots.push(...request.include);
    } else {
      this.controller.items.forEach((item) => roots.push(item));
    }
    for (const item of roots) {
      if (token.isCancellationRequested || !item.uri) break;
      const tests: vscode.TestItem[] = [];
      if (item.parent) tests.push(item);
      else item.children.forEach((t) => tests.push(t));
      for (const t of tests) run.started(t);
      const output: string[] = [];
      const tracker = vscode.debug.registerDebugAdapterTrackerFactory("vex", {
        createDebugAdapterTracker: () => ({
          onDidSendMessage: (m: { type?: string; event?: string; body?: { output?: string } }) => {
            if (m.type === "event" && m.event === "output" && m.body?.output) output.push(m.body.output);
          },
        }),
      });
      const ended = new Promise<void>((resolve) => {
        const sub = vscode.debug.onDidTerminateDebugSession((session) => {
          if (session.configuration.program === item.uri?.fsPath) {
            sub.dispose();
            resolve();
          }
        });
        token.onCancellationRequested(() => {
          sub.dispose();
          resolve();
        });
      });
      const started = await debugTest(item.uri.fsPath, item.parent ? item.label : "", { testRun: run });
      if (started) await ended;
      tracker.dispose();
      const text = output.join("");
      run.appendOutput(text.replace(/\r?\n/g, "\r\n"));
      const results = new Map<string, TestResult>();
      for (const r of parseResults(text)) results.set(r.name, r);
      for (const t of tests) {
        const r = results.get(t.label);
        if (!started) run.errored(t, new vscode.TestMessage("the debugger didn't start"));
        else if (!r) run.skipped(t);
        else if (r.passed) run.passed(t);
        else run.failed(t, new vscode.TestMessage(r.output.join("\n") || "failed"));
      }
    }
    run.end();
  }

  /**
   * Runs every test of the workspace as the Testing view does and returns
   * each one's outcome by name, for the extension's own tests.
   */
  async runAllForTest(): Promise<Record<string, string>> {
    await this.discover();
    this.outcomes.clear();
    await this.run(new vscode.TestRunRequest(), new vscode.CancellationTokenSource().token);
    return Object.fromEntries(this.outcomes);
  }

  private async runJob(
    run: vscode.TestRun,
    uri: vscode.Uri,
    tests: vscode.TestItem[],
    filter: string | undefined,
    token: vscode.CancellationToken,
  ): Promise<void> {
    const file = uri.fsPath;
    // A file of a project is tested through the project, so that it sees the rest of its module.
    const project = projectRoot(path.dirname(file));
    const cwd = project ?? path.dirname(file);
    const timeout = vscode.workspace.getConfiguration("vex").get<number>("test.timeout", 30);
    const args = [
      "test",
      project ?? file,
      ...(filter !== undefined ? ["-filter", filter] : []),
      ...(timeout !== 30 ? ["-timeout", String(timeout)] : []),
    ];
    const started = Date.now();
    const { output, error } = await runVex(args, cwd, token);
    const duration = Date.now() - started;
    run.appendOutput(output.replace(/\r?\n/g, "\r\n"));

    const results = new Map<string, TestResult>();
    for (const r of parseResults(output)) results.set(r.name, r);
    for (const item of tests) {
      const r = results.get(item.label);
      this.outcomes.set(item.label, token.isCancellationRequested ? "skipped" : !r ? "errored" : r.passed ? "passed" : "failed");
      if (token.isCancellationRequested) {
        run.skipped(item);
      } else if (!r) {
        const why = error ?? (output.trim() || "the test didn't run");
        run.errored(item, new vscode.TestMessage(why));
      } else if (r.passed) {
        run.passed(item, duration);
      } else {
        const message = new vscode.TestMessage(r.output.join("\n") || "failed");
        if (r.location) {
          const where = vscode.Uri.file(path.resolve(cwd, r.location.file));
          message.location = new vscode.Location(where, new vscode.Position(r.location.line - 1, 0));
        } else if (item.uri && item.range) {
          message.location = new vscode.Location(item.uri, item.range);
        }
        run.failed(item, message, duration);
      }
    }
  }

  dispose(): void {
    for (const d of this.disposables) d.dispose();
  }
}

/** Runs `vex` with [args] in [cwd], returning its standard output and error together. */
function runVex(
  args: string[],
  cwd: string,
  token: vscode.CancellationToken,
): Promise<{ output: string; error?: string }> {
  return new Promise((resolve) => {
    const vex = vexPath();
    const child = spawn(vex, args, { cwd, env: vexEnv() });
    let output = "";
    child.stdout.setEncoding("utf8").on("data", (s: string) => (output += s));
    child.stderr.setEncoding("utf8").on("data", (s: string) => (output += s));
    const cancel = token.onCancellationRequested(() => child.kill());
    child.on("error", (err) => {
      cancel.dispose();
      resolve({ output, error: `couldn't start ${vex}: ${err.message}. Install Vex or set vex.path.` });
    });
    child.on("close", () => {
      cancel.dispose();
      resolve({ output });
    });
  });
}
