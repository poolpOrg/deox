; Highlights for deoxlang. Where two patterns match a node the later
; one wins, so the general ones come first.

; ---------------------------------------------------------------------
; Names

(identifier) @variable

; A capitalised name in an expression is a type or a variant: Point{..},
; Shape.Circle(..), List[int]().
((identifier) @type
  (#match? @type "^[A-Z]"))

((binding_pattern) @variable)

((binding_pattern) @constructor
  (#match? @constructor "^[A-Z]"))

(type_identifier) @type

(field_identifier) @property

((selector_expression
  field: (field_identifier) @constructor)
  (#match? @constructor "^[A-Z]"))

(tuple_index) @number

; The numeric and built-in types, also where they convert: u8(x), u32.max.
((type_identifier) @type.builtin
  (#any-of? @type.builtin
    "int" "uint" "size" "offset"
    "i8" "i16" "i32" "i64" "i128"
    "u8" "u16" "u32" "u64" "u128"
    "f32" "f64" "f16" "bf16" "bool" "rune" "string" "bytes" "strbuf"))

((identifier) @type.builtin
  (#any-of? @type.builtin
    "int" "uint" "size" "offset"
    "i8" "i16" "i32" "i64" "i128"
    "u8" "u16" "u32" "u64" "u128"
    "f32" "f64" "f16" "bf16" "bool" "rune" "string" "bytes" "strbuf"))

(qualified_type
  path: (identifier) @module)

(qualified_identifier
  path: (identifier) @type)

(qualified_identifier
  name: (identifier) @constructor)

(variant_pattern
  variant: (identifier) @constructor)

(struct_pattern
  type: (identifier) @type)

; The types of a collection literal, [string, int]{...}, which the
; grammar reads as names.
(collection_types
  (identifier) @type)

(enum_variant
  name: (identifier) @constructor)

((identifier) @constructor
  (#any-of? @constructor "Some" "None" "Ok" "Err"))

((binding_pattern) @constructor
  (#any-of? @constructor "None"))

(import_declaration
  alias: (identifier) @module)

; ---------------------------------------------------------------------
; Functions

(call_expression
  function: (identifier) @function)

(call_expression
  function: (selector_expression
    field: (field_identifier) @function.method))

; Shape.Circle(r: 1.0), Some(x): a variant, not a call.
((call_expression
  function: (identifier) @type)
  (#match? @type "^[A-Z]"))

((call_expression
  function: (selector_expression
    field: (field_identifier) @constructor))
  (#match? @constructor "^[A-Z]"))

((call_expression
  function: (identifier) @constructor)
  (#any-of? @constructor "Some" "Ok" "Err"))

((call_expression
  function: (identifier) @function.builtin)
  (#any-of? @function.builtin "print" "panic" "close" "swap" "replace"))

((call_expression
  function: (identifier) @type.builtin)
  (#any-of? @type.builtin
    "int" "uint" "size" "offset"
    "i8" "i16" "i32" "i64" "i128"
    "u8" "u16" "u32" "u64" "u128"
    "f32" "f64" "f16" "bf16" "bool" "rune" "string" "bytes" "strbuf"))

(function_declaration
  name: (identifier) @function)

(function_declaration
  receiver: (receiver)
  name: (identifier) @function.method)

(function_declaration
  owner: (type_identifier)
  name: (identifier) @function.method)

(parameter
  name: (identifier) @variable.parameter)

(closure_parameter
  name: (identifier) @variable.parameter)

(function_type_parameter
  name: (identifier) @variable.parameter)

(named_argument
  name: (identifier) @variable.parameter)

(with_binding
  name: (identifier) @variable)

(from_clause
  source: (identifier) @variable.parameter)

; ---------------------------------------------------------------------
; Attributes and labels

(attribute
  "@" @attribute
  name: (identifier) @attribute)

(label) @label

; ---------------------------------------------------------------------
; Literals

(integer_literal) @number
(float_literal) @number
(boolean_literal) @boolean
(nil_literal) @constant.builtin
(rune_literal) @character

(string_literal) @string
(raw_string_literal) @string
(fstring_literal) @string
(command_string) @string
(spread) @operator
(escape_sequence) @string.escape
(format_spec) @string.special

(import_declaration
  path: (string_literal) @string.special)

(link_declaration
  library: (string_literal) @string.special)

; ---------------------------------------------------------------------
; Comments

(comment) @comment
(shebang) @keyword.directive

((comment) @comment.documentation
  (#match? @comment.documentation "^///([^/]|$)"))

; ---------------------------------------------------------------------
; Keywords

[
  "fn"
  "let"
  "const"
  "struct"
  "enum"
  "interface"
  "type"
  "extern"
  "unsafe"
  "asm"
  "chan"
  "ref"
  "mut"
  "weak"
  "with"
  "where"
  "from"
  "in"
  "onexit"
  "onerror"
  "discard"
] @keyword

[
  "import"
  "link"
] @keyword.import

[
  "if"
  "else"
  "match"
  "select"
] @keyword.conditional

[
  "for"
  "while"
  "loop"
  "break"
  "continue"
] @keyword.repeat

"return" @keyword.return

"or" @keyword.operator
"as" @keyword.operator

(visibility_modifier) @keyword.modifier
(mode) @keyword.modifier
(shared_mode) @keyword.modifier
(subject_mode) @keyword.modifier
(borrow_modifier) @keyword.modifier

(wildcard_pattern) @variable.builtin

; ---------------------------------------------------------------------
; Operators and punctuation

[
  "+" "-" "*" "/" "%"
  "<<" ">>" "&" "|" "^" "~"
  "!" "&&" "||"
  "==" "!=" "<" "<=" ">" ">="
  "="
  "+=" "-=" "*=" "/=" "%=" "<<=" ">>=" "&=" "|=" "^="
  "<-" "->" "=>" ".." "..=" "?"
] @operator

(at_pattern
  "@" @operator)

(variadic_marker) @punctuation.special

[ "(" ")" "[" "]" "{" "}" ] @punctuation.bracket

[ "," "." ":" ";" ] @punctuation.delimiter

; The braces of an f-string's interpolation, after the brackets above.
(interpolation
  "{" @punctuation.special
  "}" @punctuation.special)

(interpolation
  ":" @punctuation.special)

(variadic_modifier) @operator
