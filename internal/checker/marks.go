package checker

import (
	"fmt"
	"reflect"
	"sort"

	"github.com/poolpOrg/deox/internal/ast"
)

// What a check of a body records in Info is keyed by the body's syntax
// nodes, and much of it is written only when it holds: an expression
// is marked borrowed, a let is marked as holding a borrow, a value as
// copied. A body is checked again after it learned a bound or a mode
// (infer.go, modes.go), and the second check may own what the first
// borrowed. A mark the first check set and the second has no reason to
// write would then stay, and the backends would read it: a pattern's
// names bound as borrows of a struct the function now takes apart, and
// a list freed under its new owner.
//
// So a body's marks are undone with the rest of its check (rollback):
// every map of Info keyed by a syntax node loses its entries for the
// nodes of the body, and the next check writes what is true. The maps
// are found by their type, so a map added to Info is covered with no
// line here.

// nodeMaps are the fields of Info that are maps keyed by a syntax
// node, by index.
var nodeMaps = func() []int {
	var out []int
	node := reflect.TypeOf((*ast.Node)(nil)).Elem()
	t := reflect.TypeOf(Info{})
	for i := 0; i < t.NumField(); i++ {
		ft := t.Field(i).Type
		if ft.Kind() != reflect.Map {
			continue
		}
		if kt := ft.Key(); kt.Implements(node) || (kt.Kind() == reflect.Interface && node.Implements(kt)) {
			out = append(out, i)
		}
	}
	return out
}()

// nodesOf are the syntax nodes of body, itself included, by type.
func nodesOf(body *ast.Block) map[reflect.Type][]reflect.Value {
	out := map[reflect.Type][]reflect.Value{}
	add := func(n any) bool {
		v := reflect.ValueOf(n)
		out[v.Type()] = append(out[v.Type()], v)
		return true
	}
	add(body)
	walkChildren(body, add)
	return out
}

// clearMarks removes from Info what a check of body recorded for its
// nodes.
func (c *Checker) clearMarks(body *ast.Block) {
	if body == nil {
		return
	}
	nodes := nodesOf(body)
	info := reflect.ValueOf(c.info).Elem()
	for _, i := range nodeMaps {
		m := info.Field(i)
		if m.Len() == 0 {
			continue
		}
		kt := m.Type().Key()
		for t, vs := range nodes {
			if !t.AssignableTo(kt) {
				continue
			}
			for _, v := range vs {
				m.SetMapIndex(v, reflect.Value{})
			}
		}
	}
}

// marksOf lists what Info holds for the nodes of body, one line a
// mark: the map, the node's type and place, and the value where it is
// a plain one. It is what a test compares between two checks of one
// body.
func (c *Checker) marksOf(body *ast.Block) []string {
	if body == nil {
		return nil
	}
	nodes := nodesOf(body)
	info := reflect.ValueOf(c.info).Elem()
	var out []string
	for _, i := range nodeMaps {
		m := info.Field(i)
		if m.Len() == 0 {
			continue
		}
		name := info.Type().Field(i).Name
		kt := m.Type().Key()
		for t, vs := range nodes {
			if !t.AssignableTo(kt) {
				continue
			}
			for _, v := range vs {
				e := m.MapIndex(v)
				if !e.IsValid() {
					continue
				}
				val := ""
				switch e.Kind() {
				case reflect.Bool, reflect.Int, reflect.Uint64, reflect.String:
					val = fmt.Sprintf(" = %v", e.Interface())
				}
				at := ""
				if n, ok := v.Interface().(ast.Node); ok {
					at = n.Pos().String()
				}
				out = append(out, fmt.Sprintf("%s[%s at %s]%s", name, t.Elem().Name(), at, val))
			}
		}
	}
	sort.Strings(out)
	return out
}
