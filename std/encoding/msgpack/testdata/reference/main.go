// Command reference writes the MessagePack bytes that
// std/encoding/msgpack's typed tests read: kloset-shaped structs
// encoded by github.com/vmihailenco/msgpack/v5, the version kloset
// pins, with its defaults, as kloset calls msgpack.Marshal.
//
//	cd std/encoding/msgpack/testdata/reference && GOTOOLCHAIN=local go run . .
//
// Each value is written to NAME.msgpack in the directory given.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/vmihailenco/msgpack/v5"
)

type MAC [32]byte

type UUID [16]byte

// FileInfo is shaped as kloset's objects.FileInfo.
type FileInfo struct {
	Name    string    `msgpack:"name"`
	Size    int64     `msgpack:"size"`
	Mode    uint32    `msgpack:"mode"`
	ModTime time.Time `msgpack:"mod_time"`
	Dev     uint64    `msgpack:"dev"`
	Ino     uint64    `msgpack:"ino"`
	Uid     uint64    `msgpack:"uid"`
	Gid     uint64    `msgpack:"gid"`
	Nlink   uint16    `msgpack:"nlink"`
}

// Entry is shaped as kloset's snapshot/vfs.Entry.
type Entry struct {
	Version       uint32   `msgpack:"version"`
	ParentPath    string   `msgpack:"parent_path"`
	FileInfo      FileInfo `msgpack:"file_info"`
	SymlinkTarget string   `msgpack:"symlink_target,omitempty"`
	Object        []byte   `msgpack:"object,omitempty"`
	ContentType   string   `msgpack:"content_type,omitempty"`
	Entropy       float64  `msgpack:"entropy,omitempty"`
	Chunks        uint64   `msgpack:"chunks,omitempty"`
	Tags          []string `msgpack:"tags,omitempty"`
	Hidden        string   `msgpack:"-"`
}

type Identity struct {
	Identifier UUID   `msgpack:"identifier"`
	PublicKey  []byte `msgpack:"public_key"`
}

// Header is shaped as kloset's snapshot/header.Header.
type Header struct {
	Version    uint32        `msgpack:"version"`
	Identifier MAC           `msgpack:"identifier"`
	Timestamp  time.Time     `msgpack:"timestamp"`
	Duration   time.Duration `msgpack:"duration"`
	Identity   Identity      `msgpack:"identity"`
	Name       string        `msgpack:"name"`
	Tags       []string      `msgpack:"tags"`
}

// Chunk and Object are shaped as kloset's objects.Chunk and Object.
type Chunk struct {
	Version    uint32  `msgpack:"version"`
	ContentMAC MAC     `msgpack:"contentMAC"`
	Length     uint32  `msgpack:"length"`
	Entropy    float64 `msgpack:"entropy"`
	Flags      uint32  `msgpack:"flags"`
}

type Object struct {
	Version     uint32  `msgpack:"version"`
	ContentMAC  MAC     `msgpack:"contentMAC"`
	Chunks      []Chunk `msgpack:"chunks"`
	ContentType string  `msgpack:"content_type,omitempty"`
	Entropy     float64 `msgpack:"entropy,omitempty"`
	Flags       uint32  `msgpack:"flags"`
}

// Node is shaped as kloset's btree.Node[string, MAC, uint64].
type Node struct {
	Version  uint32   `msgpack:"version"`
	Keys     []string `msgpack:"keys"`
	Pointers []MAC    `msgpack:"pointers"`
	Values   []uint64 `msgpack:"values"`
	Prev     *MAC     `msgpack:"prev,omitempty"`
	Next     *MAC     `msgpack:"next,omitempty"`
}

// Widths holds each integer type twice, a small value and a large one,
// for the width each is written at.
type Widths struct {
	I8   int8    `msgpack:"i8"`
	I16  int16   `msgpack:"i16"`
	I32  int32   `msgpack:"i32"`
	I64  int64   `msgpack:"i64"`
	Int  int     `msgpack:"int"`
	U8   uint8   `msgpack:"u8"`
	U16  uint16  `msgpack:"u16"`
	U32  uint32  `msgpack:"u32"`
	U64  uint64  `msgpack:"u64"`
	Uint uint    `msgpack:"uint"`
	N8   int8    `msgpack:"n8"`
	N64  int64   `msgpack:"n64"`
	B32  uint32  `msgpack:"b32"`
	B64  int64   `msgpack:"b64"`
	F32  float32 `msgpack:"f32"`
	F64  float64 `msgpack:"f64"`
}

func mac(b byte) MAC {
	var m MAC
	for i := range m {
		m[i] = b + byte(i)
	}
	return m
}

func main() {
	dir := "."
	if len(os.Args) > 1 {
		dir = os.Args[1]
	}
	when := time.Date(2026, 11, 29, 21, 30, 15, 123456789, time.UTC)
	fi := FileInfo{Name: "notes.txt", Size: 4096, Mode: 0o100644, ModTime: when, Dev: 66306, Ino: 1234567, Uid: 1000, Gid: 1000, Nlink: 1}
	m := mac(0x10)
	next := mac(0x40)
	values := []struct {
		name string
		v    any
	}{
		{"entry_bare", Entry{Version: 0x10000, ParentPath: "/home/ann", FileInfo: fi, Hidden: "not written"}},
		{"entry_full", Entry{Version: 0x10000, ParentPath: "/home/ann", FileInfo: fi, SymlinkTarget: "../x", Object: m[:], ContentType: "text/plain", Entropy: 4.25, Chunks: 3, Tags: []string{"a", "b"}}},
		{"header", Header{Version: 0x10200, Identifier: mac(0x20), Timestamp: when, Duration: 1500 * time.Millisecond, Identity: Identity{Identifier: UUID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, PublicKey: []byte{0xde, 0xad}}, Name: "nightly", Tags: []string{"prod"}}},
		{"object", Object{Version: 0x10000, ContentMAC: mac(0x30), Chunks: []Chunk{{Version: 0x10000, ContentMAC: mac(0x31), Length: 65536, Entropy: 7.5, Flags: 0}, {Version: 0x10000, ContentMAC: mac(0x32), Length: 300, Entropy: 0, Flags: 2}}, Flags: 1}},
		{"node", Node{Version: 0x10000, Keys: []string{"a", "b"}, Pointers: []MAC{mac(0x50)}, Values: []uint64{7, 1 << 40}, Next: &next}},
		{"widths", Widths{I8: 7, I16: 7, I32: 7, I64: 7, Int: 7, U8: 7, U16: 7, U32: 7, U64: 7, Uint: 7, N8: -7, N64: -7, B32: 4000000000, B64: 1 << 40, F32: 1.5, F64: 1.5}},
		{"epoch", time.Unix(0, 0).UTC()},
		{"before_epoch", time.Unix(-1, 5).UTC()},
	}
	for _, c := range values {
		b, err := msgpack.Marshal(c.v)
		if err != nil {
			fmt.Fprintln(os.Stderr, c.name, err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(dir, c.name+".msgpack"), b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}
