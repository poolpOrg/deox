package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/poolpOrg/deox/internal/bind"
	"github.com/poolpOrg/deox/internal/format"
)

// bindCommand is `deox bind`: the declarations of a C header as
// deoxlang, written by internal/bind and formatted as deox fmt would.
func bindCommand(args []string, stdout, stderr io.Writer) int {
	const use = "usage: deox bind [-l LIB] [-prefix NAME] [-all] [-effects] [-dir DIR] [-I DIR] [-D NAME[=VALUE]] [-o FILE] HEADER"
	opts := bind.Options{Clang: os.Getenv("DEOX_CLANG")}
	out := ""
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if v, n, ok := flagValue(args, "-l"); ok {
			opts.Link, args = v, args[n:]
		} else if v, n, ok := flagValue(args, "-prefix"); ok {
			opts.Prefix, args = v, args[n:]
		} else if v, n, ok := flagValue(args, "-dir"); ok {
			opts.Dir, args = v, args[n:]
		} else if v, n, ok := flagValue(args, "-o"); ok {
			out, args = v, args[n:]
		} else if args[0] == "-all" {
			opts.All, args = true, args[1:]
		} else if args[0] == "-effects" {
			opts.Effects, args = true, args[1:]
		} else if strings.HasPrefix(args[0], "-I") || strings.HasPrefix(args[0], "-D") || strings.HasPrefix(args[0], "--target=") {
			// The compiler's own, as it takes them: -I DIR or -IDIR.
			if (args[0] == "-I" || args[0] == "-D") && len(args) > 1 {
				opts.Flags, args = append(opts.Flags, args[0], args[1]), args[2:]
			} else {
				opts.Flags, args = append(opts.Flags, args[0]), args[1:]
			}
		} else {
			fmt.Fprintf(stderr, "deox bind: unknown flag %s\n%s\n", args[0], use)
			return 2
		}
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, use)
		return 2
	}
	opts.Header = args[0]
	var buf bytes.Buffer
	if err := bind.Bind(opts, &buf); err != nil {
		fmt.Fprintf(stderr, "deox bind: %v\n", err)
		return 1
	}
	text := buf.Bytes()
	if formatted, err := format.Source("bind.dx", text); err == nil {
		text = formatted
	}
	if out == "" {
		stdout.Write(text)
		return 0
	}
	if err := os.WriteFile(out, text, 0o644); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
