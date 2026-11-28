import os
import strings

fn main() {
	n := if os.args.len > 1 { os.args[1].int() } else { 2000000 }
	mut buf := strings.new_builder(16)
	for i in 0 .. n {
		buf.write_string(i.str())
		buf.write_u8(`,`)
	}
	text := buf.str()
	parts := text.split(',')
	mut total := 0
	for p in parts {
		total += p.len
	}
	joined := parts.join(';')
	upper := joined.to_upper()
	mut hits := 0
	for i in 0 .. 100 {
		if upper.contains(';${n - 1 - i};') {
			hits++
		}
	}
	println('${text.len} ${parts.len} ${total} ${joined.len} ${upper.len} ${hits}')
}
