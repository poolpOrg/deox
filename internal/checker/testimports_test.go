package checker

import "testing"

// A test file's own declarations may name what only the test files
// import: its imports are loaded after the package's signatures, and
// its types and signatures are resolved after that.
func TestTestFileImportsInSignatures(t *testing.T) {
	dir := writePkg(t, map[string]string{
		"p.dx": "pub fn one() -> int { return 1 }\n",
		"p_test.dx": "import \"os/process\"\nimport \"io\"\n\n" +
			"struct Run {\n\tchild: Option[process.Child]\n\tout: process.Output\n}\n\n" +
			"fn code_of(c: own process.Child) -> Result[int, io.Error] {\n\treturn c.wait()\n}\n\n" +
			"fn (r: Run) status() -> int {\n\treturn r.out.status\n}\n\n" +
			"@test fn t_one() {\n\tlet c = process.start(\"true\", List[string]()) or panic(\"start\")\n" +
			"\tassert((code_of(c) or -1) == 0 && one() == 1, \"ran\")\n}\n",
		// A test file with no imports of its own is resolved all the same.
		"q_test.dx": "struct Pair {\n\ta: int\n\tb: int\n}\n\nfn sum(p: Pair) -> int {\n\treturn p.a + p.b\n}\n\n" +
			"@test fn t_two() {\n\tassert(sum(Pair{ a: 1, b: 1 }) == 2, \"two\")\n}\n",
	})
	if _, errs := CheckDir(Config{StdRoot: stdRoot, Test: true}, dir); len(errs) != 0 {
		t.Errorf("a test build whose helpers name test-only imports: %v", errs)
	}
	// Outside a test build the test files are not part of the package.
	if _, errs := CheckDir(Config{StdRoot: stdRoot}, dir); len(errs) != 0 {
		t.Errorf("the package alone: %v", errs)
	}
}
