# aljunalang for VS Code

Syntax highlighting for `.aj` files, bracket matching, comment toggling
and indentation, and a client that starts `aljuna lsp`: diagnostics as
you type, hover, go to definition, references, the outline, completion
and formatting.

It is not published to the marketplace. Build the `.vsix` and install
it from the file.

## Build and install

Node.js 18 or later and npm are needed to build; nothing from the build
is kept in the repository.

```sh
cd editors/vscode
npm install
npm run compile
npx vsce package --skip-license
code --install-extension aljunalang-0.1.0.vsix
```

`--skip-license` is there because the repository has no LICENSE file
yet; drop it once there is one, copied or linked into this directory.

`aljuna` must be on the `PATH` that VS Code sees, or set `aljuna.path`
to its full path in the settings. The command "aljunalang: Restart the
language server" restarts it, for instance after installing a new
`aljuna`.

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
  words are the lexer's (`internal/token/token.go`). The seven
  contextual words (`with from in link borrow default where`) are
  keywords in one position each and ordinary names elsewhere, so each
  is matched with its surroundings: `in` after a `for`, `borrow` after
  `->`, `default` before a colon at the start of a line, and so on.
  F-strings are scoped as strings with their interpolations as code,
  nested braces and nested strings included.
- `language-configuration.json`: brackets, comments, indentation.
- `src/extension.ts`: the client, about forty lines.

To try a change without packaging, open this directory in VS Code and
press F5: a second window opens with the extension loaded.

After changing the grammar, check it against the compiler's lexer as
described in [editors/README.md](../README.md).
