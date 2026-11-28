// Concurrent word counter: a thread per file (V's spawn), the results
// sent on a channel, per-file counts and a total.
import os

struct Result {
	path string
	n    int
	err  string
}

fn count_words(path string) !int {
	text := os.read_file(path)!
	if text.len == 0 {
		return error('empty')
	}
	return text.fields().len
}

fn worker(path string, results chan Result) {
	n := count_words(path) or {
		results <- Result{path, 0, err.msg()}
		return
	}
	results <- Result{path, n, ''}
}

fn main() {
	paths := os.args[1..]
	results := chan Result{cap: paths.len}
	for p in paths {
		spawn worker(p, results)
	}
	mut total := 0
	for _ in paths {
		r := <-results
		if r.err != '' {
			println('${r.path}: ${r.err}')
			continue
		}
		total += r.n
		println('${r.path}: ${r.n}')
	}
	println('total: ${total}')
}
