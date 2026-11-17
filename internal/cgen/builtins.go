package cgen

import (
	"fmt"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/ast"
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
	case "prelude.List.sort":
		et := sig.Recv.Type.(*types.Named).Args[0]
		ct := g.cType(et)
		fnT := g.cType(sig.Params[0].Type)
		tramp := g.uniqueName("ajs_less_" + g.mangle(et))
		fmt.Fprintf(&g.funcs, "static bool %s(void *ctx, const void *a, const void *b) { %s *f = ctx; return f->fn(f->env, *(const %s *)a, *(const %s *)b); }\n\n", tramp, fnT, ct, ct)
		body = fmt.Sprintf("aj_sort(self->items, self->len, sizeof(%s), %s, &p_less);\n\t%s", ct, tramp, g.dropLocal(sig.Params[0], "p_less"))
	case "prelude.List.map":
		rt := g.cType(sig.Result)
		ut := g.cType(sig.Result.(*types.Named).Args[0])
		body = fmt.Sprintf("%s out = { NULL, 0, 0 };\n\tfor (aj_size i = 0; i < self.len; i++) {\n\t\tif (out.len == out.cap) aj_list_grow((aj_list_raw *)&out, sizeof(%s));\n\t\tout.items[out.len++] = p_f.fn(p_f.env, self.items[i]);\n\t}\n\t%s\n\treturn out;", rt, ut, g.dropLocal(sig.Params[0], "p_f"))
	case "prelude.Map.insert":
		body = g.mapInsertBody(inst)
	case "prelude.Map.get":
		body = g.mapGetBody(inst)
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
	case "runtime..collect_cycles":
		body = "aj_collect_cycles();"
	case "runtime..live_boxes":
		body = "return __atomic_load_n(&aj_live_boxes, __ATOMIC_RELAXED);"
	case "ffi..to_cstring":
		body = fmt.Sprintf("%s c; c.p = malloc(p_s.len + 1); memcpy(c.p, aj_str_data(p_s), p_s.len); c.p[p_s.len] = 0; return c;", g.cType(sig.Result))
	case "ffi..from_cstring":
		body = "return aj_str_from((const char *)p_p, strlen((const char *)p_p));"
	case "ffi.cstring.ptr":
		body = fmt.Sprintf("return (%s)self.p;", g.cType(sig.Result))
	case "strings..index":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("aj_offset i = aj_str_index(p_s, p_sub);\n\tif (i < 0) return (%s){ .tag = 1 };\n\treturn (%s){ .tag = 0, .u.Some = { ._0 = (aj_size)i } };", rt, rt)
	case "strings..contains":
		body = "return aj_str_index(p_s, p_sub) >= 0;"
	case "strings..starts_with":
		body = "return p_prefix.len <= p_s.len && memcmp(aj_str_data(p_s), aj_str_data(p_prefix), p_prefix.len) == 0;"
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

// dropLocal returns the statement dropping an own parameter at the end of
// a builtin, or "" for a borrow.
func (g *Gen) dropLocal(p *types.Param, name string) string {
	if p.Mode != ast.Own {
		return ""
	}
	return g.dropStmt(p.Type, name)
}

// mapProbe returns C code finding the slot for key in a map: index i_ of
// the matching entry, or of the first free slot.
func (g *Gen) mapProbe(mapT *types.Named, self, key string) string {
	kt := mapT.Args[0]
	return fmt.Sprintf("aj_size i_ = (aj_size)%s(&%s) & (%s.cap - 1);\n\twhile (%s.ents[i_].used && !%s(&%s.ents[i_].key, &%s)) i_ = (i_ + 1) & (%s.cap - 1);",
		g.hashFn(kt), key, self, self, g.eqFn(kt), self, key, self)
}

func (g *Gen) mapInsertBody(inst *fnInst) string {
	mapT := inst.sig.Recv.Type.(*types.Named)
	kt, vt := mapT.Args[0], mapT.Args[1]
	ent := g.cType(mapT) + "_ent"
	var sb strings.Builder
	// Grow at half full, rehashing by moving entries.
	fmt.Fprintf(&sb, "if ((self->len + 1) * 2 > self->cap) {\n\t\taj_size ncap = self->cap ? self->cap * 2 : 8;\n\t\t%s *old = self->ents; aj_size ocap = self->cap;\n\t\tself->ents = calloc(ncap, sizeof(%s)); self->cap = ncap;\n", ent, ent)
	fmt.Fprintf(&sb, "\t\tfor (aj_size j_ = 0; j_ < ocap; j_++) { if (!old[j_].used) continue; aj_size i_ = (aj_size)%s(&old[j_].key) & (ncap - 1); while (self->ents[i_].used) i_ = (i_ + 1) & (ncap - 1); self->ents[i_] = old[j_]; }\n\t\tfree(old);\n\t}\n", g.hashFn(kt))
	sb.WriteString("\t" + g.mapProbe(mapT, "(*self)", "p_k") + "\n")
	fmt.Fprintf(&sb, "\tif (self->ents[i_].used) { %s %s self->ents[i_].val = p_v; return; }\n", g.dropStmt(vt, "self->ents[i_].val"), g.dropStmt(kt, "p_k"))
	sb.WriteString("\tself->ents[i_].used = 1; self->ents[i_].key = p_k; self->ents[i_].val = p_v; self->len++;")
	return sb.String()
}

func (g *Gen) mapGetBody(inst *fnInst) string {
	mapT := inst.sig.Recv.Type.(*types.Named)
	rt := g.cType(inst.sig.Result)
	return fmt.Sprintf("if (self.cap == 0) return (%s){ .tag = 1 };\n\t%s\n\tif (self.ents[i_].used) return (%s){ .tag = 0, .u.Some = { ._0 = self.ents[i_].val } };\n\treturn (%s){ .tag = 1 };",
		rt, g.mapProbe(mapT, "self", "p_k"), rt, rt)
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
