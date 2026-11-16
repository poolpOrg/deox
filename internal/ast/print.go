package ast

import (
	"fmt"
	"io"
	"reflect"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/token"
)

// Fprint writes an indented, S-expression-like dump of node to w. It is
// driven by reflection so that it never falls behind the node definitions.
// Positions are omitted; zero-valued fields are omitted.
func Fprint(w io.Writer, node any) {
	p := &printer{w: w}
	p.print(reflect.ValueOf(node), 0)
	fmt.Fprintln(w)
}

// Sprint returns what Fprint would write.
func Sprint(node any) string {
	var sb strings.Builder
	Fprint(&sb, node)
	return sb.String()
}

type printer struct {
	w io.Writer
}

var posType = reflect.TypeOf(token.Pos{})

func (p *printer) indent(n int) { fmt.Fprint(p.w, strings.Repeat("  ", n)) }

func (p *printer) print(v reflect.Value, depth int) {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr:
		if v.IsNil() {
			fmt.Fprint(p.w, "nil")
			return
		}
		p.print(v.Elem(), depth)
	case reflect.Struct:
		if v.Type() == posType {
			return
		}
		fmt.Fprintf(p.w, "(%s", v.Type().Name())
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			f := t.Field(i)
			fv := v.Field(i)
			if f.Type == posType || isZero(fv) {
				continue
			}
			if isScalar(fv) {
				fmt.Fprintf(p.w, " %s=%s", f.Name, scalar(fv))
				continue
			}
			fmt.Fprintln(p.w)
			p.indent(depth + 1)
			fmt.Fprintf(p.w, "%s: ", f.Name)
			p.print(fv, depth+1)
		}
		fmt.Fprint(p.w, ")")
	case reflect.Slice:
		fmt.Fprint(p.w, "[")
		for i := 0; i < v.Len(); i++ {
			fmt.Fprintln(p.w)
			p.indent(depth + 1)
			p.print(v.Index(i), depth+1)
		}
		fmt.Fprint(p.w, "]")
	default:
		fmt.Fprint(p.w, scalar(v))
	}
}

func isScalar(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int64, reflect.Int32:
		return true
	}
	return false
}

func scalar(v reflect.Value) string {
	switch v.Kind() {
	case reflect.String:
		return fmt.Sprintf("%q", v.String())
	case reflect.Bool:
		return fmt.Sprint(v.Bool())
	default:
		if s, ok := v.Interface().(fmt.Stringer); ok {
			return s.String()
		}
		return fmt.Sprint(v.Interface())
	}
}

func isZero(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Interface, reflect.Ptr, reflect.Slice:
		return v.IsNil() || (v.Kind() == reflect.Slice && v.Len() == 0)
	}
	return v.IsZero()
}
