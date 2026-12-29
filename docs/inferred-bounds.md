# Inferred bounds: a plan for #608 step 14

Status: built (2026-12-28). Built: parts 1
(#1080), 2 (#1096), 5 (#1649) and 6 (#1109, and the language server's
edit, #1975), seven of the nine gaps the 14b measurement found (#1639,
#1649, #1682, #1700), the migration (14a, #1979) and the refusal (14b,
#2001); of the other two gaps, G3 is decided in SPEC (#1790) and G9 is
not a gap. Not to be built: parts 3 and 4, since questions 1 and 2
were decided (A) on 2026-12-14 (#1790). Question 3 was decided (A1) on
2026-12-28 and built (#2174): a private type's parameters have the
markers its fields ask inferred (internal/checker/typebounds.go). The others
are decided or settled by what was built.

## What the step is

SPEC §3.1: "A `pub` declaration states its bounds; anything else has
them inferred." A function or a method that is not `pub` writes its
type parameters bare, and the compiler reads each bound from what the
body does with the parameter. A call whose type argument lacks one is
refused at the call, the message naming the line of the body that asks
for it. #608's line for the step adds what step 9e left it: `copyable`
inferred from an implicit copy of a value typed by a type parameter,
after which `.copy()` is refused there too.

## What main has today

Read from internal/checker/infer.go and probed with small programs on
2026-12-07.

- **The marker bounds of a private function are inferred**, by the
  loop that step 10's modes later borrowed: the body is checked with
  the parameter bare; a check that fails because the parameter lacks a
  marker puts that need on its error; the needs are learned as bounds
  and the body is checked again, until it asks for nothing new. The
  needs tagged today: `copyable` (a `.copy()` call, a move each time
  round a loop, a `let mut` of a `T` read in place), `equatable`
  (`==`, `!=`), `ordered` (`<` and its kin), `ring` and `field` (the
  arithmetic operators, `+=` and its kin, unary `-`, `T.zero()` and
  `T.one()`), `numeric` (a default value, an integer constant given as
  a `T` or beside one in an operator, a conversion to or from a `T`),
  `floating` (a float constant given as a `T` or beside one),
  `formattable`
  (an f-string), `shareable` (a channel's element, a task's capture or
  argument), and whatever a callee's own bounds ask of an argument,
  `hashable` among them, passed on with the callee named. `%` asks
  nothing, since no bound gives a `T` one. `/` beside an integer
  constant, `x / 2`, asks `numeric` for the constant and no `field`: `numeric`
  takes `/` as each instance's own division, which truncates for an
  integer. The effect markers (`noblock`, `noalloc`, `nopanic`, `realtime`)
  are learned in the effect pass, from the function's own effect
  attribute: a body whose own operation on a `T` or a call of its `F`
  breaks the effect it promises asks that effect's marker of it, and a
  private caller passing its own `T` asks it too (docs/effects.md).
- **A private method infers for its receiver type's parameters too**:
  what it learns narrows the method, as a `where` on it would, and
  not the type. The methods the language calls by name are exempt.
- **Functions that call each other** are handled: a call met while
  its callee is being checked is deferred and checked once every body
  is done.
- **The error at a call** names the bound and the line: "twice asks
  T: copyable at b.dx:3, and Conn does not satisfy copyable: it is not
  copyable".
- **A written bound is still accepted** on a private function, and
  std writes them: 108 private functions and methods outside tests
  have a written marker bound (`floating` 51, `numeric` 34,
  `copyable` 19, `equatable` 13, `ring` 13, `formattable` 13,
  `shareable` 8, `hashable` 1, `ordered` 1), and 30 more in tests. The
  180 `pub` ones stay.

  *Counted again on 2026-12-21 at 622a4c18b:* 113 private functions
  and methods outside tests (`floating` 69, `copyable` 24, `numeric`
  18, `equatable` 13, `ring` 13, `formattable` 13, `shareable` 6,
  `ordered` 1, `hashable` 0), 33 in tests and testdata, and 203 `pub`.
  The count is of declaration lines whose own type parameters or
  `where` clause name a marker, attributes and receivers skipped, so
  it is a lower bound: a signature on more than one line is not seen.
  The 14a probe counts 150 in std (part 7).

## What was not there, each seen with a program

As it was on 2026-12-07; each item ends with where it stands today.

1. **An implicit copy of a `T` asks nothing.** `fn dup[T](x: T) ->
   (T, T) { return (x, x) }` is refused with "cannot build a tuple
   with a borrow of x; call x.copy() to get an owned value". A bare
   `T` is not known to be a value, so its second use is not a copy
   and its error carries no need. This is 9e's leftover. *Built,
   #1080 (part 1).*
2. **A method called on a `T` is not inferred.** `fn show[T](x: T) ->
   string { return x.name() }` is refused with "T has no method
   name". SPEC says "a call of a method asks the method"; infer.go
   says only the markers are inferred and an interface bound is
   written. The two disagree (question 1). *Decided (A): an
   interface bound stays written, SPEC §3.1 corrected (#1790).*
3. **A type parameter must be declared.** SPEC: "or not at all where
   its parameters' types name them". `fn first(xs: List[T]) -> T`
   with no `[T]` is "undefined type T" (question 2). *Decided (A):
   `[T]` stays declared (#1790).*
4. **`deox doc` shows nothing of it**: `fn twice[T](x: T) -> (T, T)`
   is printed as written. The language server's hover prints the
   same, and there is no edit that writes the bounds out. *Built,
   #1109 and the edit #1975 (part 6).*
5. **The effects.** SPEC says the checked effects "are inferred with
   the call graph". Whether a private generic function's effect
   markers on a type parameter (`T: noblock`) are inferred was not
   probed for this plan; no private function in std writes one.
   *Built, #1649 (part 5): a function's own effect attribute asks its
   marker of a `T` or an `F` that would break it.*
6. **A written marker bound on a private function is not refused.**
   That is 14b, last. *Still so.*

## The parts, in order

Each is a PR that only accepts what was refused, until the last two.

1. **`copyable` from an implicit copy.** Where a value typed by a
   bare, inferred `T` is used in a way that is a copy for a value and
   a second move or a kept borrow for a resource (a second use, a
   `let`, a field, an element, a return of a borrowed parameter), the
   error carries the need `copyable`; once learned, `T` is a value in
   that body and the use is a copy (internal/checker/valuecopy.go is
   where a use is judged). The message at a call then names that line:
   "dup asks T: copyable at f.dx:4". Risk: a body that meant to move
   its `T` once and uses it twice by mistake now compiles, for
   copyable arguments, where it was an error; that is the rule, and
   the error moves to the call with a resource. Tests: ok and err
   programs for each way a value is kept; both backends, since a `T`
   that becomes a value changes what is generated.

   *Done* (#1080): the errors a kept or reused non-value gets carry
   the need, and the loop that infers the other markers learns it.
   Step 10's part for a parameter of a type parameter's type came
   after it: a parameter that is kept once is inferred as kept, with
   no bound, and `copyable` is asked where the value is used again or
   is no parameter. Tested by ok/infercopy.dx, under both backends,
   and err/infercopy.dx.
2. **What 9e left refused there.** `.copy()` on a value typed by a
   type parameter is refused in a private function once (1) infers
   the bound from the use, with the fix that removes it. A `pub`
   function's `T: copyable` is written, and `.copy()` on it is
   refused for the same reason as on any value. The values lane's
   #1070 is the model; this is its last case.

   *Done.* The exemption 9e left for a receiver typed by a type
   parameter is gone: once `T` is a value, by a bound written or by
   one read from a use, `.copy()` on it is "a T is a value, which is
   copied where it is taken: drop .copy()", and the language server's
   fix for that message removes it. The calls it reached were removed:
   two in std/ui and two in its test, the `largest` of the reference
   and of the course, and the checker's own fixtures. Not dropped:
   `own` on a parameter whose type is a type parameter
   (`fn hold[T: copyable](x: own T)`), 9e's other exemption, which
   belongs with step 10's modes.
3. **Methods and interface bounds**, if question 1 says to infer
   them: a call `x.m(args)` on a bare `T` asks "T has a method m of
   this shape", learned as a bound without a name and checked
   structurally at each call. Larger than the others: a bound that
   has no interface to print. Skipped if the answer is that an
   interface bound stays written.

   *Not built: question 1 was decided (A), an interface bound stays
   written (#1790).*
4. **Undeclared type parameters**, if question 2 says so. *Not
   built: question 2 was decided (A), `[T]` stays declared (#1790).*
5. **The effects**, after probing what is there: a private generic
   function's effect markers on its parameters come from the calls
   its body makes on them, with the call graph, as SPEC says.

   *Done* (#1649), which is also the 14b measurement's gap G6: a
   private function's own effect attribute (`@noalloc`, `@nopanic`,
   `@noblock`, `@realtime`) asks its marker of a `T` whose drop or
   comparison, or an `F` whose call, would break it.
6. **`deox doc`, hovers, and the edit.** `deox doc -all` and a hover
   print a private function's inferred bounds, marked as inferred so
   that they are not read as written; the language server offers the
   edit that writes them out, which is how a function becomes `pub`
   (a `pub` function with a bare `T` whose body asks for more already
   says which bound to write). The rename lane's work on step 10's
   modes in `deox doc` is the model, and its record of where a mode
   was learned is the same idea as `boundOrigin` here.

   *Done* (the edit with #1975, below). The checker gives out what
   each body asks (`Info.Asked`, with the line). `deox doc -all` says
   it in its three text forms, beside a declaration that stays as
   written: `fn twice[T](x: T) -> (T, T) // asks T: copyable` in a
   listing, "Asks T: copyable: read from the body, and a call's type
   must meet it." as the last paragraph of a function's doc, and "Asks
   T: copyable." in a brief line. A function's hover ends with the
   same sentence, each bound with its line. This is the form step 10
   chose for an inferred mode (#1062): a note beside the signature,
   not a bound printed in it, so that it is not read as written. The
   word "asks" is one constant, `checker.AsksWord`, for question 5.
   A bound learned while a signature is checked, `K: hashable +
   equatable` from a parameter `m: Map[K, V]`, is recorded in
   `Info.Asked` with the signature's line, and shown with the rest.

   *The edit, done* (#1975): the language server's action "Make f
   pub, writing its bounds", offered on a private
   generic function or method with a bound its declaration does not
   write, asked by its body or given by a type in its signature (the
   latter since the follow-up to #1975). It is one
   edit, `pub` and the bounds, since a marker bound written on a
   private function is what 14b refuses. It writes each type
   parameter's final bounds, a bound taken from a type in the
   signature included, less what is written or implied; a written
   bound (G3's kept `numeric` or `field`) is extended, never
   rewritten; a receiver type's parameter's goes in a `where` on the
   method. A function made `pub` needs nothing else written: its
   modes and its result are read from its body, which the build
   checks with its callers. Nor does it change how it is called: a
   parameter typed by a type parameter is passed as its bound set
   says (a `copyable` T is borrowed and copied where the body takes
   it; without it, the mode is the body's), written or inferred,
   `pub` or not, and the action writes the set the body gave, so the
   C the program compiles to is the same before and after it
   (TestBoundsAction). Adding a `copyable` by hand later would change
   it. The quick fix for a `pub` function's missing bound is the
   checker's: an error "bound it: [T: ordered]" on a `pub` function's
   own type parameter, met in its body or its signature, carries the
   fix that writes the marker in its brackets, which `deox fix` and the
   editor apply (cmd/deox TestFixPubBound). A receiver type's parameter
   gets none: it is the type's to bound.
7. **The migration (14a).** Remove the written marker bounds of the
   150 private functions of std and its tests (the 14a probe on
   2026-12-21: 148 it infers, and 2 of G3's kept cases, tensor's
   `apply` and complex's `nearest`; outside std, 5 in examples and
   htdocs and 19 in the docs' chapter code), and those of the
   examples, tools and test programs, by a rewriter: remove, check
   the whole tree again, put back what breaks, and list what was put
   back, since each is a case the inference does not cover. Announced
   before it is pushed, as migrations over 50 files are.
8. **The refusal (14b).** A marker bound written on a private
   function or method is an error with a fix that removes it, and the
   prose: SPEC §3.1's status, SYNTAX, the tutorial's chapter on
   generics, the reference. Tick step 14. *Done* (#2001), decided
   2026-12-28: the chapters teach the rule as the language has it (a
   private function shows no marker bound, a `pub` one writes it), and
   a `copyable` no body asks is refused like the rest, all 17 sites
   (12 in std by 14a, 5 in the tests). A `trivial` bound stays
   written on a function whose body holds `unsafe` (audio's `stride`
   and `slot`), since the checker cannot see what unsafe code relies
   on; without `unsafe` in the body it is refused like the rest.

   *What 14b's measurement found, and where each stands (2026-12-21,
   from the syntax lane):* nine gaps the checker had to close first.
   G1, G2 and G4 (a constant or a conversion as a `T`, `-x`, `+=`,
   `T.zero()`), #1639; G3, a function that divides keeps a written
   `numeric` or `field` bound, decided in SPEC §3.1, #1790; G5 and G7
   (a move in a loop asks `copyable`, a copy a task keeps
   `shareable`), #1682; G6, the effect attributes, #1649 (part 5); G8 (a
   `let mut` of a `T` read in place), #1700. G9, a `match type T`'s
   exhaustiveness: no inference gap, since an arm asks no bound; the
   fixture err/matchtypeparam.dx keeps a written `T: numeric` for its
   arm set, which is 14a's to handle (make those functions `pub`, or
   keep the fixture as 14b's allowed case).

## What the errors say

- **At a call**: the bound, the function and the line that asks, as
  today, and through a chain when the body passed the parameter on:
  "outer asks T: hashable at a.dx:9, through inner at a.dx:20".
- **In the body of a `pub` function** whose `T` is bare or bound too
  little: the bound to write, as today's messages do
  ("...; bound it, T: numeric").
- **After 14b**: "T: copyable is written on a function that is not
  pub, where the compiler reads it from the body; remove it", with
  the fix.
- A use that would need two bounds that no type has together is
  reported in the body, not at every call.

## What it waits for

- #1070, 9e's refusal, for part 2: it settles what `.copy()` on a
  value says.
- Step 10's doc and hover work (the rename lane), for part 6: the
  same printing, and the same question of how an inferred thing is
  marked.
- Nothing for part 1.

## Open questions, for the user

1. **Is a method call on a bare `T` inferred?** *Decided (A), 2026-12-14:
   SPEC §3.1 corrected, ok/err boundswritten.dx.* SPEC §3.1 said so; the
   checker's own note says an interface bound stays written.
   (A, recommended) An interface bound stays written, on private
   functions too, and SPEC is corrected: a bound with no name cannot
   be shown by `deox doc` or written out by the edit, and "which
   methods does this function need of T" is the question an interface
   answers. (B) Inferred, as SPEC has it: part 3.
2. **May a private function leave `[T]` out** where its parameters'
   types name it (`fn first(xs: List[T]) -> T`)? *Decided (A),
   2026-12-14: SPEC §3.1 corrected, err/boundswritten.dx.* SPEC said so
   and it is not built. (A, recommended) No, and SPEC is corrected: a name
   that is a type parameter because nothing else is called that is
   one typo from an "undefined type" becoming a generic function.
   (B) Yes: part 4.
3. **A private type's parameters.** *Decided (A1), 2026-12-28, and
   built: SPEC §3.1, ok/err privatetypebounds.dx, and the table of
   TestPrivateTypeCells. What the fields ask is inferred, from each
   field's, variant's or named type; a marker written where the fields
   ask it is refused with the fix that removes it (9 sites: lru's two
   K, fft's Trig, Shared, SharedReal and SharedTrig, blake3's Stream,
   and the hashbound fixtures' Counter and Half), and types that hold
   each other keep the markers no field of theirs asks; a marker they
   do not ask stays written, as which instances the type has, or what an
   interface it claims needs of a method (lru's V, http2's and http3's
   handlers).* SPEC says "a `pub` function,
   method or type" states its bounds and "anything else" has them
   inferred; infer.go says a private type writes its bounds. Is
   `struct Cache[K, V]` with a `Map[K, V]` field to have `K: hashable
   + equatable` inferred from its fields and its methods?
   (A, recommended) Yes for what the fields ask, which is a property
   of the declaration alone; a method that asks more narrows the
   method, as today. (B) A type always writes its bounds.
4. **`numeric` and `floating`**, 85 of std's 108 (87 of 113 on
   2026-12-21). *Decided (A); a
   constant beside a `T` in an operator, `x * 2`, too (Q4b,
   2026-12-14: ok/err constbeside.dx); `x / 2` on a bare `T` asks
   `numeric` alone and divides as each instance does (2026-12-20,
   kept as #1802 built it).* They are written
   today where the body calls `math` functions on a `T` or uses a
   literal as a `T`. A callee's bound is passed on already; a literal
   used as a `T` (`x * 2`, `0.5 * x`) is not a need yet. Infer
   `numeric` from an integer literal and `floating` from a float one?
   (A, recommended) Yes: it is what those 85 functions do. To verify
   on std before the migration, by its put-back list.
5. **How an inferred bound is shown.** *Settled by what was built
   (#1109, part 6): a note beside the signature, "// asks T:
   copyable", and not a bound printed in it, which is nearer (B) than
   (A).* `deox doc -all` prints private functions. (A, recommended)
   `fn twice[T: copyable](x: T)` with a note line "bounds inferred
   from the body", the same mark step 10 uses for an inferred mode.
   (B) As written, with the inferred bounds on a line below.
6. **The order with step 10.** *Moot: step 10 is done, its migration
   and refusal included.* Both refuse something written that
   std still has, and both migrations touch the same files.
   (A, recommended) Step 10's migration and refusal first, since it
   is further along; this step's parts 1, 2 and 6 meanwhile, which
   need no migration.
