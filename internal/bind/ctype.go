package bind

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// A cType is a C type as clang spells it in its AST (qualType), parsed:
// clang's JSON gives types as text, so the declarator syntax is read
// back here.
type cType struct {
	kind    cKind
	name    string // a builtin's words, a typedef's name, a tag's name
	tag     string // struct, union or enum, for a tag
	isConst bool   // of what a pointer points at, or of the type itself
	elem    *cType // a pointer's pointee, an array's element, a function's result
	n       int    // an array's length; -1 when it has none
	vector  bool   // an array that is C's SIMD vector of n elements
	params  []*cType
	dots    bool // a function's trailing ...
}

type cKind int

const (
	cBuiltin cKind = iota
	cTypedef
	cTag
	cPointer
	cArray
	cFunc
)

func (t *cType) String() string {
	switch t.kind {
	case cBuiltin, cTypedef:
		return t.name
	case cTag:
		return t.tag + " " + t.name
	case cPointer:
		return t.elem.String() + " *"
	case cArray:
		return fmt.Sprintf("%s[%d]", t.elem, t.n)
	case cFunc:
		var ps []string
		for _, p := range t.params {
			ps = append(ps, p.String())
		}
		if t.dots {
			ps = append(ps, "...")
		}
		return fmt.Sprintf("%s (%s)", t.elem, strings.Join(ps, ", "))
	}
	return "?"
}

// builtinWords are the words a builtin C type is spelled with.
var builtinWords = map[string]bool{
	"void": true, "char": true, "short": true, "int": true, "long": true, "float": true, "double": true,
	"signed": true, "unsigned": true, "_Bool": true, "bool": true, "__int128": true,
	"_Float16": true, "__fp16": true, "__bf16": true,
}

type typeParser struct {
	toks []string
	i    int
	err  error
}

// parseType reads a type as clang spells it: "const char *",
// "int (*)(void *, const char *)", "unsigned char[4]".
func parseType(s string) (*cType, error) {
	if n, elem, ok := vectorType(s); ok {
		e, err := parseType(elem)
		if err != nil {
			return nil, err
		}
		return &cType{kind: cArray, elem: e, n: n, vector: true}, nil
	}
	p := &typeParser{toks: tokenizeType(stripAttributes(s))}
	t := p.typeName()
	if p.err == nil && p.i < len(p.toks) {
		p.err = fmt.Errorf("unexpected %q", p.toks[p.i])
	}
	if p.err != nil {
		return nil, fmt.Errorf("cannot read the C type %q: %v", s, p.err)
	}
	return t, nil
}

// nullability is the qualifiers that say whether a pointer may be NULL,
// which clang writes into a type where the header marks it (glibc 2.44
// marks printf's format _Nonnull, #2276): nothing of its layout.
var nullability = map[string]bool{"_Nonnull": true, "_Nullable": true, "_Null_unspecified": true, "_Nullable_result": true}

func tokenizeType(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			i++
		case strings.IndexByte("*()[],", c) >= 0:
			out = append(out, string(c))
			i++
		case c == '.' && strings.HasPrefix(s[i:], "..."):
			out = append(out, "...")
			i += 3
		default:
			j := i
			for j < len(s) && strings.IndexByte(" \t*()[],", s[j]) < 0 {
				j++
			}
			if j == i {
				j++
			}
			out = append(out, s[i:j])
			i = j
		}
	}
	kept := out[:0]
	for _, t := range out {
		if !nullability[t] {
			kept = append(kept, t)
		}
	}
	return kept
}

func (p *typeParser) peek() string {
	if p.i < len(p.toks) {
		return p.toks[p.i]
	}
	return ""
}

func (p *typeParser) next() string {
	t := p.peek()
	p.i++
	return t
}

func (p *typeParser) fail(format string, args ...any) {
	if p.err == nil {
		p.err = fmt.Errorf(format, args...)
	}
}

// typeName is specifiers and an abstract declarator.
func (p *typeParser) typeName() *cType {
	base := p.specifiers()
	if p.err != nil {
		return nil
	}
	return p.declarator()(base)
}

func (p *typeParser) specifiers() *cType {
	isConst := false
	var words []string
	for {
		switch w := p.peek(); {
		case w == "const":
			isConst = true
			p.i++
		case w == "volatile" || w == "restrict" || w == "__restrict" || w == "_Atomic" || w == "__unaligned":
			p.i++
		case w == "struct" || w == "union" || w == "enum":
			p.i++
			name := p.next()
			if name == "(" {
				// "struct (unnamed struct at file.h:3:9)": an anonymous tag.
				var b []string
				for p.peek() != ")" && p.peek() != "" {
					b = append(b, p.next())
				}
				p.next()
				name = "(" + strings.Join(b, " ") + ")"
			}
			t := &cType{kind: cTag, tag: w, name: name}
			p.trailingConst(t, isConst)
			return t
		case builtinWords[w]:
			words = append(words, w)
			p.i++
		case w == "" || strings.IndexByte("*()[],", w[0]) >= 0 || w == "...":
			if len(words) == 0 {
				p.fail("no type before %q", w)
				return nil
			}
			return &cType{kind: cBuiltin, name: canonicalBuiltin(words), isConst: isConst}
		default:
			if len(words) > 0 {
				return &cType{kind: cBuiltin, name: canonicalBuiltin(words), isConst: isConst}
			}
			p.i++
			t := &cType{kind: cTypedef, name: w}
			p.trailingConst(t, isConst)
			return t
		}
	}
}

// trailingConst takes a const after the type's name, "char const *".
func (p *typeParser) trailingConst(t *cType, isConst bool) {
	for p.peek() == "const" || p.peek() == "volatile" {
		if p.next() == "const" {
			isConst = true
		}
	}
	t.isConst = isConst
}

// canonicalBuiltin spells a builtin as one of the names the mapping
// knows: "unsigned" alone is "unsigned int", "long int" is "long".
func canonicalBuiltin(words []string) string {
	signed, unsigned, longs, short := false, false, 0, false
	var base string
	for _, w := range words {
		switch w {
		case "signed":
			signed = true
		case "unsigned":
			unsigned = true
		case "long":
			longs++
		case "short":
			short = true
		default:
			base = w
		}
	}
	switch {
	case base == "char" && unsigned:
		return "unsigned char"
	case base == "char" && signed:
		return "signed char"
	case base == "double" && longs > 0:
		return "long double"
	case base != "" && base != "int":
		return base
	}
	name := "int"
	switch {
	case short:
		name = "short"
	case longs == 1:
		name = "long"
	case longs >= 2:
		name = "long long"
	}
	if unsigned {
		if name == "int" {
			return "unsigned int"
		}
		return "unsigned " + name
	}
	return name
}

// declarator reads an abstract declarator and returns what it makes of
// the type it applies to: pointers bind looser than the array and
// function suffixes, and a parenthesised declarator applies last.
func (p *typeParser) declarator() func(*cType) *cType {
	type ptr struct{ isConst bool }
	var ptrs []ptr
	for p.peek() == "*" {
		p.next()
		pt := ptr{}
		for p.peek() == "const" || p.peek() == "volatile" || p.peek() == "restrict" || p.peek() == "__restrict" {
			if p.next() == "const" {
				pt.isConst = true
			}
		}
		ptrs = append(ptrs, pt)
	}
	inner := func(t *cType) *cType { return t }
	if p.peek() == "(" && p.i+1 < len(p.toks) && (p.toks[p.i+1] == "*" || p.toks[p.i+1] == "(" || p.toks[p.i+1] == "[") {
		p.next()
		inner = p.declarator()
		if p.next() != ")" {
			p.fail("no ) after a declarator")
		}
	}
	type suffix struct {
		array  bool
		n      int
		params []*cType
		dots   bool
	}
	var sufs []suffix
	for p.err == nil {
		switch p.peek() {
		case "[":
			p.next()
			n := -1
			if p.peek() != "]" {
				v, err := strconv.Atoi(p.next())
				if err != nil {
					p.fail("an array length that is not a number")
				}
				n = v
			}
			if p.next() != "]" {
				p.fail("no ] after an array length")
			}
			sufs = append(sufs, suffix{array: true, n: n})
			continue
		case "(":
			p.next()
			s := suffix{}
			for p.peek() != ")" && p.err == nil {
				if p.peek() == "..." {
					p.next()
					s.dots = true
				} else {
					pt := p.typeName()
					if pt != nil && !(pt.kind == cBuiltin && pt.name == "void" && p.peek() == ")" && len(s.params) == 0) {
						s.params = append(s.params, pt)
					}
				}
				if p.peek() == "," {
					p.next()
				} else if p.peek() != ")" {
					p.fail("no , or ) in a parameter list")
				}
			}
			p.next()
			sufs = append(sufs, s)
			continue
		}
		break
	}
	return func(t *cType) *cType {
		for _, pt := range ptrs {
			t = &cType{kind: cPointer, elem: t, isConst: pt.isConst}
		}
		for i := len(sufs) - 1; i >= 0; i-- {
			s := sufs[i]
			if s.array {
				t = &cType{kind: cArray, elem: t, n: s.n}
			} else {
				t = &cType{kind: cFunc, elem: t, params: s.params, dots: s.dots}
			}
		}
		return inner(t)
	}
}

// A SIMD vector as clang spells one, of n elements: GCC's vector_size
// (__m128 on x86-64), NEON's (float32x4_t), and clang's own.
var (
	vectorPrefix = regexp.MustCompile(`^__attribute__\(\((?:__vector_size__\((\d+) \* sizeof\([^()]*\)\)|(?:neon_vector_type|neon_polyvector_type|ext_vector_type)\((\d+)\))\)\)\s*([^()*\[\]]+)$`)
	vectorSuffix = regexp.MustCompile(`^([^()*\[\]]+?)\s*__attribute__\(\(ext_vector_type\((\d+)\)\)\)$`)
)

// vectorType reports whether s is a vector type alone, not a pointer to
// one or a function that takes one, and of how many of which element.
func vectorType(s string) (n int, elem string, ok bool) {
	if m := vectorPrefix.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		c := m[1]
		if c == "" {
			c = m[2]
		}
		n, _ = strconv.Atoi(c)
		return n, m[3], n > 0
	}
	if m := vectorSuffix.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		n, _ = strconv.Atoi(m[2])
		return n, m[1], n > 0
	}
	return 0, "", false
}

// stripAttributes removes the __attribute__((...)) clang spells into
// a function's type: noreturn and the like say nothing of its layout.
func stripAttributes(s string) string {
	for {
		i := strings.Index(s, "__attribute__")
		if i < 0 {
			return s
		}
		j := i + len("__attribute__")
		depth := 0
		for j < len(s) {
			if s[j] == '(' {
				depth++
			} else if s[j] == ')' {
				depth--
				if depth == 0 {
					j++
					break
				}
			}
			j++
		}
		s = s[:i] + s[j:]
	}
}
