// csv: query a CSV file and print the answer in aligned columns.
//
//   csv FILE [--select a,b] [--where col=value] [--sort col] [--desc]
//            [--count-by col]
//   csv selftest   run queries over a built-in table, bad input included
//
// The file is read as RFC 4180: a field may be quoted, a quoted field
// may hold commas, line breaks and doubled quotes, and every record
// has as many fields as the first, which names the columns. The steps
// run in a fixed order: --where keeps rows, --count-by replaces them
// with one row per value and its count, --sort orders them, --select
// picks columns. A column whose cells are all numbers sorts and
// compares as numbers and is aligned to the right.
import "flag"
import "io"
import "os"
import "strings"

enum CsvError {
    Io(io.Error)
    Usage(flag.Error)
    OpenQuote(line: size)
    StrayQuote(line: size)
    AfterQuote(line: size)
    Ragged(record: size, want: size, got: size)
    Empty
    NoColumn(name: string)
    BadFilter(text: string)
}

fn (e: CsvError) message() -> string {
    return match e {
        Io(err)                   => f"cannot read the file: {err.message()}"
        Usage(err)                => err.message()
        OpenQuote(line)           => f"line {line}: a quoted field is never closed"
        StrayQuote(line)          => f"line {line}: a quote inside a field that is not quoted"
        AfterQuote(line)          => f"line {line}: text after a closing quote"
        Ragged(record, want, got) => f"record {record}: the field count is {got}, the header's is {want}"
        Empty                     => "no header line"
        NoColumn(name)            => f"there is no column {name}"
        BadFilter(text)           => f"--where wants col=value, not {text}"
    }
}

struct Table {
    header: List[string]
    rows: List[List[string]]
}

// ---- reading

// records cuts the text into records of fields.
fn records(text: string) -> Result[List[List[string]], CsvError] {
    var out = List[List[string]]()
    var row = List[string]()
    var field = strbuf()
    var quoted = false
    var closed = false
    var line: size = 1
    var opened: size = 0
    var i: size = 0
    while i < text.len() {
        let c = text[i]
        i += 1
        if quoted {
            if c != '"' {
                if c == '\n' { line += 1 }
                field.push_byte(c)
            } else if i < text.len() && text[i] == '"' {
                field.push_byte('"')
                i += 1
            } else {
                quoted = false
                closed = true
            }
            continue
        }
        match c {
            '"'  => {
                if closed { return Err(CsvError.AfterQuote(line)) }
                if field.len() > 0 { return Err(CsvError.StrayQuote(line)) }
                quoted = true
                opened = line
            }
            ','  => {
                row.push(field.into_string())
                field = strbuf()
                closed = false
            }
            '\n' => {
                row.push(field.into_string())
                field = strbuf()
                closed = false
                out.push(row)
                row = List[string]()
                line += 1
            }
            '\r' => {
                if i >= text.len() || text[i] != '\n' { field.push_byte(c) }
            }
            _    => {
                if closed { return Err(CsvError.AfterQuote(line)) }
                field.push_byte(c)
            }
        }
    }
    if quoted { return Err(CsvError.OpenQuote(opened)) }
    if closed || field.len() > 0 || row.len() > 0 {
        row.push(field.into_string())
        out.push(row)
    }
    return Ok(out)
}

fn parse(text: string) -> Result[Table, CsvError] {
    var all = records(text)?
    if all.len() == 0 { return Err(CsvError.Empty) }
    let header = all.remove(0)
    for i in 0..all.len() {
        let got = (all.get(i) or break).len()
        if got != header.len() {
            return Err(CsvError.Ragged(record: i + 2, want: header.len(), got: got))
        }
    }
    return Ok(Table{ header: header, rows: all })
}

// ---- columns

fn (t: Table) column(name: string) -> Result[size, CsvError] {
    for i in 0..t.header.len() {
        if (t.header.get(i) or "") == name { return Ok(i) }
    }
    return Err(CsvError.NoColumn(name.copy()))
}

fn cell(row: List[string], col: size) -> borrow string {
    return row.get(col) or ""
}

// numeric says every cell of the column that is not empty is a number,
// and that there is one.
fn (t: Table) numeric(col: size) -> bool {
    var seen = false
    for row in t.rows {
        let s = cell(row, col)
        if s.len() == 0 { continue }
        if let None = strings.parse_float(s) { return false }
        seen = true
    }
    return seen
}

// before orders two cells of a column; an empty cell is before any number.
fn before(a: string, b: string, numeric: bool) -> bool {
    if !numeric { return a < b }
    let x = strings.parse_float(a) or return b.len() > 0
    let y = strings.parse_float(b) or return false
    return x < y
}

fn same(a: string, b: string, numeric: bool) -> bool {
    return !before(a, b, numeric) && !before(b, a, numeric)
}

// ---- the steps of a query

fn filter(t: inout Table, cond: string) -> Result[(), CsvError] {
    let parts = strings.split_n(cond, "=", 2)
    if parts.len() != 2 || (parts.get(0) or "").len() == 0 { return Err(CsvError.BadFilter(cond.copy())) }
    let col = t.column(parts.get(0) or "")?
    let want = parts.get(1) or ""
    let numeric = t.numeric(col)
    var rows = List[List[string]]()
    for row in t.rows {
        if same(cell(row, col), want, numeric) { rows.push(row.copy()) }
    }
    t.rows = rows
    return Ok(())
}

// count_by makes a table of the distinct values of a column, in order
// of first appearance, with the number of rows holding each.
fn count_by(t: Table, name: string) -> Result[Table, CsvError] {
    let col = t.column(name)?
    var counts = Map[string, int]()
    var order = List[string]()
    for row in t.rows {
        let key = cell(row, col)
        if !counts.update(key, fn(n) { n += 1 }) {
            order.push(key.copy())
            counts[key.copy()] = 1
        }
    }
    var rows = List[List[string]]()
    for key in order {
        var row = List[string]()
        row.push(key.copy())
        row.push(f"{counts.get(key) or 0}")
        rows.push(row)
    }
    var header = List[string]()
    header.push(name.copy())
    header.push("count")
    return Ok(Table{ header: header, rows: rows })
}

// sort orders the rows by a column. Rows that tie keep their order,
// descending too.
fn sort(t: inout Table, name: string, desc: bool) -> Result[(), CsvError] {
    let col = t.column(name)?
    let numeric = t.numeric(col)
    var order = List[size]()
    for i in 0..t.rows.len() { order.push(i) }
    order.sort(fn(i, j) {
        let a = cell(t.rows.get(i) or panic("csv: row index"), col)
        let b = cell(t.rows.get(j) or panic("csv: row index"), col)
        if same(a, b, numeric) { return i < j }
        return before(a, b, numeric) != desc
    })
    var rows = List[List[string]]()
    for i in order { rows.push((t.rows.get(i) or panic("csv: row index")).copy()) }
    t.rows = rows
    return Ok(())
}

fn pick(t: Table, names: string) -> Result[Table, CsvError] {
    var cols = List[size]()
    var header = List[string]()
    for name in strings.split(names, ",") {
        cols.push(t.column(strings.trim_space(name))?)
        header.push(strings.trim_space(name))
    }
    var rows = List[List[string]]()
    for row in t.rows {
        var picked = List[string]()
        for c in cols { picked.push(cell(row, c).copy()) }
        rows.push(picked)
    }
    return Ok(Table{ header: header, rows: rows })
}

// ---- printing

// shown is a cell on one line: a line break in it is written \n.
fn shown(s: string) -> string {
    return strings.replace(strings.replace(s, "\r", ""), "\n", "\\n")
}

fn render(t: Table) -> string {
    var widths = List[size]()
    var right = List[bool]()
    for c in 0..t.header.len() {
        var w = strings.rune_count(t.header.get(c) or "")
        for row in t.rows {
            let n = strings.rune_count(shown(cell(row, c)))
            if n > w { w = n }
        }
        widths.push(w)
        right.push(t.numeric(c))
    }
    var out = strbuf()
    var rule = List[string]()
    for w in widths { rule.push(strings.repeat("-", w)) }
    render_row(&out, t.header, widths, right)
    render_row(&out, rule, widths, right)
    for row in t.rows { render_row(&out, row, widths, right) }
    out.push(f"({t.rows.len()} row{if t.rows.len() == 1 { "" } else { "s" }})\n")
    return out.into_string()
}

fn render_row(out: inout strbuf, row: List[string], widths: List[size], right: List[bool]) {
    var parts = List[string]()
    for c in 0..row.len() {
        let w = widths.get(c) or 0
        let s = shown(cell(row, c))
        let pad = strings.repeat(" ", w - strings.rune_count(s))
        parts.push(if right.get(c) or false { pad + s } else { s + pad })
    }
    out.push(strings.trim_right(strings.join(parts, "  "), " "))
    out.push("\n")
}

// ---- the command line

fn declare() -> flag.Flags {
    var f = flag.set("csv", "query a CSV file: csv FILE [flags]")
    f.string("select", "s", "", "columns to print, separated by commas")
    f.string("where", "w", "", "keep the rows where col=value")
    f.string("sort", "o", "", "order the rows by this column")
    f.bool("desc", "d", "largest first")
    f.string("count-by", "c", "", "count the rows for each value of this column")
    return f
}

// query runs the steps the flags ask for over the text of a file.
fn query(f: flag.Flags, text: string) -> Result[string, CsvError] {
    var t = parse(text)?
    if f.get_string("where").len() > 0 { filter(&t, f.get_string("where"))? }
    if f.get_string("count-by").len() > 0 { t = count_by(t, f.get_string("count-by"))? }
    if f.get_string("sort").len() > 0 { sort(&t, f.get_string("sort"), f.get_bool("desc"))? }
    if f.get_string("select").len() > 0 { t = pick(t, f.get_string("select"))? }
    return Ok(render(t))
}

fn try_line(line: string, text: string) -> Result[string, CsvError] {
    var f = declare()
    f.parse(strings.split(line, " "))?
    return query(f, text)
}

fn selftest() {
    let crew = "name,role,age,city,note\nAda,engineer,36,London,\"wrote \"\"the\"\" notes\"\nGrace,admiral,85,\"Arlington, VA\",\nLinus,engineer,54,Portland,\"two\nlines\"\r\nMargaret,engineer,9,Boston,\nÉmile,mathematician,,Paris,\"\"\nKen,engineer,81,\"Berkeley\",unix\n"
    let queries = [
        "csv",
        "csv --sort age",
        "csv --sort age --desc --select name,age",
        "csv --sort name --select name,city",
        "csv --where role=engineer --sort city --select city,name",
        "csv --where age=9.0",
        "csv --count-by role",
        "csv --count-by role --sort count --desc",
        "csv --where city=Paris --select note,name",
        "csv --where name=Nobody",
        "csv --select name,rank",
        "csv --where role",
        "csv --sort",
        "csv --limit 3",
    ]
    for q in queries {
        print(f"$ {q}")
        match try_line(q, crew) {
            Ok(text) => print(strings.trim_right(text, "\n"))
            Err(e)   => print(f"csv: {e.message()}")
        }
    }
    let broken = [
        "a,b\n1,\"open\n2,3\n",
        "a,b\n1,x\"y\n",
        "a,b\n\"x\"y,2\n",
        "a,b\n1,2\n3\n4,5\n",
        "",
        "a,b\r\n\"1\"\"\",\"\"\"2\"\r\n",
    ]
    for text in broken {
        print(f"$ csv < [{shown(strings.replace(text, "\r", "\\r"))}]")
        match try_line("csv", text) {
            Ok(out) => print(strings.trim_right(out, "\n"))
            Err(e)  => print(f"csv: {e.message()}")
        }
    }
}

fn run(args: List[string]) -> Result[string, CsvError] {
    var f = declare()
    f.parse(args)?
    if f.rest().len() != 1 { return Err(CsvError.Usage(flag.Error.Help)) }
    return query(f, os.read_file(f.rest().get(0) or "")?)
}

fn main() {
    let args = os.args()
    if args.len() == 2 && (args.get(1) or "") == "selftest" {
        selftest()
        return
    }
    match run(args) {
        Ok(text)         => { discard os.stdout().write(text) }
        Err(Usage(Help)) => {
            eprint(declare().usage())
            os.exit(2)
        }
        Err(Usage(e))    => {
            eprint(f"csv: {e.message()}")
            os.exit(2)
        }
        Err(e)           => {
            eprint(f"csv: {e.message()}")
            os.exit(1)
        }
    }
}
