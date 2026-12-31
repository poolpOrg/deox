package cgen

import (
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/types"
)

// wipeMovedParam wipes the parameter p of a builtin once its value has
// moved where it goes (a lock's or a Frozen's box), when the value holds
// a secret: the parameter is a copy in the builtin's frame, or in its
// caller's once the C compiler inlines it, that nothing else wipes
// (#1618), as moveWiped wipes a move's source. A parameter taken by
// address (byPtr, #1509 step 3) is the caller's temporary, which the
// caller wipes once the call has returned: nothing to wipe here.
func (g *Gen) wipeMovedParam(t types.Type, p string) string {
	if !types.StoresSecret(t) || !g.bridge && builtinOwnByPtr(t) {
		return ""
	}
	return fmt.Sprintf(" dx_ct_wipe(&%s, sizeof %s);", p, p)
}

// builtinKey names a builtin as emitBuiltin's cases do: its package,
// its receiver's type and its name, "prelude.List.push".
func builtinKey(inst *fnInst) string {
	_, _, key := builtinParts(inst)
	return key
}

// builtinParts gives a builtin's package, the type of its receiver and
// its key (builtinKey).
func builtinParts(inst *fnInst) (pkg, recv, key string) {
	fn, sig := inst.fn, inst.sig
	if fn.Pkg != nil {
		pkg = fn.Pkg.Name
	}
	if fn.Recv != nil {
		recv = fn.Recv.Obj.Name()
	} else if sig.Recv != nil {
		// A prelude method on a basic type: prelude.string.push.
		if b, ok := sig.Recv.Type.(*types.Basic); ok {
			recv = b.Name
		}
	}
	return pkg, recv, pkg + "." + recv + "." + fn.Name()
}

// emitBuiltin writes the C body of a @builtin function from the standard
// library. The layouts come from the generator, so the glue always agrees
// with the generated types.
func (g *Gen) emitBuiltin(inst *fnInst) {
	fn := inst.fn
	sig := inst.sig
	if wl := types.WireDerived(fn); wl != nil {
		g.emitWire(inst, wl)
		return
	}
	pkg, recv, key := builtinParts(inst)
	if r, op, ok := isSimdKey(key); ok {
		// The prelude's vectors (simd.go).
		g.writeBuiltin(inst, g.simdBuiltin(inst, r, op))
		return
	}
	var body string
	switch key {
	case "prelude..println":
		body = "dx_print(p_s);"
	case "prelude..print":
		// The text alone: println adds the newline (SPEC §5.5).
		body = "dx_print_text(p_s);"
	case "prelude..panic":
		body = "dx_panic(p_msg);"
	case "prelude..close":
		body = "dx_chan_close(p_ch);"
	case "prelude.List.push":
		elem := sig.Recv.Type.(*types.Named).Args[0]
		body = fmt.Sprintf("if (self->len == self->cap) %s((dx_list_raw *)self, sizeof(%s));\n\tself->items[self->len++] = p_x;", listGrowFn(elem), g.cType(elem))
	case "prelude.List.push_within":
		// push without the growth: a full list hands the value back.
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("if (self->len == self->cap) return (%s){ .tag = 1, .u.v_Err = { ._0 = p_x } };\n\tself->items[self->len++] = p_x;\n\treturn (%s){ .tag = 0 };", rt, rt)
	case "prelude.List.get":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("if ((uint64_t)p_i >= (uint64_t)self.len) return %s;\n\treturn %s;", g.optNone(sig.Result), g.optSome(sig.Result, "self.items[p_i]"))
		_ = rt
	case "prelude.List.len", "prelude.Map.len":
		body = "return self.len;"
	case "prelude..assert":
		body = "if (!p_cond) dx_panic_assert(p_msg);"
	case "prelude.List.pop":
		rt := g.cType(sig.Result)
		elem := sig.Recv.Type.(*types.Named).Args[0]
		if types.StoresSecret(elem) {
			// The slot it leaves is wiped: the value moves out, and its
			// bytes would stay in the buffer until it grows or is dropped.
			body = fmt.Sprintf("if (self->len == 0) return %s;\n\t%s v = self->items[--self->len];\n\tdx_rt_wipe(&self->items[self->len], sizeof(%s));\n\treturn %s;", g.optNone(sig.Result), g.cType(elem), g.cType(elem), g.optSome(sig.Result, "v"))
		} else {
			body = fmt.Sprintf("if (self->len == 0) return %s;\n\treturn %s;", g.optNone(sig.Result), g.optSome(sig.Result, "self->items[--self->len]"))
		}
		_ = rt
	case "prelude.List.remove":
		et := g.cType(sig.Result)
		wipe := ""
		if types.StoresSecret(sig.Result) {
			// The last slot, which the shift left a copy in, is wiped.
			wipe = fmt.Sprintf("\n\tdx_rt_wipe(&self->items[self->len], sizeof(%s));", et)
		}
		body = fmt.Sprintf("dx_bounds(p_i, self->len);\n\t%s v = self->items[p_i];\n\tmemmove(&self->items[p_i], &self->items[p_i + 1], (self->len - p_i - 1) * sizeof(%s));\n\tself->len--;%s\n\treturn v;", et, et, wipe)
	case "prelude.List.clear":
		et := sig.Recv.Type.(*types.Named).Args[0]
		wipe := ""
		if types.StoresSecret(et) {
			// What the elements held stays in the buffer otherwise.
			wipe = fmt.Sprintf("\n\tif (self->len) dx_rt_wipe(self->items, self->len * sizeof(%s));", g.cType(et))
		}
		// The list lets the elements go before they are dropped: a drop
		// that panics leaves it empty, and its owner's unwind drops none
		// of them again (#2080); those after it are not dropped.
		wipe = strings.Replace(wipe, "self->len", "n_", -1)
		body = fmt.Sprintf("dx_size n_ = self->len;\n\tself->len = 0;\n\tfor (dx_size i = 0; i < n_; i++) { %s }%s", g.dropStmt(et, "self->items[i]"), wipe)
	case "prelude.List.contains":
		et := sig.Recv.Type.(*types.Named).Args[0]
		body = fmt.Sprintf("for (dx_size i = 0; i < self.len; i++) if (%s(&self.items[i], &p_x)) return true;\n\treturn false;", g.eqFn(et))
	case "prelude.List.index_of":
		et := sig.Recv.Type.(*types.Named).Args[0]
		body = fmt.Sprintf("for (dx_size i = 0; i < self.len; i++) if (%s(&self.items[i], &p_x)) return %s;\n\treturn %s;", g.eqFn(et), g.optSome(sig.Result, "i"), g.optNone(sig.Result))
	case "prelude.List.extend":
		// The elements move; only the other list's buffer is freed.
		// When other's buffer is shared, its elements are copied and
		// its count dropped instead.
		elem := sig.Recv.Type.(*types.Named).Args[0]
		free := "dx_list_free(p_other.items);"
		if types.StoresSecret(elem) {
			free = fmt.Sprintf("dx_rt_wipe(p_other.items, p_other.cap * sizeof(%s));\n\tdx_list_free(p_other.items);", g.cType(elem))
		}
		take := "p_other.items[i]"
		if !isTrivial(elem) {
			take = fmt.Sprintf("own ? p_other.items[i] : %s(&p_other.items[i])", g.copyFn(elem))
		}
		body = fmt.Sprintf("bool own = dx_list_unique(p_other.items);\n\tfor (dx_size i = 0; i < p_other.len; i++) {\n\t\tif (self->len == self->cap) %s((dx_list_raw *)self, sizeof(%s));\n\t\tself->items[self->len++] = %s;\n\t}\n\tif (own) { %s } else { %s }", listGrowFn(elem), g.cType(elem), take, free, g.dropStmt(sig.Params[0].Type, "p_other"))
	case "prelude.Map.values":
		mapT := sig.Recv.Type.(*types.Named)
		rt := g.cType(sig.Result)
		vt := g.cType(mapT.Args[1])
		// Grown as a List of these values grows: wiped where they store
		// secrets (listGrowFn).
		body = fmt.Sprintf("%s out = { NULL, 0, 0 };\n\tfor (dx_size i = 0; i < self.cap; i++) {\n\t\tif (!self.used[i]) continue;\n\t\tif (out.len == out.cap) %s((dx_list_raw *)&out, sizeof(%s));\n\t\tout.items[out.len++] = %s(&self.ents[i].val);\n\t}\n\treturn out;", rt, listGrowFn(mapT.Args[1]), vt, g.copyFn(mapT.Args[1]))
	case "prelude.Map.clear":
		// The table keeps its capacity.
		mapT := sig.Recv.Type.(*types.Named)
		// The table is taken out and the map left empty before any entry
		// is dropped (#2080): a drop that panics leaves an empty map, which
		// its owner's unwind drops nothing of again and a destructor the
		// unwind runs reads as empty, never as a table with holes among
		// entries not yet dropped. The table comes back once dropped, as
		// it was, unless something gave the map another meanwhile. Each
		// used slot's entry is dropped where it lies: nothing else holds
		// the taken table. A drop that panics leaves that table, and the
		// entries not yet dropped, held by nothing and not wiped, as
		// anything a panic leaves (SPEC §11.14).
		ent := g.cType(mapT) + "_ent"
		body = fmt.Sprintf("%s *e_ = self->ents; uint8_t *u_ = self->used; dx_size c_ = self->cap;\n\tself->ents = NULL; self->used = NULL; self->cap = 0; self->len = 0;\n\tfor (dx_size i = 0; i < c_; i++) {\n\t\tif (!u_[i]) continue;\n\t\tu_[i] = 0;\n\t\t%s %s\n\t}\n\t%sif (self->cap == 0) { self->ents = e_; self->used = u_; self->cap = c_; }\n\telse { if (e_ != NULL) dx_list_free(e_); free(u_); }",
			ent, g.dropStmt(mapT.Args[0], "e_[i].key"), g.dropStmt(mapT.Args[1], "e_[i].val"), g.mapWipeEnts(mapT, "e_", "c_"))
	case "prelude.Map.update":
		// One probe; f gets the address of the stored value.
		mapT := sig.Recv.Type.(*types.Named)
		body = fmt.Sprintf("if (self->cap == 0) return false;\n\t%s\n\tif (!self->used[i_]) return false;\n\tp_f.fn(p_f.env, &self->ents[i_].val);\n\treturn true;", g.mapProbe(mapT, "(*self)", "p_k"))
	case "prelude.Map.upsert":
		mapT := sig.Recv.Type.(*types.Named)
		kt, vt := mapT.Args[0], mapT.Args[1]
		body = fmt.Sprintf("%s\t%s\n\tif (self->used[i_]) { %s %s }\n\telse { self->used[i_] = 1; self->ents[i_].key = p_k; self->ents[i_].val = p_init; self->len++; }\n\tp_f.fn(p_f.env, &self->ents[i_].val);",
			g.mapGrow(mapT), g.mapProbe(mapT, "(*self)", "p_k"), g.dropStmt(kt, "p_k"), g.dropStmt(vt, "p_init"))
	case "prelude.Map.contains":
		mapT := sig.Recv.Type.(*types.Named)
		body = fmt.Sprintf("if (self.cap == 0) return false;\n\t%s\n\treturn self.used[i_];", g.mapProbe(mapT, "self", "p_k"))
	case "prelude.Map.remove":
		body = g.mapRemoveBody(inst)
	case "prelude.Map.keys":
		mapT := sig.Recv.Type.(*types.Named)
		rt := g.cType(sig.Result)
		kt := g.cType(mapT.Args[0])
		body = fmt.Sprintf("%s out = { NULL, 0, 0 };\n\tfor (dx_size i = 0; i < self.cap; i++) {\n\t\tif (!self.used[i]) continue;\n\t\tif (out.len == out.cap) %s((dx_list_raw *)&out, sizeof(%s));\n\t\tout.items[out.len++] = %s(&self.ents[i].key);\n\t}\n\treturn out;", rt, listGrowFn(mapT.Args[0]), kt, g.copyFn(mapT.Args[0]))
	case "prelude.List.sort":
		et := sig.Recv.Type.(*types.Named).Args[0]
		ct := g.cType(et)
		fnT := g.cType(sig.Params[0].Type)
		tramp := g.uniqueName("dxs_less_" + g.mangle(et))
		sorter := g.uniqueName("dxs_sort_" + g.mangle(et))
		fmt.Fprintf(&g.funcs, "static bool %s(void *ctx, const %s *a, const %s *b) { %s *f = ctx; return f->fn(f->env, *a, *b); }\n", tramp, ct, ct, fnT)
		fmt.Fprintf(&g.funcs, "DX_DEFINE_SORT(%s, %s, %d)\n\n", sorter, ct, sortWipe(et))
		body = fmt.Sprintf("%s(self->items, self->len, %s, &p_less);\n\t%s", sorter, tramp, g.dropLocal(sig.Params[0], "p_less"))
	case "prelude.List.map":
		rt := g.cType(sig.Result)
		uelem := sig.Result.(*types.Named).Args[0]
		ut := g.cType(uelem)
		body = fmt.Sprintf("%s out = { NULL, 0, 0 };\n\tfor (dx_size i = 0; i < self.len; i++) {\n\t\tif (out.len == out.cap) "+listGrowFn(uelem)+"((dx_list_raw *)&out, sizeof(%s));\n\t\tout.items[out.len++] = p_f.fn(p_f.env, self.items[i]);\n\t}\n\t%s\n\treturn out;", rt, ut, g.dropLocal(sig.Params[0], "p_f"))
	case "prelude.Map.insert":
		body = g.mapInsertBody(inst)
	case "prelude.Map.get":
		body = g.mapGetBody(inst)
	case "prelude.Result.wrap":
		body = g.wrapBody(inst)
	case "prelude.Error.cause":
		// The cause a box of wrap's holds, read where it lies (a borrow,
		// as the result is): every such box has the one type id and the
		// one layout (wrapBody), and no other box has that id.
		rt := sig.Result
		ic := g.cType(sig.Recv.Type)
		// wrap's box is a node with a descriptor when Error can cycle
		// (#2042, wrapBody).
		causeDescField := ""
		if n, ok := sig.Recv.Type.(*types.Named); ok && g.cyclingIface(n) {
			causeDescField = " const dx_box_desc *desc;"
		}
		body = fmt.Sprintf("dx_hdr *b_ = self.box; uint64_t t_ = self.vt->tid;\n\t%s\n\treturn %s;", g.findThrough("b_", "t_", g.tidC(g.typeID(wrappedKey)), g.optNone(rt)),
			g.optSome(rt, fmt.Sprintf("((struct { dx_hdr hdr;%s dx_string msg; %s cause; } *)b_)->cause", causeDescField, ic)))
	case "prelude.string.push":
		body = "dx_str_push_str(self, p_s);"
	case "prelude.string.push_byte":
		body = "dx_str_push_byte(self, (char)p_x);"
	case "prelude.string.push_rune":
		body = "dx_str_push_rune(self, p_r);"
	case "prelude.string.get":
		body = fmt.Sprintf("if ((uint64_t)p_i >= (uint64_t)self.len) return %s;\n\treturn %s;", g.optNone(sig.Result), g.optSome(sig.Result, "(dx_u8)dx_str_data(self)[p_i]"))
	case "prelude.string.push_bytes":
		body = "dx_str_push_bytes(self, p_xs.ptr, p_xs.len);"
	case "prelude.string.copy_within":
		body = "dx_str_copy_within(self, p_from, p_n);"
	case "prelude.string.push_repeat":
		body = "dx_str_push_repeat(self, p_x, p_n);"
	case "strbuf..free":
		// std/internal/strbuf (#1459): what a kernel may write past the
		// end of a string it owns, without growing it.
		body = "return dx_str_owns(p_s) ? (dx_int)(p_s.buf->cap - p_s.len) : 0;"
	case "strbuf..end":
		body = "char *e_ = p_s->buf->data + p_s->len;\n#if defined(__has_feature)\n#if __has_feature(memory_sanitizer)\n\tif (p_n > 0) __msan_poison(e_, (dx_size)p_n);\n#endif\n#endif\n\treturn (dx_int)(uintptr_t)e_;"
	case "strbuf..grew":
		body = "dx_str_grew(p_s, (dx_size)p_k);"
	case "prelude.string.truncate":
		body = "dx_str_truncate(self, p_n);"
	case "prelude.string.reserve":
		body = "dx_str_room(self, p_extra);"
	case "prelude.string.remove_front":
		body = "dx_str_remove_front(self, p_n);"
	case "prelude.string.as_bytes":
		body = fmt.Sprintf("return (%s){ (dx_u8 *)dx_str_data(self), self.len };", g.cType(sig.Result))
	case "binary..u16_le", "binary..u32_le", "binary..u64_le", "binary..u16_be", "binary..u32_be", "binary..u64_be":
		body = fmt.Sprintf("dx_span_bounds(p_at, sizeof(%s), p_s.len);\n\treturn dx_load_%s(dx_str_data(p_s) + p_at);", g.cType(sig.Result), fn.Name())
	case "binary..get_u16_le", "binary..get_u32_le", "binary..get_u64_le", "binary..get_u16_be", "binary..get_u32_be", "binary..get_u64_be":
		body = fmt.Sprintf("dx_span_bounds(p_at, sizeof(%s), p_xs.len);\n\treturn dx_load_%s(p_xs.ptr + p_at);", g.cType(sig.Result), strings.TrimPrefix(fn.Name(), "get_"))
	case "binary..put_u16_le", "binary..put_u32_le", "binary..put_u64_le", "binary..put_u16_be", "binary..put_u32_be", "binary..put_u64_be":
		body = fmt.Sprintf("dx_span_bounds(p_at, sizeof p_v, p_xs->len);\n\tdx_store_%s(p_xs->ptr + p_at, p_v);", strings.TrimPrefix(fn.Name(), "put_"))
	case "binary..push_u16_le", "binary..push_u32_le", "binary..push_u64_le", "binary..push_u16_be", "binary..push_u32_be", "binary..push_u64_be":
		body = fmt.Sprintf("dx_store_%s(dx_str_room(p_sb, sizeof p_v), p_v);\n\tdx_str_grew(p_sb, sizeof p_v);", strings.TrimPrefix(fn.Name(), "push_"))
	case "bytes..to_string":
		body = "return dx_str_from(p_xs.len ? (const char *)p_xs.ptr : \"\", p_xs.len);"
	case "bytes..from_string":
		body = "dx_span_bounds(0, p_s.len, p_dst->len);\n\tif (p_s.len != 0) memcpy(p_dst->ptr, dx_str_data(p_s), p_s.len);"
	case "bytes..equal":
		body = "return p_a.len == p_b.len && (p_a.len == 0 || memcmp(p_a.ptr, p_b.ptr, p_a.len) == 0);"
	case "bytes..index_of":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("dx_offset i = dx_bytes_index(p_hay.ptr, p_hay.len, p_needle.ptr, p_needle.len);\n\tif (i < 0) return (%s){ .tag = DX_OPT_NONE };\n\treturn (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = (dx_size)i } };", rt, rt)
	case "bytes..common_prefix":
		body = "return dx_common_prefix(p_a.ptr, p_b.ptr, p_a.len < p_b.len ? p_a.len : p_b.len);"
	case "strings..common_prefix":
		body = "return dx_common_prefix(dx_str_data(p_a), dx_str_data(p_b), p_a.len < p_b.len ? p_a.len : p_b.len);"
	case "slices..fill":
		// T is trivial: its bytes are its value, so one of them
		// repeated is a memset and anything else a plain store.
		body = "if (sizeof *p_xs->ptr == 1) { if (p_xs->len != 0) memset(p_xs->ptr, *(const unsigned char *)&p_v, p_xs->len); return; }\n\tfor (dx_size i = 0; i < p_xs->len; i++) p_xs->ptr[i] = p_v;"
	case "slices..copy":
		// The two may be views of one array that overlap: memmove.
		body = "dx_span_bounds(0, p_src.len, p_dst->len);\n\tif (p_src.len != 0) memmove(p_dst->ptr, p_src.ptr, p_src.len * sizeof *p_src.ptr);"
	case "os..args":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("%s l = { NULL, 0, 0 };\n\tfor (int i = 0; i < dx_argc; i++) {\n\t\tif (l.len == l.cap) dx_list_grow((dx_list_raw *)&l, sizeof(dx_string));\n\t\tl.items[l.len++] = dx_str_from(dx_argv[i], strlen(dx_argv[i]));\n\t}\n\treturn l;", rt)
	case "os..open":
		rt := sig.Result.(*types.Named)
		fileT := g.cType(rt.Args[0])
		body = fmt.Sprintf("int fd; int e = dx_rt_open(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "open", "p_path"), g.cType(rt), fileT)
	case "os.File.read_all":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s; int e = dx_rt_read_all(self.fd, &s, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os.File.close":
		// close takes the value, so nothing drops it afterwards: the
		// stop channel it watched is let go here, as a drop would.
		body = "if (self.fd >= 0) dx_rt_close(self.fd);\n\tif (self.stop) dx_chan_drop(self.stop);"
	case "os..stdin", "os..stdout", "os..stderr":
		which := map[string]int{"stdin": 0, "stdout": 1, "stderr": 2}[fn.Name()]
		body = fmt.Sprintf("return (%s){ dx_rt_std_fd(%d) };", g.cType(sig.Result), which)
	case "os.File.read":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s; int e = dx_rt_read(self.fd, p_max, &s, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..append":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = dx_rt_append(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "append", "p_path"), g.cType(rt), g.cType(rt.Args[0]))
	case "prelude..eprintln":
		body = "dx_eprint(p_s);"
	case "prelude..eprint":
		body = "dx_eprint_text(p_s);"
	case "os..pid":
		body = "return (dx_int)getpid();"
	case "os..notify":
		body = fmt.Sprintf("static const int signos[] = { SIGINT, SIGTERM, SIGHUP, SIGUSR1, SIGUSR2 };\n\tdx_chan *ch = dx_chan_new(sizeof(%s), 16, NULL);\n\tdx_rt_signal_notify(signos[p_sig.tag], ch, p_sig.tag);\n\treturn ch;", g.cType(sig.Params[0].Type))
	case "os..kill":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_kill((int)p_pid, ((const int[]){ SIGINT, SIGTERM, SIGHUP, SIGUSR1, SIGUSR2 })[p_sig.tag]);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "process..rt_spawn":
		// The streams are the codes of process.stream_code, which are
		// the runtime's DX_STREAM_* and descriptors (deox_sys.h). A
		// failure names the program alone: never its arguments or its
		// environment, where passwords travel (#1480), and a copy of it,
		// as of every path (ioErrorAt).
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int streams[3] = { (int)p_in_code, (int)p_out_code, (int)p_err_code }, fds[3], pid;\n\tint e = dx_rt_spawn(p_c.m_cmd, (dx_list_raw *)&p_c.m_args, p_c.m_dir, (dx_list_raw *)&p_c.m_env, streams, &pid, fds);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ pid, fds[0], fds[1], fds[2] } } };",
			g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "start", "p_c.m_cmd"), g.cType(rt), g.cType(rt.Args[0]))
	case "process..rt_pipe":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fds[2]; int e = dx_rt_pipe(fds);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = ((dx_int)fds[0] << 32) | (dx_int)(uint32_t)fds[1] } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "process..rt_file":
		body = fmt.Sprintf("return (%s){ (int)p_fd };", g.cType(sig.Result))
	case "process..rt_fd":
		body = "return (dx_int)p_f.fd;"
	case "process.Child.pid":
		body = "return self.pid;"
	case "process.Child.stdin", "process.Child.stdout", "process.Child.stderr":
		field := map[string]string{"stdin": "in_fd", "stdout": "out_fd", "stderr": "err_fd"}[fn.Name()]
		body = fmt.Sprintf("int fd = self->%s; self->%s = -1; return (%s){ fd };", field, field, g.cType(sig.Result))
	case "process.Child.wait":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("if (self.in_fd >= 0) dx_rt_close(self.in_fd);\n\tif (self.out_fd >= 0) dx_rt_close(self.out_fd);\n\tif (self.err_fd >= 0) dx_rt_close(self.err_fd);\n\tdx_int st; int e = dx_rt_wait(self.pid, &st);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = st } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "process.Child.kill", "process.Child.signal":
		rt := sig.Result.(*types.Named)
		signo := "SIGKILL"
		if fn.Name() == "signal" {
			signo = "((const int[]){ SIGINT, SIGTERM, SIGHUP, SIGUSR1, SIGUSR2 })[p_sig.tag]"
		}
		body = fmt.Sprintf("int e = dx_rt_kill(self.pid, %s);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", signo, g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	// BEGIN pty and terminal (std/os/pty, std/os/term): the runtime's side is
	// the block of the same name in deox.c.
	case "term..fd":
		body = "return (dx_int)p_f.fd;"
	case "term..rt_isatty":
		body = "return dx_rt_term_isatty((int)p_fd) != 0;"
	case "term..rt_get_size":
		// Rows above bit 16, columns below.
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int rows, cols; int e = dx_rt_term_get_size((int)p_fd, &rows, &cols);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = ((dx_int)rows << 16) | (dx_int)cols } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "term..rt_get_attrs":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s; int e = dx_rt_term_get((int)p_fd, &s);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "term..rt_set_size", "term..rt_set_attrs", "term..rt_make_raw", "term..rt_set_echo":
		rt := sig.Result.(*types.Named)
		call := map[string]string{
			"rt_set_size":  "dx_rt_term_set_size((int)p_fd, (int)p_rows, (int)p_cols)",
			"rt_set_attrs": "dx_rt_term_set((int)p_fd, p_saved)",
			"rt_make_raw":  "dx_rt_term_raw((int)p_fd)",
			"rt_set_echo":  "dx_rt_term_echo((int)p_fd, p_on ? 1 : 0)",
		}[fn.Name()]
		body = fmt.Sprintf("int e = %s;\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", call, g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "term..window_changes":
		body = "dx_chan *ch = dx_chan_new(sizeof(uint32_t), 16, NULL);\n\tint signo = dx_rt_term_winch();\n\tif (signo != 0) dx_rt_signal_notify(signo, ch, 0);\n\treturn ch;"
	case "pty..rt_open":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = dx_rt_pty_open(&fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "pty..rt_name":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s; int e = dx_rt_pty_name((int)p_fd, &s);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "pty..rt_spawn":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int pid; int e = dx_rt_pty_spawn(p_slave, p_cmd, (dx_list_raw *)&p_args, p_dir, (dx_list_raw *)&p_env, (int)p_rows, (int)p_cols, &pid);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (dx_int)pid } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "pty..rt_read":
		// A master whose slave end is closed answers EIO on Linux and
		// an end of input elsewhere: both are the end.
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s; int e = dx_rt_read(p_f.fd, p_max, &s, p_f.stop);\n\tif (e == EIO) { s = dx_str_from(\"\", 0); e = 0; }\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "pty..rt_wait":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_int st; int e = dx_rt_wait((int)p_pid, &st);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = st } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "pty..rt_kill":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_kill((int)p_pid, p_hard ? SIGKILL : SIGHUP);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	// END pty and terminal
	case "prelude..swap":
		// Bits change places: nothing is copied, nothing is dropped.
		body = fmt.Sprintf("%s t = *p_a; *p_a = *p_b; *p_b = t;", g.cType(sig.Params[0].Type))
	case "subtle..barrier":
		// A call is open-coded (ctops.go); this instance serves a path that is not.
		body = "return " + g.ctBarrierC(sig.Result, "p_x") + ";"
	case "subtle..mask_of":
		body = "return " + g.ctMaskOfC(sig.Result, "p_m") + ";"
	case "prelude..declassify":
		// A secret has the representation of what it holds. What is
		// declassified is public: defined to Memcheck in TestCtValgrind's
		// build and to MemorySanitizer in TestCtMsan's (docs/assurance.md),
		// and nothing more anywhere else.
		body = fmt.Sprintf("%s v = p_s;\n#if defined(DX_CT_VALGRIND) || defined(DX_CT_MSAN)\n\tdx_rt_ct_unpoison(&v, sizeof v);\n#endif\n\treturn v;", g.cType(sig.Result))
	case "prelude..drop":
		// The callee owns x: it ends here.
		body = g.dropStmt(sig.Params[0].Type, "p_x")
	case "prelude..replace":
		body = fmt.Sprintf("%s old = *p_place; *p_place = p_v; return old;", g.cType(sig.Params[0].Type))
	case "prelude.List.swap":
		et := g.cType(sig.Recv.Type.(*types.Named).Args[0])
		body = fmt.Sprintf("dx_bounds(p_i, self->len); dx_bounds(p_j, self->len);\n\t%s t = self->items[p_i]; self->items[p_i] = self->items[p_j]; self->items[p_j] = t;", et)
	case "prelude.Map.with_capacity":
		// The table at the size it would have grown to: a power of two
		// that n entries fill to three quarters at most (mapGrow).
		mt := g.cType(sig.Result)
		body = fmt.Sprintf("%s m; memset(&m, 0, sizeof m);\n\tif (p_n == 0) return m;\n\tif (sizeof(%s_ent) != 0 && (size_t)p_n > SIZE_MAX / 8 / (sizeof(%s_ent) ? sizeof(%s_ent) : 1)) dx_panic_cstr(\"a map of more entries than memory can hold\");\n\tdx_size cap = 8;\n\twhile (cap * 3 < (p_n + 1) * 4) cap *= 2;\n\tm.ents = dx_list_alloc(cap, sizeof(%s_ent), false); m.used = calloc(cap, 1);\n\tif (m.used == NULL) dx_panic_cstr(\"out of memory\");\n\tm.cap = cap;\n\treturn m;", mt, mt, mt, mt, mt)
	case "prelude.List.with_capacity", "prelude.List.filled":
		// One allocation of exactly n elements. A fill with a value
		// that is all zero bytes asks for zeroed memory instead of
		// writing it, which the system gives without touching a page
		// until the program does.
		lt := sig.Result.(*types.Named)
		et := g.cType(lt.Args[0])
		var sb strings.Builder
		// A zero-sized element (a [0]T, #2492) divides by 1: any count of
		// it fits, and sizeof is 0 there, a division by zero at compile
		// time.
		fmt.Fprintf(&sb, "%s l = { NULL, 0, 0 };\n\tif (p_n == 0) return l;\n\tif (sizeof(%s) != 0 && (size_t)p_n > SIZE_MAX / (sizeof(%s) ? sizeof(%s) : 1)) dx_panic_cstr(\"a list of more elements than memory can hold\");\n", g.cType(lt), et, et, et)
		if fn.Name() == "with_capacity" {
			fmt.Fprintf(&sb, "\tl.items = dx_list_alloc(p_n, sizeof(%s), false);\n\tl.cap = p_n;\n\treturn l;", et)
		} else {
			zero := "false"
			if isTrivial(lt.Args[0]) {
				zero = "dx_all_zero(&p_value, sizeof p_value)"
			}
			fmt.Fprintf(&sb, "\tbool zero = %s;\n\tl.items = dx_list_alloc(p_n, sizeof(%s), zero);\n\tl.cap = p_n;\n\tif (!zero) for (dx_size i = 0; i < p_n; i++) l.items[i] = %s(&p_value);\n\tl.len = p_n;\n\treturn l;", zero, et, g.copyFn(lt.Args[0]))
		}
		body = sb.String()
	case "cpu..aes", "cpu..clmul", "cpu..sha1", "cpu..sha2", "cpu..sha512", "cpu..sha3", "cpu..vaes", "cpu..vclmul", "cpu..avx512", "cpu..avx2", "cpu..bmi2", "cpu..adx":
		// The runtime's word of features (docs/hwcrypto.md).
		// A unit without kernels answers none (cpu.go).
		body = fmt.Sprintf("return DX_CPU_KERNELS && (dx_cpu_word() & DX_CPU_%s) != 0;", strings.ToUpper(fn.Name()))
	case "random..entropy":
		body = "return dx_rt_entropy();"
	case "rand..bytes":
		body = "return dx_rt_random_bytes(p_n);"
	case "ct..poison", "ct..unpoison":
		// Memcheck's marks (docs/assurance.md), compiled in only for
		// TestCtValgrind's build, or MemorySanitizer's for TestCtMsan's:
		// elsewhere each is nothing.
		body = "\n#if defined(DX_CT_VALGRIND) || defined(DX_CT_MSAN)\n\tif (p_s.len > 0) dx_rt_ct_" + fn.Name() + "(dx_str_data(p_s), p_s.len);\n#endif\n"
	case "ct..undefined", "ct..defined":
		mark := "poison"
		if fn.Name() == "defined" {
			mark = "unpoison"
		}
		body = fmt.Sprintf("%s v = p_x;\n#if defined(DX_CT_VALGRIND) || defined(DX_CT_MSAN)\n\tdx_rt_ct_%s(&v, sizeof v);\n#endif\n\treturn v;", g.cType(sig.Result), mark)
	case "subtle..wipe":
		// T is trivial: it holds no pointer, and all zeros is a value.
		body = "dx_rt_wipe(p_x, sizeof *p_x);"
	case "subtle..wipe_list":
		// The elements and not the capacity: touching the unused tail
		// of a large buffer would make the kernel back it with memory.
		// A buffer another list shares, or a literal's, is left as it
		// is, and the answer says so.
		body = fmt.Sprintf("if (p_xs->items == NULL) return true;\n\tdx_hdr *h = dx_list_hdr(p_xs->items);\n\tif ((h->flags & DX_IMMORTAL) || __atomic_load_n(&h->count, __ATOMIC_ACQUIRE) != 1) return false;\n\tdx_rt_wipe(p_xs->items, p_xs->len * sizeof(%s));\n\treturn true;", g.cType(sig.Params[0].Type.(*types.Named).Args[0]))
	case "subtle..wipe_bytes":
		// What the view covers, in the caller's storage.
		body = "dx_rt_wipe(p_buf->ptr, p_buf->len);"
	case "subtle..wipe_string":
		body = "return dx_str_wipe(p_buf);"
	case "random..seed":
		body = fmt.Sprintf("dx_u64 st = p_s; %s r; r.m_s0 = dx_rt_splitmix(&st); r.m_s1 = dx_rt_splitmix(&st); r.m_s2 = dx_rt_splitmix(&st); r.m_s3 = dx_rt_splitmix(&st); return r;", g.cType(sig.Result))
	case "random.Rng.next":
		// xoshiro256**.
		body = `dx_u64 result = self->m_s1 * 5; result = ((result << 7) | (result >> 57)) * 9;
	dx_u64 t = self->m_s1 << 17;
	self->m_s2 ^= self->m_s0; self->m_s3 ^= self->m_s1; self->m_s1 ^= self->m_s2; self->m_s0 ^= self->m_s3;
	self->m_s2 ^= t;
	self->m_s3 = (self->m_s3 << 45) | (self->m_s3 >> 19);
	return result;`
	case "os..stat", "os..lstat", "os.File.stat":
		// FileInfo is filled by field name, so its layout is the
		// generated struct's under both backends.
		rt := sig.Result.(*types.Named)
		call := "dx_rt_stat_full(p_path, -1, true, &st)"
		switch fn.Name() + recv {
		case "lstat":
			call = "dx_rt_stat_full(p_path, -1, false, &st)"
		case "statFile":
			call = "dx_rt_stat_full((dx_string){0}, self.fd, true, &st)"
		}
		// stat and lstat name their path; a File's stat has none.
		statErr := g.errReturn(rt)
		if recv == "" {
			statErr = g.errReturnAt(rt, fn.Name(), "p_path")
		}
		body = fmt.Sprintf("dx_stat_info st; int e = %s;\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ .m_size = st.size, .m_is_dir = st.is_dir, .m_is_file = st.is_file, .m_is_link = st.is_link, .m_modified = st.modified, .m_mode = st.mode, .m_uid = st.uid, .m_gid = st.gid, .m_nlink = st.nlink, .m_inode = st.inode, .m_device = st.device, .m_accessed = st.accessed, .m_changed = st.changed, .m_block_size = st.block_size, .m_allocated = st.allocated } } };",
			call, statErr, g.cType(rt), g.cType(rt.Args[0]))
	case "os..open_with":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = dx_rt_open_with(p_path, p_o.m_read, p_o.m_write, p_o.m_append, p_o.m_create, p_o.m_create_new, p_o.m_truncate, p_o.m_mode, &fd);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };", g.errReturnAt(rt, "open", "p_path"), g.cType(rt), g.cType(rt.Args[0]))
	case "os.File.seek":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_u64 pos; int e = dx_rt_seek(self.fd, p_off, (int)p_whence.tag, &pos);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = pos } };", g.errReturn(rt), g.cType(rt))
	case "os.File.read_at":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s; int e = dx_rt_pread(self.fd, p_max, p_offset, &s);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };", g.errReturn(rt), g.cType(rt))
	case "os.File.write_at":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_pwrite(self.fd, p_data, p_offset);\n\t%s\n\treturn (%s){ .tag = 0 };", g.errReturn(rt), g.cType(rt))
	case "os.File.truncate":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_ftruncate(self.fd, p_len);\n\t%s\n\treturn (%s){ .tag = 0 };", g.errReturn(rt), g.cType(rt))
	case "os.File.sync", "os.File.datasync":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_fsync(self.fd, %v);\n\t%s\n\treturn (%s){ .tag = 0 };", fn.Name() == "datasync", g.errReturn(rt), g.cType(rt))
	case "os.File.flock":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("bool got; int e = dx_rt_flock(self.fd, (int)p_op, &got);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = got } };", g.errReturn(rt), g.cType(rt))
	case "os..chown", "os..lchown":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_chown(p_path, p_uid, p_gid, %v);\n\t%s\n\treturn (%s){ .tag = 0 };", fn.Name() == "chown", g.errReturnAt(rt, fn.Name(), "p_path"), g.cType(rt))
	case "os..mkfifo", "os..mkdir_new":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_%s(p_path, p_mode);\n\t%s\n\treturn (%s){ .tag = 0 };", fn.Name(), g.errReturnAt(rt, fn.Name(), "p_path"), g.cType(rt))
	case "os..sync_dir":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_sync_dir(p_path);\n\t%s\n\treturn (%s){ .tag = 0 };", g.errReturnAt(rt, "sync_dir", "p_path"), g.cType(rt))
	case "os..read_dir_raw":
		// Two lists side by side, names and kinds: the entries are
		// put together in the language, whose layouts it knows.
		rt := sig.Result.(*types.Named)
		tup := rt.Args[0].(*types.Tuple)
		body = fmt.Sprintf("%s names = { NULL, 0, 0 }; %s kinds = { NULL, 0, 0 };\n\tint e = dx_rt_read_dir(p_path, (dx_list_raw *)&names, (dx_list_raw *)&kinds);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ ._0 = names, ._1 = kinds } } };",
			g.cType(tup.Elems[0]), g.cType(tup.Elems[1]), g.errReturnAt(rt, "read_dir", "p_path"), g.cType(rt), g.cType(tup))
	case "os..pause_ns":
		body = "dx_sleep_ns(p_ns);"
	case "arena..raw_new":
		body = "return (dx_u64)(uintptr_t)dx_arena_new();"
	case "arena..raw_with_capacity":
		body = "return (dx_u64)(uintptr_t)dx_arena_with_capacity((size_t)p_n);"
	case "arena..raw_release":
		body = "dx_arena_release((dx_arena *)(uintptr_t)p_raw);"
	case "arena..raw_reset":
		body = "dx_arena_reset((dx_arena *)(uintptr_t)p_raw);"
	case "arena..raw_used":
		body = "return (dx_size)dx_arena_used((dx_arena *)(uintptr_t)p_raw);"
	case "arena.Arena.make":
		// Never called: each a.make(...) is built where it is written.
		body = "__builtin_trap();"
	case "os..entropy":
		body = "return dx_rt_entropy();"
	case "os..set_modified":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_set_modified(p_path, p_unix_nanos);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "set_modified", "p_path"), g.cType(rt))
	case "os..symlink":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_symlink(p_target, p_path);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "symlink", "p_path"), g.cType(rt))
	case "os..hard_link":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_link(p_src, p_dst);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioErrorTwo(rt.Args[1], "e", "hard_link", "p_src", "p_dst"), g.cType(rt))
	case "os..truncate":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_truncate(p_path, p_size);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "truncate", "p_path"), g.cType(rt))
	case "os..read_link":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s; int e = dx_rt_read_link(p_path, &s);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "read_link", "p_path"), g.cType(rt))
	case "os..list_dir":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("%s l = { NULL, 0, 0 }; int e = dx_rt_list_dir(p_path, (dx_list_raw *)&l);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = l } };",
			g.cType(rt.Args[0]), g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "list_dir", "p_path"), g.cType(rt))
	case "os..mkdir", "os..rmdir", "os..chdir":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_%s(p_path);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", fn.Name(), g.cType(rt), g.ioErrorAt(rt.Args[1], "e", fn.Name(), "p_path"), g.cType(rt))
	case "os..chmod":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_chmod(p_path, p_mode);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "chmod", "p_path"), g.cType(rt))
	case "os..rename":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_rename(p_src, p_dst);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioErrorTwo(rt.Args[1], "e", "rename", "p_src", "p_dst"), g.cType(rt))
	case "js..release":
		body = "dx_js_release(p_slot);"
	case "js..dup":
		body = "return dx_js_dup(p_slot);"
	case "js..live_values":
		body = "return dx_js_live();"
	case "js..take":
		body = g.jsTake(sig.Result.(*types.Named))
	case "js..forget":
		body = "dx_js_forget(p_id);"
	case "js..promise_new":
		body = "return dx_js_promise_new();"
	case "js..resolve":
		body = g.jsResolve(sig.Params[1].Type)
	case "js..reject":
		body = g.jsHostCall("reject", &types.Signature{Params: sig.Params}) + "(p_id, p_msg);"
	case "js..run":
		// The closure moves into the task, which drops it when it ends.
		if !g.jsRun {
			g.jsRun = true
			g.protos.WriteString("static void dxj_run(void *p) {\n\tstruct { void *env; void (*fn)(void *); const dx_fn_desc *desc; } c;\n\t__builtin_memcpy(&c, p, sizeof c);\n\tfree(p);\n\tc.fn(c.env);\n\tif (c.desc != NULL) c.desc->drop(c.env);\n}\n")
		}
		body = fmt.Sprintf("%s *c = malloc(sizeof *c);\n\tif (c == NULL) dx_panic_cstr(\"out of memory\");\n\t*c = p_f;\n\tdx_spawn(dxj_run, c);", g.cType(sig.Params[0].Type))
	case "js..func_new":
		body = g.jsFuncNew(sig.Params[0].Type)
	case "js..func_value":
		// A live js.Func is a way in (dx_js_ways_in): js.func calls
		// this once per Func, and func_free ends it.
		body = "dx_js_ways_in++;\n\treturn dx_js_func_new((void *)(uintptr_t)p_closure);"
	case "js..func_free":
		body = "struct { void *env; void *fn; const dx_fn_desc *desc; } *c = (void *)(uintptr_t)p_closure;\n\tdx_js_func_drop(c);\n\tdx_js_ways_in--;\n\tif (c->desc != NULL) c->desc->drop(c->env);\n\tfree(c);"
	case "os..cwd":
		body = "return dx_rt_cwd();"
	case "strings..last_index":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf(`if (p_sub.len > p_s.len) return (%s){ .tag = DX_OPT_NONE };
	for (dx_size i = p_s.len - p_sub.len + 1; i > 0; i--) {
		if (memcmp(dx_str_data(p_s) + i - 1, dx_str_data(p_sub), p_sub.len) == 0) return (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = i - 1 } };
	}
	return (%s){ .tag = DX_OPT_NONE };`, rt, rt, rt)
	case "net..listen", "net..dial", "net..dial_until":
		// A failure names the operation and the address it was given
		// (#1480, part 4), as a file system call names its path.
		rt := sig.Result.(*types.Named)
		call, op, keep := "dx_rt_listen(p_addr, &fd)", "listen", "NULL"
		switch fn.Name() {
		case "dial":
			call, op = "dx_rt_dial(p_addr, &fd, NULL)", "dial"
		case "dial_until":
			// The connection keeps watching the channel it dialed under.
			call, op, keep = "dx_rt_dial(p_addr, &fd, p_stop)", "dial", "dx_chan_copy(p_stop)"
		}
		body = fmt.Sprintf("int fd; int e = %s;\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd, %s } } };",
			call, g.cType(rt), g.ioErrorAt(rt.Args[1], "e", op, "p_addr"), g.cType(rt), g.cType(rt.Args[0]), keep)
	case "net..lookup":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s; int e = dx_rt_lookup(p_addr, &s, NULL);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "lookup", "p_addr"), g.cType(rt))
	case "net.Listener.accept":
		// An accepted connection watches the listener's stop channel.
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = dx_rt_accept(self.fd, &fd, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd, self.stop ? dx_chan_copy(self.stop) : NULL } } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "net.Conn.set_stop", "net.Listener.set_stop", "net.Udp.set_stop", "os.File.set_stop":
		body = "if (self->stop) dx_chan_drop(self->stop);\n\tself->stop = dx_chan_copy(p_stop);"
	case "net.Listener.addr", "net.Udp.addr":
		body = "return dx_rt_local_addr(self.fd);"
	case "net..bind_udp":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = dx_rt_bind_udp(p_addr, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };",
			g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "bind", "p_addr"), g.cType(rt), g.cType(rt.Args[0]))
	case "net.Udp.send_to":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_send_to(self.fd, p_data, p_addr);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "send", "p_addr"), g.cType(rt))
	case "net.Udp.recv_from":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s, from; int e = dx_rt_recv_from(self.fd, p_max, &s, &from, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ ._0 = s, ._1 = from } } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "net.Udp.close":
		body = "if (self.fd >= 0) dx_rt_close(self.fd);\n\tif (self.stop) dx_chan_drop(self.stop);"
	case "sync..mutex", "task..cell":
		// What a lock holds is reached by every task that has the lock,
		// so every counted object in it counts atomically (SPEC §6.2):
		// what it is made with, what lock and get leave in it, what get
		// hands out of it and what swap puts in.
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("%s_cell *c = dx_xmalloc(sizeof *c); dx_hdr_init(&c->hdr); dx_mutex_init(&c->mu); c->val = p_v;%s%s return (%s){ c };", rt, g.wipeMovedParam(mutexElem(sig.Result), "p_v"), g.shareCall(mutexElem(sig.Result), "&c->val"), rt)
	case "sync..frozen":
		// The value moves into the box, the box is shared, and then
		// everything counted in the value is (#608 step 12, part 6): any
		// task may hold a copy and read it, so every count moves
		// atomically from here on.
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("%s_cell *c = dx_xmalloc(sizeof *c); dx_hdr_init(&c->hdr); c->val = p_v;%s dx_share(&c->hdr);%s return (%s){ c };", rt, g.wipeMovedParam(mutexElem(sig.Result), "p_v"), g.shareCall(mutexElem(sig.Result), "&c->val"), rt)
	case "sync.Frozen.get":
		// A borrow of the value where it lies, as long as f is. A call
		// site reads it in place (genCall, llvm's frozenGet); this body
		// is only for what is not a call site.
		body = "return self.p->val;"
	case "sync.Mutex.lock":
		body = fmt.Sprintf("%s p_f.fn(p_f.env, v_);\n\t*hp_ = was_;%s dx_mutex_unlock(m_);", mutexHeld, g.shareCall(mutexElem(sig.Recv.Type), "v_"))
	case "sync.Mutex.get":
		body = fmt.Sprintf("%s %s r = p_f.fn(p_f.env, v_);\n\t*hp_ = was_;%s%s dx_mutex_unlock(m_); return r;", mutexHeld, g.cType(sig.Result), g.shareCall(mutexElem(sig.Recv.Type), "v_"), g.shareCall(sig.Result, "&r"))
	case "sync.Mutex.swap":
		body = fmt.Sprintf("%s%s %s old = self.p->val; self.p->val = p_v;%s dx_mutex_unlock(m_); return old;", mutexTake, g.shareCall(sig.Result, "&p_v"), g.cType(sig.Result), g.wipeMovedParam(sig.Result, "p_v"))
	case "sync..atomic":
		body = fmt.Sprintf("dx_atomic *a = dx_xmalloc(sizeof *a); dx_hdr_init(&a->hdr); __atomic_store_n(&a->v, p_v, __ATOMIC_SEQ_CST); return (%s){ a };", g.cType(sig.Result))
	case "atomic..fence":
		// Every call is open-coded with its order (memops.go); this
		// instance is only emitted, never called, and a SeqCst fence is
		// at least what any order asks.
		body = "(void)p_order; __atomic_thread_fence(__ATOMIC_SEQ_CST);"
	case "sync.AtomicInt.cell":
		// The rest of AtomicInt is std/sync over std/atomic.
		body = "return &self.p->v;"
	case "task..launch":
		// The closure moves into the task, which drops it when it ends.
		body = "dx_spawn_scoped((dx_task_closure){ p_f.env, p_f.fn, p_f.desc ? p_f.desc->drop : NULL }, p_running.p, p_node.p);"
	case "task..node":
		body = fmt.Sprintf("return (%s){ dx_scope_new(sizeof(%s)) };", g.cType(sig.Result), g.cType(types.Unit))
	case "context..root":
		body = fmt.Sprintf("return (%s){ dx_scope_child(NULL, sizeof(%s)) };", g.cType(sig.Result), g.cType(types.Unit))
	case "context..child":
		body = fmt.Sprintf("return (%s){ dx_scope_child(p_parent.p, sizeof(%s)) };", g.cType(sig.Result), g.cType(types.Unit))
	case "task..current":
		body = fmt.Sprintf("dx_scope *s = dx_task_scope();\n\treturn (%s){ s != NULL ? dx_scope_copy(s) : NULL };", g.cType(sig.Result))
	case "task.Node.cancel", "context.Node.cancel":
		body = "return self.p != NULL && dx_scope_cancel(self.p, (int)p_reason);"
	case "task.Node.reason", "context.Node.reason":
		body = "return self.p != NULL ? dx_scope_reason(self.p) : 0;"
	case "task.Node.deadline", "context.Node.deadline":
		body = "return self.p != NULL ? (dx_int)dx_scope_deadline(self.p) : 0;"
	case "task.Node.shorten", "context.Node.shorten":
		body = "if (self.p != NULL) dx_scope_shorten(self.p, (int64_t)p_at_ns);"
	case "task.Node.expire_at", "context.Node.expire_at":
		body = "if (self.p != NULL) dx_scope_expire_at(self.p, (int64_t)p_at_ns);"
	case "task.Node.holds_current":
		body = "return self.p != NULL && dx_scope_holds_current(self.p);"
	case "task.Node.end", "context.Node.end":
		body = "if (self.p != NULL) dx_scope_end(self.p);"
	case "task.Node.stop", "context.Node.stop":
		// Outside a scope, a channel nobody closes.
		body = fmt.Sprintf("return self.p != NULL ? dx_chan_copy(dx_scope_stop(self.p)) : dx_chan_new(sizeof(%s), 0, NULL);", g.cType(types.Unit))
	case "task..lift":
		// The conversion ? makes (§7.2), into the scope's error type,
		// which Scope[E].new() checked can take it.
		et := sig.Result
		from := sig.Params[0].Type
		switch u := types.Underlying(et).(type) {
		case *types.Interface:
			iface := et.(*types.Named)
			// A forwarding box when from is an interface (#1345): a node
			// with its descriptor when its value can cycle (#2042).
			box, desc := g.boxName(from), g.descInit("b", from)
			body = fmt.Sprintf("%s *b = (%s *)dx_box_raw(sizeof *b);%s b->val = p_e;\n\treturn (%s){ &b->hdr, &%s };", box, box, desc, g.cType(iface), g.vtable(iface, from))
		case *types.Enum:
			if types.Identical(et, from) {
				body = "return p_e;"
				break
			}
			for _, v := range u.Variants {
				if len(v.Fields) == 1 && types.Identical(v.Fields[0].Type, from) {
					body = fmt.Sprintf("return (%s){ .tag = %d, .u.%s = { .%s = p_e } };", g.cType(et), v.Index, variantC(v.Name), fieldName(v.Fields[0], 0))
					break
				}
			}
		}
		if body == "" {
			body = fmt.Sprintf("dx_panic_cstr(\"a task.Error does not lift into %s\");", et)
		}
	case "task..cancelled":
		body = "return dx_scope_reason(dx_task_scope()) != 0;"
	case "task..in_scope":
		body = "return dx_task_scope() != NULL;"
	case "task..done":
		body = fmt.Sprintf("dx_chan *c = dx_task_stop();\n\treturn c != NULL ? dx_chan_copy(c) : dx_chan_new(sizeof(%s), 0, NULL);", g.cType(types.Unit))
	case "sync..wait_group":
		body = fmt.Sprintf("return (%s){ dx_wg_new() };", g.cType(sig.Result))
	case "sync.WaitGroup.add":
		body = "dx_wg_add(self.p, p_n);"
	case "sync.WaitGroup.done":
		body = "dx_wg_add(self.p, -1);"
	case "sync.WaitGroup.wait":
		body = "dx_wg_wait(self.p);"
	case "hash..fnv64":
		body = "return dx_rt_fnv64(p_s);"
	case "hash..of":
		body = fmt.Sprintf("return (dx_u64)%s(&p_x);", g.hashFn(sig.Params[0].Type))
	case "net.Conn.read":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("dx_string s; int e = dx_rt_read(self.fd, p_max, &s, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "net.Conn.write":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_write(self.fd, p_data, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "net.Conn.close":
		body = "if (self.fd >= 0) dx_rt_close(self.fd);\n\tif (self.stop) dx_chan_drop(self.stop);"
	case "net.Conn.close_write":
		body = "dx_rt_close_write(self.fd);"
	case "runtime..collect_cycles":
		body = "dx_collect_cycles();"
	case "runtime..stack_remaining":
		body = "return dx_stack_remaining();"
	case "runtime..with_stack":
		// The closure crosses the stack switch by address; the trampoline
		// is what runs on the new stack.
		fnT := g.cType(sig.Params[1].Type)
		tramp := g.uniqueName("dxs_with_stack")
		fmt.Fprintf(&g.funcs, "static void %s(void *p) { %s *f = p; f->fn(f->env); }\n", tramp, fnT)
		body = fmt.Sprintf("dx_with_stack(p_bytes, %s, &p_f);", tramp)
	case "runtime..with_stack_get":
		// As with_stack, with the result in a record of this frame.
		fnT := g.cType(sig.Params[1].Type)
		rt := g.cType(sig.Result)
		tramp := g.uniqueName("dxs_with_stack")
		fmt.Fprintf(&g.funcs, "struct %s_args { %s *f; %s r; };\nstatic void %s(void *p) { struct %s_args *a = p; a->r = a->f->fn(a->f->env); }\n", tramp, fnT, rt, tramp, tramp)
		body = fmt.Sprintf("struct %s_args a = { .f = &p_f };\n\tdx_with_stack(p_bytes, %s, &a);\n\treturn a.r;", tramp, tramp)
	case "runtime..main_thread":
		// As with_stack: the closure crosses the move by address.
		fnT := g.cType(sig.Params[0].Type)
		tramp := g.uniqueName("dxs_main_thread")
		fmt.Fprintf(&g.funcs, "static void %s(void *p) { %s *f = p; f->fn(f->env); }\n", tramp, fnT)
		body = fmt.Sprintf("dx_main_thread(%s, &p_f);", tramp)
	case "runtime..main_thread_get":
		fnT := g.cType(sig.Params[0].Type)
		rt := g.cType(sig.Result)
		tramp := g.uniqueName("dxs_main_thread")
		fmt.Fprintf(&g.funcs, "struct %s_args { %s *f; %s r; };\nstatic void %s(void *p) { struct %s_args *a = p; a->r = a->f->fn(a->f->env); }\n", tramp, fnT, rt, tramp, tramp)
		body = fmt.Sprintf("struct %s_args a = { .f = &p_f };\n\tdx_main_thread(%s, &a);\n\treturn a.r;", tramp, tramp)
	case "runtime..is_main_thread":
		body = "return dx_is_main_thread();"
	case "runtime..live_boxes":
		body = "return dx_box_live();"
	case "runtime..start_cpu_profile", "runtime..write_heap_profile":
		rt := sig.Result.(*types.Named)
		cfn := map[string]string{"start_cpu_profile": "dx_prof_cpu_start", "write_heap_profile": "dx_prof_heap_write"}[fn.Name()]
		body = fmt.Sprintf("int e = %s(dx_str_data(p_path), p_path.len);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", cfn, g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "runtime..stop_cpu_profile":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_prof_cpu_stop();\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "runtime..dump_tasks":
		body = "dx_dump_tasks();"
	case "sim..set_latency":
		body = "dx_rt_sim_latency(p_min, p_max);"
	case "sim..set_net_faults":
		body = "dx_rt_sim_net_faults(p_reset, p_partial_read, p_loss);"
	case "sim..set_partition":
		body = "dx_rt_sim_partition(p_a, p_b);"
	case "sim..heal_all":
		body = "dx_rt_sim_heal();"
	case "sim..set_disk":
		body = "dx_rt_sim_disk(p_error, p_short_write, p_fsync);"
	case "sim..buggify":
		body = "return dx_rt_sim_buggify();"
	case "sim..host_enter":
		body = "return dx_rt_sim_host_enter(p_name);"
	case "sim..host_leave":
		body = "dx_rt_sim_host_leave(p_old);"
	case "ffi..as_ptr":
		body = fmt.Sprintf("return (%s)p_p;", g.cType(sig.Result))
	case "ffi..as_void":
		body = "return (void *)p_p;"
	case "ffi..ptr_at":
		body = fmt.Sprintf("return (%s)(uintptr_t)p_addr;", g.cType(sig.Result))
	case "ffi..address":
		body = "return (dx_size)(uintptr_t)p_p;"
	case "ffi..type_key":
		// The same number in every unit of a program and every build:
		// FNV-1a of the type's full name.
		h := fnv.New64a()
		h.Write([]byte(g.typeKey(inst.binds[fn.Sig.TypeParams[0]])))
		body = fmt.Sprintf("return UINT64_C(%d);", h.Sum64())
	case "ffi..into_raw":
		// The handle's count moves into the record, with the task whose
		// count it is: a ref mut's count is not atomic (SPEC §6.3).
		body = "dx_raw_ref *r = malloc(sizeof *r);\n\tif (r == NULL) dx_panic_cstr(\"out of memory\");\n\tr->box = (void *)p_h;\n\tr->task = dx_current_roots();\n\treturn (dx_size)(uintptr_t)r;"
	case "ids..next":
		// The runtime's counter, one for the process (deox_core.c).
		body = "return dx_next_id();"
	case "ffi..handle_put":
		// ffi.Handle's table is the runtime's (deox_core.c, #2074).
		body = "dx_ffi_handle_put(p_id, p_key, p_raw);"
	case "ffi..handle_get", "ffi..handle_take":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("uint64_t k; dx_size raw;\n\tif (!dx_ffi_%s(p_id, &k, &raw)) return (%s){ .tag = DX_OPT_NONE };\n\treturn (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = (%s){ ._0 = k, ._1 = raw } } };",
			fn.Name(), rt, rt, g.cType(sig.Result.(*types.Named).Args[0]))
	case "ffi..from_raw":
		body = fmt.Sprintf("dx_raw_ref *r = (dx_raw_ref *)(uintptr_t)p_addr;\n\tif (r->task != dx_current_roots()) dx_panic_cstr(\"ffi.from_raw: the value belongs to the task that made it, and a shared handle never crosses to another (SPEC 6.3): call back into it from that task, as a toolkit does on the main thread\");\n\t%s h = (%s)r->box;\n\tfree(r);\n\treturn h;", g.cType(sig.Result), g.cType(sig.Result))
	case "gpu..size_of":
		body = "(void)p_p; return (dx_size)sizeof(*p_p);"
	case "gpu..fast_div":
		body = "return p_a / p_b;"
	case "gpu..fast_sqrt":
		if b, ok := sig.Result.(*types.Basic); ok && b.Kind == types.F32 {
			body = "return __builtin_sqrtf(p_x);"
		} else {
			body = "return __builtin_sqrt(p_x);"
		}
	case "gpu..fast_exp":
		body = "return __builtin_expf(p_x);"
	case "gpu..fast_log":
		body = "return __builtin_logf(p_x);"
	case "gpu..local_index", "gpu..group_index":
		// Written where they are called, from the kernel's index
		// (kernel.go); the functions themselves are never called.
		body = "abort();"
	case "gpu..barrier":
		body = "dx_gpu_barrier();"
	case "gpu.Device.run":
		// Each call is a dispatch emitted where it is written
		// (kernel.go); the function itself is never called.
		body = "abort();"
	case "gpu..atomic_add", "gpu..atomic_sub", "gpu..atomic_min", "gpu..atomic_max", "gpu..atomic_and",
		"gpu..atomic_or", "gpu..atomic_xor", "gpu..atomic_exchange", "gpu..atomic_load", "gpu..atomic_store":
		body = g.gpuAtomic(fn.Name(), sig)
	case "ffi..to_cstring":
		body = fmt.Sprintf("%s c; c.p = dx_xmalloc(p_s.len + 1); memcpy(c.p, dx_str_data(p_s), p_s.len); c.p[p_s.len] = 0; return c;", g.cType(sig.Result))
	case "ffi..from_cstring":
		body = "return dx_str_from((const char *)p_p, strlen((const char *)p_p));"
	case "ffi..string_from":
		body = "return dx_str_from((const char *)p_p, p_n);"
	case "ffi..string_data":
		body = "return (void *)dx_str_data(p_s);"
	case "ffi.cstring.ptr":
		body = fmt.Sprintf("return (%s)self.p;", g.cType(sig.Result))
	case "strings..index":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("dx_offset i = dx_str_index(p_s, p_sub);\n\tif (i < 0) return (%s){ .tag = DX_OPT_NONE };\n\treturn (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = (dx_size)i } };", rt, rt)
	case "strings..contains":
		body = "return dx_str_index(p_s, p_sub) >= 0;"
	case "strings..starts_with":
		body = "return p_prefix.len <= p_s.len && memcmp(dx_str_data(p_s), dx_str_data(p_prefix), p_prefix.len) == 0;"
	case "strings..ends_with":
		body = "return p_suffix.len <= p_s.len && memcmp(dx_str_data(p_s) + p_s.len - p_suffix.len, dx_str_data(p_suffix), p_suffix.len) == 0;"
	case "strings..split":
		// An empty separator occurs before every byte, so the pieces are
		// the bytes of s; there is no piece for the end of the string.
		rt := g.cType(sig.Result)
		body = fmt.Sprintf(`%s out = { NULL, 0, 0 };
	dx_size start = 0;
	if (p_sep.len == 0) {
		for (; start < p_s.len; start++) {
			if (out.len == out.cap) dx_list_grow((dx_list_raw *)&out, sizeof(dx_string));
			out.items[out.len++] = dx_str_copy(dx_str_slice(p_s, start, start + 1));
		}
		return out;
	}
	for (;;) {
		dx_offset rel = dx_str_index(dx_str_slice(p_s, start, p_s.len), p_sep);
		dx_size end = rel < 0 ? p_s.len : start + (dx_size)rel;
		if (out.len == out.cap) dx_list_grow((dx_list_raw *)&out, sizeof(dx_string));
		out.items[out.len++] = dx_str_copy(dx_str_slice(p_s, start, end));
		if (rel < 0) break;
		start = end + p_sep.len;
	}
	return out;`, rt)
	case "strings..join":
		// The result's length is known before a byte is copied: the
		// builder is made that long at once, where growing it by
		// doubling copied the text again at each step, and a
		// separator of one byte is stored, not copied through a call.
		body = `dx_sb sb = dx_sb_new();
	dx_size total = p_parts.len > 1 ? (p_parts.len - 1) * p_sep.len : 0;
	for (dx_size i = 0; i < p_parts.len; i++) total += p_parts.items[i].len;
	dx_sb_reserve_exact(&sb, total);
	if (p_sep.len == 1) {
		char c = dx_str_data(p_sep)[0];
		for (dx_size i = 0; i < p_parts.len; i++) {
			if (i > 0) dx_sb_push_byte(&sb, c);
			dx_sb_push_str(&sb, p_parts.items[i]);
		}
	} else {
		for (dx_size i = 0; i < p_parts.len; i++) {
			if (i > 0) dx_sb_push_str(&sb, p_sep);
			dx_sb_push_str(&sb, p_parts.items[i]);
		}
	}
	return dx_sb_into_string(&sb);`
	case "strings..trim_space":
		body = `dx_size lo = 0, hi = p_s.len;
	const char *d = dx_str_data(p_s);
	while (lo < hi && dx_is_space(d[lo])) lo++;
	while (hi > lo && dx_is_space(d[hi - 1])) hi--;
	return dx_str_copy(dx_str_slice(p_s, lo, hi));`
	case "strings..replace":
		body = `dx_sb sb = dx_sb_new();
	dx_size start = 0;
	if (p_old.len == 0) {
		// The empty string occurs before every byte and at the end.
		for (; start < p_s.len; start++) {
			dx_sb_push_str(&sb, p_new);
			dx_sb_push_bytes(&sb, dx_str_data(p_s) + start, 1);
		}
		dx_sb_push_str(&sb, p_new);
		return dx_sb_into_string(&sb);
	}
	for (;;) {
		dx_offset rel = dx_str_index(dx_str_slice(p_s, start, p_s.len), p_old);
		if (rel < 0) { dx_sb_push_str(&sb, dx_str_slice(p_s, start, p_s.len)); break; }
		dx_sb_push_str(&sb, dx_str_slice(p_s, start, start + (dx_size)rel));
		dx_sb_push_str(&sb, p_new);
		start += (dx_size)rel + p_old.len;
	}
	return dx_sb_into_string(&sb);`
	case "strings..to_bytes":
		body = "return dx_str_copy(p_s);"
	case "strings..from_bytes":
		body = "return dx_str_copy(p_b);"
	case "strings..ascii_upper", "strings..ascii_lower":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("%s r;\n\tr.tag = dx_str_case_ascii(p_s, %v, &r.u.v_Some._0) ? DX_OPT_SOME : DX_OPT_NONE;\n\treturn r;", rt, fn.Name() == "ascii_upper")
	case "strings..repeat":
		body = `dx_sb sb = dx_sb_new();
	for (dx_size i = 0; i < p_n; i++) dx_sb_push_str(&sb, p_s);
	return dx_sb_into_string(&sb);`
	case "strings..parse_int_base":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("dx_int v;\n\tif (dx_rt_parse_int_base(p_s, p_base, &v)) return (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = v } };\n\treturn (%s){ .tag = DX_OPT_NONE };", rt, rt)
	case "strings..parse_float":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("dx_f64 v;\n\tif (dx_rt_parse_float(p_s, &v)) return (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = v } };\n\treturn (%s){ .tag = DX_OPT_NONE };", rt, rt)
	case "strings..parse_f16", "strings..parse_bf16", "strings..parse_f32":
		// Read exactly and rounded to odd at 53 bits, from which the
		// narrow format rounds once (deox_parse.c).
		rt := g.cType(sig.Result)
		round := map[string]string{"parse_f16": "dx_f16_from_f64(v)", "parse_bf16": "dx_bf16_from_f64(v)", "parse_f32": "(dx_f32)v"}[fn.Name()]
		body = fmt.Sprintf("dx_f64 v;\n\tif (dx_rt_parse_odd(p_s, &v)) return (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = %s } };\n\treturn (%s){ .tag = DX_OPT_NONE };", rt, round, rt)
	case "strings..parse_int":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("dx_int v;\n\tif (dx_rt_parse_int(p_s, &v)) return (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = v } };\n\treturn (%s){ .tag = DX_OPT_NONE };", rt, rt)
	case "os..create":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = dx_rt_create(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "create", "p_path"), g.cType(rt), g.cType(rt.Args[0]))
	case "os.File.write":
		rt := sig.Result.(*types.Named)
		// As a connection's write: a pipe or socket that is full parks
		// the task and watches the stop channel.
		body = fmt.Sprintf("int e = dx_rt_write(self.fd, p_data, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..read_file":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = dx_rt_open(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\tdx_string s; e = dx_rt_read_all(fd, &s, NULL); dx_rt_close(fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "read", "p_path"), g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "read", "p_path"), g.cType(rt))
	case "os..write_file":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = dx_rt_create(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\te = dx_rt_write_all(fd, p_data); dx_rt_close(fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };",
			g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "write", "p_path"), g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "write", "p_path"), g.cType(rt))
	case "os..remove":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = dx_rt_remove(p_path);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", "remove", "p_path"), g.cType(rt))
	case "os..env":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("dx_string v;\n\tif (dx_rt_getenv(p_name, &v)) return (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = v } };\n\treturn (%s){ .tag = DX_OPT_NONE };", rt, rt)
	case "os..exit":
		body = "dx_exit((int)p_code);"
	case "math..sqrt", "math..floor", "math..ceil", "math..round", "math..sin", "math..cos", "math..tan", "math..exp", "math..log", "math..log2",
		"math..trunc", "math..cbrt", "math..asin", "math..acos", "math..atan", "math..sinh", "math..cosh", "math..tanh", "math..log10", "math..exp2",
		"math..log1p", "math..expm1", "math..asinh", "math..acosh", "math..atanh":
		body = fmt.Sprintf("return %s(p_x);", fn.Name())
	case "io..temporary":
		body = "return dx_rt_errno_temporary((int)p_code);"
	case "net..errno_addr_in_use":
		body = "return dx_rt_errno_addr_in_use((int)p_code);"
	case "io..describe":
		body = "const char *m = dx_rt_strerror((int)p_code);\n\treturn dx_str_from(m, strlen(m));"
	case "math..hypot":
		body = "return hypot(p_x, p_y);"
	case "math..fmod":
		body = "return fmod(p_x, p_y);"
	case "math..copysign":
		body = "return copysign(p_x, p_y);"
	case "math..fma":
		body = "return fma(p_x, p_y, p_z);"
	case "math..popcount":
		body = "return __builtin_popcountll(p_x);"
	case "math..leading_zeros":
		body = "return p_x == 0 ? 64 : __builtin_clzll(p_x);"
	case "math..trailing_zeros":
		body = "return p_x == 0 ? 64 : __builtin_ctzll(p_x);"
	case "time..local_offset":
		body = "return dx_rt_local_offset(p_unix);"
	case "math..abs":
		body = "return fabs(p_x);"
	case "math..pow":
		body = fmt.Sprintf("return %s(p_x, p_y);", fn.Name())
	case "math..fmin", "math..fmax":
		// Written out rather than the C library's, which may return
		// either zero of two: a NaN gives way to the other operand, and
		// -0 is the smaller zero, as the compiler computes it
		// (checker.EvalMath) and as laneMinMax does.
		pick, other := "p_x", "p_y"
		cmp := "<"
		if fn.Name() == "fmax" {
			pick, other, cmp = "p_y", "p_x", ">"
		}
		body = fmt.Sprintf("if (p_x != p_x) return p_y;\n\tif (p_y != p_y) return p_x;\n\tif (p_x == p_y) {\n\t\tunion { dx_f64 f; dx_u64 u; } b_ = { p_x };\n\t\treturn (b_.u >> 63) ? %s : %s;\n\t}\n\treturn p_x %s p_y ? p_x : p_y;", pick, other, cmp)
	case "math..atan2":
		body = "return atan2(p_y, p_x);"
	case "math..nan":
		body = "return NAN;"
	case "math..inf":
		body = "return INFINITY;"
	case "time..now":
		body = "return dx_now_ns();"
	case "time..unix_nanos":
		body = "return dx_unix_ns();"
	case "time..sleep_ns":
		body = "dx_sleep_ns(p_ns);"
	case "time..sleep_or_ns":
		body = "return dx_sleep_or(p_ns, p_stop);"
	case "time..timer_start":
		body = "return (uint64_t)(uintptr_t)dx_timer_chan_start(p_ns, p_period, p_ch, p_owned);"
	case "time..timer_stop":
		body = "dx_timer_chan_stop((void *)(uintptr_t)p_t, p_release);"
	case "strings..fields":
		body = fmt.Sprintf("return (%s){ dx_str_copy(p_s), 0 };", g.cType(sig.Result))
	case "strings.Fields.count":
		body = "return dx_rt_count_fields(self->s, &self->pos);"
	case "strings.Fields.next":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("dx_string out;\n\tif (dx_rt_next_field(self->s, &self->pos, &out)) return (%s){ .tag = DX_OPT_SOME, .u.v_Some = { ._0 = dx_str_copy(out) } };\n\treturn (%s){ .tag = DX_OPT_NONE };", rt, rt)
		// A loop that discards the element (for _ in fields) advances
		// without the copy and the drop of each field (skipsElements).
		fmt.Fprintf(&g.protos, "static bool %s_skip(%s *self);\n", inst.name, g.cType(sig.Recv.Type))
		fmt.Fprintf(&g.funcs, "static bool %s_skip(%s *self) { dx_string out; return dx_rt_next_field(self->s, &self->pos, &out); }\n\n", inst.name, g.cType(sig.Recv.Type))
	default:
		if g.cpuIntrinsic(fn) {
			// Open-coded at every call (cpu.go), which is the only way
			// one is reached: an intrinsic is no value.
			body = "dx_panic_cstr(\"internal: an intrinsic is open-coded at its calls\");"
			break
		}
		g.unsupported("the builtin " + strings.TrimPrefix(key, "."))
		body = "abort();"
	}
	if ps := lengthParams[key]; len(ps) > 0 {
		var pre strings.Builder
		for _, p := range ps {
			fmt.Fprintf(&pre, "dx_len_check(p_%s);\n\t", p)
		}
		body = pre.String() + body
	}
	if (recv == "List" || recv == "Map") && pkg == "prelude" && sig.Recv != nil && sig.Recv.Mode == ast.Mut {
		// A change: made on a buffer the list alone holds (listMut).
		if m := g.listMut(sig.Recv.Type, "*self"); m != "" {
			if g.uncheckedBuiltin(inst) {
				// Without the test, for a list a loop made its own
				// before it (hoist.go).
				header := strings.Replace(g.signatureC(inst), inst.name+"(", inst.name+"_u(", 1)
				fmt.Fprintf(&g.protos, "%s __attribute__((unused));\n", header)
				fmt.Fprintf(&g.funcs, "%s {\n\t%s\n}\n\n", header, g.builtinPtrParams(inst, body))
			}
			body = m + "\n\t" + body
			// The copy of a shared buffer is the cost of the copy that
			// shared it, made by the caller: under the effects
			// sanitizer it is made before the method's own frame, in
			// the caller's (docs/effects.md).
			g.fxPre = m
		}
	}
	g.writeBuiltin(inst, body)
	g.fxPre = ""
}

// lengthParams are the parameters of the builtins that are a length, a
// capacity or a count: an int, which traps below zero (SPEC §4.1)
// before the body takes it as a size.
var lengthParams = map[string][]string{
	"prelude.List.with_capacity":  {"n"},
	"prelude.List.filled":         {"n"},
	"prelude.Map.with_capacity":   {"n"},
	"prelude.string.copy_within":  {"n"},
	"prelude.string.push_repeat":  {"n"},
	"strbuf..grew":                {"k"},
	"prelude.string.truncate":     {"n"},
	"prelude.string.reserve":      {"extra"},
	"prelude.string.remove_front": {"n"},
	"strings..repeat":             {"n"},
	"rand..bytes":                 {"n"},
	"os.File.read":                {"max"},
	"os.File.read_at":             {"max"},
	"os..truncate":                {"size"},
	"net.Conn.read":               {"max"},
	"net.Udp.recv_from":           {"max"},
	"pty..rt_read":                {"max"},
	"runtime..with_stack":         {"bytes"},
	"runtime..with_stack_get":     {"bytes"},
	"ffi..string_from":            {"n"},
	"arena..raw_with_capacity":    {"n"},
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
	return fmt.Sprintf("dx_size i_ = (dx_size)%s(&%s) & (%s.cap - 1);\n\twhile (%s.used[i_] && !%s(&%s.ents[i_].key, &%s)) i_ = (i_ + 1) & (%s.cap - 1);",
		g.hashFn(kt), key, self, self, g.eqFn(kt), self, key, self)
}

// isMapType reports whether t is an instance of the prelude Map.
func isMapType(t types.Type) bool {
	n, ok := t.(*types.Named)
	if !ok || len(n.Args) != 2 {
		return false
	}
	o, ok := n.Underlying().(*types.Opaque)
	return ok && o.Name == "Map"
}

// mapAtFn returns the name of the helper behind m[k]: the address of
// the value stored under a key, found with one probe; a key that is
// absent is a panic, as an index out of range is.
func (g *Gen) mapAtFn(mapT *types.Named) string {
	key := "mapat:" + g.typeKey(mapT)
	if name, ok := g.helpers[key]; ok {
		return name
	}
	name := g.uniqueName("dxh_mapat_" + g.mangle(mapT))
	g.helpers[key] = name
	mt, kt, vt := g.cType(mapT), g.cType(mapT.Args[0]), g.cType(mapT.Args[1])
	fmt.Fprintf(&g.protos, "static %s *%s(%s *self, %s const *k);\n", vt, name, mt, kt)
	probe := strings.Replace(g.mapProbe(mapT, "(*self)", "(*k)"), "\n\t", "\n\t\t", -1)
	// A fast or -g build says which key, for a string or an integer one.
	keyed := ""
	if b, ok := types.Underlying(mapT.Args[0]).(*types.Basic); ok {
		switch {
		case b.Kind == types.String:
			keyed = "#ifdef DX_SITES\n\tdx_panic_key_str(*k);\n#endif\n\t"
		case b.IsUnsigned() && wideKind(b) == "":
			keyed = "#ifdef DX_SITES\n\tdx_panic_key_uint((unsigned long long)*k);\n#endif\n\t"
		case b.IsInteger() && wideKind(b) == "":
			keyed = "#ifdef DX_SITES\n\tdx_panic_key_int((long long)*k);\n#endif\n\t"
		}
	}
	fmt.Fprintf(&g.funcs, "static %s *%s(%s *self, %s const *k) {\n\tif (self->cap != 0) {\n\t\t%s\n\t\tif (self->used[i_]) return &self->ents[i_].val;\n\t}\n\t%sdx_panic_cstr(DX_RELEASE_CHECK(\"key not found\"));\n}\n\n", vt, name, mt, kt, probe, keyed)
	return name
}

// mapGrow returns C code making room for one more entry in *self: the
// table doubles at three quarters full, rehashing by moving entries.
func (g *Gen) mapGrow(mapT *types.Named) string {
	ent := g.cType(mapT) + "_ent"
	var sb strings.Builder
	// The map's buffer is its own here (listMut): the entries move to
	// a new one, which keeps the old one's flags.
	fmt.Fprintf(&sb, "if ((self->len + 1) * 4 > self->cap * 3) {\n\t\tdx_size ncap = self->cap ? self->cap * 2 : 8;\n\t\t%s *old = self->ents; uint8_t *oused = self->used; dx_size ocap = self->cap;\n\t\tself->ents = dx_list_alloc(ncap, sizeof(%s), false); self->used = calloc(ncap, 1); self->cap = ncap;\n\t\tif (self->used == NULL) dx_panic_cstr(\"out of memory\");\n\t\tif (old != NULL) dx_list_take_flags(self->ents, old);\n", ent, ent)
	fmt.Fprintf(&sb, "\t\tfor (dx_size j_ = 0; j_ < ocap; j_++) { if (!oused[j_]) continue; dx_size i_ = (dx_size)%s(&old[j_].key) & (ncap - 1); while (self->used[i_]) i_ = (i_ + 1) & (ncap - 1); self->ents[i_] = old[j_]; self->used[i_] = 1; }\n\t\t%sdx_list_free(old); free(oused);\n\t}\n", g.hashFn(mapT.Args[0]), g.mapWipeEnts(mapT, "old", "ocap"))
	return sb.String()
}

func (g *Gen) mapInsertBody(inst *fnInst) string {
	mapT := inst.sig.Recv.Type.(*types.Named)
	kt, vt := mapT.Args[0], mapT.Args[1]
	var sb strings.Builder
	sb.WriteString(g.mapGrow(mapT))
	sb.WriteString("\t" + g.mapProbe(mapT, "(*self)", "p_k") + "\n")
	// The old value out, the new one in, then the old one dropped: a
	// drop that panics leaves the map holding the new value (#2080).
	fmt.Fprintf(&sb, "\tif (self->used[i_]) { %s o_ = self->ents[i_].val; self->ents[i_].val = p_v; %s %s return; }\n", g.cType(vt), g.dropStmt(vt, "o_"), g.dropStmt(kt, "p_k"))
	sb.WriteString("\tself->used[i_] = 1; self->ents[i_].key = p_k; self->ents[i_].val = p_v; self->len++;")
	return sb.String()
}

func (g *Gen) mapRemoveBody(inst *fnInst) string {
	mapT := inst.sig.Recv.Type.(*types.Named)
	kt := mapT.Args[0]
	ent := g.cType(mapT) + "_ent"
	// Remove by rehashing the cluster after the hole, so probing stays valid.
	// The key is taken out, the slot emptied and the cluster after it
	// rehashed, and only then is the key dropped (#2080): a drop that
	// panics leaves a whole map, without the key, which its owner's
	// unwind drops nothing of again and a destructor the unwind runs
	// reads as it should, every entry found. A hash that panics in the
	// rehash leaves the removed key held by nothing: a leak, not wiped,
	// as anything a panic leaves (SPEC §11.14).
	return fmt.Sprintf(`if (self->cap == 0) return %s;
	%s
	if (!self->used[i_]) return %s;
	%s v = self->ents[i_].val;
	%s ko_ = self->ents[i_].key; (void)ko_;%s
	self->used[i_] = 0;
	self->len--;
	dx_size j_ = (i_ + 1) & (self->cap - 1);
	while (self->used[j_]) {
		%s e_ = self->ents[j_];%s
		self->used[j_] = 0;
		dx_size k_ = (dx_size)%s(&e_.key) & (self->cap - 1);
		while (self->used[k_]) k_ = (k_ + 1) & (self->cap - 1);
		self->ents[k_] = e_; self->used[k_] = 1;
		j_ = (j_ + 1) & (self->cap - 1);
	}
	%s
	return %s;`,
		g.optNone(inst.sig.Result), strings.Replace(g.mapProbe(mapT, "(*self)", "p_k"), "self.", "self->", -1), g.optNone(inst.sig.Result), g.cType(mapT.Args[1]), g.cType(kt), g.mapWipeSlot(mapT, "i_"), ent, g.mapWipeSlot(mapT, "j_"), g.hashFn(kt), g.dropStmt(kt, "ko_"), g.optSome(inst.sig.Result, "v"))
}

func (g *Gen) mapGetBody(inst *fnInst) string {
	mapT := inst.sig.Recv.Type.(*types.Named)
	rt := inst.sig.Result
	return fmt.Sprintf("if (self.cap == 0) return %s;\n\t%s\n\tif (self.used[i_]) return %s;\n\treturn %s;",
		g.optNone(rt), g.mapProbe(mapT, "self", "p_k"), g.optSome(rt, "self.ents[i_].val"), g.optNone(rt))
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
	// An error that is already the boxed Error is the cause as it is;
	// any other is boxed first.
	boxed := types.Identical(fromT, errT)
	var box, vt string
	if !boxed {
		box = g.boxName(fromT)
		vt = g.vtable(errT, fromT)
	}
	// The wrapper box: a message and a cause. When Error can cycle, a
	// node of the collector's graph (#2042), as a forwarding layer is: a
	// descriptor after the header, its own count, the cause traced and
	// released through the descriptor.
	node := g.cyclingIface(errT)
	wrapT := g.uniqueName("dxt_wrapped_" + g.mangle(fromT))
	fmt.Fprintf(&g.pre, "typedef struct %s %s;\n", wrapT, wrapT)
	if node {
		fmt.Fprintf(&g.typeDefs, "struct %s { dx_hdr hdr; const dx_box_desc *desc; dx_string msg; %s cause; };\n", wrapT, ifaceC)
	} else {
		fmt.Fprintf(&g.typeDefs, "struct %s { dx_hdr hdr; dx_string msg; %s cause; };\n", wrapT, ifaceC)
	}
	wvt := g.uniqueName("dxv_wrapped_" + g.mangle(fromT))
	wdesc, setDesc, slots := "", "", ""
	if node {
		// Its descriptor, uncounted: wrap's box is dx_xmalloc's, not
		// among the live boxes, and its end must not count it out.
		wdesc = wvt + "_desc"
		setDesc = fmt.Sprintf(" w->desc = &%s;", wdesc)
		fmt.Fprintf(&g.protos, "static const dx_box_desc %s;\n", wdesc)
		fmt.Fprintf(&g.funcs, "static void %s_full(dx_hdr *h) { %s *w = (%s *)h; dx_str_drop(w->msg); %s }\n", wdesc, wrapT, wrapT, g.dropStmt(errT, "w->cause"))
		fmt.Fprintf(&g.funcs, "static void %s_shallow(dx_hdr *h) { %s *w = (%s *)h; dx_str_drop(w->msg); %s }\n", wdesc, wrapT, wrapT, g.shallowDropStmt(errT, "w->cause"))
		fmt.Fprintf(&g.funcs, "static void %s_fields(dx_hdr *h) { %s *w = (%s *)h; dx_str_drop(w->msg); %s }\n", wdesc, wrapT, wrapT, g.structuralDropStmt(errT, "w->cause"))
		fmt.Fprintf(&g.funcs, "static void %s_trace(dx_hdr *h, void (*visit)(dx_hdr *, void *), void *ctx) { %s *w = (%s *)h; %s(&w->cause, visit, ctx); }\n", wdesc, wrapT, wrapT, g.traceFn(errT))
		fmt.Fprintf(&g.funcs, "static const dx_box_desc %s = { %s_full, %s_shallow, %s_trace, NULL, %s_shallow, %s_fields, false, true };\n", wdesc, wdesc, wdesc, wdesc, wdesc, wdesc)
		fmt.Fprintf(&g.funcs, "static void %s_trace(dx_hdr *h, void (*visit)(dx_hdr *, void *), void *ctx) { if (!(h->flags & DX_LENT)) visit(h, ctx); }\n", wvt)
		fmt.Fprintf(&g.funcs, "static void %s_release(dx_hdr *h) { if (!(h->flags & DX_LENT)) dx_cbox_release(h); }\n", wvt)
		slots = fmt.Sprintf(", %s_trace, %s_release", wvt, wvt)
	}
	// A wrap box implements no interface but Error: its finder is none.
	wrapFind := ""
	if g.hasFinders() {
		wrapFind = "NULL, "
	}
	// The cause is dropped as any Error value is: through its table's
	// release when Error can cycle (#2010), its box then a candidate;
	// otherwise as it always was.
	causeDrop := "if (dx_dec(w->cause.box)) DX_DROP_HDR(w->cause.vt->drop, w->cause.box);"
	if node {
		causeDrop = g.dropStmt(errT, "w->cause")
	}
	dropFn := fmt.Sprintf("static void %s_drop(dx_hdr *h) { %s *w = (%s *)h; dx_str_drop(w->msg); %s free(w); }", wvt, wrapT, wrapT, causeDrop)
	if node {
		// A node's end: the collection that holds it frees it.
		dropFn = fmt.Sprintf("static void %s_drop(dx_hdr *h) { dx_cbox_zero(h); }", wvt)
	}
	fmt.Fprintf(&g.funcs, `%s
static dx_string %s_message(dx_hdr *h) { %s *w = (%s *)h; dx_string c = w->cause.vt->m_message(w->cause.box); dx_sb sb = dx_sb_new(); dx_sb_push_str(&sb, w->msg); dx_sb_push_cstr(&sb, ": "); dx_sb_push_str(&sb, c); dx_str_drop(c); return dx_sb_into_string(&sb); }
static void %s_share(dx_hdr *h) { %s *w = (%s *)h; dx_str_share(w->msg); %s(&w->cause); }
static dx_hdr *%s_clone(dx_hdr *h) { %s *w = (%s *)h; %s *n = malloc(sizeof *n); if (n == NULL) dx_panic_cstr("out of memory"); dx_hdr_init(&n->hdr);%s n->msg = dx_str_copy(w->msg); n->cause = w->cause; n->cause.box = dx_iface_copy(w->cause.box, w->cause.vt->clone, w->cause.vt->tid); return &n->hdr; }
static const struct %s_vt %s = { %s, %s%s_drop, %s_message, %s_clone, %s_share%s };

`, dropFn, wvt, wrapT, wrapT, wvt, wrapT, wrapT, g.shareFn(errT), wvt, wrapT, wrapT, wrapT, strings.Replace(setDesc, "w->", "n->", 1), ifaceC, wvt, g.tidC(g.typeID(wrappedKey)), wrapFind, wvt, wvt, wvt, wvt, slots)
	fmt.Fprintf(&g.protos, "static const struct %s_vt %s;\n", ifaceC, wvt)
	if boxed {
		return fmt.Sprintf(`if (self.tag == 0) return (%s){ .tag = 0, .u.v_Ok = { ._0 = self.u.v_Ok._0 } };
	%s *w = dx_xmalloc(sizeof *w); dx_hdr_init(&w->hdr);%s w->msg = dx_str_copy(p_msg); w->cause = self.u.v_Err._0;
	return (%s){ .tag = 1, .u.v_Err = { ._0 = (%s){ &w->hdr, &%s } } };`,
			g.cType(rt), wrapT, setDesc, g.cType(rt), ifaceC, wvt)
	}
	return fmt.Sprintf(`if (self.tag == 0) return (%s){ .tag = 0, .u.v_Ok = { ._0 = self.u.v_Ok._0 } };
	%s *b = dx_xmalloc(sizeof *b); dx_hdr_init(&b->hdr);%s b->val = self.u.v_Err._0;
	%s *w = dx_xmalloc(sizeof *w); dx_hdr_init(&w->hdr);%s w->msg = dx_str_copy(p_msg); w->cause = (%s){ &b->hdr, &%s };
	return (%s){ .tag = 1, .u.v_Err = { ._0 = (%s){ &w->hdr, &%s } } };`,
		g.cType(rt), box, g.descInit("b", fromT), wrapT, setDesc, ifaceC, vt, g.cType(rt), ifaceC, wvt)
}

// errReturn is the statement with which a builtin returning a
// Result[T, io.Error] leaves when its errno, in e, is not zero.
func (g *Gen) errReturn(rt *types.Named) string {
	return fmt.Sprintf("if (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };", g.cType(rt), g.ioError(rt.Args[1], "e"))
}

// ioError builds an io.Error from an errno value, by a helper whose
// result is zeroed and then filled in. Written as one expression, a
// chain of ?: over compound literals of the enum, gcc 16 saw a union
// it called maybe uninitialized wherever the builtin was inlined
// (os.lstat into os.remove_all), which -Wmaybe-uninitialized is right
// to stay on for elsewhere.
func (g *Gen) ioError(t types.Type, errnoVar string) string {
	n, ok := t.(*types.Named)
	if !ok {
		g.unsupported("io.Error layout")
		return "0"
	}
	key := "ioerror:" + g.typeKey(n)
	name, ok := g.helpers[key]
	if !ok {
		name = g.uniqueName("dxh_ioerror_" + g.mangle(n))
		g.helpers[key] = name
		ct := g.cType(n)
		fmt.Fprintf(&g.protos, "static %s %s(int e);\n", ct, name)
		fmt.Fprintf(&g.funcs, "static %s %s(int e) {\n\t%s r;\n\tmemset(&r, 0, sizeof r);\n\tr = %s;\n\treturn r;\n}\n\n", ct, name, ct, g.ioErrorExpr(n, "e"))
	}
	return name + "(" + errnoVar + ")"
}

// ioErrorAt builds the io.Error of an errno that op failed with on
// path, a C expression of a dx_string the builtin borrows: the error
// holds a copy of its bytes, made on failure only (#1480). Not a count
// of its buffer: a path cut from a longer string, a command line with
// a password in it, would keep the whole string alive as long as the
// error. op is a literal, immortal.
func (g *Gen) ioErrorAt(t types.Type, errnoVar, op, path string) string {
	n, ok := t.(*types.Named)
	if !ok {
		g.unsupported("io.Error layout")
		return "0"
	}
	key := "ioerror_at:" + g.typeKey(n)
	name, ok := g.helpers[key]
	if !ok {
		name = g.uniqueName("dxh_ioerror_at_" + g.mangle(n))
		g.helpers[key] = name
		ct := g.cType(n)
		fmt.Fprintf(&g.protos, "static %s %s(int e, dx_string op, dx_string path);\n", ct, name)
		fmt.Fprintf(&g.funcs, "static %s %s(int e, dx_string op, dx_string path) {\n\t%s r;\n\tmemset(&r, 0, sizeof r);\n\tr = %s;\n\treturn r;\n}\n\n", ct, name, ct, g.ioErrorFields(n, "e", "op", "dx_str_from(dx_str_data(path), path.len)", ""))
	}
	return fmt.Sprintf("%s(%s, %s, %s)", name, errnoVar, g.stringLit(op), path)
}

// ioErrorTwo is ioErrorAt for a call of two paths, rename's: the
// error's path is the source, a, and its to the destination, b, each a
// copy of the caller's bytes made on failure only.
func (g *Gen) ioErrorTwo(t types.Type, errnoVar, op, a, b string) string {
	n, ok := t.(*types.Named)
	if !ok {
		g.unsupported("io.Error layout")
		return "0"
	}
	key := "ioerror_two:" + g.typeKey(n)
	name, ok := g.helpers[key]
	if !ok {
		name = g.uniqueName("dxh_ioerror_two_" + g.mangle(n))
		g.helpers[key] = name
		ct := g.cType(n)
		fmt.Fprintf(&g.protos, "static %s %s(int e, dx_string op, dx_string a, dx_string b);\n", ct, name)
		fmt.Fprintf(&g.funcs, "static %s %s(int e, dx_string op, dx_string a, dx_string b) {\n\t%s r;\n\tmemset(&r, 0, sizeof r);\n\tr = %s;\n\treturn r;\n}\n\n", ct, name, ct,
			g.ioErrorFields(n, "e", "op", "dx_str_from(dx_str_data(a), a.len)", "dx_str_from(dx_str_data(b), b.len)"))
	}
	return fmt.Sprintf("%s(%s, %s, %s, %s)", name, errnoVar, g.stringLit(op), a, b)
}

// errReturnAt is errReturn for a builtin that failed doing op on path.
func (g *Gen) errReturnAt(rt *types.Named, op, path string) string {
	return fmt.Sprintf("if (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };", g.cType(rt), g.ioErrorAt(rt.Args[1], "e", op, path))
}

// ioErrorExpr is the io.Error of errno value errnoVar, as one C
// expression: its kind from the errno, its op and path empty (#1480).
func (g *Gen) ioErrorExpr(t types.Type, errnoVar string) string {
	n, ok := t.(*types.Named)
	if !ok {
		g.unsupported("io.Error layout")
		return "0"
	}
	return g.ioErrorFields(n, errnoVar, "", "", "")
}

// ioErrorFields is the io.Error of errno value errnoVar with op and path
// the C expressions given, the empty literal for "".
func (g *Gen) ioErrorFields(t types.Type, errnoVar, opExpr, pathExpr, toExpr string) string {
	n, ok := t.(*types.Named)
	if !ok {
		g.unsupported("io.Error layout")
		return "0"
	}
	st, ok := n.Underlying().(*types.Struct)
	if !ok {
		g.unsupported("io.Error layout")
		return "0"
	}
	// The kind from the errno; op and path empty strings, whose buffer
	// is a literal's, as every string's is never NULL.
	var inits []string
	for _, f := range st.Fields {
		if f.Name == "kind" {
			kn, ok := f.Type.(*types.Named)
			if !ok {
				g.unsupported("io.Error layout")
				return "0"
			}
			inits = append(inits, "."+fieldC(f.Name)+" = "+g.ioKindExpr(kn, errnoVar))
			continue
		}
		v := g.zeroValue(f.Type)
		switch {
		case f.Name == "op" && opExpr != "":
			v = opExpr
		case f.Name == "path" && pathExpr != "":
			v = pathExpr
		case f.Name == "to" && toExpr != "":
			v = toExpr
		}
		inits = append(inits, "."+fieldC(f.Name)+" = "+v)
	}
	return fmt.Sprintf("(%s){ %s }", g.cType(n), strings.Join(inits, ", "))
}

// ioKindExpr is the io.Kind of errno value errnoVar, as one C
// expression.
func (g *Gen) ioKindExpr(n *types.Named, errnoVar string) string {
	en := n.Underlying().(*types.Enum)
	var notFound, perm, cancelled, other = -1, -1, -1, -1
	for _, v := range en.Variants {
		switch v.Name {
		case "NotFound":
			notFound = v.Index
		case "Permission":
			perm = v.Index
		case "Cancelled":
			cancelled = v.Index
		case "Other":
			other = v.Index
		}
	}
	ct := g.cType(n)
	return fmt.Sprintf("(%s == ENOENT ? (%s){ .tag = %d } : (%s == EACCES || %s == EPERM) ? (%s){ .tag = %d } : %s == ECANCELED ? (%s){ .tag = %d } : (%s){ .tag = %d, .u.v_Other = { .m_code = (dx_int)%s } })",
		errnoVar, ct, notFound, errnoVar, errnoVar, ct, perm, errnoVar, ct, cancelled, ct, other, errnoVar)
}

// listGrowFn is the runtime's growth of a List of elem: one that wipes
// the buffer it leaves when the elements hold secrets
// (docs/secrets.md), plain realloc otherwise.
func listGrowFn(elem types.Type) string {
	if types.StoresSecret(elem) {
		return "dx_list_grow_wipe"
	}
	return "dx_list_grow"
}

// wipingChan is the C that makes a channel of elem by mk, marked to
// wipe each slot once its value is received when the elements hold
// secrets (docs/secrets.md).
func wipingChan(elem types.Type, mk string) string {
	if types.StoresSecret(elem) {
		return "dx_chan_wiping(" + mk + ")"
	}
	return mk
}

// gpuAtomic is the C body of one of std/gpu's atomics, on gpu.cpu(),
// whose invocations run one after another: the plain operation on
// xs[k], the index checked, the arithmetic wrapping in the unsigned
// type of the element's width, as the device's instruction does.
func (g *Gen) gpuAtomic(name string, sig *types.Signature) string {
	el := sig.Params[0].Type.(*types.Slice).Elem
	ct := g.cType(el)
	check := "dx_bounds(p_k, p_xs->len);\n\t"
	at := "p_xs->ptr[p_k]"
	switch name {
	case "atomic_load":
		return check + "return " + at + ";"
	case "atomic_store":
		return check + at + " = p_v;"
	}
	nv := map[string]string{
		"atomic_add":      fmt.Sprintf("(%s)((uint32_t)old + (uint32_t)p_v)", ct),
		"atomic_sub":      fmt.Sprintf("(%s)((uint32_t)old - (uint32_t)p_v)", ct),
		"atomic_min":      "p_v < old ? p_v : old",
		"atomic_max":      "p_v > old ? p_v : old",
		"atomic_and":      "old & p_v",
		"atomic_or":       "old | p_v",
		"atomic_xor":      "old ^ p_v",
		"atomic_exchange": "p_v",
	}[name]
	return fmt.Sprintf("%s%s old = %s;\n\t%s = %s;\n\treturn old;", check, ct, at, at, nv)
}

// mutexElem is T of a sync.Mutex[T].
func mutexElem(t types.Type) types.Type {
	return t.(*types.Named).Args[0]
}

// shareCall is a call of the function that marks what *at reaches as
// shared, " f(at);", or "" when nothing in t is counted.
func (g *Gen) shareCall(t types.Type, at string) string {
	fn := ""
	if t != nil {
		fn = g.shareFn(t)
	}
	if fn == "" {
		return ""
	}
	return fmt.Sprintf(" %s(%s);", fn, at)
}

// mapWipeEnts is the C that wipes a map's entries, n of them at ents,
// when its values store secrets (types.StoresSecret): before the
// buffer is freed or left with nothing in it. Empty otherwise.
func (g *Gen) mapWipeEnts(mapT *types.Named, ents, n string) string {
	if !types.StoresSecret(mapT.Args[1]) && !types.StoresSecret(mapT.Args[0]) {
		return ""
	}
	return fmt.Sprintf("if (%s != NULL) dx_rt_wipe(%s, %s * sizeof *%s);\n\t\t", ents, ents, n, ents)
}

// mapWipeSlot is the C that wipes entry i of the map's table, which a
// removal emptied or a rehash of its cluster moved away from, when its
// values store secrets. Empty otherwise.
func (g *Gen) mapWipeSlot(mapT *types.Named, i string) string {
	if !types.StoresSecret(mapT.Args[1]) && !types.StoresSecret(mapT.Args[0]) {
		return ""
	}
	return fmt.Sprintf("\n\tdx_rt_wipe(&self->ents[%s], sizeof self->ents[%s]);", i, i)
}

// sortWipe is DX_SORT_BODY's WIPE for a List of elem: 1 when its
// elements store secrets, whose copies the merge scratch holds.
func sortWipe(elem types.Type) int {
	if types.StoresSecret(elem) {
		return 1
	}
	return 0
}

// offerWrapped are the builtins that keep an own argument in a box's
// memory, a list or a map, by builtinParts key: offerWrapper wraps each.
// TestOwnBuiltinsClassified walks every @builtin of std with an own
// parameter and fails for one that is neither here nor given a reason
// there why it keeps nothing a collection must see (#1992).
var offerWrapped = map[string]bool{
	"prelude.List.push":        true,
	"prelude.List.push_within": true,
	"prelude.List.extend":      true,
	"prelude.Map.insert":       true,
	"prelude.Map.upsert":       true,
	"prelude..replace":         true,
}

// offerWrapper returns the wrapper of callee, an instance of a builtin
// that keeps an own argument (push, push_within, extend, replace, a
// Map's insert and upsert), that offers what the builtin stored to the
// collector once stored (dx_cbox_offer, #1992): called instead of the
// builtin where an argument moved a cycle-candidate handle by a
// variable's last use (noteMoved). Callee itself for any other function,
// for an element type that cannot cycle, and for an instance that takes
// or returns a value by address (conv.go).
//
// The stored value is found again where the builtin put it: the last
// element, the elements past the length before, the place, or, where
// the builtin keeps the argument whole, a copy of its bits taken before
// the call, which name the same boxes. upsert drops init when the key
// was there, and its function may change the value: it is found by its
// key, probed again, only when the key was new.
func (g *Gen) offerWrapper(inst *fnInst, callee string) string {
	_, _, key := builtinParts(inst)
	if !offerWrapped[key] {
		return callee
	}
	sig := inst.sig
	var stored types.Type
	switch key {
	case "prelude.List.push", "prelude.List.push_within", "prelude.List.extend":
		stored = sig.Recv.Type.(*types.Named).Args[0]
	case "prelude.Map.insert", "prelude.Map.upsert":
		stored = sig.Recv.Type.(*types.Named).Args[1]
	case "prelude..replace":
		stored = sig.Params[0].Type
	default:
		return callee
	}
	if !g.canCycle(stored) || g.resultByPtr(inst) {
		return callee
	}
	var all []*types.Param
	if sig.Recv != nil {
		all = append(all, sig.Recv)
	}
	all = append(all, sig.Params...)
	var params, args []string
	for i, p := range all {
		if g.byPtr(inst, p) {
			return callee
		}
		ct := g.cType(p.Type)
		if p.Mode == ast.Mut {
			ct += " *"
		}
		a := fmt.Sprintf("a%d", i)
		params = append(params, ct+" "+a)
		args = append(args, a)
	}
	name := "dxo_" + callee
	if g.offerWrappers[name] {
		return name
	}
	if g.offerWrappers == nil {
		g.offerWrappers = map[string]bool{}
	}
	g.offerWrappers[name] = true
	trace := g.traceFn(stored)
	ct := g.cType(stored)
	call := fmt.Sprintf("%s(%s)", callee, strings.Join(args, ", "))
	ret := "void"
	if sig.Result != nil && !isUnit(sig.Result) {
		ret = g.cType(sig.Result)
	}
	var body string
	switch key {
	case "prelude.List.push":
		// a0 is the list, a1 the value.
		body = fmt.Sprintf("%s s_ = a1;\n\t%s;\n\t%s(&s_, "+g.offerVisit()+", NULL);", ct, call, trace)
	case "prelude.List.push_within":
		// Kept, or handed back in the result: alive either way.
		body = fmt.Sprintf("%s s_ = a1;\n\t%s r_ = %s;\n\t%s(&s_, "+g.offerVisit()+", NULL);\n\treturn r_;", ct, ret, call, trace)
	case "prelude.List.extend":
		body = fmt.Sprintf("dx_size n_ = a0->len;\n\t%s;\n\tfor (dx_size i_ = n_; i_ < a0->len; i_++) %s(&a0->items[i_], "+g.offerVisit()+", NULL);", call, trace)
	case "prelude.Map.insert":
		// a1 is the key, a2 the value, which insert always keeps.
		body = fmt.Sprintf("%s s_ = a2;\n\t%s;\n\t%s(&s_, "+g.offerVisit()+", NULL);", ct, call, trace)
	case "prelude.Map.upsert":
		mapT := sig.Recv.Type.(*types.Named)
		kt := g.cType(mapT.Args[0])
		body = fmt.Sprintf("bool had_ = false;\n\tif (a0->cap != 0) { %s had_ = a0->used[i_]; }\n\t%s k_ = a1;\n\t%s;\n\tif (!had_) { %s %s(&a0->ents[i_].val, "+g.offerVisit()+", NULL); }",
			g.mapProbe(mapT, "(*a0)", "a1"), kt, call, g.mapProbe(mapT, "(*a0)", "k_"), trace)
	case "prelude..replace":
		// a0 is the place, a1 the value.
		body = fmt.Sprintf("%s r_ = %s;\n\t%s(a0, "+g.offerVisit()+", NULL);\n\treturn r_;", ret, call, trace)
	}
	fmt.Fprintf(&g.funcs, "static %s %s(%s) {\n\t%s\n}\n", ret, name, strings.Join(params, ", "), body)
	return name
}

// mutexTake is how Mutex's lock, get and swap take the lock: a mutex a
// function panicked holding is poisoned, and taking it panics with the
// message that names that panic (#2105, runtime/deox.c,
// dx_mutex_poisoned). The check reads the mark under the lock, where
// the panic's release set it.
const mutexTake = "dx_mutex *m_ = &self.p->mu;\n\tdx_mutex_lock(m_);\n\tif (__builtin_expect(m_->poison != NULL, 0)) dx_mutex_poisoned(m_);"

// mutexHeld takes the lock for lock and get, which run f holding it: the
// mutex goes on the running task's list of those it holds (deox.h,
// dx_mu_held), which a panic in f poisons and releases before its cleanups
// run. The head's address is read once, before f, and the pop goes
// through it, since f may park and go on on another thread: the address
// is the task's. Pushes and pops nest, so the pop puts back the head the
// push found. v_ is the value, read through a local, so that the store
// to the head does not make the compiler read self.p again.
const mutexHeld = mutexTake + "\n\tdx_mutex **hp_ = DX_HELD_SLOT(m_);\n\tdx_mutex *was_ = *hp_;\n\tm_->held_next = was_;\n\t*hp_ = m_;\n\t__typeof__(self.p->val) *v_ = &self.p->val;"
