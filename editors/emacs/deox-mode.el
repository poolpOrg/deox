;;; deox-mode.el --- Major mode for deoxlang  -*- lexical-binding: t; -*-

;; Keywords: languages
;; Package-Requires: ((emacs "27.1"))
;; Version: 0.1.0
;; URL: https://github.com/poolpOrg/deox

;;; Commentary:

;; A major mode for deoxlang source files (.dx): font-lock, indentation
;; by brackets as `deox fmt' writes it, comment commands, and the
;; registration of `deox lsp' with Eglot.
;;
;;   (add-to-list 'load-path "/path/to/deox/editors/emacs")
;;   (require 'deox-mode)
;;   (add-hook 'deox-mode-hook #'eglot-ensure)       ; the language server
;;   (setq deox-format-on-save t)                     ; deox fmt on save
;;
;; The words come from internal/token/token.go and the literals from
;; internal/lexer/lexer.go.  The inside of an f-string interpolation is
;; shown as string text; the language server does not need it.

;;; Code:

(require 'subr-x)                       ; string-trim, before Emacs 28

(defgroup deox nil
  "Support for deoxlang."
  :group 'languages
  :prefix "deox-")

(defcustom deox-command "deox"
  "The deox compiler: a name found on `exec-path', or a full path."
  :type 'string)

(defcustom deox-indent-offset 4
  "Columns per level of indentation.  `deox fmt' writes four."
  :type 'integer
  :safe #'integerp)

(defcustom deox-format-on-save nil
  "When non-nil, run `deox fmt' on a file each time it is saved."
  :type 'boolean
  :safe #'booleanp)

(defconst deox-keywords
  '("fn" "let" "const" "pub"
    "if" "else" "for" "while" "loop" "match" "return" "break" "continue"
    "spawn" "select" "case" "chan" "onexit" "onerror" "unsafe" "asm" "extern"
    "own" "ref" "mut" "weak" "discard" "or" "as")
  "The reserved words, less the three constants.
The words that open a declaration (type, struct, enum, interface,
import) are names anywhere else and are matched where they stand.")

(defconst deox-constants '("true" "false" "nil")
  "The reserved words that are values.")

(defconst deox-builtin-types
  '("int" "uint" "size" "offset" "i8" "i16" "i32" "i64" "i128"
    "u8" "u16" "u32" "u64" "u128" "f32" "f64" "f16" "bf16"
    "bool" "rune" "string" "bytes" "strbuf" "never")
  "The types that have a name of their own in the language.")

(defvar deox-mode-syntax-table
  (let ((st (make-syntax-table)))
    ;; // to end of line, and /* */.
    (modify-syntax-entry ?/ ". 124b" st)
    (modify-syntax-entry ?* ". 23" st)
    (modify-syntax-entry ?\n "> b" st)
    (modify-syntax-entry ?\" "\"" st)
    ;; A rune literal is quoted like a string: '"' must not open one.
    (modify-syntax-entry ?' "\"" st)
    (modify-syntax-entry ?\\ "\\" st)
    (modify-syntax-entry ?_ "_" st)
    (modify-syntax-entry ?@ "'" st)
    (dolist (c '(?+ ?- ?% ?& ?| ?^ ?! ?= ?< ?> ?~ ?? ?. ?: ?,))
      (modify-syntax-entry c "." st))
    st)
  "Syntax table for `deox-mode'.")

(defun deox--raw-string-backslashes (beg end)
  "Make the backslashes between BEG and END punctuation.
A raw string has no escapes, so r\"\\\" ends at its second quote."
  (save-excursion
    (goto-char beg)
    (while (search-forward "\\" end t)
      (put-text-property (1- (point)) (point) 'syntax-table (string-to-syntax ".")))))

(defconst deox--syntax-propertize
  (syntax-propertize-rules
   ("\\_<r\"[^\"\n]*\""
    (0 (ignore (deox--raw-string-backslashes (match-beginning 0) (match-end 0))))))
  "Syntax properties the table cannot express: raw strings.")

(defun deox--syntactic-face (state)
  "The face for the string or comment described by STATE.
A comment that opens its line with exactly three slashes is a doc comment."
  (cond
   ((nth 3 state) 'font-lock-string-face)
   ((save-excursion
      (goto-char (nth 8 state))
      (and (looking-at "///\\(?:[^/]\\|$\\)")
           (progn (skip-chars-backward " \t") (bolp))))
    'font-lock-doc-face)
   (t 'font-lock-comment-face)))

(defconst deox-font-lock-keywords
  (let ((ident "[A-Za-z_][A-Za-z0-9_]*"))
    `(;; @test, @build(...)
      (,(concat "@" ident) . font-lock-preprocessor-face)
      ;; fn name(  and  fn (recv: T) name(
      (,(concat "\\_<fn\\s-+\\(?:([^)\n]*)\\s-*\\)?\\(" ident "\\)\\s-*[[(]")
       1 font-lock-function-name-face)
      (,(concat "\\(?:^\\|[^.A-Za-z0-9_]\\)\\(struct\\|enum\\|interface\\|type\\)\\s-+\\(" ident "\\)")
       (1 font-lock-keyword-face) (2 font-lock-type-face))
      (,(concat "^\\s-*\\(import\\)\\s-+\\(?:" ident "\\s-+\\)?\"") 1 font-lock-keyword-face)
      ;; The contextual words, each where the grammar takes it as a keyword.
      (,(concat "^\\s-*\\(with\\)\\s-+" ident "\\s-*=[^=]") 1 font-lock-keyword-face)
      ("\\_<for\\_>[^\n]*?\\_<\\(in\\)\\_>" 1 font-lock-keyword-face)
      ("^\\s-*\\(link\\)\\s-+\"" 1 font-lock-keyword-face)
      ("->\\s-*\\(borrow\\)\\_>" 1 font-lock-keyword-face)
      ("^\\s-*\\(default\\)\\s-*:" 1 font-lock-keyword-face)
      ("\\_<\\(where\\)\\s-+[A-Z][A-Za-z0-9_.]*\\s-*\\(?::\\|==\\)" 1 font-lock-keyword-face)
      (,(concat "[]A-Za-z0-9_)]\\s-+\\(from\\)\\s-+" ident "\\s-*\\(?:{\\|$\\|where\\_>\\)")
       1 font-lock-keyword-face)
      (,(regexp-opt deox-keywords 'symbols) . font-lock-keyword-face)
      (,(regexp-opt deox-constants 'symbols) . font-lock-constant-face)
      (,(regexp-opt '("Some" "None" "Ok" "Err") 'symbols) . font-lock-constant-face)
      (,(regexp-opt deox-builtin-types 'symbols) . font-lock-type-face)
      ("\\_<[A-Z][A-Za-z0-9_]*\\_>" . font-lock-type-face)
      ;; 0xff, 0o755, 0b1010, 1_000, 1.5, 2.5e-3
      ("\\_<\\(?:0[xX][0-9A-Fa-f_]+\\|0[oO][0-7_]+\\|0[bB][01_]+\\|[0-9][0-9_]*\\(?:\\.[0-9][0-9_]*\\)?\\(?:[eE][+-]?[0-9][0-9_]*\\)?\\)\\_>"
       . font-lock-constant-face)))
  "Font-lock rules for `deox-mode'.")

(defun deox--line-indent (pos)
  "The indentation of the line that holds POS."
  (save-excursion
    (goto-char pos)
    (current-indentation)))

(defun deox--calculate-indent ()
  "The column the current line belongs at, or nil to leave it alone.
A line sits one level in from the line that opened the innermost bracket
around it, a closing bracket lines up with that line, and the body of a
select case sits one level below its case."
  (save-excursion
    ;; `syntax-ppss' leaves point where it parsed to, so it comes first.
    (let* ((state (syntax-ppss (line-beginning-position)))
           (opener (nth 1 state)))
      (back-to-indentation)
      (cond
       ;; Inside a string or a block comment: the text is the author's.
       ((or (nth 3 state) (nth 4 state)) nil)
       ((null opener) 0)
       ((looking-at "[]})]") (deox--line-indent opener))
       (t
        (let ((level (+ (deox--line-indent opener) deox-indent-offset)))
          (if (and (not (looking-at "case\\_>\\|default\\s-*:"))
                   (save-excursion
                     (goto-char opener)
                     (and (eq (char-after) ?{)
                          (looking-back "\\_<select\\s-*" (line-beginning-position)))))
              (+ level deox-indent-offset)
            level)))))))

(defun deox-indent-line ()
  "Indent the current line as deoxlang code."
  (interactive)
  (let ((column (deox--calculate-indent))
        (offset (- (current-column) (current-indentation))))
    (when column
      (indent-line-to column)
      (when (> offset 0)
        (forward-char offset)))))

(defun deox-format-buffer ()
  "Run `deox fmt' on the file of this buffer and reload it.
The buffer must be saved: the formatter rewrites the file.  A file that
does not parse is left as it is and the formatter's message is shown."
  (interactive)
  (unless buffer-file-name
    (user-error "This buffer has no file"))
  (when (buffer-modified-p)
    (user-error "Save the buffer first: deox fmt rewrites the file"))
  (let ((file buffer-file-name))
    (with-temp-buffer
      (let ((status (call-process deox-command nil t nil "fmt" file)))
        (unless (eq status 0)
          (message "deox fmt: %s" (string-trim (buffer-string)))))))
  (revert-buffer t t t))

(defun deox--after-save ()
  "Format the file after a save when `deox-format-on-save' says so."
  (when deox-format-on-save
    (deox-format-buffer)))

;;;###autoload
(define-derived-mode deox-mode prog-mode "deox"
  "Major mode for deoxlang source files."
  :syntax-table deox-mode-syntax-table
  (setq-local comment-start "// ")
  (setq-local comment-end "")
  (setq-local comment-start-skip "\\(?://+\\|/\\*+\\)\\s-*")
  (setq-local comment-use-syntax t)
  (setq-local indent-tabs-mode nil)
  (setq-local tab-width 4)
  (setq-local indent-line-function #'deox-indent-line)
  (setq-local electric-indent-chars (append '(?} ?\) ?\]) electric-indent-chars))
  (setq-local syntax-propertize-function deox--syntax-propertize)
  (setq-local font-lock-defaults
              '(deox-font-lock-keywords
                nil nil nil nil
                (font-lock-syntactic-face-function . deox--syntactic-face)))
  (add-hook 'after-save-hook #'deox--after-save nil t))

;;;###autoload
(add-to-list 'auto-mode-alist '("\\.dx\\'" . deox-mode))

;; A script whose #! line runs deox, whatever its name.
;;;###autoload
(add-to-list 'interpreter-mode-alist '("deox" . deox-mode))

;; Eglot starts the language server for a buffer in this mode.
(defvar eglot-server-programs)
(with-eval-after-load 'eglot
  (add-to-list 'eglot-server-programs `(deox-mode . (,deox-command "lsp"))))

(provide 'deox-mode)

;;; deox-mode.el ends here
