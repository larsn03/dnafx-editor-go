package device_test

import (
	"errors"
	"testing"

	"github.com/larsn03/dnafx-editor-go/device"
	"github.com/larsn03/dnafx-editor-go/device/fake"
	"github.com/larsn03/dnafx-editor-go/device/preset"
)

func connectFake(t *testing.T) (*device.Session, *preset.Spec) {
	t.Helper()
	s := device.New(fake.New())
	di, err := s.Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	sp, known := preset.ForModel(di.Name)
	if !known {
		t.Fatalf("model %q not recognised", di.Name)
	}
	return s, sp
}

func TestReadAllFake(t *testing.T) {
	s, sp := connectFake(t)
	recs, st, err := s.ReadAll(sp)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != sp.Presets {
		t.Fatalf("got %d presets, want %d (missing %v)", len(recs), sp.Presets, st.Missing)
	}
	if sp.Model == "advanced" && st.GapsFilled != sp.Presets-200 {
		t.Errorf("gaps filled = %d, want the 201..%d tail (%d)", st.GapsFilled, sp.Presets, sp.Presets-200)
	}
	if st.RecordLenDetected != sp.RecordLen {
		t.Errorf("detected record length %d, want %d", st.RecordLenDetected, sp.RecordLen)
	}
	if len(st.IRNames) != 4 {
		t.Errorf("IR names = %v", st.IRNames)
	}
	p, err := preset.DecodeRecord(sp, recs[1])
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "P001" || !p.Modules[0].On {
		t.Errorf("slot 1 decoded wrong: %+v", p)
	}
	q, err := preset.DecodeRecord(sp, recs[151])
	if err != nil {
		t.Fatal(err)
	}
	if q.Name != "USER A" {
		t.Errorf("slot 151 name %q", q.Name)
	}
}

func TestSelectAndDump(t *testing.T) {
	s, sp := connectFake(t)
	if err := s.SelectPreset(sp, 42); err != nil {
		t.Fatal(err)
	}
	data, err := s.CurrentDump(sp)
	if err != nil {
		t.Fatal(err)
	}
	p, err := preset.DecodeLive(sp, data)
	if err != nil {
		t.Fatal(err)
	}
	if p.Slot != 42 {
		t.Errorf("live dump slot %d, want 42", p.Slot)
	}
}

func TestWriteVerifyRoundtrip(t *testing.T) {
	s, sp := connectFake(t)
	raw, err := s.ReadPresetRaw(sp, 152)
	if err != nil {
		t.Fatal(err)
	}
	p, err := preset.DecodeRecord(sp, raw)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "MY SAVE"
	p.Modules[8].On = true
	rec, err := preset.EncodeRecord(sp, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteRecord(sp, rec); err != nil {
		t.Fatalf("write+verify: %v", err)
	}
	back, _ := s.ReadPresetRaw(sp, 152)
	q, _ := preset.DecodeRecord(sp, back)
	if q.Name != "MY SAVE" || !q.Modules[8].On {
		t.Errorf("device state wrong after write: %+v", q)
	}
}

func TestExpAndLevels(t *testing.T) {
	s, sp := connectFake(t)
	if err := s.SelectPreset(sp, 5); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFunction([3]int{1, 10, 0}); err != nil {
		t.Fatal(err)
	}
	data, err := s.CurrentDump(sp)
	if err != nil {
		t.Fatal(err)
	}
	p, err := preset.DecodeLive(sp, data)
	if err != nil {
		t.Fatal(err)
	}
	if p.Exp[0] != 1 || p.Exp[1] != 10 {
		t.Errorf("exp after SetFunction = %v", p.Exp)
	}
	if err := s.SetOTGLevel(15); err != nil {
		t.Fatal(err)
	}
	v, err := s.GetOTGLevel()
	if err != nil || v != 15 {
		t.Errorf("otg level = %d, %v", v, err)
	}
	if err := s.SetOTGLevel(22); !errors.Is(err, nil) && err == nil {
		t.Error("level 22 accepted")
	}
}
