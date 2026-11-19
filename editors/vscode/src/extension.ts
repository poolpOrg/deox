// The client side of `aljuna lsp`: start the server on standard input
// and output for .aj files, and stop it with the window. Everything the
// editor shows (diagnostics, hover, definitions, references, the
// outline, completion, formatting) comes from the server.
import * as vscode from "vscode";
import { LanguageClient, LanguageClientOptions, ServerOptions } from "vscode-languageclient/node";

let client: LanguageClient | undefined;

function start(): LanguageClient {
  const command = vscode.workspace.getConfiguration("aljuna").get<string>("path", "aljuna");
  const server: ServerOptions = { command, args: ["lsp"] };
  const options: LanguageClientOptions = {
    documentSelector: [{ scheme: "file", language: "aljuna" }],
  };
  const c = new LanguageClient("aljuna", "aljunalang", server, options);
  // start() rejects when the command cannot be run; say how to fix it.
  c.start().catch((err: unknown) => {
    void vscode.window.showErrorMessage(
      `aljunalang: could not start "${command} lsp" (${String(err)}). Install aljuna or set aljuna.path.`,
    );
  });
  return c;
}

export function activate(context: vscode.ExtensionContext): void {
  client = start();
  context.subscriptions.push(
    vscode.commands.registerCommand("aljuna.restartServer", async () => {
      await client?.stop().catch(() => undefined);
      client = start();
    }),
  );
}

export function deactivate(): Thenable<void> | undefined {
  return client?.stop();
}
