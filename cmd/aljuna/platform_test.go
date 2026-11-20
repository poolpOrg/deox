package main

import (
	"errors"
	"os/exec"

	"github.com/poolpOrg/aljunalang/internal/target"
)

// llvmClang is the clang the LLVM backend's halves of the tests build
// with, or the reason they are left out: no clang on PATH, or Windows,
// which the LLVM backend does not build for (its IR passes arguments
// as the System V convention does, and the driver says so).
func llvmClang() (string, error) {
	if target.Host().OS == "windows" {
		return "", errors.New("the LLVM backend does not build for Windows")
	}
	return exec.LookPath("clang")
}
