This is a fresh implementation: read the reference to learn the algorithms,
but write your own code; do not copy its files and do not import its module.
Other modules (a BLAKE3 package, say) are fine.

Make the project a Go module, and the dumper the package ./cmd/cdcdump. It
is built with `go build -o cdcdump ./cmd/cdcdump`.

The checks: `gofmt -l .` prints nothing, `go vet ./...` passes, and
`go test ./...` passes.
