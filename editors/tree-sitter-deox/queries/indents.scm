; Indentation, in nvim-treesitter's captures. Helix and Zed spell
; theirs differently: see queries/helix/indents.scm and
; ../zed/languages/deox/indents.scm.

[
  (block)
  (field_declaration_list)
  (enum_variant_list)
  (interface_body)
  (match_block)
  (select_statement)
  (field_initializer_list)
  (array_elements)
  (array_literal)
  (arguments)
  (parameters)
  (closure_parameters)
  (tuple_expression)
  (tuple_type)
  (tuple_pattern)
  (type_arguments)
  (type_parameters)
  (struct_pattern)
] @indent.begin

; A case's statements sit one level below it.
[
  (select_case)
  (default_case)
] @indent.begin

[
  "}"
  "]"
  ")"
] @indent.end

[
  "}"
  "]"
  ")"
] @indent.branch

; `else` on its own line stands under its `if`.
(else_clause
  "else" @indent.branch)

[
  (comment)
  (string_literal)
  (raw_string_literal)
  (fstring_literal)
  (cmd_literal)
] @indent.auto
