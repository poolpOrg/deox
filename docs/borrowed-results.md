# Inferred borrowed results: a design sketch

Status: done, in eight parts: a value result lies where its body says,
with nothing written, a written `-> borrow T` the body says is refused
(3b), a slice is a result, `-> []T` (4), a resource or a type
parameter's result is lent (5), index_mut's result is `-> mut E` (6),
the words left are refused where the body says them (7), and the
prose says so (8, below). It says what the step is, what the compiler
does today, a rule for each kind of result that is written `-> borrow
T` now, and the parts in order. The four questions at the end are
answered: the user took (b) for questions 1 and 2 on 2026-12-09.

Issue: [#608](https://github.com/poolpOrg/deox/issues/608).

This is step 11 of #608, "Inferred borrowed results". The tracker
decided it in half a sentence: with values, "`.copy()`, `own`,
`-> borrow T` and `from a` go". SPEC §2.9 already describes the
result: "A function returns a value or a resource, never a borrow.
Reading an element out of a list, `xs.get(i)`, returns a value:
semantically a copy, in practice an increment, which the compiler
removes where the result is used before anything could change `xs`."
SYNTAX §5 shows the signatures without the word, and SYNTAX §1 says
that `from` and `borrow` are contextual words "in a borrowed result,
`-> borrow T from p`, which step 11 removes".

So the step is: nobody writes that a result is borrowed or from what;
the compiler finds out, and uses it as it does today.

## What main had when this was planned

As the plan found it, before part 2 (parts 2, 3 and 6 have since
changed it, as their notes below say). A function said its result is a
borrow, and might say of which parameter:

```
pub fn (r: Row) value(i: int) -> borrow Value? => r.values.get(i)
pub fn (r: mut Rng) pick[T](xs: List[T]) -> borrow T? from xs { ... }
pub fn (m: mut OrderedMap[K, V]) index_mut(k: K) -> borrow mut V { ... }
```

(`index_mut` is written `-> mut V` since part 6.)

- The parser kept three facts on the declaration: `ResultBorrow`,
  `ResultMut` and `From` (internal/ast). Since part 6, `-> borrow T` is
  a `BorrowType` result and `ResultBorrow` is the signature's alone.
  The checker copies them to the signature and reads them in some
  thirty places, the backends in a dozen, and `deox doc`, the
  formatter and signature help print them.
- **At the declaration** (`checkBorrowResult`, checker.go): a borrowed
  result needs a parameter to come from. With one borrowed parameter
  or receiver it is that one; with several, `from p` names it. A slice
  result must be declared `borrow`. `-> mut` (then `-> borrow mut`) is
  `index_mut`'s only.
- **At each `return`** (`checkReturnOwnership`, stmt.go): what is
  returned must derive from the source parameter. A function whose
  result is *not* declared borrowed and that returns something
  borrowed copies it when it is a value (step 9c), and is refused when
  it is a resource: "cannot return a borrow of parameter p as an owned
  value; declare the result '-> borrow T'".
- **At the call** (expr.go): the result is an operand marked borrowed
  whose source is the argument given for the source parameter; the
  rules of any borrow then apply to it. Through a handle, the result
  points into the object behind it.
- **In the backends**: a borrowed result is returned without taking a
  count or a copy, and the caller does not drop it.

Where it is still written, counted on main at 171393fd:

| Tree | Lines with `-> borrow` |
|---|---:|
| std | 84 (74 `pub`, 10 not; 4 on builtins; one with `from`; none in an interface) |
| internal/checker/testdata | 76 |
| docs (prose and programs) | 31 |
| examples | 12 |
| bench | 9 |
| htdocs, tools | 3 |

And std's 84 by what the result is:

| The result | Count | For example |
|---|---:|---|
| a value: `Option[T]`, `Value?`, `string`, a `List`, `bigint.Int` | about 32 | `List.get`, `Map.get`, `sql.Row.value`, `csv.Record.field` |
| a slice, `[]T` | 32 | `frame.Column.f64s`, `Tensor.shape`, `Matrix.entries`, `string.as_bytes` |
| a type parameter or an associated type, which may be a resource | about 15 | `tar.Writer[W].sink() -> borrow W`, `BufReader[R].source`, `Tape[B].value -> borrow B.Array`, `OrderedMap.index -> borrow V` |
| what an arena made | 4 | `Arena.make[T] -> borrow T`, `-> borrow Node` in the arena's tests |
| `borrow mut` | 1 | `OrderedMap.index_mut` |

The four kinds do not have the same answer, which is why the step is
more than deleting a word.

## The design

### 1. A value: the result is a value, and where it lies is inferred

A function whose result is a value is written `-> T`, and that is all
its signature says. Whether its result *lies in* one of its arguments
is found from its body:

> The result of a function lies in parameter `p` when every `return`
> gives a part of `p` (the parameter, a field of it, an element, a
> payload) or the result of a call that lies in an argument that is
> itself a part of `p`. A function with a `return` that gives anything
> else, a value it made, a part of another parameter, returns a value
> of its own.

That is what `from p` says today, found and not written. Functions of
a package call each other, so it is a fixed point over the call graph,
from "lies in nothing" upwards, as step 10's modes and the effects
are; it can reuse that pass.

What it changes is cost, never meaning:

- **The callee** returns such a result without taking a count.
- **The caller** reads it where it lies while it may: until the
  statement ends, or for as long as a `let` holds it and nothing
  changes its source. Where the source is changed, moved or dropped
  while the result is still used, the caller takes the count before
  that, and from there the result is its own. This is step 9c's rule
  for `let e = xs[0]`, applied to `let e = xs.get(0)`.
- So no program is refused for what a value result lies in, and no
  message mentions it. The errors of today's borrowed results on
  values ("cannot assign to xs while borrowed") are already gone with
  9c.

Because it is not visible, it is not part of a `pub` function's API
either: a body that stops returning a part of its receiver makes its
callers take a count they did not, and breaks none of them. A caller
in another package sees it because that package's body is checked in
the same build (there is no export data: SPEC §8.7), and `deox explain`
(step 15) is where a reader sees it. `deox doc` and hovers show `-> T`. Beside it `deox doc`
notes the cost the word used to tell, `a part of v: no copy unless
kept`, from #1391's review: a note, as a kept parameter is noted, and
not a part of the signature.

Where there is no body, there is nothing to infer and the result is a
value of its own: an interface method, a `fn(...)` type, a `fn` bound
and an `extern` declaration. A builtin's answer is the compiler's
(`List.get`, `Map.get` and their kin lie in their receiver, as
declared today).

A `for` loop over a type with `next()` reads the same fact (the
checker's `IterInfo.Borrowed` is the declared one today).

### 2. `index_mut`: the place an assignment changes

`fn (m: mut T) index_mut(i: I) -> borrow mut E` is the one borrowed
result SPEC keeps, as "the place an assignment changes". SYNTAX §5
already writes it `-> mut E`. The step renames it and changes nothing
else: it stays `index_mut`'s only, a place in its `mut` receiver, for
the statement.

### 3. What an arena made

`borrow Node` is a type of its own (docs/arenas.md, SPEC §2.9's one
exception): a field, an element and a parameter may be one, and so may
a result. Today `-> borrow Node` is read as "a borrowed result of type
`Node`" and then turned into that type because `Node` is an `@arena`
struct. After the step it is read as the type, in a result as
anywhere, and the arena's own rule (a result must come from what the
function was given of arenas) is unchanged. Nothing is inferred here
and nothing is removed from the source: this is the place the word
`borrow` stays.

### 4. A slice: a result, (b)

Decided (b), by the user on 2026-12-09, and done in part 4: a slice is
a result, written `-> []T`.

SPEC §2.9 said a slice "cannot be a field, an element, a type
argument, a result or a package-level value". std had 32 functions
that return one, all `pub`, most of them accessors of numeric code,
written then `frame.Column.f64s() -> borrow []float`, `Tensor.shape()
-> borrow []int`, `Matrix.entries() -> borrow []T`, `string.as_bytes()`.
Two ways to make the tree agree with the text, and they are not the
same language:

- **(a) SPEC as written.** A slice is not a result. An accessor of a
  whole list returns the list, `-> List[float]`, a value that costs a
  count; `xs.f64s()[a..b]` is then a slice where one is wanted. An
  accessor of *part* of a buffer, or one that views one type as
  another (`as_bytes`, a `[]float[U]` of a `[]float`), has no value to
  return that is not a copy, and becomes a function that takes what
  uses the slice, or is given up.
- **(b) A slice may be a result, and what it views is inferred.** The
  rule of section 1 finds the parameter it lies in; a result that
  lies in nothing is refused ("a slice of a value made here does not
  outlive the function"). At the call it is a slice local's rule: the
  source cannot be changed while the slice lives. SPEC's sentence
  loses the word "result".

(b) keeps every one of the 32 as it is used today and is the smaller
change; (a) is the simpler language.

### 5. A resource, and a type parameter that may be one: lent, (b)

Decided (b), by the user on 2026-12-09, and done in part 5.

`tar.Writer[W].sink() -> borrow W` lends the writer's destination, so
that a caller can flush or inspect it. `W` may be a resource, which
cannot be copied, and SPEC says a function never returns a borrow.
About fifteen functions of std are of this kind. Three ways:

- **(a) Refuse it.** A resource leaves a function moved or not at
  all. The accessor becomes `with_sink(f: fn(W))`, which lends for a
  call, or `into_sink()`, which gives the writer up. For a generic
  function over `T` (`OrderedMap.index -> borrow V`, `Rng.pick`), the
  body is accepted when `V` is a value and each instance with a
  resource is refused where it is made.
- **(b) Infer it, as for a slice.** A result that is a part of a
  borrowed parameter and is a resource is lent to the caller for as
  long as it uses it, the source frozen meanwhile. This is today's
  `-> borrow W` without the word, and SPEC's "never a borrow" becomes
  "never says so".
- **(c) Only for a `shared` handle** (step 12): a resource that must
  be reached from two places is held through `shared T`, whose handle
  copies; a plain resource field is not lent.

The answer to 4 and the answer to 5 can differ, but 4(b) with 5(a)
needs a reason a slice may be lent and a file may not.

## What stays written

- On a function with a body, `pub` or not: nothing about its result.
  This is unlike bounds (step 14), which stay written on `pub`
  functions, and like modes (step 10), with the difference that a
  mode is API and this is not (section 1).
- `-> mut E` on `index_mut`.
- `borrow T` where `T` is an `@arena` type, as a type.
- If 4(b) or 5(b) is chosen, nothing more: the result's type says it
  is a slice, and a resource result that is a part of a parameter is
  seen in the body. A `pub` function's change from "lends" to "gives"
  is then a change of its API in one direction (a caller that relied
  on the source staying usable), and `deox doc` would report it as it
  reports a mode that changes.

## Errors

- `-> borrow T` on a value, and `from p` anywhere: refused once the
  tree is migrated (part 7), with a fix that removes the words, as
  9e refuses `.copy()` on a value. Since 3b, already where the body
  says them: "f returns a part of p, as its body says at line N:
  -> borrow T says it again; write -> T, and the signature takes the
  borrow from the body".
- "cannot return a borrow of parameter p as an owned value; declare
  the result '-> borrow T'": gone for values since 9c. For a resource
  parameter returned whole, step 10 already makes it a move. For a
  resource *part* of a borrowed parameter it becomes the message of
  5's answer: with (a), "f is a part of w, which this function only
  borrows: a resource leaves a function moved; take w by its `own`
  uses, or lend f to a function, `with_f(fn(F))`".
- With 4(b): "a slice of xs, made in this function, does not outlive
  it; return the list".
- With 4(a): "a slice is not a result; return the List, or take a
  function that uses the slice", at the 32 declarations when they are
  migrated.
- `-> borrow mut` outside `index_mut`: today's message, with the new
  spelling.

## How it would be built

1. **This page, and the four answers.** The plan, the counts, and the
   questions at the end put to the user.

   Test: `go test ./internal/doc ./internal/lists` (the sketch table).

2. **A value result lies where its body says.** The checker computes,
   for every function with a body whose result is a value, the
   parameter its result lies in, by the rule of section 1, in the
   pass that computes step 10's modes; a declared `-> borrow T` on a
   value must agree with it, so that the tree checks the inference
   while both exist. The signature carries the inferred fact where
   `ResultBorrow` and `From` are read. No source changes.

   Tests: checker tests of the rule (a field, an element, a call that
   lies in an argument, two parameters, a value made here, recursion,
   a cycle of two functions); a program per backend that changes the
   source after taking a result and prints both, the result
   unchanged; the generated C of an accessor has no count taken.

   *2a, done.* The checker records, after each body is checked, the
   parameter every return of a non-trivial value result gives a part
   of (`Info.Lies`, internal/checker/lies.go). A constant that owns
   nothing, `None`, a variant with no payload or a literal, lies
   wherever the rest does, and a variable is never one whatever its
   name; a value made here or a part of another parameter makes the
   result its own, and so does an `if`, a `match` or an `or` one of
   whose branches or fallback makes such a value. The fact is recorded beside the
   signature and changes nothing yet: a call of a function whose
   result lies only by inference still gives an owned result, so a
   function returning one is a value of its own for now, and a cycle
   lies in nothing. On std, all 19 non-trivial value results declared
   `-> borrow T` lie, by their bodies, in the parameter they name
   (TestLiesAgreeWithWritten), and 90 more lie in a parameter with
   nothing written. TestLies holds the rule on a program: a field, an
   element through a call, the parameter whole, a payload, the other
   parameter, a constant on one path, an `or` whose fallback is of
   the same parameter, a closure's returns left aside; and a part of
   either parameter, a value made here, literals in each arm, a
   trivial result, a closure's result, a local named like a variant,
   and an `or` or an `if` one of whose sides is made, which lie in
   nothing.

   *2b-i, done.* A function whose every use is a direct call by name
   takes the result its body says: its signature reads as if `-> borrow
   T from p` were written, its body is checked again so that its returns
   take no count, and every call of it, checked after its body
   (ensureModes, ensureMethod), reads the result as a part of its
   argument; the backends read the signature as they read a written
   one. Such a function is not `pub`, not generic, not `main`, not
   extern, exported or a builtin, never named in its package's sources
   but right before a call's `(` or `[` (a lexical scan, which a field
   of the same name also trips: that costs a count, never a wrong
   result), and, for a method, not named as any interface's method nor
   as an operator's, a literal's or a loop's hook. A call that reads
   it before its body settles, in a cycle of calls, read its result as
   owned, and it keeps that result. On std, 21 private functions take
   their result so; 4 more that lie are named outside a call.

   **Identity.** A result that lies is not part of a signature's
   identity: `types.Identical` compares the written flag only, and the
   functions of 2b-i are exactly those whose signature nothing compares
   with another, since a function value, an interface's method table,
   an operator and a literal's hook, the places that compare, cannot
   reach them. What compares the inferred fact instead, for the
   functions that can be reached there, is the adapter of 2b-ii.

   *2b-ii, done.* `pub` functions too, and with no name scan: an
   adapter makes the result owned wherever the function is not called
   directly. As a value, the function is the closure that calls it
   (`funcValue`, through #1050's `adaptFn`), typed with the signature
   without the borrow. As an interface's method, `implements` accepts
   it and its entry in the table copies the result, in the C helper
   both backends share. Called through a bound in a generic instance,
   the instance copies the result at the call (C `genCall`, LLVM
   `callResult`), where the call was checked against the bound's owned
   result. A hook keeps an owned result, as before; so does a generic
   function, a result read through a handle the parameter holds (it is
   in the object behind the handle), and a function whose lie
   parameter it keeps.

   **The guarantee.** A caller, in the package or another, compiles and
   prints the same whether the function's body returns a part of its
   parameter or a value of its own, and whether a later version of it
   changes from one to the other. Its visible form is `deox doc`'s
   `-> T`, the same for both. TestLiesAreInvisibleToCallers (cmd/deox)
   builds one caller against both versions of a library, on both
   backends, and under the sanitizers with DEOX_CFLAGS: the result
   stored in a struct and in a list, returned, sent on a channel,
   captured by a closure and by a task, passed to a parameter that
   keeps it, taken as a function value and passed on, called through an
   interface value and through a generic bound, kept after a resource
   argument is dropped, and in a loop, each read after its source
   changed. On std, 76 functions take their result so.

   Part 3 can now remove the word: a written `-> borrow T` on a value
   says what the body says.

3. **Values lose the word.** `-> borrow T` and `from p` removed from
   every function whose result is a value, in std, the examples, the
   benchmarks, the checker's test programs and the docs, by a tool
   over the checker's own information, as 9d's was. The declared and
   the inferred fact agreed in part 2, so nothing changes in what is
   compiled.

   Tests: the tree's own (`deox test std/...` in CI), and a count of
   what is left, which is sections 2 to 5's.

   *3a, done* (#1391). A throwaway tool over the checker's information
   took the words out of 40 functions, keeping an edit only where the
   package checked again with no new error and the signature took the
   same borrow from the same parameter. What stays written, 98, is
   what the rule does not take: 42 methods of generic types, 2 generic
   functions, 27 results that are not values (slices, type parameters,
   resources), 21 results an arena made, 4 trivial results and 2 `index`
   hooks.

   *3b, done.* The words are refused where they say again what the body
   says: a written `-> borrow T`, or `from p`, on a function the rule
   takes, whose returns are each a part of the parameter the words name
   and which it borrows, is an error whose fix takes them out (deox
   fix). A function on a cycle of calls keeps them: a call reads it
   before its body settles, and the word is the only way to say it.
   Everything 3a kept stays allowed, and so do index_mut's `-> borrow
   mut`, a function with no body, an export, and a result read through
   a handle; a trivial result waits for part 7. Tests: the checker's
   error file `writtenlies.dx`, an allowed case beside each refused
   one, and `TestFixWrittenBorrow` (cmd/deox), which fixes a program
   and runs it to the same output. Over the tree the error fired in
   seven of the checker's error programs, outside 3a's roots: without
   the words, each still gives the errors it expects of its callers.

4. **Slices, by the answer to question 1.** With (b): the rule of
   section 1 for a slice result, the refusal of one that lies in
   nothing, SPEC's sentence. With (a): the 32 accessors rewritten and
   the refusal.

   *Done, with (b).* A slice result is written `-> []T`: its type says
   it views what the function borrows, so the signature reads it as
   the borrowed result `-> borrow []T` was, for the receiver it
   borrows or the one borrowed parameter, and a caller holds it as a
   slice local, the source unchanged while it lives. `-> borrow []T`
   is refused, with the fix that takes `borrow` out (deox fix), and the
   tree's were taken out: std's 32 and the checker's and the C
   backend's test programs, besides docs/operators.md. What it refuses:
   a slice of a value the function made, "a slice of xs, made in this
   function, does not outlive it; return a List, or a slice of p"; a
   function that borrows nothing, "f returns a slice, which views what
   it is given, and it borrows nothing: return a List"; and, with no
   receiver, several borrowed parameters, which `-> borrow []T from p`
   names until part 7 finds `p` in the body, as it does for every
   `from`. A slice of a parameter lent `mut` is refused too, since the
   caller could change it while the slice views it, and so is a
   closure's slice result: a function value's result is a value. Tests: the checker's `ok/sliceresult.dx` and
   `err/sliceresult.dx`, and `TestFixSliceResult` (cmd/deox), which
   fixes a program and runs it to the same output.

5. **Resources and type parameters, by the answer to question 2.**

   *Done, with (b).* A function the value rule does not take, because
   its result is a resource or a type parameter, or holds one
   (`Option[T]`), or because it is generic or a method of a generic
   type, lends its result when every return is a part of one
   parameter it borrows: the signature takes the borrow as if `-> borrow
   T from p` were written (`Func.LiesLent`), with no adapter, since
   nothing can copy the result. A parameter returned whole, or taken
   apart by a `let` and returned, is moved, by step 10's rule. In a
   generic body the lend comes before the bounds: `fn (h: Holder[W])
   sink() -> W => h.w`, which asked `W: copyable`, lends for every `W`.
   A trivial value read out of a temporary by a `let` is a copy.

   The lend is not taken where the signature was read as owned before
   the body settled: a call in a cycle, the check that a type has an
   interface's methods, and the function taken as a value. The return
   is then refused, as before. A function that lends is not a value,
   "f lends its result, a part of p, which no function value can".
   Hooks (`index`), exports and builtins (the prelude's `get`) keep the
   word, and a written word the body says is refused with the fix, as
   in 3b; the tree's 25 were taken out, in the prelude, std/io, the
   archive and compression writers, `Rng.pick`, std/tensor/grad,
   parquet, interp, and examples/lru.dx. deox doc notes a lent result,
   "lent from b: used while b stays, not kept".

   Tests: the checker's `ok/lentresult.dx` and `err/lentresult.dx`,
   the error programs whose generic or resource returns now lend, and
   `TestLentResult` (cmd/deox): a resource lent by a function that is
   not generic and by a type parameter, read where it lies and dropped
   once, on both backends and under the sanitizers, after deox fix
   took the written words out; `TestDocLies` for the note.

6. **`-> mut E`, and `borrow T` as a type in a result.** The parser
   reads both; `-> borrow mut` and the special case that turns a
   borrowed result of an arena type into the type go.

   Tests: docs/operators.md's and docs/arenas.md's programs, the
   arena chapter's tests, std/arena.

   *Done.* index_mut's result is written `-> mut E`; `-> borrow mut E`
   is a parse error whose fix takes `borrow` out (err/borrowmut.dx),
   and the tree's 11 were rewritten so: the prelude's `OrderedMap`,
   the checker's operators and written-borrow programs, and a site
   snippet, besides docs/operators.md.
   `-> borrow T` is parsed as the type `borrow T`, of the whole type
   after the word, as a field's or a parameter's is: `ResultBorrow`
   leaves the syntax tree. The checker reads an arena type's as that
   type, with no special case; of another type it is the borrowed
   result that part 7 refuses, read as before. Nothing changes meaning
   outside index_mut and arena types. The formatter and its deox
   mirror, the front end's parser, `deox doc` and the tree-sitter
   grammar (whose `borrow_modifier` goes: `-> borrow T` is a
   `borrow_type`) follow.

7. **The words are refused.** `-> borrow T` on anything but an
   `@arena` type and `from p` are errors with a fix; `ResultBorrow`
   and `From` leave the syntax tree, and the formatter, `deox doc`,
   signature help and the tree-sitter grammar follow. `from` stops
   being a contextual word; `borrow` stays one, for the arena's type.

   Tests: the checker's error file for the refusal; the formatter's
   and the grammar's corpora; `go test ./editors`.

   *Done, with one change of plan.* A cycle of calls keeps the words:
   a call reads the function before its body settles, and inferring a
   fixed point is not this step's. So `from p` and `ResultBorrow` stay
   in the syntax tree, `from` stays a contextual word, and the
   formatter, `deox doc` and the grammar keep reading them. The rest:
   - A slice result of a function that borrows several parameters and
     no receiver views the one its body returns parts of, read after
     the body as part 5 reads a lent result, with the same reads that
     stop it (a cycle, an interface's check, a function value).
   - A slice or a resource the body returns from two parameters is
     refused, "f returns a part of a on one path and of b on another;
     a slice is lent from one parameter". A value is copied there, as
     before. Inferring both, the caller holding both sources, can come
     later as an addition.
   - `-> borrow T` on a trivial result is refused with the fix that
     takes it out: the caller reads a copy wherever it lies. A written
     word the body says on a slice of several parameters is refused as
     in 3b.
   - A function that returns the parameter its `-> borrow T` names
     whole is refused, with no fix: a parameter returned whole is
     taken (step 10), and the word no longer says what the body does.
     It is the one change user code can feel: a caller that used its
     argument again after the call is told the argument moved. SPEC
     §2.9 says what to write for each intent, lend a part or take and
     give back, and `deox explain` notes a function that takes a
     parameter and gives it back.
   - Hooks, builtins, functions with no body, results read through a
     handle (step 12's), what an arena made and cycles keep the words.

   The tree had no written word for this part to take out in std, the
   examples, tools or bench; nine functions of the checker's programs
   were rewritten. Tests: the checker's `err/partseven.dx` and
   `ok/fromslice.dx`, the error programs whose words are now refused,
   and `deox explain`'s `returned.dx`.

8. **The prose.** SPEC §2's status paragraph and §2.9, SYNTAX §1 and
   §5, the reference and the tutorial where they still show a
   borrowed result, the site's pages; #608's step 11 ticked.

   *Done.* SPEC §2's status paragraph says step 11 is built and where
   the words stay; §2.9 and SYNTAX §1 said so with parts 5 and 7. The
   reference no longer says a slice or a generic function keeps the
   word, nor that a result of several parameters names its own with
   `from`. The site's performance and security pages no longer call
   step 11 partly built. SYNTAX §5, the tutorial and the chapters
   showed no written borrowed result. Test: `go test
   ./internal/tutorial ./internal/doc ./internal/lists`.

## What it waits for, and what waits for it

- **Step 10** (inferred modes) first: part 2 runs in its pass, and a
  resource parameter returned whole is its rule.
- **Step 12** (`shared T`) after, or beside with care: a method called
  through a handle returns a result that points into the object
  behind it, and the checker has a path of its own for that
  (`throughMut`). For a value it is section 1's rule with #895's
  answer: a copy from the start. Step 12 rewrites that path.
- **Step 15** (`deox explain`) shows what section 1 infers.

## Alternatives not taken

- **Keep `-> borrow T` on `pub` functions**, as bounds are kept. For
  a value it documents a cost and not a contract, and SPEC and SYNTAX
  have shown signatures without it since #609.
- **Infer nothing and always count.** Simplest, and `xs.get(i)` in a
  loop then pays an increment and a decrement a call where it pays
  nothing today; std's JSON, CSV and SQL readers are made of such
  calls.
- **Remove the word and keep `from`** for the function with two
  borrowed parameters. One function of std writes it; the body says
  which.

## Open questions

For the user, as one list:

1. **May a slice be a result?** (a) no, as SPEC §2.9 says today, and
   std's 32 accessors return a `List` or take a function; (b) yes,
   with what it views inferred, and SPEC's sentence changes.
   *Answered (b), 2026-12-09; part 4.*
2. **May a function lend a resource it holds?** (a) no: it moves it
   out or lends it to a function for a call; (b) yes, inferred, as
   `-> borrow W` does today without the word; (c) only through a
   `shared` handle, decided with step 12. *Answered (b), 2026-12-09;
   part 5.*
3. **A generic function whose result is a part of its argument, of a
   type parameter `T`** (`OrderedMap.index`, `Rng.pick`): if 2 is
   (a), is it accepted for value instances and refused where an
   instance makes `T` a resource, or must its signature say something
   (a bound that `T` is a value)? *Moot with 2 answered (b): the rule
   is the same for every `T`.*
4. **Is where a value result lies part of what `deox doc` shows?**
   This page says no (it changes cost, not meaning, and `deox
   explain` shows it); the alternative is a line in the doc, as for a
   mode. Taken since, as a note and not in the signature: `deox doc`
   says `a part of v: no copy unless kept` beside `-> T`, in its
   listings and its full form, and the signature is the same.
