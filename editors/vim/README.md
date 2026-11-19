# aljunalang for Vim and Neovim

Filetype detection for `.aj`, syntax highlighting, indentation and the
buffer settings that match `aljuna fmt` (four spaces, `//` comments).
The files work in Vim 8 and later and in Neovim.

## Install

With Vim's packages, link or copy this directory:

```sh
mkdir -p ~/.vim/pack/aljuna/start
ln -s /path/to/aljunalang/editors/vim ~/.vim/pack/aljuna/start/aljuna
```

For Neovim the directory is `~/.local/share/nvim/site/pack/aljuna/start`.
A plugin manager that takes a subdirectory of a repository works too.
`filetype plugin indent on` and `syntax on` must be set, as they are by
default in Neovim.

## Language server (Neovim)

Neovim has a client built in. In `init.lua`:

```lua
vim.api.nvim_create_autocmd('FileType', {
  pattern = 'aljuna',
  callback = function(args)
    vim.lsp.start({
      name = 'aljuna',
      cmd = { 'aljuna', 'lsp' },
      root_dir = vim.fs.root(args.buf, { 'aljuna.mod', '.git' }),
    })
  end,
})
```

`vim.fs.root` needs Neovim 0.10 or later. Diagnostics, hover (`K`), go
to definition (`gd` with the usual mapping to
`vim.lsp.buf.definition`), references, completion through `omnifunc`
and formatting all come from the server. So do the rest, each through
Neovim's own function:

| Feature | In Neovim |
| --- | --- |
| rename | `vim.lsp.buf.rename()` (`grn` from 0.11) |
| code actions | `vim.lsp.buf.code_action()` (`gra`) |
| references, type definition | `vim.lsp.buf.references()` (`grr`), `vim.lsp.buf.type_definition()` |
| signature help | `vim.lsp.buf.signature_help()` (`<C-s>` in insert mode) |
| workspace symbols | `vim.lsp.buf.workspace_symbol()` |
| inlay hints | `vim.lsp.inlay_hint.enable(true)` |
| semantic tokens | on by default: the `@lsp.type.*` highlight groups |
| folding | `vim.o.foldmethod = 'expr'`, `vim.o.foldexpr = 'v:lua.vim.lsp.foldexpr()'` (0.11) |
| range formatting | `gq` over a selection, with `formatexpr` set to `v:lua.vim.lsp.formatexpr()` |

To check for another platform, so that `name_windows.aj` or a file
under `@build(os == "windows")` has diagnostics while edited here, give
the server its one setting:

```lua
vim.lsp.start({
  name = 'aljuna',
  cmd = { 'aljuna', 'lsp' },
  root_dir = vim.fs.root(args.buf, { 'aljuna.mod', '.git' }),
  init_options = { target = 'windows/amd64' },
})
```

or start Neovim with `ALJUNA_OS=windows` in its environment.

Vim itself has no client; a plugin such as vim-lsp or ALE can be told
to run `aljuna lsp` for the `aljuna` filetype.

## Format on save

With the language server, in Neovim:

```lua
vim.api.nvim_create_autocmd('BufWritePre', {
  pattern = '*.aj',
  callback = function() vim.lsp.buf.format({ async = false }) end,
})
```

Without it, in Vim or Neovim, run the formatter on the file after it is
written and reload the buffer:

```vim
augroup aljuna_fmt
  autocmd!
  autocmd BufWritePost *.aj call system('aljuna fmt ' . shellescape(expand('%:p'))) | edit
augroup END
```

`aljuna fmt` leaves a file that does not parse as it is.

## What is in here

- `ftdetect/aljuna.vim`: `*.aj` is the filetype `aljuna`.
- `ftplugin/aljuna.vim`: `shiftwidth=4`, `expandtab`, comment settings.
- `syntax/aljuna.vim`: keywords, the contextual keywords each in its
  place, types, numbers, strings, raw strings, f-strings with their
  interpolations highlighted as code, runes, attributes, comments and
  `///` doc comments.
- `indent/aljuna.vim`: indentation by brackets, with a select case's
  body one level below its case. A line broken after a binary operator
  is not indented further; `aljuna fmt` is the authority on layout.

Neovim's tree-sitter highlighting uses the grammar in
[`../tree-sitter-aljuna`](../tree-sitter-aljuna): [the editors
page](../README.md#neovim-with-tree-sitter) says how to install it.
Without it the regex syntax file above is what highlights.
