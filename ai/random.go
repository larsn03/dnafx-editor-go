package ai

import (
	"fmt"
	"math/rand"

	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device/preset"
)

// Random builds a catalog-valid preset from pure noise — the M4 "gen random"
// feature. Every parameter is drawn inside its real raw range (enums by
// index), so the result always encodes to a legal record.
func Random(cat *catalog.Catalog, sp *preset.Spec, seed int64) *Result {
	r := rand.New(rand.NewSource(seed))
	p := preset.Empty(sp)
	p.Name = randomName(r)
	p.Exp = [6]int{0, 0, 0, 0, 0, 100}

	for i := range p.Modules {
		sec := cat.Sections[i]
		if sec == nil || len(sec.Effects) == 0 {
			continue
		}
		on := r.Float64() < 0.5
		if i == 2 || i == 3 { // amp & cab: almost always the core of a patch
			on = r.Float64() < 0.9
		}
		m := &p.Modules[i]
		m.On = on
		m.Type = r.Intn(len(sec.Effects))
		eff := sec.Effects[m.Type]
		for _, par := range eff.Params {
			if par.Slot >= len(m.Words) {
				continue
			}
			lo, hi := par.RawMin(), par.RawMax()
			m.Words[par.Slot] = lo + r.Intn(hi-lo+1)
		}
		// knobs at sane defaults unless they are the module's reason to exist
		if !on {
			for _, par := range eff.Params {
				if par.Slot < len(m.Words) {
					m.Words[par.Slot] = par.DefaultRaw()
				}
			}
		}
	}
	return &Result{Preset: p, Source: fmt.Sprintf("random(seed %d)", seed)}
}

var (
	randomAdjectives = []string{"DIRTY", "SWEET", "COSMIC", "FUZZY", "GLASS", "IRON",
		"VELVET", "NEON", "THUNDER", "SILK", "WILD", "POLAR", "MOLTEN", "GOLDEN"}
	randomNouns = []string{"DRIVE", "WASH", "CHIME", "ROAR", "BLOOM", "PUNCH",
		"SHIMMER", "GRIT", "SOLO", "PAD", "TEXAS", "GLOW", "EDGE", "HUM"}
)

func randomName(r *rand.Rand) string {
	n := randomAdjectives[r.Intn(len(randomAdjectives))] + " " + randomNouns[r.Intn(len(randomNouns))]
	if len(n) > 14 {
		n = n[:14]
	}
	return n
}
