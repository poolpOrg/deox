package cgen

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
)

// ownBuiltinReasons are the builtins of std with an own parameter that
// offerWrapper does not wrap, each with why what it takes cannot close a
// cycle the collector must be told of (#1992): a handle a variable's
// last use moves into a builtin that keeps it in a box's memory is
// offered there, after the store, and a builtin that keeps nothing so
// needs no offer.
var ownBuiltinReasons = map[string]string{
	"prelude..drop":       "drops it",
	"prelude.Result.wrap": "returns it, in the Result",
	"task..lift":          "returns it",
	"ffi..into_raw":       "hands its count to C, a holder from outside the collector's graph",
	"arena.Arena.make":    "keeps it in arena memory, which no box owns and the collector does not trace",
	"sync..frozen":        "takes a shareable value, which holds no shared handle (SPEC §6.3)",
	"sync..mutex":         "takes a shareable value, which holds no shared handle (SPEC §6.3)",
	"sync.Mutex.swap":     "takes a shareable value, which holds no shared handle (SPEC §6.3)",
	"task..cell":          "takes a shareable value, which holds no shared handle (SPEC §6.3)",
	"task..launch":        "takes a function value, whose captures the collector does not trace (#1995)",
	"js..run":             "takes a function value, whose captures the collector does not trace (#1995)",
	"js..func_new":        "takes a function value, whose captures the collector does not trace (#1995)",
	"net.Conn.close":      "consumes its receiver, which holds no handle",
	"net.Udp.close":       "consumes its receiver, which holds no handle",
	"os.File.close":       "consumes its receiver, which holds no handle",
	"process.Child.wait":  "consumes its receiver, which holds no handle",
}

// TestOwnBuiltinsClassified walks every @builtin function of std and
// fails for one with an own parameter that is neither wrapped to offer
// what it stores (offerWrapped) nor given a reason here: a new builtin
// that keeps its argument would otherwise leak the cycles a move into
// it closes, as push did before #1992. A function of std written in
// deox needs neither: its own stores offer (genAssign, offerWrapper).
func TestOwnBuiltinsClassified(t *testing.T) {
	root := "../../std"
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".dx") || strings.HasSuffix(path, "_test.dx") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(path, src)
		if err != nil {
			// A builtin in a file the parser refuses would go unseen
			// (asm's review).
			t.Errorf("%s: %v", path, err)
			return nil
		}
		pkg := filepath.Base(filepath.Dir(path))
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || !hasAttr(fd.Attrs, "builtin") {
				continue
			}
			own := fd.Receiver != nil && fd.Receiver.Mode == ast.Own
			for _, p := range fd.Params {
				own = own || p.Mode == ast.Own
			}
			if !own {
				continue
			}
			recv := ""
			if fd.Receiver != nil {
				if n, ok := fd.Receiver.Type.(*ast.NamedType); ok && len(n.Path) > 0 {
					recv = n.Path[len(n.Path)-1]
				}
			}
			key := pkg + "." + recv + "." + fd.Name
			seen[key] = true
			if offerWrapped[key] {
				if ownBuiltinReasons[key] != "" {
					t.Errorf("%s: %s is both wrapped and given a reason not to be", path, key)
				}
				continue
			}
			if ownBuiltinReasons[key] == "" {
				t.Errorf("%s: %s takes an own parameter: wrap it in offerWrapped (builtins.go) if it keeps the argument where a box reaches it, or give the reason it cannot in ownBuiltinReasons", path, key)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var stale []string
	for key := range offerWrapped {
		if !seen[key] {
			stale = append(stale, key)
		}
	}
	for key := range ownBuiltinReasons {
		if !seen[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	for _, key := range stale {
		t.Errorf("%s is listed but no @builtin of std with an own parameter has that key", key)
	}
}

func hasAttr(attrs []*ast.Attr, name string) bool {
	for _, a := range attrs {
		if a.Name == name {
			return true
		}
	}
	return false
}
