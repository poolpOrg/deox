# The core reference and its chapters: a design sketch

Status: done. Every step of "How it would be built" is done, and its
*Done* paragraph says what was built and how it is tested. Its design
questions were decided by the worker who wrote it while the user was
away, and are listed under "Decided while the user was away" for the
user to confirm or change; one of them, the core's budget, was changed
on the way (step 7).

Issue: [#608](https://github.com/poolpOrg/deox/issues/608).

This is step 16 of #608, which decided it in one line: "a 'core
deox' reference of about 15 pages holds what every program uses.
Units, bit-field, wire and register structs, `Secret`, SIMD, kernels,
effects, arenas and `@realtime` move to chapters of their own, and a
compiler error about one of them links to its chapter." This page
says how.

## Why

The language is meant to be quick to learn (#608's goal). What a
newcomer, or a model, reads first decides how quick that is.

- **The reference holds features most programs never use.**
  docs/reference.md is 49 KB, under a 52 KB budget
  (`TestReferenceBudget`). Arenas, `@realtime`, bit-field structs and
  units are in it or pointed at from it, beside `let` and `match`, with
  the same weight. A reader cannot tell what they can skip.
- **The specialised features are documented as design sketches.**
  docs/arenas.md, docs/units.md, docs/layout.md, docs/secrets.md,
  docs/simd.md, docs/gpu.md and docs/effects.md say why each feature
  was built and how, step by step, with its alternatives. That is the
  right record and the wrong first page: a user who meets `@arena`
  needs ten lines and an example, not the build plan.
- **Errors already point at those sketches, ad hoc.** About a hundred
  checker messages end with a path in parentheses: `(docs/arenas.md)`
  16 times, `(docs/units.md)` 11, `(docs/secrets.md)` 8, and so on over
  27 different sketches. Nothing checks that the path exists, that the
  page explains the error, or that a new error in the same feature
  carries one. The language server shows the path as text.

## The design

### Two layers

- **The core reference** stays docs/reference.md: what every program
  uses. Syntax, values and resources, collections and strings, errors,
  tasks, the library most programs call, modules and tests, `unsafe`
  and C, and the mistakes from other languages. Its budget drops to
  50,000 bytes, about 15 printed pages, enforced by the test that
  enforces today's budget. It ends with a list of the chapters, one
  line each: what the feature is for, and when a program needs it.
- **Chapters** are new pages under docs/chapters/, one per feature
  #608 names, each written for a user who has just met the feature:
  what it is for, the rules, a complete example, the errors it raises
  and what each one asks for. A chapter is short (a budget of 12,000
  bytes each) and points to its design sketch for the why.

The chapters, from #608's list:

| Chapter | Covers | Design sketch |
| --- | --- | --- |
| docs/chapters/units.md | units of measure | docs/units.md |
| docs/chapters/layout.md | bit-field, wire and register structs | docs/layout.md |
| docs/chapters/secrets.md | `Secret` and constant time | docs/secrets.md |
| docs/chapters/simd.md | SIMD vectors | docs/simd.md |
| docs/chapters/kernels.md | GPU kernels | docs/gpu.md |
| docs/chapters/effects.md | `@noalloc`, `@nopanic`, `@noblock` and `@realtime` | docs/effects.md |
| docs/chapters/arenas.md | arenas and `@arena` structs | docs/arenas.md |

`@realtime` is in the effects chapter: it is the four effects together
(docs/effects.md), and a reader learns it there.

### Errors link to their chapter

A checker error gets a `Chapter` field, set where the error is made
(`c.chapterf(chapterArenas, pos, ...)` beside `c.errorf`). Every way an
error is shown uses it the same way:

- the command line prints the message, then `see docs/chapters/arenas.md`
  on the same line, replacing today's hand-written parenthesis;
- the language server sets the diagnostic's `codeDescription.href` to
  the chapter, so an editor shows it as a link.

The pointers in messages to sketches that are not chapters stay as
they are, the cheapest useful pointer there is, until a chapter exists
for them (see the open questions).

### The tests that keep it true

- The core's byte budget, `TestReferenceBudget`, at 50,000 (52,000
  while the page is being renamed: step 7).
- A chapter's budget, and the reference test's other checks, run over
  every chapter: each `dx` block is compiled, each `dx fails=` block's
  error is the one the compiler prints, and each pointer to SPEC or
  SYNTAX names a heading that exists.
- Every chapter is listed at the end of the core, and every listed
  chapter exists.
- A test over the checker's source: a file that implements a chaptered
  feature (arena.go, units.go, bits.go, layout.go, mmio.go, secret.go,
  ctinstr.go, simd.go, kernel.go, effects.go, nopanic.go) makes its
  errors through `chapterf` with its chapter, so a new error there
  cannot leave the link out.
- Every chapter's "Errors" section shows at least one error the
  checker makes with that chapter, compiled from a `dx fails=` block.

## Steps 10 to 12 are not in the way

The core describes the memory model, which steps 9 to 12 change
(values and copies, inferred `own`, inferred borrowed results, `shared
T`). #608's guidance has each language step migrate the docs it makes
wrong in the same PR, so each of those steps rewrites the core's
section 2, whichever order this work lands in. This plan moves
paragraphs between pages and adds the links; it does not rewrite the
ownership rules, so it can start now and run beside 5c, 9d and 10 to
12. The chapters that mention ownership (arenas, which use `borrow T`)
are migrated by those steps like any other page.

## Alternatives not taken

- **The design sketches as the chapters.** They hold the right facts,
  but in build order, with steps, alternatives and *Done* paragraphs
  for the people who made the feature. A user page would have to be
  cut out of each anyway, and the sketches stay the record of why.
- **One long reference with a "skip this" marker.** Cheaper, but a
  model reads all of it, and #608 asks for 15 pages.
- **Error codes** (Rust's `E0382`, with `rustc --explain`). A code is
  a second name for an error the message already states, and a lookup
  table to keep. A link to the page that explains the feature does
  the same job with what is already written.
- **Links to the website rather than to docs/.** The site renders
  docs/ (step 17 of #608 restyles it), and a path in the repository is
  right in a clone, offline and in CI logs. The language server can
  map the path to the site's page once the site has stable chapter
  URLs.

## How it would be built

Each step is one pull request, with its tests.

1. **This page.** Decided while the user was away; the decisions are
   listed below for the user to confirm.

   *Done.* In #821.
2. **The chapter test harness and the first chapter, arenas.**
   internal/tutorial's reference tests take a list of pages: the core
   and every docs/chapters/*.md, each with its own budget, its code
   under docs/chapters/code/NAME/. docs/chapters/arenas.md, written from
   docs/arenas.md and the arena errors' messages; the core keeps one
   line on arenas, in its list of chapters. Tests: the chapter's
   programs compile and its `fails=` blocks print what they show; a
   chapter over budget fails; a chapter not listed in the core fails.

   *Done.* docs/chapters/arenas.md says what an arena is for, its
   rules, a complete program (an expression tree built and evaluated in
   rounds with a reset between them, and a parent link set after both
   nodes exist), and three errors: a resource in an `@arena` struct, a
   reset while a value made in the arena is in use, and an `@arena`
   value built outside an arena. Its programs sit in docs/chapters/code/,
   beside the page as the tutorial's do, so TestBlocks compiles, runs and
   refuses them with every other page's. TestChapters
   (internal/tutorial/reference_test.go) holds each chapter to 12,000
   bytes and to SPEC and SYNTAX pointers that name a heading, and the
   core to listing every chapter and no other; the core lists them in a
   new section 10. Removing the core's line, or naming a chapter that
   does not exist, fails it.
3. **Errors carry their chapter.** `Error.Chapter`, `chapterf`, the
   command line's `see ...`, `codeDescription.href` in the language
   server. The arena errors move to it, and
   their parentheses go. Tests: an arena error printed with its
   chapter; the language server's diagnostic for it carries the href
   (internal/lsp); the source test that arena.go makes no error
   without its chapter; internal/checker's err tests unchanged, since
   they match a substring of the message.

   *Done.* `Error.Chapter` (internal/checker/checker.go) names the
   chapter, and `ChapterPath` its page; `Error()` prints the message,
   then `; see docs/chapters/arenas.md`. Every error of arena.go, and
   the arena errors of checker.go, expr.go, stmt.go and view.go, 25 in
   all, are made by `chapterf` with the arenas chapter, and their
   hand-written "(docs/arenas.md)" is gone. The language server gives
   such a diagnostic the chapter as its `code` and a `codeDescription`
   whose `href` is the chapter on the repository's main branch on
   GitHub, a link every editor can open, until the website gives the
   chapters pages of their own. `TestErrorChapter` checks the field and
   the printed link, `TestChapteredSources` that arena.go makes no
   error without its chapter, that no message points at the sketch of
   a chaptered feature, and that every chapter the checker names
   exists, and internal/lsp's `TestDiagnosticChapter` the diagnostic.
   The arenas chapter's error blocks show the link.
4. **Units, and layout.** The two chapters, their errors moved to
   `chapterf`, the core's paragraphs on them moved out. Tests: as in
   step 2 and 3, for units.go, bits.go, layout.go and mmio.go.

   *Done.* docs/chapters/units.md (declaring units, the arithmetic,
   literals, `as` and `rescale`, unit parameters, and that a plain-number
   library takes no unit) and docs/chapters/layout.md (`@bits`, `@wire`,
   `@mmio`, and checked sizes and offsets), each with a program and the
   errors a newcomer meets. The errors of units.go, and of bits.go,
   layout.go, mmio.go and wire.go, which the plan had missed, 143 in
   all, are made by `chapterf`, as are the unit mismatches of `+`, `-`
   and the comparisons in expr.go and the units errors elsewhere that
   pointed at docs/units.md. The core lists both chapters. Its
   paragraph of attributes keeps naming `@bits`, `@wire` and `@mmio`,
   since the closed-set test asks it to name every attribute; step 7
   moves the rest.
5. **Secrets, and SIMD.** The same for secret.go, ctinstr.go and
   simd.go.

   *Done.* docs/chapters/secrets.md (what may and may not touch a
   secret, masks, `declassify`, wiping, `deox test -ct`) and
   docs/chapters/simd.md (lanes and widths, lane-by-lane arithmetic,
   masks and `choose`, loads and stores, reductions, shuffles), each
   with a program and three errors. The errors of secret.go, ctinstr.go
   and simd.go, 78, are made by `chapterf`, including those for a
   branch on a secret, a trapping operator on one and an index by one.
   A message about secret lanes that are not built yet still points at
   its section of docs/secrets.md, as a design question rather than a
   rule. The core lists both chapters.

6. **Kernels, and effects.** The same for kernel.go, effects.go and
   nopanic.go, `@realtime` in the effects chapter.

   *Done.* docs/chapters/kernels.md (the index parameter, buffers, the
   rules against races, what a kernel may not do, floats, workgroups,
   and `gpu.cpu()` as the reference device) and docs/chapters/effects.md
   (the four effects, what each refuses and allows, inference, and
   `deox check -why`), each with a program and its errors. The errors
   of kernel.go and effects.go, 25, are made by `chapterf`, the effects
   pass's report of the chain of calls among them. A kernel's group
   memory is written `shared [N]T` until step 12 renames it `group`.

7. **The core at 45,000 bytes.** What is left of the specialised
   features in the core moves to its chapter, the core's list of
   chapters is complete, and the budget drops from 52,000 to 45,000.
   Tests: `TestReferenceBudget` at the new budget; the closed-set test
   (`TestReferenceClosedSets`) told which attributes are taught in a
   chapter rather than the core.

   *Done*, at 50,000 bytes rather than 45,000, and at 52,000 for the
   time being (see the end of this paragraph). Once the chapters were
   written, what the core said of their features came to a few hundred
   bytes: their attributes, and a line each in the list of chapters.
   The rest of the core's 50,000 bytes is what every program uses, so
   reaching 45,000 would have meant cutting the core itself, which is
   not this step's to decide. The budget is 50,000, down from 52,000,
   about 15 pages at 3,300 bytes a page, and the core is under it. The
   core's paragraph of attributes keeps those every program may meet
   and says that the layout attributes, `@arena`, the effects and
   `@kernel` are taught in their chapters. `TestReferenceClosedSets`
   accepts an attribute named in code by a chapter rather than the
   core, and still requires the core to name every keyword.

   **52,000 for now** (the user, 2026-12-06). Two renames are rewriting
   the page's programs and signatures, `print` to `println` (#899) and
   `f64` to `float` (#608 step 5e), and each adds bytes the page did
   not choose: the first took it 81 over, and was fitted by cutting 82
   bytes of the introduction (#942), which are back. The budget is
   52,000 until both are done; then the page is trimmed once, on
   purpose, with the cut shown to the user, and the budget returns to
   50,000. The list of names always in scope gains `println` and
   `eprintln`, and the contextual keywords `const`, which had no room.

8. **#608 step 16 ticked.** The persona and site pages that point at
   the sketches for these features point at the chapters instead
   (the rest of the site is step 17).

   *Done*, by adding rather than replacing. The site's claims cite a
   sketch for the steps that built a feature ("docs/secrets.md, steps 1
   to 3"), which a chapter does not have, so each of the 21 claims of
   htdocs/personas.html, security.html and performance.html that cites
   a chaptered feature's sketch keeps its citation and gains a link to
   the chapter beside it, and the two links in running text, `@wire`
   and `@realtime`, point at the layout and effects chapters (#888).
   htdocs/check.py holds the pages. Step 16 is ticked on #608.

## Decided while the user was away

#608 left these open. The worker took its own recommendation on each
so that the work could go on; each is the user's to change.

1. **The core stays docs/reference.md**, renamed nowhere, so the
   agent-reference work (#68) and its tests keep their page.
2. **Chapters live in docs/chapters/,** one file per feature, separate
   from the design sketches, which stay where they are.
3. **Seven chapters,** exactly #608's list, `@realtime` inside
   effects, and bit-field, wire and register structs in one layout
   chapter.
4. **"About 15 pages" is 50,000 bytes** of the core, measured as
   today's budget is; a chapter's budget is 12,000 bytes. (The plan
   first said 45,000; step 7 says why it became 50,000.)
5. **An error links by a field, not by text:** `Error.Chapter`, shown
   by the command line and the language server. Links point
   at paths in the repository, not at the website.
6. **Only the chaptered features' errors change.** The other hundred
   or so pointers to design sketches stay in their messages.

## Open questions

- **More chapters.** The JS FFI (docs/js.md, 8 pointers),
  capabilities (7), operator overloading (6), custom literals (6),
  inline assembly and freestanding builds each have errors that point
  at a sketch. Whether they become chapters, and so leave the core or
  move out of the sketches, is not in #608's list.
- **The website's chapter URLs.** When step 17 gives the chapters
  stable pages, whether the language server links there rather than to
  the repository path.
- **The tutorial.** docs/tutorial teaches the core in order; whether it
  gains a chapter per specialised feature too, or points at these.
