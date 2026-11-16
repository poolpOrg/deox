package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/types"
)

// emitBuiltin writes the C body of a @builtin function from the standard
// library. The layouts come from the generator, so the glue always agrees
// with the generated types.
func (g *Gen) emitBuiltin(inst *fnInst) {
	fn := inst.fn
	sig := inst.sig
	pkg := ""
	if fn.Pkg != nil {
		pkg = fn.Pkg.Name
	}
	recv := ""
	if fn.Recv != nil {
		recv = fn.Recv.Obj.Name()
	}
	key := pkg + "." + recv + "." + fn.Name()
	var body string
	switch key {
	case "prelude..print":
		body = "aj_print(p_s);"
	case "prelude..panic":
		body = "aj_panic(p_msg);"
	case "prelude..close":
		body = "aj_chan_close(p_ch);"
	case "prelude.List.push":
		et := g.cType(sig.Recv.Type.(*types.Named).Args[0])
		body = fmt.Sprintf("if (self->len == self->cap) aj_list_grow((aj_list_raw *)self, sizeof(%s));\n\tself->items[self->len++] = p_x;", et)
	case "prelude.List.get":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("if (p_i >= self.len) return (%s){ .tag = 1 };\n\treturn (%s){ .tag = 0, .u.Some = { ._0 = self.items[p_i] } };", rt, rt)
	case "prelude.List.len", "prelude.Map.len":
		body = "return self.len;"
	case "prelude.Result.wrap":
		body = g.wrapBody(inst)
	case "prelude.strbuf.push":
		body = "aj_sb_push_str(&self->sb, p_s);"
	case "prelude.strbuf.into_string":
		body = "return aj_sb_into_string(&self.sb);"
	case "os..args":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("%s l = { NULL, 0, 0 };\n\tfor (int i = 0; i < aj_argc; i++) {\n\t\tif (l.len == l.cap) aj_list_grow((aj_list_raw *)&l, sizeof(aj_string));\n\t\tl.items[l.len++] = aj_str_from(aj_argv[i], strlen(aj_argv[i]));\n\t}\n\treturn l;", rt)
	case "os..open":
		rt := sig.Result.(*types.Named)
		fileT := g.cType(rt.Args[0])
		body = fmt.Sprintf("int fd; int e = aj_rt_open(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.Ok = { ._0 = (%s){ fd } } };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), fileT)
	case "os.File.read_all":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_read_all(self.fd, &s);\n\tif (e != 0) return (%s){ .tag = 1, .u.Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.Ok = { ._0 = s } };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os.File.close":
		body = "if (self.fd >= 0) aj_rt_close(self.fd);"
	case "net..listen", "net..dial":
		rt := sig.Result.(*types.Named)
		call := "aj_rt_listen"
		if fn.Name() == "dial" {
			call = "aj_rt_dial"
		}
		body = fmt.Sprintf("int fd; int e = %s(p_addr, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.Ok = { ._0 = (%s){ fd } } };",
			call, g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "net.Listener.accept":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = aj_rt_accept(self.fd, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.Ok = { ._0 = (%s){ fd } } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "net.Listener.addr":
		body = "return aj_rt_local_addr(self.fd);"
	case "net.Conn.read":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_read(self.fd, p_max, &s);\n\tif (e != 0) return (%s){ .tag = 1, .u.Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "net.Conn.write":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_write(self.fd, p_data);\n\tif (e != 0) return (%s){ .tag = 1, .u.Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "net.Conn.close":
		body = "if (self.fd >= 0) aj_rt_close(self.fd);"
	case "strings..fields":
		body = fmt.Sprintf("return (%s){ aj_str_copy(p_s), 0 };", g.cType(sig.Result))
	case "strings.Fields.next":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("aj_string out;\n\tif (aj_rt_next_field(self->s, &self->pos, &out)) return (%s){ .tag = 0, .u.Some = { ._0 = aj_str_copy(out) } };\n\treturn (%s){ .tag = 1 };", rt, rt)
	default:
		g.unsupported("the builtin " + strings.TrimPrefix(key, "."))
		body = "abort();"
	}
	fmt.Fprintf(&g.funcs, "%s {\n\t%s\n}\n\n", g.signatureC(inst), body)
}

// wrapBody implements Result[T, E].wrap(msg) -> Result[T, Error]: the
// error is boxed into Error, then wrapped in a boxed value whose message
// is "msg: cause".
func (g *Gen) wrapBody(inst *fnInst) string {
	self := inst.sig.Recv.Type.(*types.Named)
	rt := inst.sig.Result.(*types.Named)
	errT := rt.Args[1].(*types.Named) // Error
	fromT := self.Args[1]
	ifaceC := g.cType(errT)
	box := g.boxName(fromT)
	vt := g.vtable(errT, fromT)
	// The wrapper box: a message and a cause.
	wrapT := g.uniqueName("ajt_wrapped_" + g.mangle(fromT))
	fmt.Fprintf(&g.pre, "typedef struct %s %s;\n", wrapT, wrapT)
	fmt.Fprintf(&g.typeDefs, "struct %s { aj_hdr hdr; aj_string msg; %s cause; };\n", wrapT, ifaceC)
	wvt := g.uniqueName("ajv_wrapped_" + g.mangle(fromT))
	fmt.Fprintf(&g.funcs, `static void %s_drop(aj_hdr *h) { %s *w = (%s *)h; aj_str_drop(w->msg); if (aj_dec(w->cause.box)) w->cause.vt->drop(w->cause.box); free(w); }
static aj_string %s_message(aj_hdr *h) { %s *w = (%s *)h; aj_string c = w->cause.vt->message(w->cause.box); aj_sb sb = aj_sb_new(); aj_sb_push_str(&sb, w->msg); aj_sb_push_cstr(&sb, ": "); aj_sb_push_str(&sb, c); aj_str_drop(c); return aj_sb_into_string(&sb); }
static const struct %s_vt %s = { %s_drop, %s_message };

`, wvt, wrapT, wrapT, wvt, wrapT, wrapT, ifaceC, wvt, wvt, wvt)
	fmt.Fprintf(&g.protos, "static const struct %s_vt %s;\n", ifaceC, wvt)
	return fmt.Sprintf(`if (self.tag == 0) return (%s){ .tag = 0, .u.Ok = { ._0 = self.u.Ok._0 } };
	%s *b = malloc(sizeof *b); aj_hdr_init(&b->hdr); b->val = self.u.Err._0;
	%s *w = malloc(sizeof *w); aj_hdr_init(&w->hdr); w->msg = aj_str_copy(p_msg); w->cause = (%s){ &b->hdr, &%s };
	return (%s){ .tag = 1, .u.Err = { ._0 = (%s){ &w->hdr, &%s } } };`,
		g.cType(rt), box, wrapT, ifaceC, vt, g.cType(rt), ifaceC, wvt)
}

// ioError builds an io.Error from an errno value.
func (g *Gen) ioError(t types.Type, errnoVar string) string {
	n, ok := t.(*types.Named)
	if !ok {
		g.unsupported("io.Error layout")
		return "0"
	}
	en := n.Underlying().(*types.Enum)
	var notFound, perm, other = -1, -1, -1
	for _, v := range en.Variants {
		switch v.Name {
		case "NotFound":
			notFound = v.Index
		case "Permission":
			perm = v.Index
		case "Other":
			other = v.Index
		}
	}
	ct := g.cType(n)
	return fmt.Sprintf("(%s == ENOENT ? (%s){ .tag = %d } : (%s == EACCES || %s == EPERM) ? (%s){ .tag = %d } : (%s){ .tag = %d, .u.Other = { .code = (aj_int)%s } })",
		errnoVar, ct, notFound, errnoVar, errnoVar, ct, perm, ct, other, errnoVar)
}
