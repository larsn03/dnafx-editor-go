package preset

import (
	"fmt"
	"strings"
)

// Module is one of the nine effect positions.
type Module struct {
	On    bool
	Type  int   // 0-based effect index within the section
	Words []int // raw parameter region, length = Spec.ParamWords(i); sparse slots included
}

// Preset is a full preset as stored on the device (one of 200 slots).
type Preset struct {
	Slot    int // 1..200
	Name    string
	Modules [9]Module
	Exp     [6]int // MODULE_CTRL, PARA_CTRL, FUN_SWITCH, VOL_SWITCH, VOL_MIN, VOL_MAX
	Page    int    // live dumps only; 0 for stored records
}

// ExpKeys documents the fixed order of the six expression/function words
// (ekoppen protocol.js, hardware-verified).
var ExpKeys = [6]string{"MODULE_CTRL", "PARA_CTRL", "FUN_SWITCH", "VOL_SWITCH", "VOL_MIN", "VOL_MAX"}

// DecodeRecord parses a stored record (READ_ALL / READ_PRESET payload).
// Payloads longer than the expected record are accepted (forward padding);
// callers compare Spec.RecordLen with the observed length to auto-detect
// unknown layouts.
func DecodeRecord(sp *Spec, rec []byte) (*Preset, error) {
	need := recordLen(sp)
	if len(rec) < need {
		return nil, fmt.Errorf("record too short: %d bytes, layout %s wants %d", len(rec), sp.Model, need)
	}
	p := &Preset{Slot: int(rec[0])}
	p.Name = DecodeName(rec[1 : 1+sp.NameLen])
	off := 1 + sp.NameLen
	for i := range sp.Words {
		m, n, err := decodeModule(sp.Words[i], rec[off:])
		if err != nil {
			return nil, fmt.Errorf("module %s: %w", Sections[i], err)
		}
		p.Modules[i] = m
		off += n
	}
	for i := 0; i < 6; i++ {
		p.Exp[i] = int(le16(rec[off+i*2:]))
	}
	return p, nil
}

// DecodeLive parses a READ_CURRENT dump payload:
// [slot, page] [9 modules] [6 exp words] (no name field).
func DecodeLive(sp *Spec, data []byte) (*Preset, error) {
	need := 2 + 2*wordTotal(&sp.Words) + 12
	if len(data) < need {
		return nil, fmt.Errorf("live dump too short: %d bytes, layout %s wants %d", len(data), sp.Model, need)
	}
	p := &Preset{Slot: int(data[0]), Page: int(data[1])}
	off := 2
	for i := range sp.Words {
		m, n, err := decodeModule(sp.Words[i], data[off:])
		if err != nil {
			return nil, fmt.Errorf("module %s: %w", Sections[i], err)
		}
		p.Modules[i] = m
		off += n
	}
	for i := 0; i < 6; i++ {
		p.Exp[i] = int(le16(data[off+i*2:]))
	}
	return p, nil
}

// EncodeRecord serialises p for WRITE_PRESET. Slot 0 keeps the byte as-is
// (some flows write without knowing the slot).
func EncodeRecord(sp *Spec, p *Preset) ([]byte, error) {
	name, err := EncodeName(p.Name, sp.NameLen)
	if err != nil {
		return nil, err
	}
	rec := make([]byte, 0, recordLen(sp))
	rec = append(rec, byte(p.Slot))
	rec = append(rec, name...)
	for i := range sp.Words {
		w, err := encodeModule(sp.Words[i], p.Modules[i])
		if err != nil {
			return nil, fmt.Errorf("module %s: %w", Sections[i], err)
		}
		rec = append(rec, w...)
	}
	for _, v := range p.Exp {
		if v < 0 || v > 0xFFFF {
			return nil, fmt.Errorf("exp word out of range: %d", v)
		}
		rec = append(rec, byte(v), byte(v>>8))
	}
	return rec, nil
}

// Clone returns a deep copy.
func (p *Preset) Clone() *Preset {
	q := *p
	for i := range p.Modules {
		q.Modules[i].Words = append([]int(nil), p.Modules[i].Words...)
	}
	return &q
}

// Empty returns an all-off preset with zeroed parameters — the basis for
// `dnafx clear` (official equivalent of loading the factory Empty).
func Empty(sp *Spec) *Preset {
	p := &Preset{Exp: [6]int{0, 0, 0, 0, 0, 100}}
	for i := range sp.Words {
		p.Modules[i].Words = make([]int, sp.Words[i]-2)
	}
	return p
}

// Diff lists human-readable differences between two presets (used by the
// verify-after-write pass, SPEC §3.2 policy 5).
func Diff(a, b *Preset) []string {
	var out []string
	if a.Slot != b.Slot {
		out = append(out, fmt.Sprintf("slot %d != %d", a.Slot, b.Slot))
	}
	if a.Name != b.Name {
		out = append(out, fmt.Sprintf("name %q != %q", a.Name, b.Name))
	}
	for i := range a.Modules {
		x, y := a.Modules[i], b.Modules[i]
		if x.On != y.On {
			out = append(out, fmt.Sprintf("%s: on %v != %v", Sections[i], x.On, y.On))
		}
		if x.Type != y.Type {
			out = append(out, fmt.Sprintf("%s: type %d != %d", Sections[i], x.Type, y.Type))
		}
		for j := range x.Words {
			if j < len(y.Words) && x.Words[j] != y.Words[j] {
				out = append(out, fmt.Sprintf("%s: param word %d: %d != %d", Sections[i], j, x.Words[j], y.Words[j]))
			}
		}
	}
	for i, k := range ExpKeys {
		if a.Exp[i] != b.Exp[i] {
			out = append(out, fmt.Sprintf("%s: %d != %d", k, a.Exp[i], b.Exp[i]))
		}
	}
	return out
}

// --- name codec -----------------------------------------------------------

// DecodeName extracts a preset name; devices pad with 0x00 or 0xFF.
func DecodeName(b []byte) string {
	i := 0
	for ; i < len(b); i++ {
		if b[i] < 0x20 || b[i] > 0x7E || b[i] == 0xFF {
			break
		}
	}
	return strings.TrimRight(string(b[:i]), " ")
}

// EncodeName validates and pads a name; only printable ASCII is accepted.
func EncodeName(name string, n int) ([]byte, error) {
	if len(name) > n {
		return nil, fmt.Errorf("name %q too long: max %d characters", name, n)
	}
	out := make([]byte, n)
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x20 || c > 0x7E {
			return nil, fmt.Errorf("name %q: character %q not printable ASCII", name, c)
		}
		out[i] = c
	}
	return out, nil
}

// --- helpers ---------------------------------------------------------------

func recordLen(sp *Spec) int { return 1 + sp.NameLen + 2*wordTotal(&sp.Words) + 12 }

func wordTotal(w *[9]int) int {
	t := 0
	for _, n := range w {
		t += n
	}
	return t
}

func le16(b []byte) uint16 { return uint16(b[0]) | uint16(b[1])<<8 }

func decodeModule(words int, b []byte) (Module, int, error) {
	if len(b) < words*2 {
		return Module{}, 0, fmt.Errorf("need %d words, %d bytes left", words, len(b))
	}
	m := Module{On: le16(b) != 0, Type: int(le16(b[2:]))}
	if m.Type < 0 || m.Type > 0xFFFF {
		return Module{}, 0, fmt.Errorf("type out of range: %d", m.Type)
	}
	m.Words = make([]int, words-2)
	for i := range m.Words {
		m.Words[i] = int(le16(b[4+i*2:]))
	}
	return m, words * 2, nil
}

func encodeModule(words int, m Module) ([]byte, error) {
	if len(m.Words) != words-2 {
		return nil, fmt.Errorf("region has %d parameter words, module carries %d", words-2, len(m.Words))
	}
	if m.Type < 0 || m.Type > 0xFFFF {
		return nil, fmt.Errorf("type out of range: %d", m.Type)
	}
	out := make([]byte, words*2)
	put16 := func(o, v int) { out[o] = byte(v); out[o+1] = byte(v >> 8) }
	if m.On {
		put16(0, 1)
	}
	put16(2, m.Type)
	for i, v := range m.Words {
		if v < 0 || v > 0xFFFF {
			return nil, fmt.Errorf("parameter word %d out of 16-bit range: %d", i, v)
		}
		put16(4+i*2, v)
	}
	return out, nil
}
