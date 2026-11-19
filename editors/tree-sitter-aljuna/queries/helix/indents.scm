; Indentation, in Helix's captures: copy to
; runtime/queries/aljuna/indents.scm.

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
  (select_case)
  (default_case)
] @indent

[
  "}"
  "]"
  ")"
] @outdent

; A case label stands at the level of its select.
(select_case
  "case" @outdent)

(default_case
  "default" @outdent)
