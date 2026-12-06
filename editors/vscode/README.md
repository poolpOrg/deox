# deox for VS Code

Syntax highlighting for `.dx` files, bracket matching, comment toggling
and indentation, and a client that starts `deox lsp`: diagnostics as
you type, hover, go to definition and to a value's type, references
across the workspace, rename, the outline and workspace symbols,
completion, signature help, quick fixes for the compiler's mechanical
errors, inlay hints, semantic colours, folding, and formatting of a
file or a selection.

It is not published to the marketplace. Build the `.vsix` and install
it from the file.

The extension is named `deox`. One installed under its earlier name
stays beside it: uninstall that one (`code --list-extensions` shows its
name), then install this one.

## Build and install

Node.js 18 or later and npm are needed to build; nothing from the build
is kept in the repository.

```sh
cd editors/vscode
npm install
npm run compile
npx vsce package
code --install-extension deox-0.1.0.vsix
```

`deox` must be on the `PATH` that VS Code sees, or set `deox.path`
to its full path in the settings. The command "deox: Restart the
language server" restarts it, for instance after installing a new
`deox`.

## Settings

| Setting | What it does |
| --- | --- |
| `deox.path` | the `deox` to run: a name on the `PATH`, or a full path |
| `deox.target` | the platform packages are checked for, `OS/ARCH` (`windows/amd64`): the files another system builds, by name suffix or `@build`, get diagnostics and navigation. Empty is this machine, or `DEOX_OS`/`DEOX_ARCH` |
| `deox.inlayHints` | inferred `let` types and parameter names in the text; off sets `editor.inlayHints.enabled` to `off` for `.dx` files |

The server's semantic tokens say what a name is (a parameter, a
variant, a method, a name of the standard library), which the TextMate
grammar cannot know. They use the protocol's standard token types, so a
theme colours them as it does for any language;
`semanticTokenScopes` in `package.json` gives the TextMate scopes a
theme without semantic rules falls back to. `"[deox]":
{"editor.semanticHighlighting.enabled": false}` turns them off.

"Organize Imports" removes the imports nothing uses; to do it on save:

```json
{
  "[deox]": { "editor.codeActionsOnSave": { "source.organizeImports": "explicit" } }
}
```

## Format on save

On by default for `.dx` files: the extension sets
`editor.formatOnSave` for the language, and formatting is the language
server's, which is what `deox fmt` writes. To turn it off:

```json
{
  "[deox]": { "editor.formatOnSave": false }
}
```

## What is in here

- `package.json`: the language id `deox`, the `.dx` extension, the
  grammar, the settings.
- `syntaxes/deox.tmLanguage.json`: the TextMate grammar. Reserved
  words are the lexer's (`internal/token/token.go`). The contextual
  words (`with from in link borrow default where`, and `type struct
  enum interface import`, which open a declaration) are keywords in
  one position each and ordinary names elsewhere, so each is matched
  with its surroundings: `in` after a `for`, `borrow` after `->`,
  `type` before the
  name it declares, and so on.
  F-strings are scoped as strings with their interpolations as code,
  nested braces and nested strings included.
- `language-configuration.json`: brackets, comments, indentation.
- `src/extension.ts`: the client: it starts the server, hands it the
  settings, and restarts it when `deox.path` changes.

To try a change without packaging, open this directory in VS Code and
press F5: a second window opens with the extension loaded.

After changing the grammar, check it against the compiler's lexer as
described in [editors/README.md](../README.md).
