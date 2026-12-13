package main

import (
	"bytes"
	"os"
	"testing"
)

// TestGenerated checks that tools/frontend/ast.dx is what astgen writes
// from internal/ast today: a node or a field added in Go fails here
// until the deox tree has it (go run ./tools/frontend/astgen).
func TestGenerated(t *testing.T) {
	want, err := Generate("../../../internal/ast/ast.go")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../ast.dx")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("tools/frontend/ast.dx is not what astgen writes from internal/ast; run go run ./tools/frontend/astgen")
	}
}
