// The client side of `deox lsp`: start the server on standard input
// and output for .dx files, and stop it with the window. Everything the
// editor shows (diagnostics, hover, definitions, references, rename,
// the outline, completion, signatures, code actions, inlay hints,
// semantic colours, folding, formatting) comes from the server.
import * as vscode from "vscode";
import { LanguageClient, LanguageClientOptions, ServerOptions } from "vscode-languageclient/node";

let client: LanguageClient | undefined;

// What the server is told of the settings: the target, as it reads it.
function settings(): { target: string } {
  return { target: vscode.workspace.getConfiguration("deox").get<string>("target", "") };
}

function start(): LanguageClient {
  const command = vscode.workspace.getConfiguration("deox").get<string>("path", "deox");
  const server: ServerOptions = { command, args: ["lsp"] };
  const options: LanguageClientOptions = {
    documentSelector: [{ scheme: "file", language: "deox" }],
    initializationOptions: settings(),
    // A change under "deox" is sent as workspace/didChangeConfiguration.
    synchronize: { configurationSection: "deox" },
  };
  const c = new LanguageClient("deox", "deoxlang", server, options);
  // start() rejects when the command cannot be run; say how to fix it.
  c.start().catch((err: unknown) => {
    void vscode.window.showErrorMessage(
      `deoxlang: could not start "${command} lsp" (${String(err)}). Install deox or set deox.path.`,
    );
  });
  return c;
}

// deox.inlayHints is the editor's own setting, for this language.
async function applyInlayHints(): Promise<void> {
  const on = vscode.workspace.getConfiguration("deox").get<boolean>("inlayHints", true);
  const editor = vscode.workspace.getConfiguration("editor", { languageId: "deox" });
  const inspected = editor.inspect<string>("inlayHints.enabled");
  // Leave alone what the user set for the language themselves.
  if (inspected?.globalLanguageValue !== undefined || inspected?.workspaceLanguageValue !== undefined) {
    return;
  }
  if (!on) {
    await editor.update("inlayHints.enabled", "off", vscode.ConfigurationTarget.Global, true);
  }
}

export function activate(context: vscode.ExtensionContext): void {
  client = start();
  void applyInlayHints();
  context.subscriptions.push(
    vscode.commands.registerCommand("deox.restartServer", async () => {
      await client?.stop().catch(() => undefined);
      client = start();
    }),
    vscode.workspace.onDidChangeConfiguration(async (e) => {
      if (e.affectsConfiguration("deox.path")) {
        await client?.stop().catch(() => undefined);
        client = start();
      }
      if (e.affectsConfiguration("deox.inlayHints")) {
        await applyInlayHints();
      }
    }),
  );
}

export function deactivate(): Thenable<void> | undefined {
  return client?.stop();
}
