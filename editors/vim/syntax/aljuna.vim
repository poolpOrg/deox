" Vim syntax file
" Language: aljunalang (.aj)
" The words come from internal/token/token.go; the literals from
" internal/lexer/lexer.go and SYNTAX.md §2.
if exists("b:current_syntax")
  finish
endif

syn case match

" Reserved words.
syn keyword aljunaConditional if else match select case
syn keyword aljunaRepeat for while loop
syn keyword aljunaStatement return break continue defer errdefer spawn discard
syn keyword aljunaOperatorWord or
syn keyword aljunaDeclaration fn let var extern unsafe
syn keyword aljunaModifier pub own inout ref mut weak chan
syn keyword aljunaBoolean true false
syn keyword aljunaConstant nil

" Contextual words: each is a keyword in one place and a name anywhere
" else (SYNTAX.md §2), so each is matched with its surroundings.
syn match aljunaContextual "^\s*\zswith\ze\s\+\h\w*\s*=[^=]"
" The words that open a declaration are names anywhere else: a field
" may be called `type`. Each is a keyword before the name it declares.
syn match aljunaDeclaration "\%([.A-Za-z0-9_]\)\@<!\<\%(struct\|enum\|interface\|type\)\>\ze\s\+\%(in\>\)\@!\h"
syn match aljunaDeclaration "^\s*\zsimport\ze\s\+\%(\h\w*\s\+\)\?\""
syn match aljunaContextual "\%(\<for\>\%(\%(\<in\>\)\@!.\)\{-}\)\@<=\<in\>"
syn match aljunaContextual "^\s*\zslink\ze\s\+\""
syn match aljunaContextual "->\s*\zsborrow\>"
syn match aljunaContextual "^\s*\zsdefault\ze\s*:"
syn match aljunaContextual "\<where\ze\s\+\u[A-Za-z0-9_.]*\s*\%(:\|==\)"
syn match aljunaContextual "\%([A-Za-z0-9_\])]\s\+\)\@<=from\ze\s\+\h\w*\s*\%({\|$\|where\>\)"

" Types: the built-in ones by name, any other by its capital.
syn keyword aljunaType int uint size offset i8 i16 i32 i64 i128 u8 u16 u32 u64 u128 f32 f64
syn keyword aljunaType bool rune string bytes strbuf never
syn match aljunaTypeName "\<\u\w*\>"
syn keyword aljunaVariant Some None Ok Err

" Names being declared, and attributes.
syn match aljunaFunction "\%(\<fn\s\+\)\@<=\h\w*\ze\s*[\[(]"
syn match aljunaAttribute "@\h\w*"

" Numbers: 42, 1_000, 0xff, 0o755, 0b1010, 1.5, 2.5e-3. A dot must be
" followed by a digit to be a fraction, so 0..n stays a range.
syn match aljunaNumber "\<\d[0-9_]*\>"
syn match aljunaNumber "\<0[xX][0-9A-Fa-f_]\+\>"
syn match aljunaNumber "\<0[oO][0-7_]\+\>"
syn match aljunaNumber "\<0[bB][01_]\+\>"
syn match aljunaFloat "\<\d[0-9_]*\.\d[0-9_]*\%([eE][+-]\=\d[0-9_]*\)\=\>"
syn match aljunaFloat "\<\d[0-9_]*[eE][+-]\=\d[0-9_]*\>"

" Strings, raw strings, f-strings and runes.
syn match aljunaEscapeError contained "\\."
syn match aljunaEscape contained "\\\%([ntr\\0\"']\|x\x\{2}\|u{\x\{1,6}}\)"
syn region aljunaString start=+"+ skip=+\\\\\|\\"+ end=+"+ contains=aljunaEscapeError,aljunaEscape,@Spell
syn region aljunaRawString start=+\<r"+ end=+"+
syn region aljunaFString start=+\<f"+ skip=+\\\\\|\\"+ end=+"+ contains=aljunaEscapeError,aljunaEscape,aljunaInterpolation,aljunaBraceEscape
" An interpolation holds any expression, strings and braces included.
syn region aljunaInterpolation matchgroup=aljunaInterpolationDelimiter start=+{+ end=+}+ contained contains=ALLBUT,aljunaInterpolation,aljunaEscape,aljunaEscapeError,aljunaBraceEscape,aljunaTodo
syn region aljunaInnerBraces start=+{+ end=+}+ contained transparent contains=ALLBUT,aljunaInterpolation,aljunaFormatSpec,aljunaEscape,aljunaEscapeError,aljunaBraceEscape,aljunaTodo
syn match aljunaFormatSpec contained ":[0-]\=\d*\%(\.\d\+\)\=[xXobfeg]\=\ze}"
" Defined after the interpolation so that {{ wins over { at the same place.
syn match aljunaBraceEscape contained "{{\|}}"
syn match aljunaRune "'\%([^'\\]\|\\\%([ntr\\0\"']\|x\x\{2}\|u{\x\{1,6}}\)\)'"

" Comments. /// alone on its line documents the declaration below;
" //// and a /// after code are ordinary comments.
syn keyword aljunaTodo contained TODO FIXME XXX NOTE
syn region aljunaComment start="//" end="$" contains=aljunaTodo,@Spell
syn region aljunaBlockComment start="/\*" end="\*/" contains=aljunaTodo,@Spell
syn match aljunaDocComment "^\s*///\%(/\)\@!.*$" contains=aljunaTodo,@Spell

hi def link aljunaConditional Conditional
hi def link aljunaRepeat Repeat
hi def link aljunaStatement Statement
hi def link aljunaOperatorWord Operator
hi def link aljunaDeclaration Keyword
hi def link aljunaModifier StorageClass
hi def link aljunaContextual Keyword
hi def link aljunaBoolean Boolean
hi def link aljunaConstant Constant
hi def link aljunaType Type
hi def link aljunaTypeName Type
hi def link aljunaVariant Constant
hi def link aljunaFunction Function
hi def link aljunaAttribute PreProc
hi def link aljunaNumber Number
hi def link aljunaFloat Float
hi def link aljunaString String
hi def link aljunaRawString String
hi def link aljunaFString String
hi def link aljunaRune Character
hi def link aljunaEscape SpecialChar
hi def link aljunaBraceEscape SpecialChar
hi def link aljunaEscapeError Error
hi def link aljunaFormatSpec SpecialChar
hi def link aljunaInterpolationDelimiter Delimiter
hi def link aljunaComment Comment
hi def link aljunaBlockComment Comment
hi def link aljunaDocComment SpecialComment
hi def link aljunaTodo Todo

let b:current_syntax = "aljuna"
