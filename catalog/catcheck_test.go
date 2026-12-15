package catalog

import "testing"

func TestEmbeddedCatalogs(t *testing.T) {
	off, err := Official()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"FX/COMP": 8, "DS/OD": 20, "AMP": 65, "CAB": 36, "NS GATE": 3, "EQ": 4, "MOD": 19, "DELAY": 9, "REVERB": 7}
	for i, s := range Sections {
		sec := off.Sections[i]
		if len(sec.Effects) != want[s] {
			t.Errorf("%s effects=%d want %d", s, len(sec.Effects), want[s])
		}
		t.Logf("%-9s n=%2d maxparams=%d", s, len(sec.Effects), off.MaxParams(i))
	}
	eq := off.SectionByName("EQ").Effects[0]
	if p := eq.Params[0]; p.Min != -16 || p.RawMin() != 0 || p.RawMax() != 32 {
		t.Errorf("EQ raw range wrong: %+v shift=%d", p, p.Shift())
	}
	delay := off.SectionByName("DELAY").Effects[0]
	for _, p := range delay.Params {
		if p.Name == "TIME" && (p.Min != 40 || p.Max != 2500 || p.Shift() != 0) {
			t.Errorf("TIME %+v", p)
		}
		if p.Name == "SUB-D" && len(p.Items) != 10 {
			t.Errorf("SUB-D items=%d", len(p.Items))
		}
	}
	core, err := Core()
	if err != nil {
		t.Fatal(err)
	}
	if core.Official {
		t.Error("core misdetected as official schema")
	}
	for i, s := range Sections {
		t.Logf("core %-9s n=%2d maxparams=%d", s, len(core.Sections[i].Effects), core.MaxParams(i))
	}
	if core.Sections[5].Effects[0].Params[0].Min != -16 {
		t.Error("core EQ min wrong")
	}
}

func TestOfficialSparseSlots(t *testing.T) {
	off, _ := Official()
	ph := off.SectionByName("MOD").Effects[0]
	if ph.Name != "PHASER" {
		t.Fatalf("first MOD effect is %q", ph.Name)
	}
	if ph.Params[2].Name != "DEPTH" || ph.Params[2].Slot != 3 {
		t.Errorf("PHASER DEPTH slot=%d want 3 (%+v)", ph.Params[2].Slot, ph.Params)
	}
}
