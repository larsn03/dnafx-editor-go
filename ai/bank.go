package ai

import (
	"strings"

	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device/preset"
)

// Recipe is one curated preset in the offline bank.
type Recipe struct {
	Tags []string
	Doc  Doc
}

func m(sec, eff string, params map[string]any) DocModule {
	on := true
	return DocModule{Section: sec, Effect: eff, On: &on, Params: params}
}

// recipes is the built-in offline bank (SPEC §8: usable with no API key).
// Effect names refer to the official Advanced catalog; entries whose effect
// name is absent from the generation's catalog are skipped at apply time.
var recipes = []Recipe{
	{Tags: []string{"metal", "thrash", "djent", "heavy", "rhythm", "chug"}, Doc: Doc{
		Name: "METAL RHYTHM",
		Modules: []DocModule{
			m("NS GATE", "NOISE KILLER", map[string]any{"THRES": 35}),
			m("DS/OD", "TIGHT DS", map[string]any{"GAIN": 62, "TONE": 55, "VOLUME": 48}),
			m("AMP", "JET 100H OD", map[string]any{"GAIN": 70, "BASS": 45, "MID": 40, "TREBLE": 62, "PRES": 55}),
			m("CAB", "1960 412", map[string]any{"TUBE": 40, "MIC": 50, "CENTER": 45, "DISTANCE": 30}),
			m("EQ", "METAL EQ", map[string]any{"80Hz": 6, "240Hz": -4, "750Hz": -3, "2.2KHz": 4, "6.6KHz": 5}),
		},
	}},
	{Tags: []string{"clean", "funk", "skank", "chicken", "spank"}, Doc: Doc{
		Name: "CLEAN FUNK",
		Modules: []DocModule{
			m("FX/COMP", "YELLOW COMP", map[string]any{"ATTACK": 45, "THRES": 50, "RATIO": 60, "LEVEL": 50}),
			m("AMP", "65 US DX", map[string]any{"GAIN": 25, "BASS": 50, "MID": 45, "TREBLE": 65, "PRES": 50}),
			m("CAB", "US DLX 112", map[string]any{"TUBE": 30, "MIC": 50, "CENTER": 50, "DISTANCE": 35}),
			m("MOD", "ANA-CHORUS", map[string]any{"RATE": 30, "MIX": 25, "TONE": 55, "DEPTH": 40}),
			m("DELAY", "DIGITAL", map[string]any{"LEVEL": 15, "F.BACK": 20, "TIME": 240, "SUB-D": "1/8"}),
		},
	}},
	{Tags: []string{"blues", "rockabilly", "lead", "bend"}, Doc: Doc{
		Name: "BLUES LEAD",
		Modules: []DocModule{
			m("DS/OD", "JIMMY OD", map[string]any{"GAIN": 45, "TONE": 55, "VOLUME": 55}),
			m("AMP", "US BLUES OD", map[string]any{"GAIN": 55, "BASS": 50, "MID": 55, "TREBLE": 50, "PRES": 45}),
			m("CAB", "BLUES 112", map[string]any{"TUBE": 45, "MIC": 50, "CENTER": 50, "DISTANCE": 30}),
			m("DELAY", "REAL", map[string]any{"LEVEL": 22, "F.BACK": 28, "TIME": 380, "SUB-D": "1/8"}),
			m("REVERB", "PLATE", map[string]any{"P.DELAY": 20, "LEVEL": 28, "DECAY": 45, "TONE": 55}),
		},
	}},
	{Tags: []string{"ambient", "space", "post-rock", "wash", "dream", "shoegaze"}, Doc: Doc{
		Name: "AMBIENT WASH",
		Modules: []DocModule{
			m("AMP", "JAZZ 120", map[string]any{"GAIN": 22, "BASS": 50, "MID": 45, "TREBLE": 50, "PRES": 40}),
			m("CAB", "JAZZ 212", map[string]any{"TUBE": 25, "MIC": 55, "CENTER": 50, "DISTANCE": 45}),
			m("MOD", "PHASER", map[string]any{"RATE": 20, "LEVEL": 35, "DEPTH": 40}),
			m("DELAY", "TAPE", map[string]any{"LEVEL": 35, "F.BACK": 45, "TIME": 520, "SUB-D": "1/4"}),
			m("REVERB", "HALL", map[string]any{"P.DELAY": 30, "LEVEL": 60, "DECAY": 75, "TONE": 45}),
		},
	}},
	{Tags: []string{"80s", "hair", "glam", "shred", "solo", "virtuoso"}, Doc: Doc{
		Name: "80s SHRED",
		Modules: []DocModule{
			m("DS/OD", "GOLD CLON", map[string]any{"GAIN": 30, "TONE": 60, "VOLUME": 70}),
			m("AMP", "MARKV DS", map[string]any{"GAIN": 75, "BASS": 50, "MID": 55, "TREBLE": 60, "PRES": 60}),
			m("CAB", "MARK 112", map[string]any{"TUBE": 50, "MIC": 50, "CENTER": 50, "DISTANCE": 25}),
			m("DELAY", "MOD", map[string]any{"LEVEL": 25, "F.BACK": 35, "TIME": 400, "SUB-D": "1/8"}),
			m("REVERB", "MOD", map[string]any{"P.DELAY": 15, "LEVEL": 35, "DECAY": 55, "TONE": 55}),
		},
	}},
	{Tags: []string{"country", "twang", "twangy", "nashville"}, Doc: Doc{
		Name: "TWANG COUNTRY",
		Modules: []DocModule{
			m("FX/COMP", "BLUE COMP", map[string]any{"ATTACK": 60, "THRES": 45, "RATIO": 55, "LEVEL": 50}),
			m("AMP", "65 US TW", map[string]any{"GAIN": 35, "BASS": 45, "MID": 55, "TREBLE": 70, "PRES": 55}),
			m("CAB", "US TWN 212", map[string]any{"TUBE": 35, "MIC": 50, "CENTER": 55, "DISTANCE": 30}),
			m("REVERB", "SPRING", map[string]any{"P.DELAY": 25, "LEVEL": 30, "DECAY": 40, "TONE": 60}),
		},
	}},
	{Tags: []string{"jazz", "cool", "smooth", "session"}, Doc: Doc{
		Name: "JAZZ SESSION",
		Modules: []DocModule{
			m("FX/COMP", "BLUE COMP", map[string]any{"ATTACK": 40, "THRES": 40, "RATIO": 45, "LEVEL": 45}),
			m("AMP", "JAZZ 120", map[string]any{"GAIN": 18, "BASS": 55, "MID": 50, "TREBLE": 45, "PRES": 40}),
			m("CAB", "JAZZ 212", map[string]any{"TUBE": 30, "MIC": 55, "CENTER": 50, "DISTANCE": 40}),
			m("MOD", "TRI-CHORUS", map[string]any{"RATE": 25, "MIX": 20, "TONE": 50, "DEPTH": 35}),
			m("REVERB", "ROOM", map[string]any{"P.DELAY": 15, "LEVEL": 25, "DECAY": 35, "TONE": 55}),
		},
	}},
	{Tags: []string{"rock", "classic", "hard", "garage", "punk"}, Doc: Doc{
		Name: "CLASSIC ROCK",
		Modules: []DocModule{
			m("DS/OD", "FULL DRV", map[string]any{"GAIN": 55, "TONE": 55, "VOLUME": 50}),
			m("AMP", "PLX100", map[string]any{"GAIN": 60, "BASS": 50, "MID": 55, "TREBLE": 55, "PRES": 50}),
			m("CAB", "1960 412", map[string]any{"TUBE": 45, "MIC": 50, "CENTER": 50, "DISTANCE": 30}),
			m("EQ", "GUITAR EQ", map[string]any{"100Hz": 2, "250Hz": 0, "630Hz": 2, "1.6KHz": 3, "4KHz": 1}),
			m("REVERB", "ROOM", map[string]any{"P.DELAY": 10, "LEVEL": 18, "DECAY": 30, "TONE": 55}),
		},
	}},
	{Tags: []string{"worship", "pad", "swell", "church", "hymn"}, Doc: Doc{
		Name: "WORSHIP PAD",
		Modules: []DocModule{
			m("FX/COMP", "BLUE COMP", map[string]any{"ATTACK": 70, "THRES": 50, "RATIO": 60, "LEVEL": 50}),
			m("AMP", "UK30 CL", map[string]any{"GAIN": 35, "BASS": 50, "MID": 50, "TREBLE": 55, "PRES": 45}),
			m("CAB", "UK 212", map[string]any{"TUBE": 40, "MIC": 55, "CENTER": 50, "DISTANCE": 40}),
			m("DELAY", "DYNAMIC", map[string]any{"LEVEL": 35, "F.BACK": 40, "TIME": 480, "SUB-D": "1/4", "THRES": 30}),
			m("REVERB", "CHURCH", map[string]any{"P.DELAY": 35, "LEVEL": 65, "DECAY": 80, "TONE": 50}),
		},
	}},
	{Tags: []string{"wah", "funk wah", "quack", "auto"}, Doc: Doc{
		Name: "AUTO WAH FUNK",
		Modules: []DocModule{
			m("FX/COMP", "TOUCH WAH", map[string]any{"ATTACK": 55, "SENS": 60, "PEAK": 65, "LEVEL": 55}),
			m("DS/OD", "808", map[string]any{"GAIN": 35, "TONE": 60, "VOLUME": 50}),
			m("AMP", "65 US DX", map[string]any{"GAIN": 30, "BASS": 48, "MID": 45, "TREBLE": 60, "PRES": 50}),
			m("CAB", "US DLX 112", map[string]any{"TUBE": 35, "MIC": 50, "CENTER": 50, "DISTANCE": 35}),
		},
	}},
	{Tags: []string{"acoustic", "unplugged", "ballad"}, Doc: Doc{
		Name: "ACOUSTIC SIM",
		Modules: []DocModule{
			m("FX/COMP", "BLUE COMP", map[string]any{"ATTACK": 50, "THRES": 45, "RATIO": 50, "LEVEL": 50}),
			m("AMP", "ACOUSTIC 1", map[string]any{"GAIN": 30, "BASS": 50, "MID": 50, "TREBLE": 55, "PRES": 45}),
			m("CAB", "ACOUSTIC112", map[string]any{"TUBE": 30, "MIC": 50, "CENTER": 50, "DISTANCE": 40}),
			m("REVERB", "HALL", map[string]any{"P.DELAY": 20, "LEVEL": 35, "DECAY": 50, "TONE": 55}),
		},
	}},
	{Tags: []string{"practice", "warmup", "dry", "flat", "metronome"}, Doc: Doc{
		Name: "PRACTICE",
		Modules: []DocModule{
			m("NS GATE", "NOISE KILLER", map[string]any{"THRES": 20}),
			m("AMP", "65 US DX", map[string]any{"GAIN": 25, "BASS": 50, "MID": 50, "TREBLE": 50, "PRES": 50}),
			m("CAB", "US DLX 112", map[string]any{"TUBE": 30, "MIC": 50, "CENTER": 50, "DISTANCE": 35}),
			m("EQ", "GUITAR EQ", map[string]any{"100Hz": 0, "250Hz": 0, "630Hz": 0, "1.6KHz": 0, "4KHz": 0}),
		},
	}},
}

// bank picks the best-tagged recipe for prompt and applies it.
func bank(cat *catalog.Catalog, sp *preset.Spec, prompt string) (*preset.Preset, string, []string) {
	p := strings.ToLower(prompt)
	best, bestScore := -1, 0
	for i, r := range recipes {
		score := 0
		for _, t := range r.Tags {
			if strings.Contains(p, strings.ToLower(t)) {
				score++
			}
		}
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		best = len(recipes) - 1 // practice fallback
	}
	doc := recipes[best].Doc
	// Drop modules whose effect name this generation's catalog lacks, so the
	// bank degrades gracefully on Core-generation catalogs.
	var keep []DocModule
	var warn []string
	for _, dm := range doc.Modules {
		_, sec := findSection(cat, dm.Section)
		if sec == nil || findEffect(sec, dm.Effect) == nil {
			warn = append(warn, "recipe effect unavailable for this model, skipped: "+dm.Section+"/"+dm.Effect)
			continue
		}
		keep = append(keep, dm)
	}
	doc.Modules = keep
	p2, w2, err := Apply(doc, cat, sp)
	if err != nil {
		return preset.Empty(sp), "offline-bank", append(warn, "recipe failed: "+err.Error())
	}
	return p2, "offline-bank", append(warn, w2...)
}
