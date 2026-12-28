/**
 * Tree-sitter grammar for deox, written from internal/lexer,
 * internal/parser and SYNTAX.md.
 *
 * Statement terminators. The compiler's lexer inserts a terminator at a
 * line break when the last token could end a statement and the next
 * line does not begin with a selector's dot, as Go's does but for the
 * dot. Here the line break is a token of its own, _line_break, which
 * src/scanner.c produces only in a parse state that accepts one and
 * only when the next line does not begin with a dot; everywhere else it
 * is whitespace. The two agree on every program the compiler accepts,
 * with one exception the grammar spells out: an `else` may begin the
 * line after its `if` block (else_clause).
 *
 * The grammar is more lenient than the compiler where leniency costs
 * nothing: an editor's tree should survive what the compiler refuses.
 *
 * @file deox grammar for tree-sitter
 * @license ISC
 */

/// <reference types="tree-sitter-cli/dsl" />
// @ts-check

const PREC = {
  closure: -2,
  control: -1,
  or: 1,
  range: 2,
  lor: 3,
  land: 4,
  compare: 5,
  add: 6,
  mul: 7,
  pow: 8,
  as: 9,
  unary: 10,
  postfix: 11,
};

// A comma-separated list with an optional trailing comma, possibly empty.
function commaSep(rule) {
  return optional(commaSep1(rule));
}

function commaSep1(rule) {
  return seq(rule, repeat(seq(',', rule)), optional(','));
}

// sep1 is one or more of rule, separated by sep, as `int | f64`.
function sep1(rule, sep) {
  return seq(rule, repeat(seq(sep, rule)));
}

// The members of a braced body: fields, variants, arms. Each ends in a
// comma, a terminator, or the closing brace.
function members($, rule) {
  return seq(
    '{',
    repeat(choice(seq(rule, choice(',', $._terminator)), $._terminator)),
    optional(rule),
    '}',
  );
}

// Statements up to a closing brace.
function statements($) {
  return seq(
    repeat(choice(seq($._statement, $._terminator), $._terminator)),
    optional($._statement),
  );
}

// A loop's attributes, @bound(n) (SYNTAX §16): each on the loop's line
// or on a line of its own above it.
function loopAttributes($) {
  return repeat(seq(field('attribute', $.attribute), optional($._line_break)));
}

// The three loops, each a statement that follows a => (SYNTAX §8).
function loops($) {
  return [$.for_statement, $.while_statement, $.loop_statement];
}

module.exports = grammar({
  name: 'deox',

  word: $ => $.identifier,

  externals: $ => [$._line_break],

  extras: $ => [/\s/, $.comment],

  supertypes: $ => [$._expression, $._type, $._pattern, $._statement, $._declaration],

  inline: $ => [$._type_name, $._path],

  conflicts: $ => [
    // `T[3]` is a type argument, or a unit that starts with a factor;
    // the checker allows a factor in a unit declaration only.
    [$.unit_factor, $.type_arguments],
    // `f64[si.m` is a unit of a package, or a qualified type argument.
    [$.unit_name, $.qualified_type],
    // `if x {`: x{...} is a struct literal or x is the condition and the
    // brace opens the block. Both are tried; the one that parses stays.
    [$._expression, $._struct_type],
    // `[n]` is a one-element array literal, or the length of `[n]T{...}`.
    [$.array_literal, $.array_type],
    // `[]` is the empty literal, or the empty types of `[]{...}`; and
    // `[a, b]` is an array literal or the types of a collection literal.
    [$.array_literal, $.collection_types],
    // `[[]` begins an array literal of an empty one, or the slice type
    // among a collection literal's types, `[[]u8][...]`.
    [$.array_literal, $.slice_type],
    [$.array_type, $.array_literal, $.collection_types],
    [$.slice_type, $.array_literal, $.collection_types],
    // A line break after an if block ends the statement, or precedes
    // the else that begins the next line.
    [$.if_expression],
    // At a script's top level `fn (` opens a method, or a closure that
    // is a statement of its own.
    [$.parameter, $.closure_parameter],
    // At a script's top level an attribute is the file's, or a loop's,
    // `@bound(n)`, which the next line decides.
    [$.source_file, $.for_statement, $.while_statement, $.loop_statement, $.labeled_statement],
    // `p.command(` begins a command literal, or the call of a method
    // command; the string after it decides, and the literal wins a tie.
    [$._expression, $.command_literal],
    // `fn()` begins a closure, `fn() => x`, or a function type among a
    // collection literal's types, `[fn() -> M][]`; what follows the
    // result decides.
    [$.closure_parameters, $.function_type],
    // `fn(x` among a collection literal's brackets: x names a closure's
    // parameter, `[fn(x: int) -> int => x]`, or is a function type's
    // parameter type, `[fn(int) -> int][]`; the `=>` or the block after
    // the result decides. At one precedence, so neither is dropped
    // before it (#2159; namedkinds.dx:112 had main's tree fail).
    [$.closure_parameter, $.function_type_parameter],
    [$.closure_parameter, $._type],
    // `*(*[4]u8, ...)`: a pointer to the tuple whose element is the
    // pointer, among a type argument's brackets (#2151).
    [$._type, $._tuple_pointer_type],
  ],

  rules: {
    // A script, whose first line is #!, has statements at the top level
    // too (SPEC §11.15); the compiler refuses them in any other file.
    source_file: $ => seq(
      repeat(choice(
        // First in the file for the compiler; here anywhere among the
        // terminators, since a blank line before it is a line break.
        $.shebang,
        $.attribute,
        seq(choice($._declaration, $._top_statement), $._terminator),
        $._terminator,
      )),
      optional(choice($._declaration, $._top_statement)),
    ),

    // The statements but the let, a declaration there, and fill.
    _top_statement: $ => choice(
      $.expression_statement,
      $.assignment_statement,
      $.send_statement,
      $.for_statement,
      $.while_statement,
      $.loop_statement,
      $.labeled_statement,
      $.exit_statement,
      $.discard_statement,
      $.unsafe_block,
      $.asm_statement,
      $.select_statement,
      $.with_statement,
    ),

    _terminator: $ => choice($._line_break, ';'),

    // -----------------------------------------------------------------
    // Declarations

    _declaration: $ => choice(
      $.import_declaration,
      $.link_declaration,
      $.let_declaration,
      $.const_declaration,
      $.function_declaration,
      $.struct_declaration,
      $.enum_declaration,
      $.interface_declaration,
      $.type_declaration,
      $.unit_declaration,
    ),

    // unit m, a base unit; unit N = kg * m / s**2, an alias (docs/units.md).
    unit_declaration: $ => seq(
      optional($.visibility_modifier),
      'unit',
      field('name', $.identifier),
      optional(seq('=', field('value', $._unit_expression))),
    ),

    // A unit expression: names, * and /, ** with an integer, 1,
    // numbers and parentheses. A number other than 1 is a scaled
    // unit's factor: unit km = 1000 * m.
    _unit_expression: $ => choice(
      $.unit_name,
      $.unit_one,
      $.unit_factor,
      $.unit_binary_expression,
      $.unit_power_expression,
      $.unit_parenthesized_expression,
    ),

    // si.m has qualified_type's precedence, so that f64[si.m / si.s] is
    // tried as both; where both parse, T[io.Error], the type stays.
    unit_name: $ => choice(
      field('name', $.identifier),
      prec.dynamic(-2, prec.right(2, seq(prec(2, seq(field('package', $.identifier), '.')), field('name', $.identifier)))),
    ),

    unit_one: _ => '1',

    unit_factor: $ => choice($.integer_literal, $.float_literal),

    unit_binary_expression: $ => prec.left(1, seq(
      field('left', $._unit_expression),
      field('operator', choice('*', '/')),
      field('right', $._unit_expression),
    )),

    unit_power_expression: $ => prec.left(2, seq(
      field('base', $._unit_expression),
      '**',
      optional('-'),
      field('exponent', $.integer_literal),
    )),

    unit_parenthesized_expression: $ => seq('(', $._unit_expression, ')'),

    // @name or @name(args), before the declaration it applies to or
    // alone on its line at the top of the file.
    attribute: $ => prec.right(seq(
      '@',
      field('name', $.identifier),
      optional(field('arguments', $.attribute_arguments)),
    )),

    attribute_arguments: $ => seq(token.immediate('('), commaSep(choice($._expression, $.named_argument)), ')'),

    visibility_modifier: _ => 'pub',

    import_declaration: $ => seq(
      'import',
      optional(field('alias', $.identifier)),
      field('path', $.string_literal),
    ),

    link_declaration: $ => seq('link', field('library', $.string_literal)),

    // A package-level let or let mut, and the statement.
    let_declaration: $ => seq(
      optional($.visibility_modifier),
      'let',
      optional('mut'),
      field('pattern', $._pattern),
      optional(seq(':', field('type', $._type))),
      optional(seq('=', field('value', $._expression))),
    ),

    // const NAME: T = value, computed when the program is built
    // (docs/consteval.md).
    const_declaration: $ => seq(
      optional($.visibility_modifier),
      'const',
      field('name', $.identifier),
      optional(seq(':', field('type', $._type))),
      // Without a value the checker refuses it ("needs a value"); the
      // parser takes it, and so does this (#2165).
      optional(seq('=', field('value', $._expression))),
    ),

    function_declaration: $ => seq(
      optional($.visibility_modifier),
      optional(seq('extern', field('abi', $.string_literal))),
      'fn',
      optional(field('receiver', $.receiver)),
      choice(
        // fn name[T](...)
        seq(
          field('name', $.identifier),
          optional(field('type_parameters', $.type_parameters)),
        ),
        // fn Type[A].name[T](...): a function on a type.
        seq(
          field('owner', alias($.identifier, $.type_identifier)),
          optional(field('owner_parameters', $.type_parameters)),
          '.',
          field('name', $.identifier),
          optional(field('type_parameters', $.type_parameters)),
        ),
      ),
      field('parameters', $.parameters),
      // -> mut E is index_mut's place; -> borrow T is the type borrow T.
      optional(seq('->', optional('mut'), field('result', $._type))),
      optional($.from_clause),
      optional($.where_clause),
      optional(choice(
        field('body', $.block),
        // fn area(r: f64) -> f64 => 3.14 * r * r: an expression body, or
        // what a match arm takes, one assignment or send, or a loop with
        // no result (#1466).
        seq('=>', field('body', choice($._expression, $.assignment_statement, $.send_statement, ...loops($)))),
        // extern "c" fn f(...) asm { amd64 { ... } }: a whole function
        // in assembly (docs/asm.md).
        field('body', $.asm_statement),
      )),
    ),

    receiver: $ => seq('(', $.parameter, ')'),

    parameters: $ => seq(
      '(',
      commaSep(choice(
        $.parameter,
        // An interface method's receiver mode: fn next(mut).
        $.mode,
        $.variadic_marker,
      )),
      ')',
    ),

    // name: mode Type, then the two forms a parameter may add: a
    // variadic `xs: ..T` and a default `p: T = expr`.
    // At closure_parameter's precedence, so that a script's `fn (`
    // stays a method or a closure until what follows decides (see
    // conflicts).
    parameter: $ => prec(1, seq(
      field('name', $.identifier),
      ':',
      optional(choice($.mode, $.group_mode)),
      optional($.variadic_modifier),
      field('type', $._type),
      optional(seq('=', field('default', $._expression))),
    )),

    // tile: group [N]T, a kernel's workgroup memory; group is a word
    // only there.
    group_mode: _ => 'group',

    variadic_modifier: _ => '..',

    mode: _ => choice('mut', 'own'),

    // The C variadic part of an extern function.
    variadic_marker: _ => '...',

    from_clause: $ => seq('from', field('source', $.identifier)),

    where_clause: $ => prec.right(seq('where', $.constraint, repeat(seq(',', $.constraint)))),

    constraint: $ => seq(
      field('left', $._type),
      choice(
        seq(':', field('bounds', $.bounds)),
        seq('==', field('right', $._type)),
      ),
    ),

    bounds: $ => seq($._type, repeat(seq('+', $._type))),

    type_parameters: $ => seq('[', commaSep1($.type_parameter), ']'),

    type_parameter: $ => seq(
      field('name', alias($.identifier, $.type_identifier)),
      optional(seq(':', field('bounds', $.bounds))),
    ),

    struct_declaration: $ => seq(
      optional($.visibility_modifier),
      'struct',
      field('name', alias($.identifier, $.type_identifier)),
      optional(field('type_parameters', $.type_parameters)),
      optional(seq(':', field('implements', $._type), repeat(seq(',', field('implements', $._type))))),
      field('body', $.field_declaration_list),
    ),

    field_declaration_list: $ => members($, $.field_declaration),

    // A field's attributes, @tag(...), before it on its line or on
    // lines of their own.
    field_declaration: $ => seq(
      repeat(seq($.attribute, optional($._line_break))),
      optional($.visibility_modifier),
      optional('mut'),
      field('name', alias($.identifier, $.field_identifier)),
      ':',
      field('type', $._type),
    ),

    enum_declaration: $ => seq(
      optional($.visibility_modifier),
      'enum',
      field('name', alias($.identifier, $.type_identifier)),
      optional(field('type_parameters', $.type_parameters)),
      field('body', $.enum_variant_list),
    ),

    enum_variant_list: $ => members($, $.enum_variant),

    // A variant's attributes, @tag(...), as a field's.
    enum_variant: $ => seq(
      repeat(seq($.attribute, optional($._line_break))),
      field('name', $.identifier),
      optional(seq('(', commaSep($.variant_field), ')')),
    ),

    variant_field: $ => seq(
      optional(seq(field('name', alias($.identifier, $.field_identifier)), ':')),
      field('type', $._type),
    ),

    interface_declaration: $ => seq(
      optional($.visibility_modifier),
      'interface',
      field('name', alias($.identifier, $.type_identifier)),
      optional(field('type_parameters', $.type_parameters)),
      field('body', $.interface_body),
    ),

    // A method's attributes, @realtime and the other effects, before
    // it on its line or on lines of their own, as a field's.
    interface_body: $ => members($, choice(
      $.associated_type,
      seq(repeat(seq($.attribute, optional($._line_break))), $.function_declaration),
    )),

    // type Failure: Error, a bound every implementer's binding meets
    // (#1441).
    associated_type: $ => seq(
      'type',
      field('name', alias($.identifier, $.type_identifier)),
      optional(seq(':', field('bounds', $.bounds))),
    ),

    type_declaration: $ => seq(
      optional($.visibility_modifier),
      'type',
      field('name', alias($.identifier, $.type_identifier)),
      optional(field('type_parameters', $.type_parameters)),
      '=',
      field('type', $._type),
    ),

    // -----------------------------------------------------------------
    // Types

    // Where a name could be read as a type or as an expression, between
    // the brackets of `List[ref Node]()`, it is a type, as the parser
    // has it: hence the precedences on the type rules below.
    _type: $ => choice(
      prec(1, alias($.identifier, $.type_identifier)),
      $.qualified_type,
      $.unit_type,
      $.generic_type,
      $.slice_type,
      $.array_type,
      $.tuple_type,
      $.ref_type,
      $.weak_type,
      $.chan_type,
      $.pointer_type,
      $.borrow_type,
      $.function_type,
      $.optional_type,
      $.fallible_type,
    ),

    _type_name: $ => choice(alias($.identifier, $.type_identifier), $.qualified_type),

    // io.Error, I.Item, prelude.Error
    qualified_type: $ => prec.right(2, seq(
      repeat1(prec(2, seq(field("path", $.identifier), "."))),
      field('name', alias($.identifier, $.type_identifier)),
    )),

    generic_type: $ => prec(2, seq(
      field('type', $._type_name),
      field('arguments', $.type_arguments),
    )),

    // A constant stands for a parameter N: size, Simd[f32, 4].
    type_arguments: $ => seq('[', commaSep1(choice($._type, $.bound_set, $.bound_param, $.integer_literal)), ']'),

    // f64[m/s]: a built-in number with a unit (docs/units.md). The
    // bracket after a number's name holds a unit expression, never a
    // type argument; the name is any identifier here, as the parser
    // decides by the name and the grammar need not.
    unit_type: $ => prec.dynamic(1, prec(2, seq(
      field('type', alias($.identifier, $.type_identifier)),
      '[',
      field('unit', $._unit_expression),
      ']',
    ))),

    // List[E: Codec], in a fields[...] alternative or a match type arm:
    // an element the bounds say what it is.
    bound_param: $ => seq(
      field('name', alias($.identifier, $.type_identifier)),
      ':',
      field('bounds', $.bounds),
    ),

    // The argument of a fields[...] bound: int | string | equatable + Encode.
    bound_set: $ => prec.left(seq($._type, repeat1(seq(choice('|', '+'), $._type)))),

    // T? is Option[T] and T! is Result[T, Error]. A suffix applies to
    // the whole type to its left, so the prefix types below bind
    // tighter than it (chan T? is an optional channel), and a function
    // type's result takes it (fn() -> int? returns an int?).
    optional_type: $ => prec.left(-1, seq(field('element', $._type), '?')),

    fallible_type: $ => prec.left(-1, seq(field('element', $._type), '!')),

    slice_type: $ => seq('[', ']', field('element', $._type)),

    array_type: $ => seq('[', field('length', $._expression), ']', field('element', $._type)),

    tuple_type: $ => prec(1, seq('(', commaSep($._type), ')')),

    ref_type: $ => seq(choice(seq('ref', optional('mut')), 'shared'), field('element', $._type)),

    weak_type: $ => seq('weak', optional('mut'), field('element', $._type)),

    chan_type: $ => prec(1, seq('chan', field('element', $._type))),

    pointer_type: $ => seq('*', optional('mut'), field('element', $._type)),

    // borrow Node: a value of an @arena struct that an arena made.
    borrow_type: $ => prec.right(seq('borrow', field('element', $._type))),

    // A C function pointer type may carry the effects a call of it
    // keeps: @noblock extern "c" fn(...).
    function_type: $ => prec.right(-2, seq(
      optional(seq(repeat(field('effect', $.attribute)), 'extern', field('abi', $.string_literal))),
      'fn',
      '(',
      commaSep(choice($.function_type_parameter, $.variadic_marker)),
      ')',
      optional(seq('->', field('result', $._type))),
    )),

    function_type_parameter: $ => prec(1, seq(
      optional(seq(field('name', $.identifier), ':')),
      optional($.mode),
      field('type', $._type),
    )),

    // -----------------------------------------------------------------
    // Statements

    _statement: $ => choice(
      $.let_declaration,
      $.expression_statement,
      $.assignment_statement,
      $.send_statement,
      $.for_statement,
      $.while_statement,
      $.loop_statement,
      $.labeled_statement,
      $.exit_statement,
      $.discard_statement,
      $.unsafe_block,
      $.asm_statement,
      $.select_statement,
      $.with_statement,
      $.fill_statement,
    ),

    // f: value, in the loop of a literal it fills.
    fill_statement: $ => seq(
      field('field', alias($.identifier, $.field_identifier)),
      ':',
      field('value', $._expression),
    ),

    expression_statement: $ => $._expression,

    block: $ => seq('{', statements($), '}'),

    assignment_statement: $ => seq(
      field('left', $._expression),
      field('operator', choice('=', '+=', '-=', '*=', '/=', '%=', '<<=', '>>=', '&=', '|=', '^=')),
      field('right', $._expression),
    ),

    send_statement: $ => seq(
      field('channel', $._expression),
      '<-',
      field('value', $._expression),
    ),

    // A loop's attributes, @bound(n), before it on its line or on
    // lines of their own, and before its label when it has one.
    for_statement: $ => seq(
      loopAttributes($),
      'for',
      field('pattern', $._pattern),
      // `for i, x in xs`: the parser takes the comma, for the checker to
      // say the pair is a tuple from enumerate (#2165).
      repeat(seq(',', field('pattern', $._pattern))),
      'in',
      field('iterator', $._expression),
      field('body', choice($.block, $.arrow_body)),
    ),

    while_statement: $ => seq(
      loopAttributes($),
      'while',
      field('condition', choice($._expression, $.let_condition)),
      field('body', choice($.block, $.arrow_body)),
    ),

    // The body of an if, an else, a for or a while written => stmt: one
    // statement, what a match arm takes or a loop (SYNTAX §8).
    arrow_body: $ => prec.right(seq(
      '=>',
      choice(
        $._expression,
        $.assignment_statement,
        $.send_statement,
        ...loops($),
      ),
    )),

    loop_statement: $ => seq(loopAttributes($), 'loop', field('body', $.block)),

    // A label stands above its loop.
    labeled_statement: $ => seq(
      loopAttributes($),
      field('label', alias($.identifier, $.label)),
      ':',
      choice($.for_statement, $.while_statement, $.loop_statement),
    ),

    exit_statement: $ => seq(choice('onexit', 'onerror'), $._statement),

    discard_statement: $ => seq('discard', $._expression),


    unsafe_block: $ => seq('unsafe', $.block),

    // asm { amd64 { "rdtsc" ... } arm64 { ... } } (docs/asm.md). A line
    // is a template string, or an operand, a clobber list or the
    // options, which all begin with a word and a parenthesised list;
    // the compiler tells them apart.
    asm_statement: $ => seq('asm', members($, $.asm_block)),

    // 386 is a number, as in a file suffix: the 32-bit x86's block.
    asm_block: $ => seq(
      field('architecture', choice($.identifier, $.integer_literal)),
      members($, choice($.string_literal, $.asm_operand)),
    ),

    asm_operand: $ => seq(
      optional(seq(field('name', $.identifier), '=')),
      // in, out, lateout, inout; sym and const in a whole function,
      // whose argument is an expression and which take no value.
      field('kind', choice($.identifier, alias('const', $.identifier))),
      '(',
      commaSep($._expression),
      ')',
      optional(seq(
        field('value', $._expression),
        optional(seq('=>', field('place', $._expression))),
      )),
    ),

    with_statement: $ => seq(
      'with',
      $.with_binding,
      repeat(seq(',', $.with_binding)),
      field('body', $.block),
    ),

    with_binding: $ => seq(field('name', $.identifier), '=', field('value', $._expression)),

    // select's arms are written as a match's (SYNTAX §11): a receive,
    // a receive bound to a pattern, a send, or `_`, taken when nothing
    // else is ready; each with a block or one statement.
    select_statement: $ => seq('select', members($, $.select_arm)),

    select_arm: $ => seq(
      choice(
        // v = <-ch, <-ch
        seq(
          optional(seq(field('binding', alias($.identifier, $.binding_pattern)), '=')),
          field('receive', $.unary_expression),
        ),
        // ch <- v
        $.send_statement,
        $.wildcard_pattern,
      ),
      '=>',
      field('body', $._statement),
    ),

    // -----------------------------------------------------------------
    // Expressions

    _expression: $ => choice(
      $.identifier,
      $.integer_literal,
      $.float_literal,
      $.string_literal,
      $.raw_string_literal,
      $.fstring_literal,
      $.command_literal,
      $.rune_literal,
      $.boolean_literal,
      $.nil_literal,
      $.unit_expression,
      $.parenthesized_expression,
      $.tuple_expression,
      $.array_literal,
      $.typed_array_literal,
      $.collection_literal,
      $.struct_literal,
      $.closure_expression,
      $.if_expression,
      $.match_expression,
      $.match_type_expression,
      $.block,
      $.return_expression,
      $.break_expression,
      $.continue_expression,
      $.chan_expression,
      $.unary_expression,
      $.ref_expression,
      $.weak_expression,
      $.binary_expression,
      $.as_expression,
      $.range_expression,
      $.or_expression,
      $.selector_expression,
      $.call_expression,
      $.index_expression,
      $.try_expression,
    ),

    unit_expression: _ => seq('(', ')'),

    parenthesized_expression: $ => seq('(', $._expression, ')'),

    // A tuple between the brackets of an expression may be a type
    // argument, G[(int, fn(int) -> int)], whose elements may then be a
    // function type or an array type, which no expression spells
    // (#2151); elsewhere the checker refuses a type there.
    tuple_expression: $ => seq(
      '(',
      $._tuple_element,
      ',',
      commaSep($._tuple_element),
      ')',
    ),

    _tuple_element: $ => choice(
      $._expression,
      prec(-1, $.function_type),
      prec(-1, $.array_type),
      // G[(int, []u8)]: the checker refuses the slice in a tuple, and
      // says so at the element (typeargtuple.dx, #2165).
      prec(-1, $.slice_type),
      prec(-1, alias($._tuple_pointer_type, $.pointer_type)),
    ),

    // *fn(int) -> int, *[4]u8 or *[]u8 in such a tuple: a pointer to
    // what no expression spells. Not *T at large, which would take
    // (*p as U)'s dereference for a type.
    _tuple_pointer_type: $ => seq('*', optional('mut'), field('element', choice($.function_type, $.array_type, $.slice_type))),

    array_literal: $ => seq('[', commaSep($._expression), ']'),

    // [4]u8{}, [2][3]u8{...}
    typed_array_literal: $ => seq(
      field('type', $.array_type),
      field('body', $.array_elements),
    ),

    // [int][1, 2], [string]{"a"}, [string, int]{"a": 1}, and with the
    // types left out []{"a"} and []{"a": 1} (SPEC §4.2). `[A][B]` at
    // the start of an expression is a list, never an array literal
    // indexed; but where an array literal reads as well before a brace,
    // `for x in [a, b] {`, it is one: the brace opens the block.
    collection_literal: $ => choice(
      prec.dynamic(1, seq(field('types', $.collection_types), field('body', $.list_elements))),
      prec.dynamic(-1, seq(field('types', $.collection_types), field('body', choice($.set_elements, $.map_entries)))),
    ),

    // The types are read as the expressions a name, pkg.T and List[T]
    // also are, so that `[a, b]` stays an array literal until what
    // follows says otherwise; the forms no expression has are types.
    collection_types: $ => seq('[', commaSep(choice(
      $._expression,
      // [[256]u16][]: a list of arrays.
      $.array_type,
      $.slice_type,
      $.ref_type,
      $.chan_type,
      $.function_type,
      $.pointer_type,
      // T!, which no expression is: T? reads as the expression x? does.
      alias($._fallible_element, $.fallible_type),
    )), ']'),

    _fallible_element: $ => seq(field('element', $._expression), '!'),

    list_elements: $ => seq('[', commaSep($._expression), ']'),

    set_elements: $ => seq('{', commaSep1($._expression), '}'),

    map_entries: $ => seq('{', commaSep($.map_entry), '}'),

    map_entry: $ => seq(field('key', $._expression), ':', field('value', $._expression)),

    array_elements: $ => seq('{', commaSep($._expression), '}'),

    struct_literal: $ => prec.dynamic(-1, seq(
      field('type', $._struct_type),
      field('body', choice($.field_initializer_list, $.field_fill)),
    )),

    // T{ for f in fields[T] { ...; f: value } }
    // The loop walks fields[X], which a struct literal could not follow:
    // fields[T] { f: 1 } is the loop's head and body.
    field_fill: $ => seq('{', alias($._fill_loop, $.for_statement), '}'),

    _fill_loop: $ => seq(
      'for',
      field('pattern', $._pattern),
      'in',
      field('iterator', alias($._fill_fields, $.index_expression)),
      field('body', $.block),
    ),

    _fill_fields: $ => seq(field('operand', $.identifier), '[', $.identifier, ']'),

    _struct_type: $ => choice($.identifier, $.selector_expression, $.index_expression),

    field_initializer_list: $ => seq('{', commaSep($.field_initializer), '}'),

    field_initializer: $ => seq(
      field('name', alias($.identifier, $.field_identifier)),
      ':',
      field('value', $._expression),
    ),

    // fn(a, b) { ... } and fn(x) => x * 2
    closure_expression: $ => prec.right(PREC.closure, seq(
      'fn',
      field('parameters', $.closure_parameters),
      optional(seq('->', field('result', $._type))),
      choice(
        seq('=>', field('body', choice($._expression, ...loops($)))),
        field('body', $.block),
      ),
    )),

    // At the precedence of function_type, so that `fn()` is tried as
    // both (see conflicts).
    closure_parameters: $ => prec(-2, seq('(', commaSep($.closure_parameter), ')')),

    // At the precedence of a function type's parameter and of a
    // function's, so that `fn(x` is tried as each (see conflicts).
    closure_parameter: $ => prec(1, seq(
      field('name', $.identifier),
      optional(seq(':', optional($.mode), field('type', $._type))),
    )),

    if_expression: $ => seq(
      'if',
      field('condition', choice($._expression, $.let_condition)),
      field('consequence', choice($.block, $.arrow_body)),
      optional(field('alternative', $.else_clause)),
    ),

    // if let P = x, while let P = own x
    let_condition: $ => seq(
      'let',
      field('pattern', $._pattern),
      '=',
      optional($.subject_mode),
      field('value', $._expression),
    ),

    // How a match, if let or while let takes its subject.
    subject_mode: _ => choice('own', 'mut'),

    else_clause: $ => seq(
      optional($._line_break),
      'else',
      choice($.block, $.arrow_body, $.if_expression),
    ),

    match_expression: $ => seq(
      'match',
      optional($.subject_mode),
      field('subject', $._expression),
      field('body', $.match_block),
    ),

    match_block: $ => members($, $.match_arm),

    match_arm: $ => seq(
      field('pattern', $._pattern),
      optional(field('guard', $.match_guard)),
      '=>',
      field('body', choice($._expression, $.assignment_statement, $.send_statement, ...loops($))),
    ),

    match_guard: $ => seq('if', $._expression),

    // match type f.type { int | f64 => ..., Encode => ..., _ => ... }:
    // the arm of a fields loop's round, chosen when the program is built;
    // match type T { f32 => ..., _ => ... }, the arm of an instance.
    match_type_expression: $ => seq(
      'match',
      'type',
      choice(
        seq(field('handle', $.identifier), '.', 'type'),
        field('param', alias($.identifier, $.type_identifier)),
      ),
      field('body', alias($.type_match_block, $.match_block)),
    ),

    type_match_block: $ => members($, $.type_arm),

    type_arm: $ => seq(
      field('pattern', choice($.wildcard_pattern, sep1($._type, '|'))),
      // The parser takes a guard, which the checker refuses on a type's
      // arm: read here, so the rest of the match keeps its tree (#2165).
      optional(field('guard', $.match_guard)),
      '=>',
      field('body', choice($._expression, $.assignment_statement, $.send_statement)),
    ),

    return_expression: $ => choice(
      prec.left(PREC.control, seq('return', $._expression)),
      prec(PREC.control - 1, 'return'),
    ),

    break_expression: $ => prec.right(seq('break', optional(alias($.identifier, $.label)))),

    continue_expression: $ => prec.right(seq('continue', optional(alias($.identifier, $.label)))),

    // chan Job(100), chan ()()
    chan_expression: $ => prec.right(seq(
      'chan',
      field('element', $._type),
      optional(seq('(', optional(field('capacity', $._expression)), ')')),
    )),

    unary_expression: $ => prec(PREC.unary, seq(
      field('operator', choice('-', '!', '~', '&', '*', '<-')),
      field('operand', $._expression),
    )),

    ref_expression: $ => prec(PREC.unary, seq(choice(seq('ref', optional('mut')), 'shared'), $._expression)),

    weak_expression: $ => prec(PREC.unary, seq('weak', $._expression)),

    // x as T: a conversion. It binds tighter than * and looser than a
    // prefix operator, so -x as u8 converts -x. x as? T is the downcast
    // of an interface value: the ? right after as is the operator's.
    as_expression: $ => prec.left(PREC.as, seq(
      field('value', $._expression),
      'as',
      optional(field('downcast', '?')),
      field('type', $._type),
    )),

    binary_expression: $ => {
      const table = [
        [PREC.pow, '**'],
        [PREC.mul, choice('*', '/', '%', '<<', '>>', '&')],
        [PREC.add, choice('+', '-', '|', '^')],
        [PREC.compare, choice('==', '!=', '<', '<=', '>', '>=')],
        [PREC.land, '&&'],
        [PREC.lor, '||'],
      ];
      return choice(...table.map(([p, op]) => prec.left(p, seq(
        field('left', $._expression),
        field('operator', op),
        field('right', $._expression),
      ))));
    },

    range_expression: $ => choice(
      prec.left(PREC.range, seq($._expression, choice('..', '..='), $._expression)),
      prec.right(PREC.range, seq($._expression, choice('..', '..='))),
      prec.left(PREC.range, seq(choice('..', '..='), $._expression)),
      prec.right(PREC.range, choice('..', '..=')),
    ),

    // x or fallback: lowest, and it associates to the right.
    or_expression: $ => prec.right(PREC.or, seq(
      field('value', $._expression),
      'or',
      field('fallback', $._expression),
    )),

    selector_expression: $ => prec(PREC.postfix, seq(
      field('operand', $._expression),
      '.',
      field('field', choice(
        alias($.identifier, $.field_identifier),
        $.tuple_index,
      )),
    )),

    // The 0 of t.0; t.0.1 is two of them, not a float.
    tuple_index: _ => /[0-9]+/,

    call_expression: $ => prec(PREC.postfix, seq(
      field('function', $._expression),
      field('arguments', $.arguments),
    )),

    // A spread argument, f(..list) or f(xs: ..list), reads as a range
    // without a lower bound: the same tokens, and the compiler's parser
    // tells them apart by where they stand.
    arguments: $ => seq('(', commaSep(choice($._expression, $.named_argument)), ')'),

    named_argument: $ => seq(field('name', $.identifier), ':', field('value', $._expression)),

    // xs[i], xs[a..b], List[int], Map[string, []u8]
    index_expression: $ => prec(PREC.postfix, seq(
      field('operand', $._expression),
      '[',
      commaSep1(choice($._expression, $._type_argument)),
      ']',
    )),

    // What can only be a type between the brackets of an expression,
    // [N]T without its elements among them (#2151).
    _type_argument: $ => choice(
      $.slice_type,
      $.ref_type,
      $.weak_type,
      $.pointer_type,
      $.function_type,
      $.chan_type,
      $.array_type,
      alias($.fallible_argument, $.fallible_type),
    ),

    // f[int!](x): T! where a type is parsed as an expression, and ! after
    // one is no operator. (T? there is a try_expression.)
    fallible_argument: $ => prec(PREC.postfix, seq(field('element', $._expression), '!')),

    try_expression: $ => prec(PREC.postfix, seq($._expression, '?')),

    // -----------------------------------------------------------------
    // Patterns

    _pattern: $ => choice(
      $.wildcard_pattern,
      // A bare name binds, unless it names a variant that carries
      // nothing: only the checker can tell. A constant is qualified,
      // Self.LIMIT or config.LIMIT, a variant_pattern here.
      alias($.identifier, $.binding_pattern),
      $.variant_pattern,
      $.struct_pattern,
      $.at_pattern,
      $.tuple_pattern,
      $.literal_pattern,
      $.range_pattern,
      $.or_pattern,
    ),

    wildcard_pattern: _ => '_',

    _path: $ => choice($.identifier, $.qualified_identifier),

    qualified_identifier: $ => seq(
      repeat1(seq(field('path', $.identifier), '.')),
      field('name', $.identifier),
    ),

    // Some(x), Shape.Circle(r), io.Error.NotFound
    variant_pattern: $ => choice(
      seq(field('variant', $._path), '(', commaSep($._pattern), ')'),
      field('variant', $.qualified_identifier),
    ),

    // Point{ x, y: 0 }
    struct_pattern: $ => seq(
      field('type', $._path),
      '{',
      commaSep($.field_pattern),
      '}',
    ),

    field_pattern: $ => seq(
      field('name', alias($.identifier, $.field_identifier)),
      optional(seq(':', field('pattern', $._pattern))),
    ),

    // name @ pattern: the alternatives to its right are all the pattern.
    at_pattern: $ => prec.right(seq(
      field('name', alias($.identifier, $.binding_pattern)),
      '@',
      field('pattern', $._pattern),
    )),

    tuple_pattern: $ => seq('(', commaSep($._pattern), ')'),

    literal_pattern: $ => seq(optional('-'), $._pattern_literal),

    _pattern_literal: $ => choice(
      $.integer_literal,
      $.float_literal,
      $.string_literal,
      $.raw_string_literal,
      $.rune_literal,
      $.boolean_literal,
    ),

    range_pattern: $ => seq(
      field('low', $.literal_pattern),
      choice('..', '..='),
      field('high', $.literal_pattern),
    ),

    or_pattern: $ => prec.left(1, seq($._pattern, '|', $._pattern)),

    // -----------------------------------------------------------------
    // Tokens

    identifier: _ => /[_\p{XID_Start}][_\p{XID_Continue}]*/u,

    integer_literal: _ => token(choice(
      /0[xX][0-9a-fA-F_]+/,
      /0[oO][0-7_]+/,
      /0[bB][01_]+/,
      /[0-9][0-9_]*/,
    )),

    float_literal: _ => token(choice(
      /[0-9][0-9_]*\.[0-9][0-9_]*([eE][+-]?[0-9]+)?/,
      /[0-9][0-9_]*[eE][+-]?[0-9]+/,
    )),

    boolean_literal: _ => choice('true', 'false'),

    nil_literal: _ => 'nil',

    string_literal: $ => seq(
      '"',
      repeat(choice(
        alias(token.immediate(prec(1, /[^"\\\n]+/)), $.string_content),
        $.escape_sequence,
      )),
      token.immediate('"'),
    ),

    escape_sequence: _ => token.immediate(seq(
      '\\',
      choice(
        /x[0-9a-fA-F]{2}/,
        /u\{[0-9a-fA-F]{1,6}\}/,
        /[^xu\n]/,
      ),
    )),

    // r"...": no escapes, and it may span lines.
    raw_string_literal: _ => token(seq('r"', /[^"]*/, '"')),

    rune_literal: _ => token(seq(
      '\'',
      choice(
        /[^'\\\n]/,
        seq('\\', choice(/x[0-9a-fA-F]{2}/, /u\{[0-9a-fA-F]{1,6}\}/, /[^xu\n]/)),
      ),
      '\'',
    )),

    // f"text {expr:spec} {{literal braces}}"
    fstring_literal: $ => seq(
      'f"',
      repeat(choice(
        alias(token.immediate(prec(1, /[^"\\{}\n]+/)), $.string_content),
        $.escape_sequence,
        alias(token.immediate(choice('{{', '}}')), $.escape_sequence),
        $.interpolation,
      )),
      token.immediate('"'),
    ),

    interpolation: $ => seq(
      token.immediate('{'),
      field('expression', $._expression),
      optional(seq(':', optional($.format_spec))),
      '}',
    ),

    format_spec: _ => token.immediate(/[^{}"\n]+/),

    // process.command("tar -czf {out} {..files}"): a command literal
    // (SYNTAX.md §19b), the one-argument form of os/process's command,
    // under any name the package is imported as. A single-quoted part
    // is text, braces included. The compiler reads the string this way
    // only when ) follows it directly, and checks that the name is
    // os/process; a method command on another value reads the same.
    command_literal: $ => prec.dynamic(1, seq(
      field('package', $.identifier),
      '.',
      alias('command', $.field_identifier),
      '(',
      $.command_string,
      token.immediate(')'),
    )),

    command_string: $ => seq(
      '"',
      repeat(choice(
        alias(token.immediate(prec(1, /[^"\\{}'\n]+/)), $.string_content),
        alias(token.immediate(/'([^'"\n]|\\")*'/), $.string_content),
        $.escape_sequence,
        alias(token.immediate(choice('{{', '}}')), $.escape_sequence),
        alias($.cmd_interpolation, $.interpolation),
      )),
      token.immediate('"'),
    ),

    // {x}, one argument, or {..xs}, as many as xs has elements.
    cmd_interpolation: $ => seq(
      token.immediate('{'),
      optional(alias(token.immediate(prec(1, '..')), $.spread)),
      field('expression', $._expression),
      optional(seq(':', optional($.format_spec))),
      '}',
    ),

    // `//` to the end of the line, and `/* */`. A doc comment is a line
    // comment of exactly three slashes; the queries tell them apart.
    // The #! line of a script, which only the first line can be.
    shebang: _ => token(prec(1, /#![^\n]*/)),

    comment: _ => token(choice(
      seq('//', /[^\n]*/),
      seq('/*', /[^*]*\*+([^/*][^*]*\*+)*/, '/'),
    )),
  },
});
