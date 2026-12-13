package cgen

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// protobufProto is testdata/protobuf.dx's message M as protoc reads it.
const protobufProto = `syntax = "proto3";
package t;

message Inner {
  int32 a = 1;
  string s = 2;
}

enum Color {
  RED = 0;
  GREEN = 1;
  BLUE = 2;
}

message M {
  int32 i32v = 1;
  int64 i64v = 2;
  uint32 u32v = 3;
  uint64 u64v = 4;
  sint32 s32 = 5;
  sint64 s64 = 6;
  fixed32 f32v = 7;
  fixed64 f64v = 8;
  sfixed32 sf32 = 9;
  sfixed64 sf64 = 10;
  float fl = 11;
  double db = 12;
  bool flag = 13;
  string name = 14;
  bytes blob = 15;
  Color color = 16;
  Inner child = 17;
  optional int64 maybe = 18;
  optional string label = 19;
  Inner sub = 20;
  optional Color shade = 21;
  repeated int32 nums = 22;
  repeated sint64 deltas = 23;
  repeated fixed32 words = 24;
  repeated double reals = 25;
  repeated string names = 26;
  repeated Inner kids = 27;
  repeated Color colors = 28;
  repeated uint64 loose = 29 [packed = false];
  map<string, string> attrs = 30;
  map<string, int64> counts = 31;
  map<int32, Inner> byid = 32;
  map<uint64, string> names_by = 33;
  repeated bool bits = 34;
  repeated float floats = 35;
  map<string, sint32> zz = 36;
  oneof body {
    string text = 37;
    Inner part = 38;
    sint64 delta = 39;
    Color hue = 40;
  }
}
`

// protobufCases are the cases of testdata/protobuf.dx in protoc's text
// format. "maps" is made by protobufMaps.
var protobufCases = []struct{ name, text string }{
	{"empty", ""},
	{"scalars", `i32v: -2147483648 i64v: -9223372036854775808 u32v: 4294967295
u64v: 18446744073709551615 s32: -2147483648 s64: 9223372036854775807
f32v: 3735928559 f64v: 18446744073709551615 sf32: -7 sf64: -9223372036854775808
fl: 1.5 db: -2.25 flag: true name: "h\303\251llo, w\303\266rld" blob: "\000\001\376\377"
color: BLUE child { a: 150 s: "in" }`},
	{"containers", `maybe: 0 label: "" sub {} shade: RED nums: [1, -1, 300]
deltas: [-1, -9223372036854775808] words: [1, 4294967295] reals: [0.5, -0]
names: ["a", ""] kids { a: 1 } kids {} colors: [GREEN, 9] loose: [5, 0]
attrs { key: "k" value: "v" } counts { key: "n" value: -3 }
byid { key: -1 value { a: 2 s: "x" } } names_by { key: 18446744073709551615 value: "max" }
bits: [true, false] floats: [-1] zz { key: "z" value: -2 }`},
	{"maps", protobufMaps()},
	{"oneoftext", `text: ""`},
	{"oneofpart", `part {}`},
	{"oneofdelta", `delta: -1`},
	{"oneofhue", `hue: RED`},
}

func protobufMaps() string {
	var b strings.Builder
	for i := range 20 {
		fmt.Fprintf(&b, "attrs { key: \"key%d\" value: \"value%d\" }\n", i, i)
		fmt.Fprintf(&b, "counts { key: \"c%d\" value: %d }\n", i, i*-1000)
		fmt.Fprintf(&b, "byid { key: %d value { a: %d } }\n", i-10, i)
		fmt.Fprintf(&b, "names_by { key: %d value: \"n%d\" }\n", uint64(i)*1000000007, i)
	}
	return b.String()
}

// TestProtobufInterop holds std/encoding/protobuf to protoc: each case
// encoded by both is the same bytes (but for maps of many entries,
// which protoc writes in an order of its own), reads back as the same
// text, and protoc's bytes decode to what encodes to deox's.
func TestProtobufInterop(t *testing.T) {
	slow(t, "compares std/encoding/protobuf with protoc")
	t.Parallel()
	needCC(t)
	protoc, err := exec.LookPath("protoc")
	if err != nil {
		t.Skip("protoc is not installed")
	}
	src, err := os.ReadFile("testdata/protobuf.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "protobuf.dx", src)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "m.proto"), []byte(protobufProto), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(stdin []byte, name string, args ...string) ([]byte, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Stdin = bytes.NewReader(stdin)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), strings.Join(args, " "), err, stderr.String())
		}
		return out, nil
	}
	text := func(wire []byte) string {
		out, err := run(wire, protoc, "-I.", "--decode=t.M", "m.proto")
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	for _, c := range protobufCases {
		t.Run(c.name, func(t *testing.T) {
			theirs, err := run([]byte(c.text), protoc, "-I.", "--encode=t.M", "m.proto")
			if err != nil {
				t.Fatal(err)
			}
			out, err := run(nil, bin, c.name)
			if err != nil {
				t.Fatal(err)
			}
			out = bytes.TrimSpace(out)
			ours, err := hex.DecodeString(string(out))
			if err != nil {
				t.Fatalf("%s: %v", out, err)
			}
			if c.name != "maps" && !bytes.Equal(ours, theirs) {
				t.Errorf("encoded:\n ours   %x\n protoc %x", ours, theirs)
			}
			if a, b := text(ours), text(theirs); a != b {
				t.Errorf("read back by protoc:\n ours:\n%s\n protoc's:\n%s", a, b)
			}
			again, err := run(nil, bin, "decode", hex.EncodeToString(theirs))
			if err != nil {
				t.Fatal(err)
			}
			if again = bytes.TrimSpace(again); string(again) != string(out) {
				t.Errorf("protoc's bytes decoded and encoded again:\n %s\nnot\n %s", again, out)
			}
		})
	}
}

// TestProtobufTagMistakes: a proto tag that is wrong panics, naming the
// field, the first time its struct is encoded or decoded.
func TestProtobufTagMistakes(t *testing.T) {
	t.Parallel()
	needCC(t)
	src, err := os.ReadFile("testdata/protobuf.dx")
	if err != nil {
		t.Fatal(err)
	}
	bin := compile(t, "protobuf.dx", src)
	cases := map[string]string{
		"notag":    `protobuf: field a has no field number: give it one, @tag("proto", "1")`,
		"zigzag":   "protobuf: field a: zigzag is for i32 and i64, and this is u32",
		"twice":    "protobuf: field c has the number 2 of a field before it, a",
		"twicedec": "protobuf: field c has the number 2 of a field before it, a",
		"zero":     `protobuf: field a: the field number in "0" is not 1 to 536870911`,
		"large":    `protobuf: field a: the field number in "536870912" is not 1 to 536870911`,
		"unknown":  `protobuf: field a: "packed" in "1,packed" is not zigzag, fixed or unpacked`,
		"unpacked": "protobuf: field a: unpacked is for a list of numbers, and this is a list of strings",
		"vnotag":   `protobuf: variant B has no field number: give it one, @tag("proto", "1")`,
		"vtwo":     "protobuf: variant A holds 2 values, and a member of a oneof holds one: A(T)",
		"vshared":  "protobuf: variant B has the number 1 of variant A",
		"vzigzag":  "protobuf: variant A: zigzag is for i32 and i64, and this is a string",
		"vfield":   "protobuf: field o, a oneof, has the number 2 of a field before it, a",
		"vnumber":  `protobuf: field o is a oneof, numbered by its variants: tag it @tag("proto", "oneof")`,
		"notoneof": `protobuf: field a: "oneof" is for an Option of an enum that is a protobuf.Oneof`,
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(bin, "tag", name)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Run(); err == nil {
				t.Fatal("no panic")
			}
			if !strings.Contains(stderr.String(), "panic: "+want) {
				t.Errorf("stderr lacks %q:\n%s", want, stderr.String())
			}
		})
	}
}
