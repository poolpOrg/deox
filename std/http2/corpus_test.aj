// The http2jp/hpack-test-case corpus: header blocks written by a dozen
// other implementations, each with the fields it stands for. The
// corpus is 66 MB and is not in the tree: with
// ALJUNA_HPACK_CORPUS naming a checkout of it, every story of every
// implementation is decoded and compared; with ALJUNA_HPACK_OUT
// naming a directory as well, the stories of raw-data are encoded
// into it, a line of hex per block, for another implementation to
// decode. Without the first the test says so and passes.
import "hex"
import "json"
import "os"
import "strings"

// The fields of one case, in order.
fn case_headers(c: json.Value) -> List[Field] {
    mut out = List[Field]()
    let headers = c.get("headers") or return out
    for i in 0..headers.len() {
        let one = headers.at(i) or break
        match one {
            Object(members) => {
                for (name, value) in members { out.push(Field{ name: name.copy(), value: (value.as_string() or "").copy(), sensitive: false }) }
            }
            _               => { }
        }
    }
    return out
}

fn same_fields(a: List[Field], b: List[Field]) -> bool {
    if a.len() != b.len() { return false }
    for i in 0..a.len() {
        let x = a.get(i) or return false
        let y = b.get(i) or return false
        if x.name != y.name || x.value != y.value { return false }
    }
    return true
}

fn story(path: string) -> json.Value {
    let text = os.read_file(path) or panic("reading " + path)
    return json.parse(text) or panic("parsing " + path)
}

@test fn the_hpack_test_case_corpus_decodes() {
    let root = os.env("ALJUNA_HPACK_CORPUS") or ""
    if root.len() == 0 {
        print("skipped: ALJUNA_HPACK_CORPUS names no checkout of http2jp/hpack-test-case")
        return
    }
    mut dirs = os.list_dir(root) or panic("listing " + root)
    dirs.sort(fn(a, b) => a < b)
    mut implementations = 0
    mut stories = 0
    mut cases = 0
    mut fields: size = 0
    for dir in dirs {
        if dir == "raw-data" || !os.is_dir(root + "/" + dir) { continue }
        mut names = os.list_dir(root + "/" + dir) or panic("listing " + dir)
        names.sort(fn(a, b) => a < b)
        implementations += 1
        for name in names {
            if !strings.ends_with(name, ".json") { continue }
            let s = story(f"{root}/{dir}/{name}")
            let list = s.get("cases") or panic(f"{dir}/{name}: no cases")
            // One connection per story: the table lives across its cases.
            mut d = decoder(4096)
            stories += 1
            for i in 0..list.len() {
                let c = list.at(i) or break
                if let Some(n) = c.get("header_table_size") {
                    // What a SETTINGS frame allowed before this block.
                    d.allow(size(n.as_number() or 4096.0))
                }
                let wire = hex.decode((c.get("wire") or panic("no wire")).as_string() or "") or panic(f"{dir}/{name} case {i}: wire that is not hex")
                let want = case_headers(c)
                let got = match d.decode(wire, 1 << 24) {
                    Ok(got) => got
                    Err(e)  => panic(f"{dir}/{name} case {i}: {e}")
                }
                assert(same_fields(got, want), f"{dir}/{name} case {i}: decoded {got.len()} fields that differ from the story's {want.len()}")
                cases += 1
                fields += got.len()
            }
        }
    }
    print(f"hpack-test-case: {implementations} implementations, {stories} stories, {cases} header blocks, {fields} fields decoded and compared")

    let out = os.env("ALJUNA_HPACK_OUT") or ""
    if out.len() == 0 { return }
    mut raw = os.list_dir(root + "/raw-data") or panic("listing raw-data")
    raw.sort(fn(a, b) => a < b)
    mut encoded = 0
    mut wire_bytes: size = 0
    mut plain_bytes: size = 0
    for name in raw {
        if !strings.ends_with(name, ".json") { continue }
        let s = story(f"{root}/raw-data/{name}")
        let list = s.get("cases") or panic("no cases")
        mut e = encoder(4096)
        mut d = decoder(4096)
        mut lines = List[string]()
        for i in 0..list.len() {
            let want = case_headers(list.at(i) or break)
            let wire = e.encode(want)
            let back = d.decode(wire, 1 << 24) or panic(f"raw-data/{name} case {i}: this decoder refuses this encoder")
            assert(same_fields(back, want), f"raw-data/{name} case {i}: round trip")
            lines.push(hex.encode(wire))
            encoded += 1
            wire_bytes += wire.len()
            for f in want { plain_bytes += f.name.len() + f.value.len() }
        }
        os.write_lines(f"{out}/{name}.hex", lines) or panic("writing " + out)
    }
    print(f"hpack-test-case: {encoded} header blocks of raw-data encoded, {plain_bytes} bytes of names and values in {wire_bytes}")
}
