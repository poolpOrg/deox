#!/bin/sh
# run.sh LANG: one headless agent run porting go-cdc-chunkers to LANG
# (deox, rust or go) in an empty directory, EVAL_ROOT/runs/LANG/work.
# Writes transcript.jsonl (stream-json), meta.json and stderr.log beside it.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
lang=$1
: "${EVAL_ROOT:=${TMPDIR:-/tmp}/deox-eval-cdc}"
: "${CLAUDE:=claude}"
: "${MODEL:=claude-opus-5-5}"
: "${EFFORT:=high}"
: "${BUDGET:=20}"

names="deox=deox rust=Rust go=Go"
LANGNAME=$(echo "$names" | tr ' ' '\n' | sed -n "s/^$lang=//p")
[ -n "$LANGNAME" ] || { echo "unknown language $lang" >&2; exit 2; }

run=$EVAL_ROOT/runs/$lang
[ ! -e "$run" ] || { echo "$run exists; move it away to run again" >&2; exit 1; }
mkdir -p "$run/work"

sed "s|@DOCS@|$EVAL_ROOT/deox-docs|g" "$here/lang/$lang.md" > "$run/notes.txt"
sed -e "/^@LANGNOTES@\$/r $run/notes.txt" -e '/^@LANGNOTES@$/d' \
	-e "s|@REF@|$EVAL_ROOT/ref|g" -e "s|@VECTORS@|$EVAL_ROOT/vectors|g" \
	-e "s|@LANG@|$LANGNAME|g" "$here/prompt.md" > "$run/prompt.txt"
rm "$run/notes.txt"
grep -q 'You are done' "$run/prompt.txt" || { echo "empty prompt" >&2; exit 1; }

dirs="$EVAL_ROOT/ref $EVAL_ROOT/vectors"
[ "$lang" != deox ] || dirs="$dirs $EVAL_ROOT/deox-docs"

start=$(date +%s)
cd "$run/work"
# The prompt goes on stdin: --add-dir and the tool lists take any number
# of values and would swallow a prompt argument.
# shellcheck disable=SC2086
PATH="$EVAL_ROOT/bin:$PATH" "$CLAUDE" -p \
	--output-format stream-json --verbose \
	--model "$MODEL" --effort "$EFFORT" --max-budget-usd "$BUDGET" \
	--no-session-persistence --strict-mcp-config --setting-sources project \
	--permission-mode acceptEdits \
	--allowedTools Bash Read Edit Write Glob Grep TodoWrite \
	--disallowedTools WebFetch WebSearch Agent Task \
	--add-dir $dirs \
	< "$run/prompt.txt" > "$run/transcript.jsonl" 2> "$run/stderr.log" || true
end=$(date +%s)

jq -n --arg lang "$lang" --arg model "$MODEL" --arg effort "$EFFORT" \
	--argjson budget "$BUDGET" --argjson start "$start" --argjson end "$end" \
	--arg claude "$("$CLAUDE" --version)" \
	'{lang: $lang, model: $model, effort: $effort, budget_usd: $budget,
	  claude: $claude, start: $start, wall_s: ($end - $start)}' > "$run/meta.json"
tail -n 1 "$run/transcript.jsonl" | jq '{subtype, is_error, num_turns, total_cost_usd, duration_ms, usage: {input_tokens: .usage.input_tokens, output_tokens: .usage.output_tokens, cache_read: .usage.cache_read_input_tokens, cache_write: .usage.cache_creation_input_tokens}}' || true
