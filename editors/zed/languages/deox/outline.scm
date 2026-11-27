; The outline panel and the breadcrumbs: declarations by name.
(function_declaration
  (visibility_modifier)? @context
  "fn" @context
  owner: (type_identifier)? @context
  name: (identifier) @name) @item

(struct_declaration
  (visibility_modifier)? @context
  "struct" @context
  name: (type_identifier) @name) @item

(enum_declaration
  (visibility_modifier)? @context
  "enum" @context
  name: (type_identifier) @name) @item

(enum_variant
  name: (identifier) @name) @item

(interface_declaration
  (visibility_modifier)? @context
  "interface" @context
  name: (type_identifier) @name) @item

(type_declaration
  (visibility_modifier)? @context
  "type" @context
  name: (type_identifier) @name) @item

(field_declaration
  name: (field_identifier) @name) @item

(source_file
  (let_declaration
    (visibility_modifier)? @context
    ["let" "mut"] @context
    pattern: (binding_pattern) @name) @item)
