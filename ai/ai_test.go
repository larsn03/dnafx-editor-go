package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device/preset"
	"github.com/larsn03/dnafx-editor-go/formats/phb"
)

func TestOfflineBank(t *testing.T) {
	cat, err := catalog.Official()
	if err != nil {
		t.Fatal(err)
	}
	sp := &preset.Advanced
	res, err := Generate(context.Background(), cat, sp, Options{Prompt: "80s hair metal solo with big reverb"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != "offline-bank" {
		t.Errorf("source %q", res.Source)
	}
	p := res.Preset
	if p.Modules[1].Type == 0 && !p.Modules[1].On {
		t.Errorf("expected a drive engaged: %+v", p.Modules[1])
	}
	// Every module region must match the spec, and the record must encode.
	for i := range sp.Words {
		if len(p.Modules[i].Words) != sp.Words[i]-2 {
			t.Fatalf("module %d region %d words", i, len(p.Modules[i].Words))
		}
	}
	p.Slot = 155
	if _, err := preset.EncodeRecord(sp, p); err != nil {
		t.Fatal(err)
	}
	if _, err := phb.FromPreset(p, cat, sp); err != nil {
		t.Fatalf("generated preset not phb-representable: %v", err)
	}
}

func TestBankDegradesOnCore(t *testing.T) {
	cat, err := catalog.Core()
	if err != nil {
		t.Fatal(err)
	}
	res, err := Generate(context.Background(), cat, &preset.Core, Options{Prompt: "djent rhythm", Offline: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Preset.Modules[1].On != true {
		t.Error("expected DS engaged even after graceful skips")
	}
	t.Logf("core-bank warnings: %v", res.Warnings)
}

func TestApplyValidation(t *testing.T) {
	cat, _ := catalog.Official()
	sp := &preset.Advanced
	_, _, err := Apply(Doc{Modules: []DocModule{{Section: "NOPE", Effect: "X"}}}, cat, sp)
	if err == nil {
		t.Error("unknown section accepted")
	}
	_, _, err = Apply(Doc{Modules: []DocModule{{Section: "AMP", Effect: "NOT AN AMP"}}}, cat, sp)
	if err == nil {
		t.Error("unknown effect accepted")
	}
	on := true
	p, warn, err := Apply(Doc{
		Name: "CLAMP TEST",
		Modules: []DocModule{{Section: "EQ", Effect: "METAL EQ", On: &on, Params: map[string]any{
			"80Hz":  999,   // out of range → clamp + warn
			"NOPE":  5,     // unknown param → warn
			"240Hz": "-12", // string number, negative display
		}}},
	}, cat, sp)
	if err != nil {
		t.Fatal(err)
	}
	if len(warn) != 2 {
		t.Fatalf("warnings = %v, want clamp + unknown-param", warn)
	}
	w := p.Modules[5].Words
	if w[0] != 16+16 { // clamped to raw max = 16+shift(16)=32
		t.Errorf("80Hz raw = %d, want 32", w[0])
	}
	if w[1] != -12+16 {
		t.Errorf("240Hz raw = %d, want 4", w[1])
	}
}

func TestEffectLookupForms(t *testing.T) {
	cat, _ := catalog.Official()
	_, amp := findSection(cat, "amp")
	if amp == nil {
		t.Fatal("amp section not found")
	}
	for _, q := range []string{"J800", "j800", "07:J800", "7"} {
		if findEffect(amp, q) == nil {
			t.Errorf("effect lookup failed for %q", q)
		}
	}
	if !strings.EqualFold(amp.Effects[6].Name, "J800") {
		t.Fatalf("catalog drift: %+v", amp.Effects[6])
	}
}
