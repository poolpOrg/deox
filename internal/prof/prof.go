// Package prof reads the profiles an aljunalang program writes
// (ALJUNA_CPUPROFILE, ALJUNA_MEMPROFILE, SPEC §10) and reports on them:
// it is what `aljuna prof` runs. The files are pprof's profile.proto,
// gzip-compressed or not, so anything else that writes that format can
// be read as well; only the fields a report needs are decoded.
package prof

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
)

// MaxSize bounds how much of a profile is read, compressed or not: a
// profile is small, and a file that is not one must not be swallowed
// whole.
const MaxSize = 1 << 30

// ValueType names one of the numbers a sample carries, as "cpu" in
// "nanoseconds".
type ValueType struct {
	Type, Unit string
}

// Frame is one function on a sample's stack.
type Frame struct {
	Func string // in source form: package.function
	File string // empty when the program had no line table
	Line int
}

// Sample is one stack with its values, one per sample type.
type Sample struct {
	Stack  []Frame // innermost first
	Values []int64
}

// Profile is a decoded profile.
type Profile struct {
	SampleTypes   []ValueType
	Samples       []Sample
	PeriodType    ValueType
	Period        int64
	TimeNanos     int64
	DurationNanos int64
	// DefaultType is the sample type the writer suggests reporting,
	// empty when it suggested none.
	DefaultType string
}

// msg is a cursor over one protobuf message.
type msg struct {
	b []byte
}

var errTruncated = errors.New("truncated")

func (m *msg) varint() (uint64, error) {
	var v uint64
	for shift := uint(0); shift < 64; shift += 7 {
		if len(m.b) == 0 {
			return 0, errTruncated
		}
		c := m.b[0]
		m.b = m.b[1:]
		v |= uint64(c&0x7f) << shift
		if c < 0x80 {
			return v, nil
		}
	}
	return 0, errors.New("a varint longer than ten bytes")
}

// field reads the next field: its number, and either its integer value
// or its bytes.
func (m *msg) field() (num int, v uint64, data []byte, err error) {
	key, err := m.varint()
	if err != nil {
		return 0, 0, nil, err
	}
	num = int(key >> 3)
	switch key & 7 {
	case 0:
		v, err = m.varint()
	case 1:
		if len(m.b) < 8 {
			return 0, 0, nil, errTruncated
		}
		m.b = m.b[8:]
	case 2:
		var n uint64
		if n, err = m.varint(); err != nil {
			return 0, 0, nil, err
		}
		if n > uint64(len(m.b)) {
			return 0, 0, nil, errTruncated
		}
		data = m.b[:n]
		m.b = m.b[n:]
	case 5:
		if len(m.b) < 4 {
			return 0, 0, nil, errTruncated
		}
		m.b = m.b[4:]
	default:
		return 0, 0, nil, fmt.Errorf("wire type %d", key&7)
	}
	return num, v, data, err
}

// ints appends a repeated integer field's values: one when it came
// unpacked, all of them when packed.
func ints(dst []uint64, v uint64, data []byte) ([]uint64, error) {
	if data == nil {
		return append(dst, v), nil
	}
	m := msg{data}
	for len(m.b) > 0 {
		x, err := m.varint()
		if err != nil {
			return nil, err
		}
		dst = append(dst, x)
	}
	return dst, nil
}

type rawLine struct {
	fn   uint64
	line int64
}

type rawFunc struct {
	name, file uint64
}

// Parse decodes a profile.
func Parse(data []byte) (*Profile, error) {
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("profile: %w", err)
		}
		data, err = io.ReadAll(io.LimitReader(zr, MaxSize+1))
		if err != nil {
			return nil, fmt.Errorf("profile: %w", err)
		}
		if len(data) > MaxSize {
			return nil, fmt.Errorf("profile: more than %d bytes when decompressed", MaxSize)
		}
	}
	p, err := parse(data)
	if err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	return p, nil
}

func parse(data []byte) (*Profile, error) {
	type rawSample struct {
		locs, values []uint64
	}
	var (
		strs        []string
		sampleTypes [][2]uint64
		samples     []rawSample
		locs        = map[uint64][]rawLine{}
		funcs       = map[uint64]rawFunc{}
		period      [2]uint64
		p           = &Profile{}
		defaultType uint64
	)
	valueType := func(data []byte) (vt [2]uint64, err error) {
		m := msg{data}
		for len(m.b) > 0 {
			num, v, _, err := m.field()
			if err != nil {
				return vt, err
			}
			if num == 1 || num == 2 {
				vt[num-1] = v
			}
		}
		return vt, nil
	}
	top := msg{data}
	for len(top.b) > 0 {
		num, v, sub, err := top.field()
		if err != nil {
			return nil, err
		}
		switch num {
		case 1:
			vt, err := valueType(sub)
			if err != nil {
				return nil, err
			}
			sampleTypes = append(sampleTypes, vt)
		case 2:
			var s rawSample
			m := msg{sub}
			for len(m.b) > 0 {
				num, v, data, err := m.field()
				if err != nil {
					return nil, err
				}
				switch num {
				case 1:
					s.locs, err = ints(s.locs, v, data)
				case 2:
					s.values, err = ints(s.values, v, data)
				}
				if err != nil {
					return nil, err
				}
			}
			samples = append(samples, s)
		case 4:
			var id uint64
			var lines []rawLine
			m := msg{sub}
			for len(m.b) > 0 {
				num, v, data, err := m.field()
				if err != nil {
					return nil, err
				}
				switch num {
				case 1:
					id = v
				case 4:
					var l rawLine
					lm := msg{data}
					for len(lm.b) > 0 {
						num, v, _, err := lm.field()
						if err != nil {
							return nil, err
						}
						switch num {
						case 1:
							l.fn = v
						case 2:
							l.line = int64(v)
						}
					}
					lines = append(lines, l)
				}
			}
			locs[id] = lines
		case 5:
			var id uint64
			var f rawFunc
			m := msg{sub}
			for len(m.b) > 0 {
				num, v, _, err := m.field()
				if err != nil {
					return nil, err
				}
				switch num {
				case 1:
					id = v
				case 2:
					f.name = v
				case 4:
					f.file = v
				}
			}
			funcs[id] = f
		case 6:
			strs = append(strs, string(sub))
		case 9:
			p.TimeNanos = int64(v)
		case 10:
			p.DurationNanos = int64(v)
		case 11:
			if period, err = valueType(sub); err != nil {
				return nil, err
			}
		case 12:
			p.Period = int64(v)
		case 14:
			defaultType = v
		}
	}
	str := func(i uint64) (string, error) {
		if i >= uint64(len(strs)) {
			return "", fmt.Errorf("string %d of a table of %d", i, len(strs))
		}
		return strs[i], nil
	}
	var err error
	for _, vt := range sampleTypes {
		var t ValueType
		if t.Type, err = str(vt[0]); err != nil {
			return nil, err
		}
		if t.Unit, err = str(vt[1]); err != nil {
			return nil, err
		}
		p.SampleTypes = append(p.SampleTypes, t)
	}
	if len(p.SampleTypes) == 0 {
		return nil, errors.New("no sample types: not a pprof profile")
	}
	if len(strs) > 0 {
		if p.PeriodType.Type, err = str(period[0]); err != nil {
			return nil, err
		}
		if p.PeriodType.Unit, err = str(period[1]); err != nil {
			return nil, err
		}
		if p.DefaultType, err = str(defaultType); err != nil {
			return nil, err
		}
	}
	// A location is one frame, or several when calls were inlined
	// there, innermost first.
	frames := map[uint64][]Frame{}
	for id, lines := range locs {
		for _, l := range lines {
			f, ok := funcs[l.fn]
			if !ok {
				return nil, fmt.Errorf("location %d names function %d, which is not in the profile", id, l.fn)
			}
			fr := Frame{Line: int(l.line)}
			if fr.Func, err = str(f.name); err != nil {
				return nil, err
			}
			if fr.File, err = str(f.file); err != nil {
				return nil, err
			}
			frames[id] = append(frames[id], fr)
		}
		if len(lines) == 0 {
			frames[id] = []Frame{{Func: "[unknown]"}}
		}
	}
	for _, rs := range samples {
		if len(rs.values) != len(p.SampleTypes) {
			return nil, fmt.Errorf("a sample with %d values in a profile of %d sample types", len(rs.values), len(p.SampleTypes))
		}
		s := Sample{Values: make([]int64, len(rs.values))}
		for i, v := range rs.values {
			s.Values[i] = int64(v)
		}
		for _, id := range rs.locs {
			fs, ok := frames[id]
			if !ok {
				return nil, fmt.Errorf("a sample names location %d, which is not in the profile", id)
			}
			s.Stack = append(s.Stack, fs...)
		}
		p.Samples = append(p.Samples, s)
	}
	return p, nil
}

// SampleIndex is the index of the sample type called name; with an
// empty name, of the one the profile suggests, or else the last, which
// is the convention (a CPU profile's time, after its count).
func (p *Profile) SampleIndex(name string) (int, error) {
	if name == "" {
		name = p.DefaultType
	}
	if name == "" {
		return len(p.SampleTypes) - 1, nil
	}
	var have []string
	for i, t := range p.SampleTypes {
		if t.Type == name {
			return i, nil
		}
		have = append(have, t.Type)
	}
	return 0, fmt.Errorf("the profile has no sample type %q; it has %v", name, have)
}

// Total is the sum of every sample's value of the given type.
func (p *Profile) Total(index int) int64 {
	var t int64
	for _, s := range p.Samples {
		t += s.Values[index]
	}
	return t
}
