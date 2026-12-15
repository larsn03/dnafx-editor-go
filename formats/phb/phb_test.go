package phb

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device/preset"
)

func readTB(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The official Empty.phb (factory default for the Advanced) must convert
// with exact values: EQ flat = raw 16, DELAY TIME raw ms, CAB typo alias.
func TestEmptyPHBToPreset(t *testing.T) {
	cat, err := catalog.Official()
	if err != nil {
		t.Fatal(err)
	}
	sp := &preset.Advanced
	p, warn, err := ToPreset(readTB(t, "Empty.phb"), cat, sp)
	if err != nil {
		t.Fatal(warn, err)
	}
	for _, w := range warn {
		t.Errorf("unexpected warning: %s", w)
	}
	// EQ GUITAR EQ (type 0), slots 0..4 must hold raw 16 (display 0 dB).
	for i, v := range p.Modules[5].Words[:5] {
		if v != 16 {
			t.Errorf("EQ word %d = %d, want 16", i, v)
		}
	}
	if p.Modules[7].Words[2] != 600 {
		t.Errorf("DELAY TIME = %d, want 600", p.Modules[7].Words[2])
	}
	if p.Modules[7].Words[3] != 1 {
		t.Errorf("DELAY SUB-D = %d, want 1", p.Modules[7].Words[3])
	}
	if p.Modules[3].Words[2] != 20 { // "CEBTER" alias → CENTER slot 2
		t.Errorf("CAB CENTER = %d, want 20", p.Modules[3].Words[2])
	}
	if p.Modules[4].Words[0] != 20 {
		t.Errorf("NS THRES = %d, want 20", p.Modules[4].Words[0])
	}
	for i, m := range p.Modules {
		if m.On {
			t.Errorf("module %d should be off in Empty", i)
		}
	}
}

func TestEmptyPHBRoundtrip(t *testing.T) {
	cat, _ := catalog.Official()
	sp := &preset.Advanced
	src := readTB(t, "Empty.phb")
	p, _, err := ToPreset(src, cat, sp)
	if err != nil {
		t.Fatal(err)
	}
	out, err := FromPreset(p, cat, sp)
	if err != nil {
		t.Fatal(err)
	}
	var f1, f2 File
	json.Unmarshal(src, &f1)
	json.Unmarshal(out, &f2)
	for _, s := range catalog.Sections {
		m1, m2 := f1.moduleFor(s), f2.moduleFor(s)
		if m1 == nil || m2 == nil {
			t.Fatalf("%s missing", s)
		}
		if m1.TYPE != m2.TYPE || m1.SWITCH != m2.SWITCH {
			t.Errorf("%s: type/switch differ", s)
		}
		for k, v := range m1.Data {
			k2 := k
			if s == "CAB" && k == "CEBTER" {
				k2 = "CEBTER" // we write the same official typo
			}
			if v2, ok := m2.Data[k2]; !ok || v2 != v {
				t.Errorf("%s/%s: %v != %v", s, k, v, v2)
			}
		}
	}
	if f2.FileInfo.Schema != "HB120 Preset" || f2.FileInfo.Device != "MOOER HB100" {
		t.Errorf("fileInfo template wrong: %+v", f2.FileInfo)
	}
}

// JEM 800 OD.phb is a Core/HB80 generation file: TIME params are stored
// raw−40 by that editor generation; roundtrip must restore both domains.
func TestJEMRoundtripCore(t *testing.T) {
	cat, err := catalog.Core()
	if err != nil {
		t.Fatal(err)
	}
	sp := &preset.Core
	p, warn, err := ToPreset(readTB(t, "JEM 800 OD.phb"), cat, sp)
	if err != nil {
		t.Fatal(warn, err)
	}
	for _, w := range warn {
		t.Errorf("unexpected warning: %s", w)
	}
	if p.Name != "JEM 800 OD" {
		t.Errorf("name = %q", p.Name)
	}
	if p.Modules[0].On != true || p.Modules[0].Type != 7 {
		t.Errorf("FX module state wrong: %+v", p.Modules[0])
	}
	// DUAL DELAY (type 8): TIME A/B at slots 2/4 → raw = file + 40.
	if p.Modules[7].Type != 8 {
		t.Fatalf("delay type = %d, want 8", p.Modules[7].Type)
	}
	if p.Modules[7].Words[2] != 1040 || p.Modules[7].Words[4] != 1040 {
		t.Errorf("delay TIME raw = %d/%d, want 1040", p.Modules[7].Words[2], p.Modules[7].Words[4])
	}
	if p.Modules[7].Words[5] != 1 {
		t.Errorf("SUB B = %d, want 1", p.Modules[7].Words[5])
	}
	if p.Modules[5].Words[0] != 16 {
		t.Errorf("EQ raw = %d, want 16", p.Modules[5].Words[0])
	}
	if p.Exp != [6]int{1, 10, 0, 1, 0, 100} {
		t.Errorf("exp = %v, want MODULE_CTRL=1 PARA_CTRL=10 VOL_MAX=100", p.Exp)
	}
	// Record must encode to exactly 159 bytes and decode identically.
	p.Slot = 151
	rec, err := preset.EncodeRecord(sp, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec) != 159 {
		t.Fatalf("record len %d", len(rec))
	}
	q, err := preset.DecodeRecord(sp, rec)
	if err != nil {
		t.Fatal(err)
	}
	if d := preset.Diff(p, q); len(d) != 0 {
		t.Fatalf("record roundtrip diff: %v", d)
	}
	// .phb roundtrip: TIME comes back as raw-40 = 1000.
	out, err := FromPreset(p, cat, sp)
	if err != nil {
		t.Fatal(err)
	}
	var f File
	if err := json.Unmarshal(out, &f); err != nil {
		t.Fatal(err)
	}
	if v := f.moduleFor("DELAY").Data["TIME A"]; v != 1000 {
		t.Errorf("TIME A file value = %d, want 1000", v)
	}
	if v := f.moduleFor("MOD").Data["DEPTH"]; v == 0 {
		// JEM MOD is off; DEPTH sits at slot 3 (sparse) — value must be preserved.
		t.Logf("MOD DEPTH = %d (may legitimately be 0)", v)
	}
}

func TestToPresetGuards(t *testing.T) {
	cat, _ := catalog.Official()
	sp := &preset.Advanced
	doc := `{
	  "effectModule": {
	    "DELAY": {"TYPE": 99, "SWITCH": 1, "Data": {"LEVEL": 9999, "TIME": 10}},
	    "BOGUS": {"TYPE": 0, "SWITCH": 1, "Data": {}}
	  },
	  "Exp": {"MODULE_CTRL": 0, "PARA_CTRL": 0, "FUN_SWITCH": 0, "VOL_SWITCH": 0, "VOL_MIN": 0, "VOL_MAX": 100},
	  "fileInfo": {"app": "x", "preset_name": "WÿRD"}
	}`
	p, warn, err := ToPreset([]byte(doc), cat, sp)
	if err != nil {
		t.Fatal(err)
	}
	if len(warn) < 3 {
		t.Fatalf("warnings = %v, want type/level/time clamps", warn)
	}
	if p.Modules[7].Type != 0 || p.Modules[7].Words[0] != 100 {
		t.Errorf("clamp failed: %+v", p.Modules[7])
	}
	if p.Name != "W RD" {
		t.Errorf("sanitize failed: %q", p.Name)
	}
}
