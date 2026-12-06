# Editor support

Two things make an editor useful for deox, and they are separate.

**The language server.** `deox lsp` speaks the Language Server
Protocol on standard input and output. It is the compiler's own parser,
checker and formatter, so what it says is what `deox check` and
`deox fmt` say. It needs no configuration: a directory is a package,
and `deox.mod` is found by walking up. `deox` must be on the
`PATH`, or the editor given its full path. What it provides:

| Feature | What it does |
| --- | --- |
| Diagnostics | the compiler's errors for the whole package, from unsaved buffers, a moment after each edit and on save |
| Hover | the declaration or the type, and the `///` comment as Markdown |
| Go to definition, type definition | across packages, modules and into the standard library; the type of the value under the cursor |
| References, highlights | every use in the workspace or the module, the declaration included; the uses in the file |
| Rename | across the workspace, checked before it is offered: it is refused when the name is declared outside the workspace (the standard library, another module), when the new name is not a name, and when the package would no longer check |
| Symbols | the outline of a file; the declarations of the workspace by name |
| Completion | after `pkg.`, after a value's dot (fields, methods), after `Type.` (variants, functions on the type), names in scope and keywords, attributes after `@`, import paths inside `import "` |
| Signature help | the parameters of the call being typed, the current one marked, named arguments followed |
| Code actions | the edits the compiler's messages spell out: add `.copy()`, add `&` on an argument to a `mut` parameter, add the arms a `match` lacks, import a standard package that is used, remove an unused import; "organize imports" removes them all |
| Inlay hints | the inferred type of a `let`, the parameter names of a call's arguments |
| Semantic tokens | what each name is: parameter, variable, property, variant, function, method, type, namespace; with `declaration`, `readonly`, `defaultLibrary` |
| Folding | brackets, comment blocks, the imports; from the tokens, so a broken file folds |
| Formatting | the file, or the lines of a selection: what `deox fmt` writes |

**Settings.** One: `target`, as `OS/ARCH` (`windows/amd64`). The server
checks packages for that platform, so a file only another system builds
(`name_windows.dx`, or `@build(os == "windows")`) has diagnostics,
hover and the rest while it is edited here. It is read from
`initializationOptions` and from `workspace/didChangeConfiguration`, as
`{"target": "windows/amd64"}` or under an `deox` key; empty is the
default again. The default is this machine, or what `DEOX_OS` and
`DEOX_ARCH` name in the server's environment, as for `deox build`.
`deox doc -target OS/ARCH` documents a package for another platform
the same way.

**Robustness.** A request the client cancels (`$/cancelRequest`) before
the server reaches it is answered as cancelled and not run. A handler
that fails is that request's error, logged to standard error, and the
session goes on; `go test ./internal/lsp` types random edits into
standard library files and asks every request after each.

**Syntax highlighting and indentation.** These are per editor, and what
is here is listed below. [`tree-sitter-deox/`](tree-sitter-deox/) is
a tree-sitter grammar with its queries, which is what Helix, Zed,
Neovim's tree-sitter highlighting and Emacs's `treesit` read.

| Editor | Highlighting | Indentation | Language server | Format on save |
| --- | --- | --- | --- | --- |
| [VS Code](vscode/README.md) | TextMate grammar | bracket rules | bundled client | on by default |
| [Vim and Neovim](vim/README.md) | `syntax/deox.vim` | `indent/deox.vim` | Neovim: `vim.lsp.start` | an autocommand |
| [Emacs](emacs/README.md) | `deox-mode` | `deox-mode` | Eglot | `deox-format-on-save` |
| Helix | tree-sitter | tree-sitter | `languages.toml` below | `auto-format` |
| [Zed](zed/) | tree-sitter | tree-sitter | the extension in `zed/` | through the server |
| Neovim, tree-sitter | tree-sitter | `indent/deox.vim` or tree-sitter | `vim.lsp.start` | an autocommand |

## Formatting on save

`deox fmt FILE` rewrites a file in the canonical style, and `deox
fmt -` writes standard input formatted to standard output, which is what
an editor's external formatter setting wants. An editor formats through
the language server (`textDocument/formatting`, which returns what
`deox fmt` would write, for the buffer as it is), by piping the buffer
through `deox fmt -`, or by running `deox fmt` on the file after it
is saved and reloading it. Each editor's page says which and how. A file
that does not parse is left unchanged either way: `deox fmt -` writes
nothing and exits 1 with the error on standard error.

## The tree-sitter grammar

`tree-sitter-deox/` holds `grammar.js`, the parser generated from it
under `src/` (committed, since editors build the parser from `src/` and
never run the generator), and the queries:

| File | What it gives |
| --- | --- |
| `queries/highlights.scm` | highlighting |
| `queries/locals.scm` | scopes and definitions, so a use is coloured as what it names |
| `queries/injections.scm` | comments handed to the `comment` grammar |
| `queries/indents.scm` | indentation, in nvim-treesitter's captures |
| `queries/helix/indents.scm` | indentation, in Helix's |
| `queries/folds.scm` | folding |

The grammar is written from `internal/lexer`, `internal/parser` and
SYNTAX.md. A line break ends a statement where the parser accepts an
end of statement and the next line does not begin with a selector's
dot, and is space elsewhere, which agrees with the compiler's lexer on
every program the compiler accepts; an `else` on the line after its
block is the one case spelled out. The contextual
keywords (`type`, `struct`, `with`, `from` and the others)
are keywords where the grammar expects them and names elsewhere. The
expression between the braces of an f-string is parsed in place, with
its format spec, so it needs no injection. `src/scanner.c` is a small
external scanner for that line break, which needs to look at the next
line; with `src/parser.c` it is all there is to compile. It is generated for ABI 14,
which every tree-sitter since 0.20 loads, Emacs 29's included.

To change the grammar: edit `grammar.js`, then in `tree-sitter-deox/`

```sh
npm install                   # tree-sitter-cli, into node_modules (not committed)
npx tree-sitter generate --abi 14
npx tree-sitter test          # test/corpus: trees; test/highlight: captures
```

and commit `src/` with it. `go test ./editors` runs the same tests when
`tree-sitter` is on the `PATH` (it skips them otherwise), parses every
`.dx` file under `std/`, `examples/`, `bench/`, `docs/tutorial/code/`
and `internal/checker/testdata/ok/` and fails on any `ERROR` or
`MISSING` node, compiles every query file, Helix's and Zed's included,
and fails if `src/parser.c` is not what `grammar.js` generates. Without
`tree-sitter` it still checks that every keyword of `internal/token` is
in `grammar.js` and that Zed's copies of the queries are the grammar's.

## Helix

In `~/.config/helix/languages.toml`:

```toml
[language-server.deox]
command = "deox"
args = ["lsp"]
# config = { target = "windows/amd64" }   # check for another platform

[[language]]
name = "deox"
scope = "source.deox"
file-types = ["dx"]
roots = ["deox.mod"]
comment-tokens = ["//", "///"]
block-comment-tokens = { start = "/*", end = "*/" }
indent = { tab-width = 4, unit = "    " }
language-servers = ["deox"]
auto-format = true

[[grammar]]
name = "deox"
source = { git = "https://github.com/poolpOrg/deox", rev = "main", subpath = "editors/tree-sitter-deox" }
```

Put a commit hash in `rev` to pin the grammar; with a clone on disk,
`source = { path = "/path/to/deox/editors/tree-sitter-deox" }`
builds from it. Then fetch and build the grammar, and give Helix the
queries, which it reads from its runtime directory and not from the
grammar:

```sh
hx --grammar fetch && hx --grammar build
mkdir -p ~/.config/helix/runtime/queries/deox
cd /path/to/deox/editors/tree-sitter-deox/queries
cp highlights.scm locals.scm injections.scm ~/.config/helix/runtime/queries/deox/
cp helix/indents.scm ~/.config/helix/runtime/queries/deox/indents.scm
```

`auto-format = true` formats through the language server on `:write`.
`hx --health deox` shows whether Helix found the server, the grammar
and each query. Rename is `space r`, code actions `space a`, signature
help appears while a call is typed, workspace symbols are `space S`,
and inlay hints show with `lsp.display-inlay-hints = true` under
`[editor]` in `config.toml`. The `config` table of the language server
is sent to it as its settings: uncomment the line above to edit the
files of another platform. This follows Helix's documented configuration and has
not been run in Helix by the authors of this page; the query files are
compiled against the grammar by `go test ./editors`.

## Neovim with tree-sitter

`editors/vim` gives the filetype, and with it Neovim highlights by
regular expressions. For tree-sitter highlighting, register the parser
with nvim-treesitter and install it. With nvim-treesitter's `master`
branch, in `init.lua`:

```lua
vim.filetype.add({ extension = { dx = 'deox' } })

require('nvim-treesitter.parsers').get_parser_configs().deox = {
  install_info = {
    url = 'https://github.com/poolpOrg/deox',
    location = 'editors/tree-sitter-deox',
    files = { 'src/parser.c', 'src/scanner.c' },
    branch = 'main',
  },
  filetype = 'deox',
}
```

then `:TSInstall deox`. On nvim-treesitter's `main` branch the same
table is added in a `User TSUpdate` autocommand, as
`require('nvim-treesitter.parsers').deox = { install_info = { url =
..., location = 'editors/tree-sitter-deox', revision = '<commit>' } }`.
Without the plugin, compile `src/parser.c` and `src/scanner.c` into
`~/.local/share/nvim/site/parser/deox.so` (`cc -shared -fPIC -O2 -I src
src/parser.c src/scanner.c -o deox.so`) and call `vim.treesitter.start()` in a
`FileType deox` autocommand.

Neovim reads queries from `queries/deox/` on its runtime path:

```sh
mkdir -p ~/.config/nvim/queries/deox
cd /path/to/deox/editors/tree-sitter-deox/queries
cp highlights.scm locals.scm injections.scm indents.scm folds.scm ~/.config/nvim/queries/deox/
```

Highlighting is then `vim.treesitter.start()` or nvim-treesitter's
`highlight = { enable = true }`. `indents.scm` is used by
nvim-treesitter's `indent = { enable = true }`; `indent/deox.vim`
stays in charge otherwise. This follows the two projects' documentation
and has not been run in Neovim by the authors of this page.

## Zed

[`zed/`](zed/) is an extension: `extension.toml` names the grammar (this
repository, `editors/tree-sitter-deox`) and the language server,
`languages/deox/` holds the language's configuration and its queries
(highlights, indents, brackets, the outline), and `src/lib.rs` starts
`deox lsp` with the `deox` on the `PATH`, or the one named by
`lsp.deox.binary.path` in Zed's settings. To use it, clone the
repository, set `rev` in `extension.toml` to the commit you cloned, and
run *zed: install dev extension* on `editors/zed`; Zed needs Rust
installed through rustup to build the extension. Formatting on save
goes through the server:

```json
{
  "languages": {
    "deox": { "format_on_save": "on", "formatter": "language_server" }
  }
}
```

The extension is named `deox`: one installed under its earlier name is
uninstalled first.

What is under `lsp.deox.settings` is sent to the server as its
configuration. The extension's Rust type-checks against
`zed_extension_api` 0.6 and its queries are compiled against the grammar
by `go test ./editors`; it has not been run in Zed by the authors of
this page.

## Emacs with treesit

`deox-mode` does not use tree-sitter. Emacs 29 and later can load the
grammar all the same, for `treesit-explore-mode`, structural navigation
or a mode of your own:

```elisp
(add-to-list 'treesit-language-source-alist
             '(deox "https://github.com/poolpOrg/deox" "main"
                      "editors/tree-sitter-deox/src"))
(treesit-install-language-grammar 'deox)
```

or compile it by hand into a directory on `treesit-extra-load-path`:
`cc -shared -fPIC -O2 -I src src/parser.c src/scanner.c -o libtree-sitter-deox.so`.
The second was done with Emacs 29.3: `(treesit-language-available-p
'deox)` is `t` and `examples/sum.dx` parses without an error node.

## Other editors

Any editor with a Language Server Protocol client can run `deox lsp`:
tell it the command is `deox` with the argument `lsp`, that it speaks
over standard input and output, and that it applies to `*.dx`. The
server goes by the file name and ignores files that do not end in
`.dx`. What it has to say outside the protocol (a handler that failed,
for instance) goes to standard error, where the editor's LSP log shows
it.

## How these files are checked

The tree-sitter grammar is checked by `go test ./editors`, as said
above. Nothing else here runs in CI, since CI has no editors. The rest
was checked by hand as follows, and the same can be repeated after a
change to the lexer.

- The VS Code grammar was run with `vscode-textmate` and
  `vscode-oniguruma` over every `.dx` file under `examples/`, `std/`,
  `bench/`, `docs/tutorial/code/` and `internal/checker/testdata/ok/`,
  and compared with `deox tokens`: every reserved word the lexer
  reports carries a keyword scope, every string, rune and number a
  literal scope, no identifier carries a keyword scope, no token of the
  lexer falls inside a comment scope, and nothing is scoped `invalid`.
- The Vim and Emacs indentation was run over the examples, the
  tutorial's programs and three standard packages, all formatted by
  `deox fmt`: re-indenting them changes nothing.
- `deox-mode.el` byte-compiles without warnings on Emacs 29.
- The VS Code extension compiles and packages into a `.vsix`. It has not
  been run inside VS Code by the authors of this page.

## Jupyter

[`jupyter/`](jupyter/README.md) is a Jupyter kernel: `ipykernel`'s
wrapper around `deox repl -json`, a session whose cells are run and
whose values are shown as text.
