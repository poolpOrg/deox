# aljunalang for VS Code

Syntax highlighting for `.aj` files, bracket matching, comment toggling
and indentation, and a client that starts `aljuna lsp`: diagnostics as
you type, hover, go to definition and to a value's type, references
across the workspace, rename, the outline and workspace symbols,
completion, signature help, quick fixes for the compiler's mechanical
errors, inlay hints, semantic colours, folding, and formatting of a
file or a selection.

It is not published to the marketplace. Build the `.vsix` and install
it from the file.

## Build and install

Node.js 18 or later and npm are needed to build; nothing from the build
is kept in the repository.

```sh
cd editors/vscode
npm install
npm run compile
npx vsce package
code --install-extension aljunalang-0.1.0.vsix
```

`aljuna` must be on the `PATH` that VS Code sees, or set `aljuna.path`
to its full path in the settings. The command "aljunalang: Restart the
language server" restarts it, for instance after installing a new
`aljuna`.

## Settings

| Setting | What it does |
| --- | --- |
| `aljuna.path` | the `aljuna` to run: a name on the `PATH`, or a full path |
| `aljuna.target` | the platform packages are checked for, `OS/ARCH` (`windows/amd64`): the files another system builds, by name suffix or `@build`, get diagnostics and navigation. Empty is this machine, or `ALJUNA_OS`/`ALJUNA_ARCH` |
| `aljuna.inlayHints` | inferred `let` types and parameter names in the text; off sets `editor.inlayHints.enabled` to `off` for `.aj` files |

The server's semantic tokens say what a name is (a parameter, a
variant, a method, a name of the standard library), which the TextMate
grammar cannot know. They use the protocol's standard token types, so a
theme colours them as it does for any language;
`semanticTokenScopes` in `package.json` gives the TextMate scopes a
theme without semantic rules falls back to. `"[aljuna]":
{"editor.semanticHighlighting.enabled": false}` turns them off.

"Organize Imports" removes the imports nothing uses; to do it on save:

```json
{
  "[aljuna]": { "editor.codeActionsOnSave": { "source.organizeImports": "explicit" } }
}
```

## Format on save

On by default for `.aj` files: the extension sets
`editor.formatOnSave` for the language, and formatting is the language
server's, which is what `aljuna fmt` writes. To turn it off:

```json
{
  "[aljuna]": { "editor.formatOnSave": false }
}
```

## What is in here

- `package.json`: the language id `aljuna`, the `.aj` extension, the
  grammar, the settings.
- `syntaxes/aljuna.tmLanguage.json`: the TextMate grammar. Reserved
  words are the lexer's (`internal/token/token.go`). The contextual
  words (`with from in link borrow default where`, and `type struct
  enum interface import`, which open a declaration) are keywords in
  one position each and ordinary names elsewhere, so each is matched
  with its surroundings: `in` after a `for`, `borrow` after `->`,
  `default` before a colon at the start of a line, `type` before the
  name it declares, and so on.
  F-strings are scoped as strings with their interpolations as code,
  nested braces and nested strings included.
- `language-configuration.json`: brackets, comments, indentation.
- `src/extension.ts`: the client: it starts the server, hands it the
  settings, and restarts it when `aljuna.path` changes.

To try a change without packaging, open this directory in VS Code and
press F5: a second window opens with the extension loaded.

After changing the grammar, check it against the compiler's lexer as
described in [editors/README.md](../README.md).
