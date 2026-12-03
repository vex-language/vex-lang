import * as vscode from "vscode";
import { findMains, outline, OutlineItem, OutlineKind } from "./outline";
import { appRunsElsewhere } from "./target";
import { findTests } from "./testParse";

const symbolKinds: Record<OutlineKind, vscode.SymbolKind> = {
  struct: vscode.SymbolKind.Struct,
  enum: vscode.SymbolKind.Enum,
  interface: vscode.SymbolKind.Interface,
  extension: vscode.SymbolKind.Namespace,
  typedef: vscode.SymbolKind.TypeParameter,
  function: vscode.SymbolKind.Function,
  method: vscode.SymbolKind.Method,
  operator: vscode.SymbolKind.Operator,
  property: vscode.SymbolKind.Property,
  constructor: vscode.SymbolKind.Constructor,
  field: vscode.SymbolKind.Field,
  case: vscode.SymbolKind.EnumMember,
  constant: vscode.SymbolKind.Constant,
  variable: vscode.SymbolKind.Variable,
  test: vscode.SymbolKind.Event,
};

/**
 * Lists a file's declarations for the Outline view, breadcrumbs, sticky scroll
 * and Go to Symbol, read from the text. It answers only while the language
 * server doesn't: when the server is off, or is a `vex` without an outline.
 */
export class VexSymbolProvider implements vscode.DocumentSymbolProvider {
  constructor(private readonly serverAnswers: () => boolean) {}

  provideDocumentSymbols(document: vscode.TextDocument): vscode.DocumentSymbol[] {
    if (this.serverAnswers()) return [];
    const text = document.getText();
    const names = findTests(text).map((t) => t.name);
    const convert = (item: OutlineItem): vscode.DocumentSymbol => {
      const line = document.lineAt(Math.min(item.line, document.lineCount - 1));
      const end = document.lineAt(Math.min(item.endLine, document.lineCount - 1));
      const range = new vscode.Range(line.range.start, end.range.end);
      const column = Math.min(item.column, line.text.length);
      const nameEnd = Math.min(column + item.name.length, line.text.length);
      const selection = new vscode.Range(item.line, column, item.line, Math.max(nameEnd, column));
      const symbol = new vscode.DocumentSymbol(
        item.name === "" ? "(unnamed)" : item.name,
        item.detail,
        symbolKinds[item.kind],
        range,
        range.contains(selection) ? selection : range,
      );
      symbol.children = item.children.map(convert);
      return symbol;
    };
    return outline(text, names).map(convert);
  }
}

/**
 * Shows Run and Debug above `fn main`, unless the Vex UI extension runs the
 * app, and Run Test and Debug Test above each test.
 */
export class VexCodeLensProvider implements vscode.CodeLensProvider {
  private readonly changed = new vscode.EventEmitter<void>();
  readonly onDidChangeCodeLenses = this.changed.event;

  /** Asks the editor to read the lenses again, after a setting changed. */
  refresh(): void {
    this.changed.fire();
  }

  provideCodeLenses(document: vscode.TextDocument): vscode.CodeLens[] {
    if (document.uri.scheme !== "file") return [];
    if (!vscode.workspace.getConfiguration("vex").get<boolean>("codeLens.enabled", true)) return [];
    const text = document.getText();
    const lenses: vscode.CodeLens[] = [];
    const mains = appRunsElsewhere(document.uri) ? [] : findMains(text);
    for (const main of mains) {
      const range = new vscode.Range(main.line, main.column, main.line, main.column + 2);
      lenses.push(
        new vscode.CodeLens(range, { title: "$(play) Run", command: "vex.run", tooltip: "Run this program" }),
        new vscode.CodeLens(range, { title: "$(debug-alt) Debug", command: "vex.debug", tooltip: "Debug this program" }),
      );
    }
    for (const test of findTests(text)) {
      const range = new vscode.Range(test.line, test.column, test.line, test.column + 4);
      lenses.push(
        new vscode.CodeLens(range, {
          title: "$(beaker) Run Test",
          command: "vex.runTest",
          arguments: [document.uri.fsPath, test.name],
          tooltip: "Run this test",
        }),
        new vscode.CodeLens(range, {
          title: "$(debug-alt) Debug Test",
          command: "vex.debugTest",
          arguments: [document.uri.fsPath, test.name],
          tooltip: "Debug this test",
        }),
      );
    }
    return lenses;
  }
}
