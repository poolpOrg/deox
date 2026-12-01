" Vim syntax file
" Language: deoxlang (.dx)
" The words come from internal/token/token.go; the literals from
" internal/lexer/lexer.go and SYNTAX.md §2.
if exists("b:current_syntax")
  finish
endif

syn case match

" Reserved words.
syn keyword deoxConditional if else match select case
syn keyword deoxRepeat for while loop
syn keyword deoxStatement return break continue onexit onerror spawn discard
syn keyword deoxOperatorWord or as
syn keyword deoxDeclaration fn let const extern unsafe asm
syn keyword deoxModifier pub own ref mut weak chan
syn keyword deoxBoolean true false
syn keyword deoxConstant nil

" Contextual words: each is a keyword in one place and a name anywhere
" else (SYNTAX.md §2), so each is matched with its surroundings.
syn match deoxContextual "^\s*\zswith\ze\s\+\h\w*\s*=[^=]"
" The words that open a declaration are names anywhere else: a field
" may be called `type`. Each is a keyword before the name it declares.
syn match deoxDeclaration "\%([.A-Za-z0-9_]\)\@<!\<\%(struct\|enum\|interface\|type\)\>\ze\s\+\%(in\>\)\@!\h"
syn match deoxDeclaration "^\s*\zsimport\ze\s\+\%(\h\w*\s\+\)\?\""
syn match deoxContextual "\%(\<for\>\%(\%(\<in\>\)\@!.\)\{-}\)\@<=\<in\>"
syn match deoxContextual "^\s*\zslink\ze\s\+\""
syn match deoxContextual "->\s*\zsborrow\>"
syn match deoxContextual "^\s*\zsdefault\ze\s*:"
syn match deoxContextual "\<where\ze\s\+\u[A-Za-z0-9_.]*\s*\%(:\|==\)"
syn match deoxContextual "\%([A-Za-z0-9_\])]\s\+\)\@<=from\ze\s\+\h\w*\s*\%({\|$\|where\>\)"

" Types: the built-in ones by name, any other by its capital.
syn keyword deoxType int uint size offset i8 i16 i32 i64 i128 u8 u16 u32 u64 u128 f32 f64 f16 bf16
syn keyword deoxType bool rune string bytes strbuf never
syn match deoxTypeName "\<\u\w*\>"
syn keyword deoxVariant Some None Ok Err

" Names being declared, and attributes.
syn match deoxFunction "\%(\<fn\s\+\)\@<=\h\w*\ze\s*[\[(]"
syn match deoxAttribute "@\h\w*"

" Numbers: 42, 1_000, 0xff, 0o755, 0b1010, 1.5, 2.5e-3. A dot must be
" followed by a digit to be a fraction, so 0..n stays a range.
syn match deoxNumber "\<\d[0-9_]*\>"
syn match deoxNumber "\<0[xX][0-9A-Fa-f_]\+\>"
syn match deoxNumber "\<0[oO][0-7_]\+\>"
syn match deoxNumber "\<0[bB][01_]\+\>"
syn match deoxFloat "\<\d[0-9_]*\.\d[0-9_]*\%([eE][+-]\=\d[0-9_]*\)\=\>"
syn match deoxFloat "\<\d[0-9_]*[eE][+-]\=\d[0-9_]*\>"

" Strings, raw strings, f-strings and runes.
syn match deoxEscapeError contained "\\."
syn match deoxEscape contained "\\\%([ntr\\0\"']\|x\x\{2}\|u{\x\{1,6}}\)"
syn region deoxString start=+"+ skip=+\\\\\|\\"+ end=+"+ contains=deoxEscapeError,deoxEscape,@Spell
syn region deoxRawString start=+\<r"+ end=+"+
syn region deoxFString start=+\<f"+ skip=+\\\\\|\\"+ end=+"+ contains=deoxEscapeError,deoxEscape,deoxInterpolation,deoxBraceEscape
" A command literal: an f-string whose single-quoted parts are text.
syn region deoxCmdString start=+\<cmd"+ skip=+\\\\\|\\"+ end=+"+ contains=deoxEscapeError,deoxEscape,deoxInterpolation,deoxBraceEscape,deoxCmdQuoted
syn region deoxCmdQuoted start=+'+ skip=+\\"+ end=+'+ contained
" An interpolation holds any expression, strings and braces included.
syn region deoxInterpolation matchgroup=deoxInterpolationDelimiter start=+{+ end=+}+ contained contains=ALLBUT,deoxInterpolation,deoxEscape,deoxEscapeError,deoxBraceEscape,deoxTodo
syn region deoxInnerBraces start=+{+ end=+}+ contained transparent contains=ALLBUT,deoxInterpolation,deoxFormatSpec,deoxEscape,deoxEscapeError,deoxBraceEscape,deoxTodo
syn match deoxFormatSpec contained ":[0-]\=\d*\%(\.\d\+\)\=[xXobfeg]\=\ze}"
" Defined after the interpolation so that {{ wins over { at the same place.
syn match deoxBraceEscape contained "{{\|}}"
syn match deoxRune "'\%([^'\\]\|\\\%([ntr\\0\"']\|x\x\{2}\|u{\x\{1,6}}\)\)'"

" Comments. /// alone on its line documents the declaration below;
" //// and a /// after code are ordinary comments.
syn keyword deoxTodo contained TODO FIXME XXX NOTE
syn region deoxComment start="//" end="$" contains=deoxTodo,@Spell
syn region deoxBlockComment start="/\*" end="\*/" contains=deoxTodo,@Spell
syn match deoxDocComment "^\s*///\%(/\)\@!.*$" contains=deoxTodo,@Spell
" The #! line of a script, on the first line only.
syn match deoxShebang "\%^#!.*$"

hi def link deoxShebang PreProc
hi def link deoxConditional Conditional
hi def link deoxRepeat Repeat
hi def link deoxStatement Statement
hi def link deoxOperatorWord Operator
hi def link deoxDeclaration Keyword
hi def link deoxModifier StorageClass
hi def link deoxContextual Keyword
hi def link deoxBoolean Boolean
hi def link deoxConstant Constant
hi def link deoxType Type
hi def link deoxTypeName Type
hi def link deoxVariant Constant
hi def link deoxFunction Function
hi def link deoxAttribute PreProc
hi def link deoxNumber Number
hi def link deoxFloat Float
hi def link deoxString String
hi def link deoxRawString String
hi def link deoxFString String
hi def link deoxCmdString String
hi def link deoxCmdQuoted String
hi def link deoxRune Character
hi def link deoxEscape SpecialChar
hi def link deoxBraceEscape SpecialChar
hi def link deoxEscapeError Error
hi def link deoxFormatSpec SpecialChar
hi def link deoxInterpolationDelimiter Delimiter
hi def link deoxComment Comment
hi def link deoxBlockComment Comment
hi def link deoxDocComment SpecialComment
hi def link deoxTodo Todo

let b:current_syntax = "deox"
