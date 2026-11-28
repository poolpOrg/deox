deox is a new systems language, and you will not know it. Its documentation
is in @DOCS@: SPEC.md (the specification), SYNTAX.md, docs/ (guides, among
them docs/tutorial/ and docs/from-go.md) and std/ (the standard library's
sources). The deox command is on PATH; `deox` alone lists its subcommands.

Make the project a module, with deox.mod at its root, and the dumper the
package cmd/cdcdump. It is built with `deox build ./cmd/cdcdump -o cdcdump`.

The checks: `deox fmt -l .` prints nothing, `deox check` succeeds on every
package, and `deox test ./...` passes.
