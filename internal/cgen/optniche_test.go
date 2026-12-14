package cgen

import (
	"os"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/token"
	"github.com/poolpOrg/deox/internal/types"
)

// TestOptionNicheHandles: an Option of a one-pointer handle, a
// sync.Frozen, Mutex, AtomicInt or WaitGroup, is the handle's size,
// with the null pointer for None, as an Option of a shared T is
// (#1687). The LLVM backend asserts the layout it relies on in the C
// unit, so the sizes below are the C compiler's too.
func TestOptionNicheHandles(t *testing.T) {
	src, err := os.ReadFile("../checker/testdata/ok/optniche.dx")
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, "optniche.dx", src)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	c, _, err := GenerateLLVM(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{
		`_Static_assert(sizeof(dxt_Holder) == 48, "llvm layout: size of dxt_Holder");`,
		`_Static_assert(offsetof(dxt_Holder, m_f) == 0, "llvm layout: dxt_Holder.m_f");`,
		`_Static_assert(offsetof(dxt_Holder, m_m) == 8, "llvm layout: dxt_Holder.m_m");`,
		`_Static_assert(offsetof(dxt_Holder, m_a) == 16, "llvm layout: dxt_Holder.m_a");`,
		`_Static_assert(offsetof(dxt_Holder, m_w) == 24, "llvm layout: dxt_Holder.m_w");`,
		`_Static_assert(offsetof(dxt_Holder, m_s) == 32, "llvm layout: dxt_Holder.m_s");`,
		`_Static_assert(offsetof(dxt_Holder, m_n) == 40, "llvm layout: dxt_Holder.m_n");`,
	} {
		if !strings.Contains(c, w) {
			t.Errorf("the C unit has no %s", w)
		}
	}
	if t.Failed() {
		for _, line := range strings.Split(c, "\n") {
			if strings.Contains(line, "dxt_Holder") && strings.Contains(line, "_Static_assert") {
				t.Log(line)
			}
		}
	}
}

// TestRecordNicheIsSyncs: a handle of std/sync is a record niche, and an
// Opaque of another package under the same name (a @builtin or @mmio
// struct of a program's own) is not.
func TestRecordNicheIsSyncs(t *testing.T) {
	mk := func(path string) types.Type {
		obj := types.NewTypeName("Mutex", token.Pos{}, &types.Package{Path: path, Name: path})
		n := types.NewNamed(obj, nil)
		n.SetUnderlying(&types.Opaque{Name: "Mutex"})
		return n
	}
	if !types.IsRecordNiche(mk("sync")) {
		t.Errorf("sync.Mutex is not a record niche")
	}
	if types.IsRecordNiche(mk("main")) {
		t.Errorf("main.Mutex, an Opaque of the program's own, is a record niche")
	}
}
