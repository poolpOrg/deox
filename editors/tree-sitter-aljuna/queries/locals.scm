; Scopes, definitions and references, for highlighting a name as what
; it was declared to be and for jumping between its uses in a file.

; Scopes
[
  (function_declaration)
  (closure_expression)
  (block)
  (for_statement)
  (while_statement)
  (if_expression)
  (match_arm)
  (with_statement)
  (select_case)
] @local.scope

; Definitions
(parameter
  name: (identifier) @local.definition)

(closure_parameter
  name: (identifier) @local.definition)

(with_binding
  name: (identifier) @local.definition)

; Every name a pattern binds: a let, a for, an if let, a match arm.
(binding_pattern) @local.definition

; Point{ x, y }: a field named alone binds under its own name.
(field_pattern
  name: (field_identifier) @local.definition
  !pattern)

; case v := <-ch
(select_case
  binding: (identifier) @local.definition)

(type_parameter
  name: (type_identifier) @local.definition)

; References
(identifier) @local.reference
(type_identifier) @local.reference
