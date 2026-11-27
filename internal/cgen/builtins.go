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
		body = fmt.Sprintf("if (p_i >= self.len) return %s;\n\treturn %s;", g.optNone(sig.Result), g.optSome(sig.Result, "self.items[p_i]"))
		_ = rt
	case "prelude.List.len", "prelude.Map.len":
		body = "return self.len;"
	case "prelude..assert":
		body = "if (!p_cond) aj_panic(p_msg);"
	case "prelude.List.pop":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("if (self->len == 0) return %s;\n\treturn %s;", g.optNone(sig.Result), g.optSome(sig.Result, "self->items[--self->len]"))
		_ = rt
	case "prelude.List.remove":
		et := g.cType(sig.Result)
		body = fmt.Sprintf("aj_bounds(p_i, self->len);\n\t%s v = self->items[p_i];\n\tmemmove(&self->items[p_i], &self->items[p_i + 1], (self->len - p_i - 1) * sizeof(%s));\n\tself->len--;\n\treturn v;", et, et)
	case "prelude.List.clear":
		et := sig.Recv.Type.(*types.Named).Args[0]
		body = fmt.Sprintf("for (aj_size i = 0; i < self->len; i++) { %s }\n\tself->len = 0;", g.dropStmt(et, "self->items[i]"))
	case "prelude.List.contains":
		et := sig.Recv.Type.(*types.Named).Args[0]
		body = fmt.Sprintf("for (aj_size i = 0; i < self.len; i++) if (%s(&self.items[i], &p_x)) return true;\n\treturn false;", g.eqFn(et))
	case "prelude.List.index_of":
		et := sig.Recv.Type.(*types.Named).Args[0]
		body = fmt.Sprintf("for (aj_size i = 0; i < self.len; i++) if (%s(&self.items[i], &p_x)) return %s;\n\treturn %s;", g.eqFn(et), g.optSome(sig.Result, "i"), g.optNone(sig.Result))
	case "prelude.List.extend":
		// The elements move; only the other list's buffer is freed.
		et := g.cType(sig.Recv.Type.(*types.Named).Args[0])
		body = fmt.Sprintf("for (aj_size i = 0; i < p_other.len; i++) {\n\t\tif (self->len == self->cap) aj_list_grow((aj_list_raw *)self, sizeof(%s));\n\t\tself->items[self->len++] = p_other.items[i];\n\t}\n\tfree(p_other.items);", et)
	case "prelude.Map.values":
		mapT := sig.Recv.Type.(*types.Named)
		rt := g.cType(sig.Result)
		vt := g.cType(mapT.Args[1])
		body = fmt.Sprintf("%s out = { NULL, 0, 0 };\n\tfor (aj_size i = 0; i < self.cap; i++) {\n\t\tif (!self.used[i]) continue;\n\t\tif (out.len == out.cap) aj_list_grow((aj_list_raw *)&out, sizeof(%s));\n\t\tout.items[out.len++] = %s(&self.ents[i].val);\n\t}\n\treturn out;", rt, vt, g.copyFn(mapT.Args[1]))
	case "prelude.Map.clear":
		// The table keeps its capacity.
		mapT := sig.Recv.Type.(*types.Named)
		body = fmt.Sprintf("for (aj_size i = 0; i < self->cap; i++) {\n\t\tif (!self->used[i]) continue;\n\t\t%s %s\n\t\tself->used[i] = 0;\n\t}\n\tself->len = 0;", g.dropStmt(mapT.Args[0], "self->ents[i].key"), g.dropStmt(mapT.Args[1], "self->ents[i].val"))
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
		body = fmt.Sprintf("%s out = { NULL, 0, 0 };\n\tfor (aj_size i = 0; i < self.cap; i++) {\n\t\tif (!self.used[i]) continue;\n\t\tif (out.len == out.cap) aj_list_grow((aj_list_raw *)&out, sizeof(%s));\n\t\tout.items[out.len++] = %s(&self.ents[i].key);\n\t}\n\treturn out;", rt, kt, g.copyFn(mapT.Args[0]))
	case "prelude.List.sort":
		et := sig.Recv.Type.(*types.Named).Args[0]
		ct := g.cType(et)
		fnT := g.cType(sig.Params[0].Type)
		tramp := g.uniqueName("ajs_less_" + g.mangle(et))
		sorter := g.uniqueName("ajs_sort_" + g.mangle(et))
		fmt.Fprintf(&g.funcs, "static bool %s(void *ctx, const %s *a, const %s *b) { %s *f = ctx; return f->fn(f->env, *a, *b); }\n", tramp, ct, ct, fnT)
		fmt.Fprintf(&g.funcs, "AJ_DEFINE_SORT(%s, %s)\n\n", sorter, ct)
		body = fmt.Sprintf("%s(self->items, self->len, %s, &p_less);\n\t%s", sorter, tramp, g.dropLocal(sig.Params[0], "p_less"))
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
	case "prelude.strbuf.push_byte":
		body = "aj_sb_push_byte(&self->sb, (char)p_x);"
	case "prelude.strbuf.push_rune":
		body = "aj_sb_push_rune(&self->sb, p_r);"
	case "prelude.strbuf.len":
		body = "return self.sb.len;"
	case "prelude.strbuf.get":
		body = fmt.Sprintf("if (p_i >= self.sb.len) return %s;\n\treturn %s;", g.optNone(sig.Result), g.optSome(sig.Result, "(aj_u8)self.sb.data[p_i]"))
	case "prelude.strbuf.into_string":
		body = "return aj_sb_into_string(&self.sb);"
	case "prelude.strbuf.push_bytes":
		body = "aj_sb_push_data(&self->sb, p_xs.ptr, p_xs.len);"
	case "prelude.strbuf.copy_within":
		body = "aj_sb_copy_within(&self->sb, p_from, p_n);"
	case "prelude.strbuf.push_repeat":
		body = "aj_sb_push_repeat(&self->sb, p_x, p_n);"
	case "prelude.strbuf.truncate":
		body = "if (p_n < self->sb.len) self->sb.len = p_n;"
	case "prelude.strbuf.reserve":
		body = "aj_sb_reserve(&self->sb, p_extra);"
	case "prelude.strbuf.remove_front":
		body = "aj_span_bounds(0, p_n, self->sb.len);\n\tif (p_n == 0) return;\n\tmemmove(self->sb.data, self->sb.data + p_n, self->sb.len - p_n);\n\tself->sb.len -= p_n;"
	case "prelude.strbuf.substring":
		body = "aj_slice_bounds(p_lo, p_hi, self.sb.len);\n\treturn aj_str_from(self.sb.data ? self.sb.data + p_lo : \"\", p_hi - p_lo);"
	case "prelude.strbuf.as_bytes":
		body = fmt.Sprintf("return (%s){ (aj_u8 *)self.sb.data, self.sb.len };", g.cType(sig.Result))
	case "binary..u16_le", "binary..u32_le", "binary..u64_le", "binary..u16_be", "binary..u32_be", "binary..u64_be":
		body = fmt.Sprintf("aj_span_bounds(p_at, sizeof(%s), p_s.len);\n\treturn aj_load_%s(aj_str_data(p_s) + p_at);", g.cType(sig.Result), fn.Name())
	case "binary..get_u16_le", "binary..get_u32_le", "binary..get_u64_le", "binary..get_u16_be", "binary..get_u32_be", "binary..get_u64_be":
		body = fmt.Sprintf("aj_span_bounds(p_at, sizeof(%s), p_xs.len);\n\treturn aj_load_%s(p_xs.ptr + p_at);", g.cType(sig.Result), strings.TrimPrefix(fn.Name(), "get_"))
	case "binary..put_u16_le", "binary..put_u32_le", "binary..put_u64_le", "binary..put_u16_be", "binary..put_u32_be", "binary..put_u64_be":
		body = fmt.Sprintf("aj_span_bounds(p_at, sizeof p_v, p_xs->len);\n\taj_store_%s(p_xs->ptr + p_at, p_v);", strings.TrimPrefix(fn.Name(), "put_"))
	case "binary..push_u16_le", "binary..push_u32_le", "binary..push_u64_le", "binary..push_u16_be", "binary..push_u32_be", "binary..push_u64_be":
		body = fmt.Sprintf("aj_sb_%s(&p_sb->sb, p_v);", fn.Name())
	case "bytes..to_string":
		body = "return aj_str_from(p_xs.len ? (const char *)p_xs.ptr : \"\", p_xs.len);"
	case "bytes..from_string":
		body = "aj_span_bounds(0, p_s.len, p_dst->len);\n\tif (p_s.len != 0) memcpy(p_dst->ptr, aj_str_data(p_s), p_s.len);"
	case "bytes..equal":
		body = "return p_a.len == p_b.len && (p_a.len == 0 || memcmp(p_a.ptr, p_b.ptr, p_a.len) == 0);"
	case "bytes..index_of":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("aj_offset i = aj_bytes_index(p_hay.ptr, p_hay.len, p_needle.ptr, p_needle.len);\n\tif (i < 0) return (%s){ .tag = 1 };\n\treturn (%s){ .tag = 0, .u.v_Some = { ._0 = (aj_size)i } };", rt, rt)
	case "bytes..common_prefix":
		body = "return aj_common_prefix(p_a.ptr, p_b.ptr, p_a.len < p_b.len ? p_a.len : p_b.len);"
	case "strings..common_prefix":
		body = "return aj_common_prefix(aj_str_data(p_a), aj_str_data(p_b), p_a.len < p_b.len ? p_a.len : p_b.len);"
	case "slices..fill":
		// T is trivial: its bytes are its value, so one of them
		// repeated is a memset and anything else a plain store.
		body = "if (sizeof *p_xs->ptr == 1) { if (p_xs->len != 0) memset(p_xs->ptr, *(const unsigned char *)&p_v, p_xs->len); return; }\n\tfor (aj_size i = 0; i < p_xs->len; i++) p_xs->ptr[i] = p_v;"
	case "slices..copy":
		// The two may be views of one array that overlap: memmove.
		body = "aj_span_bounds(0, p_src.len, p_dst->len);\n\tif (p_src.len != 0) memmove(p_dst->ptr, p_src.ptr, p_src.len * sizeof *p_src.ptr);"
	case "os..args":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("%s l = { NULL, 0, 0 };\n\tfor (int i = 0; i < aj_argc; i++) {\n\t\tif (l.len == l.cap) aj_list_grow((aj_list_raw *)&l, sizeof(aj_string));\n\t\tl.items[l.len++] = aj_str_from(aj_argv[i], strlen(aj_argv[i]));\n\t}\n\treturn l;", rt)
	case "os..open":
		rt := sig.Result.(*types.Named)
		fileT := g.cType(rt.Args[0])
		body = fmt.Sprintf("int fd; int e = aj_rt_open(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), fileT)
	case "os.File.read_all":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_read_all(self.fd, &s, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os.File.close":
		// close takes the value, so nothing drops it afterwards: the
		// stop channel it watched is let go here, as a drop would.
		body = "if (self.fd >= 0) aj_rt_close(self.fd);\n\tif (self.stop) aj_chan_drop(self.stop);"
	case "os..stdin", "os..stdout", "os..stderr":
		which := map[string]int{"stdin": 0, "stdout": 1, "stderr": 2}[fn.Name()]
		body = fmt.Sprintf("return (%s){ aj_rt_std_fd(%d) };", g.cType(sig.Result), which)
	case "os.File.read":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_read(self.fd, p_max, &s, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..append":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = aj_rt_append(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "prelude..eprint":
		body = "aj_eprint(p_s);"
	case "os..pid":
		body = "return (aj_int)getpid();"
	case "os..notify":
		body = fmt.Sprintf("static const int signos[] = { SIGINT, SIGTERM, SIGHUP, SIGUSR1, SIGUSR2 };\n\taj_chan *ch = aj_chan_new(sizeof(%s), 16, NULL);\n\taj_rt_signal_notify(signos[p_sig.tag], ch, p_sig.tag);\n\treturn ch;", g.cType(sig.Params[0].Type))
	case "os..kill":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_kill((int)p_pid, ((const int[]){ SIGINT, SIGTERM, SIGHUP, SIGUSR1, SIGUSR2 })[p_sig.tag]);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "process.Command.start":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int pid, in_fd, out_fd, err_fd; int e = aj_rt_spawn(self.m_cmd, (aj_list_raw *)&self.m_args, self.m_dir, (aj_list_raw *)&self.m_env, &pid, &in_fd, &out_fd, &err_fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ pid, in_fd, out_fd, err_fd } } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "process.Child.pid":
		body = "return self.pid;"
	case "process.Child.stdin", "process.Child.stdout", "process.Child.stderr":
		field := map[string]string{"stdin": "in_fd", "stdout": "out_fd", "stderr": "err_fd"}[fn.Name()]
		body = fmt.Sprintf("int fd = self->%s; self->%s = -1; return (%s){ fd };", field, field, g.cType(sig.Result))
	case "process.Child.wait":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("if (self.in_fd >= 0) aj_rt_close(self.in_fd);\n\tif (self.out_fd >= 0) aj_rt_close(self.out_fd);\n\tif (self.err_fd >= 0) aj_rt_close(self.err_fd);\n\taj_int st; int e = aj_rt_wait(self.pid, &st);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = st } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "process.Child.kill", "process.Child.signal":
		rt := sig.Result.(*types.Named)
		signo := "SIGKILL"
		if fn.Name() == "signal" {
			signo = "((const int[]){ SIGINT, SIGTERM, SIGHUP, SIGUSR1, SIGUSR2 })[p_sig.tag]"
		}
		body = fmt.Sprintf("int e = aj_rt_kill(self.pid, %s);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", signo, g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	// BEGIN pty and terminal (std/pty, std/term): the runtime's side is
	// the block of the same name in aj.c.
	case "term..fd":
		body = "return (aj_int)p_f.fd;"
	case "term..rt_isatty":
		body = "return aj_rt_term_isatty((int)p_fd) != 0;"
	case "term..rt_get_size":
		// Rows above bit 16, columns below.
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int rows, cols; int e = aj_rt_term_get_size((int)p_fd, &rows, &cols);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = ((aj_int)rows << 16) | (aj_int)cols } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "term..rt_get_attrs":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_term_get((int)p_fd, &s);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "term..rt_set_size", "term..rt_set_attrs", "term..rt_make_raw", "term..rt_set_echo":
		rt := sig.Result.(*types.Named)
		call := map[string]string{
			"rt_set_size":  "aj_rt_term_set_size((int)p_fd, (int)p_rows, (int)p_cols)",
			"rt_set_attrs": "aj_rt_term_set((int)p_fd, p_saved)",
			"rt_make_raw":  "aj_rt_term_raw((int)p_fd)",
			"rt_set_echo":  "aj_rt_term_echo((int)p_fd, p_on ? 1 : 0)",
		}[fn.Name()]
		body = fmt.Sprintf("int e = %s;\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", call, g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "term..window_changes":
		body = "aj_chan *ch = aj_chan_new(sizeof(uint32_t), 16, NULL);\n\tint signo = aj_rt_term_winch();\n\tif (signo != 0) aj_rt_signal_notify(signo, ch, 0);\n\treturn ch;"
	case "pty..rt_open":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = aj_rt_pty_open(&fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "pty..rt_name":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_pty_name((int)p_fd, &s);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "pty..rt_spawn":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int pid; int e = aj_rt_pty_spawn(p_slave, p_cmd, (aj_list_raw *)&p_args, p_dir, (aj_list_raw *)&p_env, (int)p_rows, (int)p_cols, &pid);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (aj_int)pid } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "pty..rt_read":
		// A master whose slave end is closed answers EIO on Linux and
		// an end of input elsewhere: both are the end.
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_read(p_f.fd, p_max, &s, p_f.stop);\n\tif (e == EIO) { s = aj_str_from(\"\", 0); e = 0; }\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "pty..rt_wait":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_int st; int e = aj_rt_wait((int)p_pid, &st);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = st } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "pty..rt_kill":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_kill((int)p_pid, p_hard ? SIGKILL : SIGHUP);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	// END pty and terminal
	case "prelude..swap":
		// Bits change places: nothing is copied, nothing is dropped.
		body = fmt.Sprintf("%s t = *p_a; *p_a = *p_b; *p_b = t;", g.cType(sig.Params[0].Type))
	case "prelude..replace":
		body = fmt.Sprintf("%s old = *p_place; *p_place = p_v; return old;", g.cType(sig.Params[0].Type))
	case "prelude.List.swap":
		et := g.cType(sig.Recv.Type.(*types.Named).Args[0])
		body = fmt.Sprintf("aj_bounds(p_i, self->len); aj_bounds(p_j, self->len);\n\t%s t = self->items[p_i]; self->items[p_i] = self->items[p_j]; self->items[p_j] = t;", et)
	case "prelude.Map.with_capacity":
		// The table at the size it would have grown to: a power of two
		// that n entries fill to three quarters at most (mapGrow).
		mt := g.cType(sig.Result)
		body = fmt.Sprintf("%s m; memset(&m, 0, sizeof m);\n\tif (p_n == 0) return m;\n\tif (p_n > SIZE_MAX / 8 / sizeof(%s_ent)) aj_panic_cstr(\"a map of more entries than memory can hold\");\n\taj_size cap = 8;\n\twhile (cap * 3 < (p_n + 1) * 4) cap *= 2;\n\tm.ents = malloc(cap * sizeof(%s_ent)); m.used = calloc(cap, 1);\n\tif (m.ents == NULL || m.used == NULL) aj_panic_cstr(\"out of memory\");\n\tm.cap = cap;\n\treturn m;", mt, mt, mt)
	case "prelude.List.with_capacity", "prelude.List.filled":
		// One allocation of exactly n elements. A fill with a value
		// that is all zero bytes asks for zeroed memory instead of
		// writing it, which the system gives without touching a page
		// until the program does.
		lt := sig.Result.(*types.Named)
		et := g.cType(lt.Args[0])
		var sb strings.Builder
		fmt.Fprintf(&sb, "%s l = { NULL, 0, 0 };\n\tif (p_n == 0) return l;\n\tif (p_n > SIZE_MAX / sizeof(%s)) aj_panic_cstr(\"a list of more elements than memory can hold\");\n", g.cType(lt), et)
		if fn.Name() == "with_capacity" {
			fmt.Fprintf(&sb, "\tl.items = malloc(p_n * sizeof(%s));\n\tif (l.items == NULL) aj_panic_cstr(\"out of memory\");\n\tl.cap = p_n;\n\treturn l;", et)
		} else {
			zero := "false"
			if isTrivial(lt.Args[0]) {
				zero = "aj_all_zero(&p_value, sizeof p_value)"
			}
			fmt.Fprintf(&sb, "\tbool zero = %s;\n\tl.items = zero ? calloc(p_n, sizeof(%s)) : malloc(p_n * sizeof(%s));\n\tif (l.items == NULL) aj_panic_cstr(\"out of memory\");\n\tl.cap = p_n;\n\tif (!zero) for (aj_size i = 0; i < p_n; i++) l.items[i] = %s(&p_value);\n\tl.len = p_n;\n\treturn l;", zero, et, et, g.copyFn(lt.Args[0]))
		}
		body = sb.String()
	case "random..entropy":
		body = "return aj_rt_entropy();"
	case "rand..bytes":
		body = "return aj_rt_random_bytes(p_n);"
	case "subtle..wipe":
		// T is trivial: it holds no pointer, and all zeros is a value.
		body = "aj_rt_wipe(p_x, sizeof *p_x);"
	case "subtle..wipe_list":
		// The elements and not the capacity: touching the unused tail
		// of a large buffer would make the kernel back it with memory.
		body = fmt.Sprintf("aj_rt_wipe(p_xs->items, p_xs->len * sizeof(%s));", g.cType(sig.Params[0].Type.(*types.Named).Args[0]))
	case "subtle..wipe_bytes":
		// What the view covers, in the caller's storage.
		body = "aj_rt_wipe(p_buf->ptr, p_buf->len);"
	case "subtle..wipe_strbuf":
		body = "aj_rt_wipe(p_buf->sb.data, p_buf->sb.cap);"
	case "random..seed":
		body = fmt.Sprintf("aj_u64 st = p_s; %s r; r.m_s0 = aj_rt_splitmix(&st); r.m_s1 = aj_rt_splitmix(&st); r.m_s2 = aj_rt_splitmix(&st); r.m_s3 = aj_rt_splitmix(&st); return r;", g.cType(sig.Result))
	case "random.Rng.next":
		// xoshiro256**.
		body = `aj_u64 result = self->m_s1 * 5; result = ((result << 7) | (result >> 57)) * 9;
	aj_u64 t = self->m_s1 << 17;
	self->m_s2 ^= self->m_s0; self->m_s3 ^= self->m_s1; self->m_s1 ^= self->m_s2; self->m_s0 ^= self->m_s3;
	self->m_s2 ^= t;
	self->m_s3 = (self->m_s3 << 45) | (self->m_s3 >> 19);
	return result;`
	case "os..stat", "os..lstat", "os.File.stat":
		// FileInfo is filled by field name, so its layout is the
		// generated struct's under both backends.
		rt := sig.Result.(*types.Named)
		call := "aj_rt_stat_full(p_path, -1, true, &st)"
		switch fn.Name() + recv {
		case "lstat":
			call = "aj_rt_stat_full(p_path, -1, false, &st)"
		case "statFile":
			call = "aj_rt_stat_full((aj_string){0}, self.fd, true, &st)"
		}
		body = fmt.Sprintf("aj_stat_info st; int e = %s;\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ .m_size = st.size, .m_is_dir = st.is_dir, .m_is_file = st.is_file, .m_is_link = st.is_link, .m_modified = st.modified, .m_mode = st.mode, .m_uid = st.uid, .m_gid = st.gid, .m_nlink = st.nlink, .m_inode = st.inode, .m_device = st.device, .m_accessed = st.accessed, .m_changed = st.changed, .m_block_size = st.block_size, .m_allocated = st.allocated } } };",
			call, g.errReturn(rt), g.cType(rt), g.cType(rt.Args[0]))
	case "os..open_with":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = aj_rt_open_with(p_path, p_o.m_read, p_o.m_write, p_o.m_append, p_o.m_create, p_o.m_create_new, p_o.m_truncate, p_o.m_mode, &fd);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };", g.errReturn(rt), g.cType(rt), g.cType(rt.Args[0]))
	case "os.File.seek":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_u64 pos; int e = aj_rt_seek(self.fd, p_offset, (int)p_whence.tag, &pos);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = pos } };", g.errReturn(rt), g.cType(rt))
	case "os.File.read_at":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_pread(self.fd, p_max, p_offset, &s);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };", g.errReturn(rt), g.cType(rt))
	case "os.File.write_at":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_pwrite(self.fd, p_data, p_offset);\n\t%s\n\treturn (%s){ .tag = 0 };", g.errReturn(rt), g.cType(rt))
	case "os.File.truncate":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_ftruncate(self.fd, p_len);\n\t%s\n\treturn (%s){ .tag = 0 };", g.errReturn(rt), g.cType(rt))
	case "os.File.sync", "os.File.datasync":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_fsync(self.fd, %v);\n\t%s\n\treturn (%s){ .tag = 0 };", fn.Name() == "datasync", g.errReturn(rt), g.cType(rt))
	case "os.File.flock":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("bool got; int e = aj_rt_flock(self.fd, (int)p_op, &got);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = got } };", g.errReturn(rt), g.cType(rt))
	case "os..chown", "os..lchown":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_chown(p_path, p_uid, p_gid, %v);\n\t%s\n\treturn (%s){ .tag = 0 };", fn.Name() == "chown", g.errReturn(rt), g.cType(rt))
	case "os..mkfifo", "os..mkdir_new":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_%s(p_path, p_mode);\n\t%s\n\treturn (%s){ .tag = 0 };", fn.Name(), g.errReturn(rt), g.cType(rt))
	case "os..sync_dir":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_sync_dir(p_path);\n\t%s\n\treturn (%s){ .tag = 0 };", g.errReturn(rt), g.cType(rt))
	case "os..read_dir_raw":
		// Two lists side by side, names and kinds: the entries are
		// put together in the language, whose layouts it knows.
		rt := sig.Result.(*types.Named)
		tup := rt.Args[0].(*types.Tuple)
		body = fmt.Sprintf("%s names = { NULL, 0, 0 }; %s kinds = { NULL, 0, 0 };\n\tint e = aj_rt_read_dir(p_path, (aj_list_raw *)&names, (aj_list_raw *)&kinds);\n\t%s\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ ._0 = names, ._1 = kinds } } };",
			g.cType(tup.Elems[0]), g.cType(tup.Elems[1]), g.errReturn(rt), g.cType(rt), g.cType(tup))
	case "os..pause_ns":
		body = "aj_sleep_ns(p_ns);"
	case "os..entropy":
		body = "return aj_rt_entropy();"
	case "os..set_modified":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_set_modified(p_path, p_unix_nanos);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..symlink":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_symlink(p_target, p_path);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..hard_link":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_link(p_src, p_dst);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..truncate":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_truncate(p_path, p_size);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..read_link":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_read_link(p_path, &s);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..list_dir":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("%s l = { NULL, 0, 0 }; int e = aj_rt_list_dir(p_path, (aj_list_raw *)&l);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = l } };",
			g.cType(rt.Args[0]), g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..mkdir", "os..rmdir", "os..chdir":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_%s(p_path);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", fn.Name(), g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..chmod":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_chmod(p_path, p_mode);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..rename":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_rename(p_src, p_dst);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..cwd":
		body = "return aj_rt_cwd();"
	case "strings..last_index":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf(`if (p_sub.len > p_s.len) return (%s){ .tag = 1 };
	for (aj_size i = p_s.len - p_sub.len + 1; i > 0; i--) {
		if (memcmp(aj_str_data(p_s) + i - 1, aj_str_data(p_sub), p_sub.len) == 0) return (%s){ .tag = 0, .u.v_Some = { ._0 = i - 1 } };
	}
	return (%s){ .tag = 1 };`, rt, rt, rt)
	case "net..listen", "net..dial", "net..dial_until":
		rt := sig.Result.(*types.Named)
		call, stop, keep := "aj_rt_listen(p_addr, &fd)", "", "NULL"
		switch fn.Name() {
		case "dial":
			call = "aj_rt_dial(p_addr, &fd, NULL)"
		case "dial_until":
			// The connection keeps watching the channel it dialed under.
			call, keep = "aj_rt_dial(p_addr, &fd, p_stop)", "aj_chan_copy(p_stop)"
		}
		_ = stop
		body = fmt.Sprintf("int fd; int e = %s;\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd, %s } } };",
			call, g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]), keep)
	case "net.Listener.accept":
		// An accepted connection watches the listener's stop channel.
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = aj_rt_accept(self.fd, &fd, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd, self.stop ? aj_chan_copy(self.stop) : NULL } } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "net.Conn.set_stop", "net.Listener.set_stop", "os.File.set_stop":
		body = "if (self->stop) aj_chan_drop(self->stop);\n\tself->stop = aj_chan_copy(p_stop);"
	case "net.Listener.addr", "net.Udp.addr":
		body = "return aj_rt_local_addr(self.fd);"
	case "net..bind_udp":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = aj_rt_bind_udp(p_addr, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "net.Udp.send_to":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_send_to(self.fd, p_data, p_addr);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "net.Udp.recv_from":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s, from; int e = aj_rt_recv_from(self.fd, p_max, &s, &from);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ ._0 = s, ._1 = from } } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "net.Udp.close":
		body = "if (self.fd >= 0) aj_rt_close(self.fd);\n\tif (self.stop) aj_chan_drop(self.stop);"
	case "sync..mutex":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("%s_cell *c = malloc(sizeof *c); aj_hdr_init(&c->hdr); aj_mutex_init(&c->mu); c->val = p_v; return (%s){ c };", rt, rt)
	case "sync.Mutex.lock":
		body = "aj_mutex_lock(&self.p->mu); p_f.fn(p_f.env, &self.p->val); aj_mutex_unlock(&self.p->mu);"
	case "sync.Mutex.get":
		body = fmt.Sprintf("aj_mutex_lock(&self.p->mu); %s r = p_f.fn(p_f.env, &self.p->val); aj_mutex_unlock(&self.p->mu); return r;", g.cType(sig.Result))
	case "sync.Mutex.swap":
		body = fmt.Sprintf("aj_mutex_lock(&self.p->mu); %s old = self.p->val; self.p->val = p_v; aj_mutex_unlock(&self.p->mu); return old;", g.cType(sig.Result))
	case "sync..atomic":
		body = fmt.Sprintf("aj_atomic *a = malloc(sizeof *a); aj_hdr_init(&a->hdr); __atomic_store_n(&a->v, p_v, __ATOMIC_SEQ_CST); return (%s){ a };", g.cType(sig.Result))
	case "sync.AtomicInt.load":
		body = "return __atomic_load_n(&self.p->v, __ATOMIC_SEQ_CST);"
	case "sync.AtomicInt.store":
		body = "__atomic_store_n(&self.p->v, p_v, __ATOMIC_SEQ_CST);"
	case "sync.AtomicInt.add":
		body = "return __atomic_add_fetch(&self.p->v, p_d, __ATOMIC_SEQ_CST);"
	case "sync.AtomicInt.compare_swap":
		body = "aj_int e = p_expected; return __atomic_compare_exchange_n(&self.p->v, &e, p_desired, false, __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST);"
	case "sync..wait_group":
		body = fmt.Sprintf("return (%s){ aj_wg_new() };", g.cType(sig.Result))
	case "sync.WaitGroup.add":
		body = "aj_wg_add(self.p, p_n);"
	case "sync.WaitGroup.done":
		body = "aj_wg_add(self.p, -1);"
	case "sync.WaitGroup.wait":
		body = "aj_wg_wait(self.p);"
	case "hash..fnv64":
		body = "return aj_rt_fnv64(p_s);"
	case "hash..of":
		body = fmt.Sprintf("return (aj_u64)%s(&p_x);", g.hashFn(sig.Params[0].Type))
	case "net.Conn.read":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("aj_string s; int e = aj_rt_read(self.fd, p_max, &s, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "net.Conn.write":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_write(self.fd, p_data, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "net.Conn.close":
		body = "if (self.fd >= 0) aj_rt_close(self.fd);\n\tif (self.stop) aj_chan_drop(self.stop);"
	case "net.Conn.close_write":
		body = "aj_rt_close_write(self.fd);"
	case "runtime..collect_cycles":
		body = "aj_collect_cycles();"
	case "runtime..stack_remaining":
		body = "return aj_stack_remaining();"
	case "runtime..with_stack":
		// The closure crosses the stack switch by address; the trampoline
		// is what runs on the new stack.
		fnT := g.cType(sig.Params[1].Type)
		tramp := g.uniqueName("ajs_with_stack")
		fmt.Fprintf(&g.funcs, "static void %s(void *p) { %s *f = p; f->fn(f->env); }\n", tramp, fnT)
		body = fmt.Sprintf("aj_with_stack(p_bytes, %s, &p_f);", tramp)
	case "runtime..with_stack_get":
		// As with_stack, with the result in a record of this frame.
		fnT := g.cType(sig.Params[1].Type)
		rt := g.cType(sig.Result)
		tramp := g.uniqueName("ajs_with_stack")
		fmt.Fprintf(&g.funcs, "struct %s_args { %s *f; %s r; };\nstatic void %s(void *p) { struct %s_args *a = p; a->r = a->f->fn(a->f->env); }\n", tramp, fnT, rt, tramp, tramp)
		body = fmt.Sprintf("struct %s_args a = { .f = &p_f };\n\taj_with_stack(p_bytes, %s, &a);\n\treturn a.r;", tramp, tramp)
	case "runtime..live_boxes":
		body = "return __atomic_load_n(&aj_live_boxes, __ATOMIC_RELAXED);"
	case "runtime..start_cpu_profile", "runtime..write_heap_profile":
		rt := sig.Result.(*types.Named)
		cfn := map[string]string{"start_cpu_profile": "aj_prof_cpu_start", "write_heap_profile": "aj_prof_heap_write"}[fn.Name()]
		body = fmt.Sprintf("int e = %s(aj_str_data(p_path), p_path.len);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", cfn, g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "runtime..stop_cpu_profile":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_prof_cpu_stop();\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "runtime..dump_tasks":
		body = "aj_dump_tasks();"
	case "ffi..as_ptr":
		body = fmt.Sprintf("return (%s)p_p;", g.cType(sig.Result))
	case "ffi..as_void":
		body = "return (void *)p_p;"
	case "ffi..to_cstring":
		body = fmt.Sprintf("%s c; c.p = malloc(p_s.len + 1); memcpy(c.p, aj_str_data(p_s), p_s.len); c.p[p_s.len] = 0; return c;", g.cType(sig.Result))
	case "ffi..from_cstring":
		body = "return aj_str_from((const char *)p_p, strlen((const char *)p_p));"
	case "ffi..string_from":
		body = "return aj_str_from((const char *)p_p, p_n);"
	case "ffi..string_data":
		body = "return (void *)aj_str_data(p_s);"
	case "ffi.cstring.ptr":
		body = fmt.Sprintf("return (%s)self.p;", g.cType(sig.Result))
	case "strings..index":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("aj_offset i = aj_str_index(p_s, p_sub);\n\tif (i < 0) return (%s){ .tag = 1 };\n\treturn (%s){ .tag = 0, .u.v_Some = { ._0 = (aj_size)i } };", rt, rt)
	case "strings..contains":
		body = "return aj_str_index(p_s, p_sub) >= 0;"
	case "strings..starts_with":
		body = "return p_prefix.len <= p_s.len && memcmp(aj_str_data(p_s), aj_str_data(p_prefix), p_prefix.len) == 0;"
	case "strings..ends_with":
		body = "return p_suffix.len <= p_s.len && memcmp(aj_str_data(p_s) + p_s.len - p_suffix.len, aj_str_data(p_suffix), p_suffix.len) == 0;"
	case "strings..split":
		// An empty separator occurs before every byte, so the pieces are
		// the bytes of s; there is no piece for the end of the string.
		rt := g.cType(sig.Result)
		body = fmt.Sprintf(`%s out = { NULL, 0, 0 };
	aj_size start = 0;
	if (p_sep.len == 0) {
		for (; start < p_s.len; start++) {
			if (out.len == out.cap) aj_list_grow((aj_list_raw *)&out, sizeof(aj_string));
			out.items[out.len++] = aj_str_copy(aj_str_slice(p_s, start, start + 1));
		}
		return out;
	}
	for (;;) {
		aj_offset rel = aj_str_index(aj_str_slice(p_s, start, p_s.len), p_sep);
		aj_size end = rel < 0 ? p_s.len : start + (aj_size)rel;
		if (out.len == out.cap) aj_list_grow((aj_list_raw *)&out, sizeof(aj_string));
		out.items[out.len++] = aj_str_copy(aj_str_slice(p_s, start, end));
		if (rel < 0) break;
		start = end + p_sep.len;
	}
	return out;`, rt)
	case "strings..join":
		body = `aj_sb sb = aj_sb_new();
	for (aj_size i = 0; i < p_parts.len; i++) {
		if (i > 0) aj_sb_push_str(&sb, p_sep);
		aj_sb_push_str(&sb, p_parts.items[i]);
	}
	return aj_sb_into_string(&sb);`
	case "strings..trim_space":
		body = `aj_size lo = 0, hi = p_s.len;
	const char *d = aj_str_data(p_s);
	while (lo < hi && aj_is_space(d[lo])) lo++;
	while (hi > lo && aj_is_space(d[hi - 1])) hi--;
	return aj_str_copy(aj_str_slice(p_s, lo, hi));`
	case "strings..replace":
		body = `aj_sb sb = aj_sb_new();
	aj_size start = 0;
	if (p_old.len == 0) {
		// The empty string occurs before every byte and at the end.
		for (; start < p_s.len; start++) {
			aj_sb_push_str(&sb, p_new);
			aj_sb_push_bytes(&sb, aj_str_data(p_s) + start, 1);
		}
		aj_sb_push_str(&sb, p_new);
		return aj_sb_into_string(&sb);
	}
	for (;;) {
		aj_offset rel = aj_str_index(aj_str_slice(p_s, start, p_s.len), p_old);
		if (rel < 0) { aj_sb_push_str(&sb, aj_str_slice(p_s, start, p_s.len)); break; }
		aj_sb_push_str(&sb, aj_str_slice(p_s, start, start + (aj_size)rel));
		aj_sb_push_str(&sb, p_new);
		start += (aj_size)rel + p_old.len;
	}
	return aj_sb_into_string(&sb);`
	case "strings..to_bytes":
		body = "return aj_str_copy(p_s);"
	case "strings..from_bytes":
		body = "return aj_str_copy(p_b);"
	case "strings..ascii_upper", "strings..ascii_lower":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("%s r;\n\tr.tag = !aj_str_case_ascii(p_s, %v, &r.u.v_Some._0);\n\treturn r;", rt, fn.Name() == "ascii_upper")
	case "strings..repeat":
		body = `aj_sb sb = aj_sb_new();
	for (aj_size i = 0; i < p_n; i++) aj_sb_push_str(&sb, p_s);
	return aj_sb_into_string(&sb);`
	case "strings..parse_int_base":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("aj_int v;\n\tif (aj_rt_parse_int_base(p_s, p_base, &v)) return (%s){ .tag = 0, .u.v_Some = { ._0 = v } };\n\treturn (%s){ .tag = 1 };", rt, rt)
	case "strings..parse_float":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("aj_f64 v;\n\tif (aj_rt_parse_float(p_s, &v)) return (%s){ .tag = 0, .u.v_Some = { ._0 = v } };\n\treturn (%s){ .tag = 1 };", rt, rt)
	case "strings..parse_int":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("aj_int v;\n\tif (aj_rt_parse_int(p_s, &v)) return (%s){ .tag = 0, .u.v_Some = { ._0 = v } };\n\treturn (%s){ .tag = 1 };", rt, rt)
	case "os..create":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = aj_rt_create(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = (%s){ fd } } };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.cType(rt.Args[0]))
	case "os.File.write":
		rt := sig.Result.(*types.Named)
		// As a connection's write: a pipe or socket that is full parks
		// the task and watches the stop channel.
		body = fmt.Sprintf("int e = aj_rt_write(self.fd, p_data, self.stop);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..read_file":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = aj_rt_open(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\taj_string s; e = aj_rt_read_all(fd, &s, NULL); aj_rt_close(fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0, .u.v_Ok = { ._0 = s } };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..write_file":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int fd; int e = aj_rt_create(p_path, &fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\te = aj_rt_write_all(fd, p_data); aj_rt_close(fd);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };",
			g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..remove":
		rt := sig.Result.(*types.Named)
		body = fmt.Sprintf("int e = aj_rt_remove(p_path);\n\tif (e != 0) return (%s){ .tag = 1, .u.v_Err = { ._0 = %s } };\n\treturn (%s){ .tag = 0 };", g.cType(rt), g.ioError(rt.Args[1], "e"), g.cType(rt))
	case "os..env":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("aj_string v;\n\tif (aj_rt_getenv(p_name, &v)) return (%s){ .tag = 0, .u.v_Some = { ._0 = v } };\n\treturn (%s){ .tag = 1 };", rt, rt)
	case "os..exit":
		body = "aj_exit((int)p_code);"
	case "math..sqrt", "math..floor", "math..ceil", "math..round", "math..sin", "math..cos", "math..tan", "math..exp", "math..log", "math..log2",
		"math..trunc", "math..cbrt", "math..asin", "math..acos", "math..atan", "math..sinh", "math..cosh", "math..tanh", "math..log10", "math..exp2":
		body = fmt.Sprintf("return %s(p_x);", fn.Name())
	case "io..temporary":
		body = "return aj_rt_errno_temporary((int)p_code);"
	case "io..describe":
		body = "const char *m = aj_rt_strerror((int)p_code);\n\treturn aj_str_from(m, strlen(m));"
	case "math..hypot":
		body = "return hypot(p_x, p_y);"
	case "math..fmod":
		body = "return fmod(p_x, p_y);"
	case "math..popcount":
		body = "return __builtin_popcountll(p_x);"
	case "math..leading_zeros":
		body = "return p_x == 0 ? 64 : __builtin_clzll(p_x);"
	case "math..trailing_zeros":
		body = "return p_x == 0 ? 64 : __builtin_ctzll(p_x);"
	case "time..local_offset":
		body = "return aj_rt_local_offset(p_unix);"
	case "math..abs":
		body = "return fabs(p_x);"
	case "math..pow", "math..fmin", "math..fmax":
		body = fmt.Sprintf("return %s(p_x, p_y);", fn.Name())
	case "math..atan2":
		body = "return atan2(p_y, p_x);"
	case "math..nan":
		body = "return NAN;"
	case "math..inf":
		body = "return INFINITY;"
	case "time..now":
		body = "return aj_now_ns();"
	case "time..unix_nanos":
		body = "return aj_unix_ns();"
	case "time..sleep_ns":
		body = "aj_sleep_ns(p_ns);"
	case "time..sleep_or_ns":
		body = "return aj_sleep_or(p_ns, p_stop);"
	case "strings..fields":
		body = fmt.Sprintf("return (%s){ aj_str_copy(p_s), 0 };", g.cType(sig.Result))
	case "strings.Fields.next":
		rt := g.cType(sig.Result)
		body = fmt.Sprintf("aj_string out;\n\tif (aj_rt_next_field(self->s, &self->pos, &out)) return (%s){ .tag = 0, .u.v_Some = { ._0 = aj_str_copy(out) } };\n\treturn (%s){ .tag = 1 };", rt, rt)
		// A loop that discards the element (for _ in fields) advances
		// without the copy and the drop of each field (skipsElements).
		fmt.Fprintf(&g.protos, "static bool %s_skip(%s *self);\n", inst.name, g.cType(sig.Recv.Type))
		fmt.Fprintf(&g.funcs, "static bool %s_skip(%s *self) { aj_string out; return aj_rt_next_field(self->s, &self->pos, &out); }\n\n", inst.name, g.cType(sig.Recv.Type))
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
	return fmt.Sprintf("aj_size i_ = (aj_size)%s(&%s) & (%s.cap - 1);\n\twhile (%s.used[i_] && !%s(&%s.ents[i_].key, &%s)) i_ = (i_ + 1) & (%s.cap - 1);",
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
	name := g.uniqueName("ajh_mapat_" + g.mangle(mapT))
	g.helpers[key] = name
	mt, kt, vt := g.cType(mapT), g.cType(mapT.Args[0]), g.cType(mapT.Args[1])
	fmt.Fprintf(&g.protos, "static %s *%s(%s *self, %s const *k);\n", vt, name, mt, kt)
	probe := strings.Replace(g.mapProbe(mapT, "(*self)", "(*k)"), "\n\t", "\n\t\t", -1)
	fmt.Fprintf(&g.funcs, "static %s *%s(%s *self, %s const *k) {\n\tif (self->cap != 0) {\n\t\t%s\n\t\tif (self->used[i_]) return &self->ents[i_].val;\n\t}\n\taj_panic_cstr(\"key not found\");\n}\n\n", vt, name, mt, kt, probe)
	return name
}

// mapGrow returns C code making room for one more entry in *self: the
// table doubles at three quarters full, rehashing by moving entries.
func (g *Gen) mapGrow(mapT *types.Named) string {
	ent := g.cType(mapT) + "_ent"
	var sb strings.Builder
	fmt.Fprintf(&sb, "if ((self->len + 1) * 4 > self->cap * 3) {\n\t\taj_size ncap = self->cap ? self->cap * 2 : 8;\n\t\t%s *old = self->ents; uint8_t *oused = self->used; aj_size ocap = self->cap;\n\t\tself->ents = malloc(ncap * sizeof(%s)); self->used = calloc(ncap, 1); self->cap = ncap;\n", ent, ent)
	fmt.Fprintf(&sb, "\t\tfor (aj_size j_ = 0; j_ < ocap; j_++) { if (!oused[j_]) continue; aj_size i_ = (aj_size)%s(&old[j_].key) & (ncap - 1); while (self->used[i_]) i_ = (i_ + 1) & (ncap - 1); self->ents[i_] = old[j_]; self->used[i_] = 1; }\n\t\tfree(old); free(oused);\n\t}\n", g.hashFn(mapT.Args[0]))
	return sb.String()
}

func (g *Gen) mapInsertBody(inst *fnInst) string {
	mapT := inst.sig.Recv.Type.(*types.Named)
	kt, vt := mapT.Args[0], mapT.Args[1]
	var sb strings.Builder
	sb.WriteString(g.mapGrow(mapT))
	sb.WriteString("\t" + g.mapProbe(mapT, "(*self)", "p_k") + "\n")
	fmt.Fprintf(&sb, "\tif (self->used[i_]) { %s %s self->ents[i_].val = p_v; return; }\n", g.dropStmt(vt, "self->ents[i_].val"), g.dropStmt(kt, "p_k"))
	sb.WriteString("\tself->used[i_] = 1; self->ents[i_].key = p_k; self->ents[i_].val = p_v; self->len++;")
	return sb.String()
}

func (g *Gen) mapRemoveBody(inst *fnInst) string {
	mapT := inst.sig.Recv.Type.(*types.Named)
	kt := mapT.Args[0]
	ent := g.cType(mapT) + "_ent"
	// Remove by rehashing the cluster after the hole, so probing stays valid.
	return fmt.Sprintf(`if (self->cap == 0) return %s;
	%s
	if (!self->used[i_]) return %s;
	%s v = self->ents[i_].val;
	%s
	self->used[i_] = 0;
	self->len--;
	aj_size j_ = (i_ + 1) & (self->cap - 1);
	while (self->used[j_]) {
		%s e_ = self->ents[j_];
		self->used[j_] = 0;
		aj_size k_ = (aj_size)%s(&e_.key) & (self->cap - 1);
		while (self->used[k_]) k_ = (k_ + 1) & (self->cap - 1);
		self->ents[k_] = e_; self->used[k_] = 1;
		j_ = (j_ + 1) & (self->cap - 1);
	}
	return %s;`,
		g.optNone(inst.sig.Result), strings.Replace(g.mapProbe(mapT, "(*self)", "p_k"), "self.", "self->", -1), g.optNone(inst.sig.Result), g.cType(mapT.Args[1]), g.dropStmt(kt, "self->ents[i_].key"), ent, g.hashFn(kt), g.optSome(inst.sig.Result, "v"))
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
	// The wrapper box: a message and a cause.
	wrapT := g.uniqueName("ajt_wrapped_" + g.mangle(fromT))
	fmt.Fprintf(&g.pre, "typedef struct %s %s;\n", wrapT, wrapT)
	fmt.Fprintf(&g.typeDefs, "struct %s { aj_hdr hdr; aj_string msg; %s cause; };\n", wrapT, ifaceC)
	wvt := g.uniqueName("ajv_wrapped_" + g.mangle(fromT))
	fmt.Fprintf(&g.funcs, `static void %s_drop(aj_hdr *h) { %s *w = (%s *)h; aj_str_drop(w->msg); if (aj_dec(w->cause.box)) w->cause.vt->drop(w->cause.box); free(w); }
static aj_string %s_message(aj_hdr *h) { %s *w = (%s *)h; aj_string c = w->cause.vt->m_message(w->cause.box); aj_sb sb = aj_sb_new(); aj_sb_push_str(&sb, w->msg); aj_sb_push_cstr(&sb, ": "); aj_sb_push_str(&sb, c); aj_str_drop(c); return aj_sb_into_string(&sb); }
static const struct %s_vt %s = { %s_drop, %s_message };

`, wvt, wrapT, wrapT, wvt, wrapT, wrapT, ifaceC, wvt, wvt, wvt)
	fmt.Fprintf(&g.protos, "static const struct %s_vt %s;\n", ifaceC, wvt)
	if boxed {
		return fmt.Sprintf(`if (self.tag == 0) return (%s){ .tag = 0, .u.v_Ok = { ._0 = self.u.v_Ok._0 } };
	%s *w = malloc(sizeof *w); aj_hdr_init(&w->hdr); w->msg = aj_str_copy(p_msg); w->cause = self.u.v_Err._0;
	return (%s){ .tag = 1, .u.v_Err = { ._0 = (%s){ &w->hdr, &%s } } };`,
			g.cType(rt), wrapT, g.cType(rt), ifaceC, wvt)
	}
	return fmt.Sprintf(`if (self.tag == 0) return (%s){ .tag = 0, .u.v_Ok = { ._0 = self.u.v_Ok._0 } };
	%s *b = malloc(sizeof *b); aj_hdr_init(&b->hdr); b->val = self.u.v_Err._0;
	%s *w = malloc(sizeof *w); aj_hdr_init(&w->hdr); w->msg = aj_str_copy(p_msg); w->cause = (%s){ &b->hdr, &%s };
	return (%s){ .tag = 1, .u.v_Err = { ._0 = (%s){ &w->hdr, &%s } } };`,
		g.cType(rt), box, wrapT, ifaceC, vt, g.cType(rt), ifaceC, wvt)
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
		name = g.uniqueName("ajh_ioerror_" + g.mangle(n))
		g.helpers[key] = name
		ct := g.cType(n)
		fmt.Fprintf(&g.protos, "static %s %s(int e);\n", ct, name)
		fmt.Fprintf(&g.funcs, "static %s %s(int e) {\n\t%s r;\n\tmemset(&r, 0, sizeof r);\n\tr = %s;\n\treturn r;\n}\n\n", ct, name, ct, g.ioErrorExpr(n, "e"))
	}
	return name + "(" + errnoVar + ")"
}

// ioErrorExpr is the io.Error of errno value errnoVar, as one C
// expression.
func (g *Gen) ioErrorExpr(t types.Type, errnoVar string) string {
	n, ok := t.(*types.Named)
	if !ok {
		g.unsupported("io.Error layout")
		return "0"
	}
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
	return fmt.Sprintf("(%s == ENOENT ? (%s){ .tag = %d } : (%s == EACCES || %s == EPERM) ? (%s){ .tag = %d } : %s == ECANCELED ? (%s){ .tag = %d } : (%s){ .tag = %d, .u.v_Other = { .m_code = (aj_int)%s } })",
		errnoVar, ct, notFound, errnoVar, errnoVar, ct, perm, errnoVar, ct, cancelled, ct, other, errnoVar)
}
