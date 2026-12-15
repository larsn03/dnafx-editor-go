// Package catalog provides the effect/parameter metadata for the DNAfx GiT
// family, parsed from two canonical sources (SPEC §5, §8):
//
//   - official "preset.json" shipped inside the DNAfx GiT Advanced app
//     (advanced-preset-catalog.json) — sections keyed by "NN:NAME" or as
//     [names…, param-descriptor…] chunk lists;
//   - ekoppen's types.json for the Core/HB80 generation (core-types.json) —
//     [name, [[param, slot, min, max, unit?, perUnit?, items?]…]…].
//
// Both describe the same device model: per effect, an ordered parameter list
// whose array order equals the parameter's slot in the module word region
// (confirmed: official parmaIndex values match array order, and Empty.phb
// Data counts match the module word map). Parameter values are in *raw wire
// units*: negative display ranges are stored device-side shifted to start at
// 0 (EQ −16..+16 dB → raw 0..32, 16 = flat); item/enum parameters store the
// index into Items. See SPEC §4.4.
package catalog

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Sections lists the nine module positions in record order.
var Sections = [9]string{"FX/COMP", "DS/OD", "AMP", "CAB", "NS GATE", "EQ", "MOD", "DELAY", "REVERB"}

// Param describes one parameter of an effect. Min/Max are the *display* bounds
// exactly as the official catalog states them (e.g. EQ −16..16, delay TIME
// 40..2500 ms). The wire/.phb representation is the raw value:
// raw = display + Shift().
type Param struct {
	Name  string
	Slot  int // index inside the module region after [SWITCH, TYPE]
	Min   int // display units
	Max   int // display units
	Unit  string
	Items []string // non-nil for enum parameters; raw value = index
}

// SlotNote documents where Slot came from: explicit catalog index or array
// order. (Official catalogs carry "parmaIndex" only where it differs from
// array order — verified: PHASER DEPTH=3, CUSTOM EQ 0,2,4,6,7,8 pattern.)

// Shift is the offset the device applies to negative display ranges so the
// wire value starts at 0 (EQ: display −16 → raw 0, 16 = flat). Enum and
// non-negative params have Shift()==0.
func (p Param) Shift() int {
	if p.Items == nil && p.Min < 0 {
		return -p.Min
	}
	return 0
}

// RawMin/RawMax are the wire-domain bounds.
func (p Param) RawMin() int {
	if p.Items != nil {
		return 0
	}
	return p.Min + p.Shift()
}

func (p Param) RawMax() int {
	if p.Items != nil {
		return len(p.Items) - 1
	}
	return p.Max + p.Shift()
}

// ClampRaw forces a wire value into the raw range.
func (p Param) ClampRaw(v int) int {
	lo, hi := p.RawMin(), p.RawMax()
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// DefaultRaw returns the catalogue midpoint in wire units — the fallback a
// generator uses when a parameter is unspecified.
func (p Param) DefaultRaw() int {
	return (p.RawMin() + p.RawMax()) / 2
}

// Effect is one selectable effect in a section.
type Effect struct {
	ID     int // 1-based, as printed on the pedal ("01:CRY WAH")
	Name   string
	Params []Param
}

// Index is the 0-based TYPE value used on the wire.
func (e Effect) Index() int { return e.ID - 1 }

// Section is one of the nine module positions.
type Section struct {
	Name    string
	Effects []Effect
}

// Catalog holds all nine sections.
type Catalog struct {
	Official bool // true when parsed from the official Advanced preset.json
	Sections [9]*Section
}

// SectionByName returns the section or nil.
func (c *Catalog) SectionByName(name string) *Section {
	for _, s := range c.Sections {
		if s != nil && strings.EqualFold(s.Name, name) {
			return s
		}
	}
	return nil
}

// MaxParams is the largest parameter count over all effects of a section —
// the lower bound for that module's word region.
func (c *Catalog) MaxParams(sectionIdx int) int {
	m := 0
	s := c.Sections[sectionIdx]
	if s == nil {
		return 0
	}
	for _, e := range s.Effects {
		if len(e.Params) > m {
			m = len(e.Params)
		}
	}
	return m
}

//go:embed advanced-preset-catalog.json
var officialJSON []byte

//go:embed core-types.json
var coreJSON []byte

// Official returns the DNAfx GiT Advanced catalog extracted from the official
// editor app (V1.0.0).
func Official() (*Catalog, error) { return Parse(officialJSON) }

// Core returns the Core/HB80 generation catalog (ekoppen types.json).
func Core() (*Catalog, error) { return Parse(coreJSON) }

// Parse auto-detects the two catalogue schemas.
func Parse(data []byte) (*Catalog, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("catalog: %w", err)
	}
	c := &Catalog{}
	official := false
	// Official marker: a section whose value is an object keyed "NN:NAME".
	for _, sec := range Sections {
		v, ok := raw[sec]
		if !ok {
			continue
		}
		trimmed := strings.TrimSpace(string(v))
		if strings.HasPrefix(trimmed, "{") {
			official = true
		}
		break
	}
	c.Official = official
	for i, sec := range Sections {
		v, ok := raw[sec]
		if !ok {
			return nil, fmt.Errorf("catalog: missing section %q", sec)
		}
		var s *Section
		var err error
		if official {
			s, err = parseOfficialSection(sec, v)
		} else {
			s, err = parseTypesSection(sec, v)
		}
		if err != nil {
			return nil, err
		}
		c.Sections[i] = s
	}
	return c, nil
}

// ---------- official preset.json schema ----------

type officialParam struct {
	TypeName  string   `json:"typeName"`
	MinValue  *string  `json:"minValue"`
	MaxValue  *string  `json:"maxValue"`
	Item      []string `json:"item"`
	Unit      string   `json:"unit"`
	ParmIndex string   `json:"parmaIndex"` // == array order (verified); ignored
}

func parseOfficialSection(name string, v json.RawMessage) (*Section, error) {
	// Shape A: object "NN:NAME" → [param…]
	var obj map[string][]officialParam
	if err := json.Unmarshal(v, &obj); err == nil && len(obj) > 0 {
		ids := make([]string, 0, len(obj))
		for k := range obj {
			ids = append(ids, k)
		}
		sort.Strings(ids)
		s := &Section{Name: name}
		for _, k := range ids {
			id, effName, ok := strings.Cut(k, ":")
			if !ok {
				return nil, fmt.Errorf("catalog %s: effect key %q lacks 'NN:' prefix", name, k)
			}
			n, err := strconv.Atoi(strings.TrimSpace(id))
			if err != nil {
				return nil, fmt.Errorf("catalog %s: bad id in %q", name, k)
			}
			params, err := officialParams(obj[k])
			if err != nil {
				return nil, fmt.Errorf("catalog %s/%s: %w", name, k, err)
			}
			s.Effects = append(s.Effects, Effect{ID: n, Name: strings.TrimSpace(effName), Params: params})
		}
		if !effectsSequential(s) {
			return nil, fmt.Errorf("catalog %s: effect ids not 1..N", name)
		}
		return s, nil
	}

	// Shape B: chunk list [ [names…], {param}, {param}, … ] — one shared
	// parameter template for every effect of the section.
	var chunks []json.RawMessage
	if err := json.Unmarshal(v, &chunks); err != nil || len(chunks) < 2 {
		return nil, fmt.Errorf("catalog %s: neither official schema matches", name)
	}
	var names []string
	if err := json.Unmarshal(chunks[0], &names); err != nil {
		return nil, fmt.Errorf("catalog %s: chunk 0 is not a name list: %w", name, err)
	}
	var plist []officialParam
	for _, ch := range chunks[1:] {
		var p officialParam
		if err := json.Unmarshal(ch, &p); err != nil || p.TypeName == "" {
			return nil, fmt.Errorf("catalog %s: chunk after names is not a parameter", name)
		}
		plist = append(plist, p)
	}
	params, err := officialParams(plist)
	if err != nil {
		return nil, fmt.Errorf("catalog %s: %w", name, err)
	}
	s := &Section{Name: name}
	for i, k := range names {
		id, effName, ok := strings.Cut(k, ":")
		if !ok {
			return nil, fmt.Errorf("catalog %s: effect key %q lacks 'NN:' prefix", name, k)
		}
		n, err := strconv.Atoi(strings.TrimSpace(id))
		if err != nil || n != i+1 {
			return nil, fmt.Errorf("catalog %s: name %q out of sequence at %d", name, k, i)
		}
		// Shared template with unique copies so Params stay independent per effect.
		pc := make([]Param, len(params))
		copy(pc, params)
		s.Effects = append(s.Effects, Effect{ID: n, Name: strings.TrimSpace(effName), Params: pc})
	}
	return s, nil
}

func officialParams(list []officialParam) ([]Param, error) {
	out := make([]Param, 0, len(list))
	for i, p := range list {
		pa := Param{Name: strings.TrimSpace(p.TypeName), Slot: i, Items: p.Item}
		if s, err := strconv.Atoi(strings.TrimSpace(p.ParmIndex)); err == nil && p.ParmIndex != "" {
			pa.Slot = s // explicit slot when the catalog states one (sparse layouts)
		}
		if pa.Items != nil {
			pa.Min, pa.Max = 0, len(pa.Items)-1
		} else {
			pa.Min, pa.Max = 0, 100
			if p.MinValue != nil {
				n, err := strconv.Atoi(strings.TrimSpace(*p.MinValue))
				if err != nil {
					return nil, fmt.Errorf("param %s: bad minValue %q", pa.Name, *p.MinValue)
				}
				pa.Min = n
			}
			if p.MaxValue != nil {
				n, err := strconv.Atoi(strings.TrimSpace(*p.MaxValue))
				if err != nil {
					return nil, fmt.Errorf("param %s: bad maxValue %q", pa.Name, *p.MaxValue)
				}
				pa.Max = n
			}
		}
		pa.Unit = p.Unit
		out = append(out, pa)
	}
	return out, nil
}

// ---------- ekoppen types.json schema ----------

func parseTypesSection(name string, v json.RawMessage) (*Section, error) {
	var arr [][]json.RawMessage
	if err := json.Unmarshal(v, &arr); err != nil {
		return nil, fmt.Errorf("catalog %s: not a types.json section: %w", name, err)
	}
	s := &Section{Name: name}
	for i, e := range arr {
		if len(e) != 2 {
			return nil, fmt.Errorf("catalog %s: entry %d is not [name, params]", name, i)
		}
		var effName string
		if err := json.Unmarshal(e[0], &effName); err != nil {
			return nil, fmt.Errorf("catalog %s: entry %d name: %w", name, i, err)
		}
		var plist [][]json.RawMessage
		if err := json.Unmarshal(e[1], &plist); err != nil {
			return nil, fmt.Errorf("catalog %s: entry %d params: %w", name, i, err)
		}
		params := make([]Param, 0, len(plist))
		for j, p := range plist {
			if len(p) < 4 {
				return nil, fmt.Errorf("catalog %s/%s: param %d has fewer than 4 fields", name, effName, j)
			}
			pa := Param{Slot: j}
			if err := json.Unmarshal(p[0], &pa.Name); err != nil {
				return nil, fmt.Errorf("catalog %s/%s: param %d name: %w", name, effName, j, err)
			}
			if err := json.Unmarshal(p[1], &pa.Slot); err != nil {
				return nil, fmt.Errorf("catalog %s/%s: param %d slot: %w", name, effName, j, err)
			}
			if err := json.Unmarshal(p[2], &pa.Min); err != nil {
				return nil, fmt.Errorf("catalog %s/%s: param %d min: %w", name, effName, j, err)
			}
			if err := json.Unmarshal(p[3], &pa.Max); err != nil {
				return nil, fmt.Errorf("catalog %s/%s: param %d max: %w", name, effName, j, err)
			}
			if len(p) > 4 {
				var unit string
				if json.Unmarshal(p[4], &unit) == nil {
					pa.Unit = unit
				}
			}
			if len(p) > 6 {
				var items []string
				if json.Unmarshal(p[6], &items) == nil {
					pa.Items = items
					pa.Min, pa.Max = 0, len(items)-1
				}
			}
			params = append(params, pa)
		}
		s.Effects = append(s.Effects, Effect{ID: i + 1, Name: effName, Params: params})
	}
	return s, nil
}

func effectsSequential(s *Section) bool {
	for i, e := range s.Effects {
		if e.ID != i+1 {
			return false
		}
	}
	return true
}
