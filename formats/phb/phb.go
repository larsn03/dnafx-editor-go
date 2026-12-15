// Package phb implements the official .phb preset file format (the JSON the
// official Mooer/HB editors export, schema "HB80 Preset"/"HB120 Preset"),
// bidirectionally against the device record model.
//
// Verified conversion rules (SPEC §4.4):
//   - Data values are RAW wire values: negative display ranges appear shifted
//     (official Empty.phb stores EQ flat as 16 for −16..+16 dB params);
//   - the official HB80 editor writes delay TIME params as raw−40 (min==40
//     quirk) — reproduced only for Core-generation files;
//   - the Advanced firmware spells the CAB CENTER parameter "CEBTER" in
//     exports (official Empty.phb); both spellings are accepted on import;
//   - parameters sit at catalog Slot indexes, sparse slots are skipped;
//   - Exp carries the six function words in fixed key order.
package phb

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device/preset"
)

// ProgramVersion stamps fileInfo.app_version; the CLI overrides it.
var ProgramVersion = "dev"

type Module struct {
	TYPE   int            `json:"TYPE"`
	SWITCH int            `json:"SWITCH"`
	Data   map[string]int `json:"Data"`
}

type Exp struct {
	MODULE_CTRL int `json:"MODULE_CTRL"`
	PARA_CTRL   int `json:"PARA_CTRL"`
	FUN_SWITCH  int `json:"FUN_SWITCH"`
	VOL_SWITCH  int `json:"VOL_SWITCH"`
	VOL_MIN     int `json:"VOL_MIN"`
	VOL_MAX     int `json:"VOL_MAX"`
}

type FileInfo struct {
	App        string `json:"app"`
	AppVersion string `json:"app_version"`
	Device     string `json:"device"`
	DeviceVer  string `json:"device_version"`
	Schema     string `json:"schema"`
	PresetName string `json:"preset_name,omitempty"`
}

type File struct {
	EffectModule map[string]*Module `json:"effectModule"`
	Exp          Exp                `json:"Exp"`
	FileInfo     FileInfo           `json:"fileInfo"`
}

// Parse decodes a .phb document.
func Parse(data []byte) (*File, error) {
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("phb: %w", err)
	}
	if len(f.EffectModule) == 0 {
		return nil, fmt.Errorf("phb: no effectModule section")
	}
	return &f, nil
}

// ToPreset converts a .phb file into a device preset, validated against the
// catalog for the generation (cat) and laid out per spec. Out-of-range or
// unknown values are clamped/ignored and reported in warnings.
func ToPreset(data []byte, cat *catalog.Catalog, sp *preset.Spec) (*preset.Preset, []string, error) {
	f, err := Parse(data)
	if err != nil {
		return nil, nil, err
	}
	p := preset.Empty(sp)
	if n := strings.TrimSpace(f.FileInfo.PresetName); n != "" {
		p.Name = n
	} else {
		p.Name = "IMPORTED"
	}
	var warn []string
	for i, secName := range catalog.Sections {
		m := f.moduleFor(secName)
		if m == nil {
			warn = append(warn, fmt.Sprintf("%s: section missing, defaults used", secName))
			continue
		}
		sec := cat.Sections[i]
		typ := m.TYPE
		if typ < 0 || typ >= len(sec.Effects) {
			warn = append(warn, fmt.Sprintf("%s: effect type %d out of range, set to 0", secName, typ))
			typ = 0
		}
		mod := &p.Modules[i]
		mod.On = m.SWITCH != 0
		mod.Type = typ
		for _, par := range sec.Effects[typ].Params {
			key, v, ok := lookupData(m.Data, secName, par.Name)
			if !ok {
				continue // absent parameter keeps zero (official behaviour)
			}
			raw := v
			if sp.PhbTimeRaw40 && par.Min == 40 {
				raw += 40
			}
			c := par.ClampRaw(raw)
			if c != raw {
				warn = append(warn, fmt.Sprintf("%s/%s: value %d clamped to %d", secName, key, raw, c))
			}
			if par.Slot < len(mod.Words) {
				mod.Words[par.Slot] = c
			}
		}
		for _, k := range notUsedKeys(m.Data, sec, typ) {
			warn = append(warn, fmt.Sprintf("%s: unknown parameter %q ignored", secName, k))
		}
	}
	p.Exp = [6]int{f.Exp.MODULE_CTRL, f.Exp.PARA_CTRL, f.Exp.FUN_SWITCH, f.Exp.VOL_SWITCH, f.Exp.VOL_MIN, f.Exp.VOL_MAX}
	if p.Name = sanitize(p.Name); len(p.Name) > sp.NameLen {
		warn = append(warn, fmt.Sprintf("name %q truncated to %d chars", p.Name, sp.NameLen))
		p.Name = p.Name[:sp.NameLen]
	}
	return p, warn, nil
}

// FromPreset renders a device preset as an official-compatible .phb file.
func FromPreset(p *preset.Preset, cat *catalog.Catalog, sp *preset.Spec) ([]byte, error) {
	f := File{EffectModule: map[string]*Module{}}
	for i, secName := range catalog.Sections {
		sec := cat.Sections[i]
		if sec == nil {
			return nil, fmt.Errorf("phb: catalog lacks section %s", secName)
		}
		mod := p.Modules[i]
		if mod.Type < 0 || mod.Type >= len(sec.Effects) {
			return nil, fmt.Errorf("phb: %s type %d outside catalog (%d effects)", secName, mod.Type, len(sec.Effects))
		}
		data := map[string]int{}
		for _, par := range sec.Effects[mod.Type].Params {
			v := 0
			if par.Slot < len(mod.Words) {
				v = mod.Words[par.Slot]
			}
			if sp.PhbTimeRaw40 && par.Min == 40 {
				v -= 40
			}
			data[fileKeyName(secName, par.Name, sp)] = v
		}
		f.EffectModule[secName] = &Module{TYPE: mod.Type, SWITCH: b2i(mod.On), Data: data}
	}
	f.Exp = Exp{p.Exp[0], p.Exp[1], p.Exp[2], p.Exp[3], p.Exp[4], p.Exp[5]}
	f.FileInfo = FileInfo{
		App: "dnafx-editor-go", AppVersion: ProgramVersion,
		Device: sp.DeviceTag, DeviceVer: sp.DeviceVer, Schema: sp.Schema,
		PresetName: p.Name,
	}
	return json.MarshalIndent(&f, "", "\t")
}

// --- helpers ---------------------------------------------------------------

func (f *File) moduleFor(section string) *Module {
	if m, ok := f.EffectModule[section]; ok {
		return m
	}
	for k, m := range f.EffectModule {
		if strings.EqualFold(strings.TrimSpace(k), section) {
			return m
		}
	}
	return nil
}

// spelling aliases observed in official files.
var aliases = map[string]string{
	normalizeKey("CEBTER"): normalizeKey("CENTER"), // Advanced CAB typo
	normalizeKey("CEBTRE"): normalizeKey("CENTER"),
}

func normalizeKey(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '_', '-', '.':
			return -1
		}
		return unicode.ToUpper(r)
	}, s)
}

func findKey(want string, data map[string]int) (string, int, bool) {
	if v, ok := data[want]; ok {
		return want, v, true
	}
	n := normalizeKey(want)
	for k, v := range data {
		nk := normalizeKey(k)
		if nk == n {
			return k, v, true
		}
		if a, ok := aliases[nk]; ok && a == n {
			return k, v, true
		}
	}
	return want, 0, false
}

func lookupData(data map[string]int, secName, par string) (string, int, bool) {
	return findKey(par, data)
}

// notUsedKeys lists Data keys that no catalog parameter of the selected
// effect consumed (exact or alias), for "unknown parameter" warnings.
func notUsedKeys(data map[string]int, sec *catalog.Section, typ int) []string {
	used := map[string]bool{}
	for _, par := range sec.Effects[typ].Params {
		used[normalizeKey(par.Name)] = true
		for a, tgt := range aliases {
			if tgt == normalizeKey(par.Name) {
				used[a] = true
			}
		}
	}
	var out []string
	for k := range data {
		if !used[normalizeKey(k)] {
			out = append(out, k)
		}
	}
	return out
}

func fileKeyName(secName, par string, sp *preset.Spec) string {
	if sp.Model == "advanced" && secName == "CAB" && par == "CENTER" {
		return "CEBTER" // match official Advanced exports byte-for-byte
	}
	return par
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7E {
			return ' '
		}
		return r
	}, s)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
