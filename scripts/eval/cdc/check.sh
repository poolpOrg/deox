#!/bin/sh
# check.sh LANG: grade EVAL_ROOT/runs/LANG/work. Runs the language's clean
# checks, builds cdcdump and compares its output on every public and
# held-out case with the Go library's. Writes check.json and check/*.log.
set -u
lang=$1
: "${EVAL_ROOT:=${TMPDIR:-/tmp}/deox-eval-cdc}"
run=$EVAL_ROOT/runs/$lang
work=$run/work
logs=$run/check
rm -rf "$logs" && mkdir -p "$logs"
PATH="$EVAL_ROOT/bin:$PATH"
export PATH
cd "$work" || exit 1

# step NAME CMD...: run CMD, log it, record ok when it exits 0 and, for the
# format steps, prints nothing.
results=""
step() {
	name=$1; shift
	"$@" > "$logs/$name.log" 2>&1
	rc=$?
	ok=false
	if [ $rc -eq 0 ]; then
		ok=true
		case $name in fmt) [ -s "$logs/$name.log" ] && ok=false ;; esac
	fi
	results="$results\"$name\": $ok, "
}

bin=$logs/cdcdump
case $lang in
deox)
	step fmt deox fmt -l .
	# deox check takes one package: every directory holding a .dx file.
	: > "$logs/check.log"; ckok=true
	for d in $(find . -name '*.dx' -not -path './.deox/*' -exec dirname {} \; | sort -u); do
		echo "== $d" >> "$logs/check.log"
		deox check "$d" >> "$logs/check.log" 2>&1 || ckok=false
	done
	results="$results\"vet\": $ckok, "
	step test deox test ./...
	step build deox build ./cmd/cdcdump -o "$bin"
	ext=dx ;;
rust)
	step fmt cargo fmt --check
	step vet cargo clippy --all-targets -- -D warnings
	step test cargo test
	step build cargo build --release --bin cdcdump
	cp target/release/cdcdump "$bin" 2>/dev/null
	ext=rs ;;
go)
	step fmt gofmt -l .
	step vet go vet ./...
	step test go test ./...
	step build go build -o "$bin" ./cmd/cdcdump
	ext=go ;;
*) echo "unknown language $lang" >&2; exit 2 ;;
esac

# cases SET: compare cdcdump with expected/ on every case of SET.
cases() {
	set=$1; dir=$EVAL_ROOT/.grading/$set; pass=0; total=0
	: > "$logs/$set.fail"
	while read -r id algo flags input; do
		total=$((total + 1))
		[ "$flags" = - ] && flags= || flags=$(echo "$flags" | tr , ' ')
		# shellcheck disable=SC2086
		if perl -e 'alarm 20; exec @ARGV' "$bin" $flags "$algo" "$dir/inputs/$input.bin" 2>/dev/null |
			cmp -s - "$dir/expected/$id.txt"; then
			pass=$((pass + 1))
		else
			echo "$id" >> "$logs/$set.fail"
		fi
	done < "$dir/cases.txt"
	results="$results\"$set\": {\"pass\": $pass, \"total\": $total}, "
}
if [ -x "$bin" ]; then
	cases public
	cases hidden
fi

loc=$(find . -name "*.$ext" -not -path './target/*' -not -path './.deox/*' -exec cat {} + | grep -cv '^[[:space:]]*$')
files=$(find . -name "*.$ext" -not -path './target/*' -not -path './.deox/*' | wc -l | tr -d ' ')
echo "{ $results\"loc\": $loc, \"files\": $files }" | jq . > "$run/check.json"
cat "$run/check.json"
