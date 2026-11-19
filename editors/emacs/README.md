# aljunalang for Emacs

`aljuna-mode.el` is a major mode for `.aj` files: font-lock,
indentation by brackets as `aljuna fmt` writes it, the comment
commands, and the registration of `aljuna lsp` with Eglot. It needs
Emacs 27.1 or later; Eglot is part of Emacs from 29 and a package
before that.

## Install

```elisp
(add-to-list 'load-path "/path/to/aljunalang/editors/emacs")
(require 'aljuna-mode)
```

Files ending in `.aj` then open in `aljuna-mode`.

## Language server

The mode tells Eglot which program serves it, so starting it is one
line:

```elisp
(add-hook 'aljuna-mode-hook #'eglot-ensure)
```

or `M-x eglot` in a buffer. Diagnostics come through Flymake, hover
and signatures through ElDoc, `M-.` goes to a definition, `M-?` finds
references across the workspace, and completion works through
`completion-at-point`. `M-x eglot-rename` renames, `M-x
eglot-code-actions` offers the compiler's fixes (`eglot-code-action-organize-imports`
removes unused imports), `M-x eglot-find-typeDefinition` goes to a
value's type, `M-x eglot-inlay-hints-mode` shows inferred types and
parameter names, and `eglot-format` formats the region when one is
active. Set `aljuna-command` before the mode is loaded if `aljuna` is
not on `exec-path`.

To check for another platform, so that `name_windows.aj` or a file
under `@build(os == "windows")` has diagnostics while edited here:

```elisp
(setq-default eglot-workspace-configuration
              '(:aljuna (:target "windows/amd64")))
```

or, for one project, the same in its `.dir-locals.el`.

## Format on save

Either let the mode run `aljuna fmt` on the file after each save and
reload it:

```elisp
(setq aljuna-format-on-save t)
```

or format through the language server before the save:

```elisp
(add-hook 'aljuna-mode-hook
          (lambda () (add-hook 'before-save-hook #'eglot-format-buffer nil t)))
```

`M-x aljuna-format-buffer` formats a saved buffer on demand.

## Limits

The inside of an f-string interpolation is shown as string text. A line
broken after a binary operator is indented as its bracket depth says,
not one level further; `aljuna fmt` fixes the layout on save.

To byte-compile: `emacs --batch -f batch-byte-compile aljuna-mode.el`.
The `.elc` is not kept in the repository.
