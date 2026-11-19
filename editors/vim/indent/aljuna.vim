" Vim indent file
" Language: aljunalang (.aj)
"
" Indentation by brackets, four spaces a level, as `aljuna fmt` writes
" it: a line goes one level deeper than the line that opened the bracket
" it sits in, a closing bracket lines up with its opener's line, and a
" select case's body sits one level below its case. A line broken after
" a binary operator is not recognised; `aljuna fmt` is the authority.
if exists("b:did_indent")
  finish
endif
let b:did_indent = 1

setlocal indentexpr=GetAljunaIndent(v:lnum)
setlocal indentkeys=0{,0},0),0],!^F,o,O,0=case,0=default
setlocal nosmartindent nocindent autoindent

let b:undo_indent = "setlocal indentexpr< indentkeys< smartindent< cindent< autoindent<"

if exists("*GetAljunaIndent")
  finish
endif

" Whether the character at a position is code: not in a string or comment.
function! s:IsCode(lnum, col) abort
  return synIDattr(synID(a:lnum, a:col, 1), "name") !~# 'String\|Comment\|Rune\|Escape'
endfunction

" The line that opens the innermost bracket around the start of lnum, or 0.
function! s:Opener(lnum) abort
  let save = getpos(".")
  call cursor(a:lnum, 1)
  let skip = '!s:IsCode(line("."), col("."))'
  let found = searchpairpos('[{(\[]', '', '[})\]]', 'bnW', skip, max([1, a:lnum - 500]))
  call setpos(".", save)
  return found[0]
endfunction

function! GetAljunaIndent(lnum) abort
  let line = getline(a:lnum)
  " Inside a block comment, leave the author's layout alone.
  if synIDattr(synID(a:lnum, 1, 1), "name") =~# 'BlockComment' && line !~# '^\s*/\*'
    return indent(a:lnum)
  endif
  " A line that starts inside a string literal is text, not code.
  if synIDattr(synID(a:lnum, 1, 1), "name") =~# 'String' && line !~# '^\s*[rf]\="'
    return -1
  endif
  let opener = s:Opener(a:lnum)
  if opener == 0
    return 0
  endif
  let base = indent(opener)
  if line =~# '^\s*[})\]]'
    return base
  endif
  let level = base + shiftwidth()
  " In a select, cases sit one level in and their bodies one more.
  if getline(opener) =~# '\<select\s*{\s*\%(//.*\)\=$' && line !~# '^\s*\%(case\>\|default\s*:\)'
    return level + shiftwidth()
  endif
  return level
endfunction
