; Indentation, in Helix's captures: copy to
; runtime/queries/deox/indents.scm.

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
  (list_elements)
  (set_elements)
  (map_entries)
  (arguments)
  (parameters)
  (closure_parameters)
  (tuple_expression)
  (tuple_type)
  (tuple_pattern)
  (type_arguments)
  (type_parameters)
  (struct_pattern)
] @indent

[
  "}"
  "]"
  ")"
] @outdent

