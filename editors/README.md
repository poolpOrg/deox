# Editor support

Two things make an editor useful for aljunalang, and they are separate.

**The language server.** `aljuna lsp` speaks the Language Server
Protocol on standard input and output. It is the compiler's own parser,
checker and formatter, so what it says is what `aljuna check` and
`aljuna fmt` say. It provides diagnostics as you type (for the whole
package, from unsaved buffers), hover with types and `///` comments, go
to definition (into the standard library too), references within the
package, the document outline, completion (after `pkg.`, after a
value's dot, and of names in scope) and formatting. It does not provide
rename, code actions, signature help, semantic tokens or workspace
symbols. It needs no configuration: a directory is a package, and
`aljuna.mod` is found by walking up. `aljuna` must be on the `PATH`, or
the editor given its full path.

**Syntax highlighting and indentation.** These are per editor, and what
is here is listed below. There is no tree-sitter grammar yet, which is
what Helix, Zed and Neovim's tree-sitter highlighting would need.

| Editor | Highlighting | Indentation | Language server | Format on save |
| --- | --- | --- | --- | --- |
| [VS Code](vscode/README.md) | TextMate grammar | bracket rules | bundled client | on by default |
| [Vim and Neovim](vim/README.md) | `syntax/aljuna.vim` | `indent/aljuna.vim` | Neovim: `vim.lsp.start` | an autocommand |
| [Emacs](emacs/README.md) | `aljuna-mode` | `aljuna-mode` | Eglot | `aljuna-format-on-save` |
| Helix | none | none | `languages.toml` below | `auto-format` |
| Zed | none | none | needs an extension, not provided | no |

## Formatting on save

`aljuna fmt FILE` rewrites a file in the canonical style, and `aljuna
fmt -` writes standard input formatted to standard output, which is what
an editor's external formatter setting wants. An editor formats through
the language server (`textDocument/formatting`, which returns what
`aljuna fmt` would write, for the buffer as it is), by piping the buffer
through `aljuna fmt -`, or by running `aljuna fmt` on the file after it
is saved and reloading it. Each editor's page says which and how. A file
that does not parse is left unchanged either way: `aljuna fmt -` writes
nothing and exits 1 with the error on standard error.

## Helix

Helix has a language server client and no way to add highlighting
without a tree-sitter grammar, so this gives diagnostics, hover, go to
definition, completion and formatting on plain text. In
`~/.config/helix/languages.toml`:

```toml
[language-server.aljuna]
command = "aljuna"
args = ["lsp"]

[[language]]
name = "aljuna"
scope = "source.aljuna"
file-types = ["aj"]
roots = ["aljuna.mod"]
comment-tokens = ["//", "///"]
block-comment-tokens = { start = "/*", end = "*/" }
indent = { tab-width = 4, unit = "    " }
language-servers = ["aljuna"]
auto-format = true
```

`auto-format = true` formats through the language server on `:write`.
`hx --health aljuna` shows whether Helix found the server. This snippet
follows Helix's documented configuration and has not been run in Helix
by the authors of this page.

## Zed

Zed learns a language and its language server only from an extension,
and an extension's language needs a tree-sitter grammar. Neither is
provided, so in Zed today `.aj` files are plain text with no language
server. Zed's external formatter setting pipes the buffer through a
command, which `aljuna fmt -` is:

```json
{
  "languages": {
    "Plain Text": {
      "formatter": { "external": { "command": "aljuna", "arguments": ["fmt", "-"] } }
    }
  }
}
```

Running `aljuna check` and `aljuna fmt` from Zed's terminal or a task
works as anywhere:

```json
[
  {
    "label": "aljuna check",
    "command": "aljuna check $ZED_DIRNAME"
  },
  {
    "label": "aljuna fmt",
    "command": "aljuna fmt $ZED_FILE"
  }
]
```

That goes in `.zed/tasks.json` or `~/.config/zed/tasks.json`. It follows
Zed's documented task format and has not been run in Zed by the authors
of this page.

## Other editors

Any editor with a Language Server Protocol client can run `aljuna lsp`:
tell it the command is `aljuna` with the argument `lsp`, that it speaks
over standard input and output, and that it applies to `*.aj`. The
server goes by the file name and ignores files that do not end in
`.aj`. What it has to say outside the protocol (a handler that failed,
for instance) goes to standard error, where the editor's LSP log shows
it.

## How these files are checked

Nothing here runs in CI, since CI has no editors. They were checked by
hand as follows, and the same can be repeated after a change to the
lexer.

- The VS Code grammar was run with `vscode-textmate` and
  `vscode-oniguruma` over every `.aj` file under `examples/`, `std/`,
  `bench/`, `docs/tutorial/code/` and `internal/checker/testdata/ok/`,
  and compared with `aljuna tokens`: every reserved word the lexer
  reports carries a keyword scope, every string, rune and number a
  literal scope, no identifier carries a keyword scope, no token of the
  lexer falls inside a comment scope, and nothing is scoped `invalid`.
- The Vim and Emacs indentation was run over the examples, the
  tutorial's programs and three standard packages, all formatted by
  `aljuna fmt`: re-indenting them changes nothing.
- `aljuna-mode.el` byte-compiles without warnings on Emacs 29.
- The VS Code extension compiles and packages into a `.vsix`. It has not
  been run inside VS Code by the authors of this page.
