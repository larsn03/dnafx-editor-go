package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/larsn03/dnafx-editor-go/ai"
	"github.com/larsn03/dnafx-editor-go/device/preset"
)

//go:embed web/index.html
var webFS embed.FS

// runServe is the M5 web GUI: a small local HTTP server around the same
// session/flows the CLI uses. Reads are free; the Save button goes through
// the identical guarded path (factory check + confirm-by-click + verify).
func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	o := bindDevice(fs)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	g := &gui{d: d}
	mux := http.NewServeMux()
	mux.HandleFunc("/", g.page)
	mux.HandleFunc("/api/info", g.info)
	mux.HandleFunc("/api/catalog", g.catalog)
	mux.HandleFunc("/api/list", g.list)
	mux.HandleFunc("/api/preset", g.getPreset)
	mux.HandleFunc("/api/save", g.savePreset)
	mux.HandleFunc("/api/select", g.selectPreset)
	mux.HandleFunc("/api/ai", g.ai)
	fmt.Printf("GUI at http://%s/ — %s via %s\n", *addr, d.info.Name, d.s.Description())
	return http.ListenAndServe(*addr, mux)
}

type gui struct {
	d  *dev
	mu sync.Mutex // one USB bus: serialise every command
}

// --- JSON shapes ------------------------------------------------------------

type jModule struct {
	On    bool  `json:"on"`
	Type  int   `json:"type"`
	Words []int `json:"words"`
}

type jPreset struct {
	Slot    int       `json:"slot"`
	Name    string    `json:"name"`
	Modules []jModule `json:"modules"`
	Exp     []int     `json:"exp"`
}

func toJ(p *preset.Preset) jPreset {
	out := jPreset{Slot: p.Slot, Name: p.Name, Exp: p.Exp[:]}
	for i := range p.Modules {
		m := p.Modules[i]
		w := append([]int{}, m.Words...)
		out.Modules = append(out.Modules, jModule{On: m.On, Type: m.Type, Words: w})
	}
	return out
}

func fromJ(j jPreset, sp *preset.Spec) (*preset.Preset, error) {
	if len(j.Modules) != 9 {
		return nil, fmt.Errorf("expected 9 modules, got %d", len(j.Modules))
	}
	p := preset.Empty(sp)
	p.Slot, p.Name = j.Slot, j.Name
	copy(p.Exp[:], j.Exp)
	for i, m := range j.Modules {
		if len(m.Words) != len(p.Modules[i].Words) {
			return nil, fmt.Errorf("module %d: expected %d parameter words, got %d",
				i+1, len(p.Modules[i].Words), len(m.Words))
		}
		p.Modules[i].On, p.Modules[i].Type = m.On, m.Type
		copy(p.Modules[i].Words, m.Words)
	}
	return p, nil
}

// --- handlers ---------------------------------------------------------------

func (g *gui) page(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	p, err := webFS.ReadFile("web/index.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(p)
}

func (g *gui) info(w http.ResponseWriter, r *http.Request) {
	jsonOut(w, map[string]any{
		"model":  g.d.info.Name,
		"fw":     g.d.info.Firmware,
		"layout": g.d.sp.String(),
		"fake":   strings.HasPrefix(g.d.s.Description(), "fake"),
		"user":   g.d.sp.UserFirst,
	})
}

func (g *gui) catalog(w http.ResponseWriter, r *http.Request) {
	type par struct {
		Name  string   `json:"name"`
		Slot  int      `json:"slot"`
		Min   int      `json:"min"`
		Max   int      `json:"max"`
		Unit  string   `json:"unit"`
		Items []string `json:"items"`
		Shift int      `json:"shift"`
	}
	type eff struct {
		ID     int    `json:"id"`
		Name   string `json:"name"`
		Params []par  `json:"params"`
	}
	type sec struct {
		Name    string `json:"name"`
		Effects []eff  `json:"effects"`
	}
	var secs [9]*sec
	for i := range g.d.cat.Sections {
		s := g.d.cat.Sections[i]
		if s == nil {
			continue
		}
		cs := &sec{Name: s.Name}
		for _, e := range s.Effects {
			ce := eff{ID: e.ID, Name: e.Name}
			for _, p := range e.Params {
				ce.Params = append(ce.Params, par{
					Name: p.Name, Slot: p.Slot, Min: p.Min, Max: p.Max,
					Unit: p.Unit, Items: p.Items, Shift: p.Shift(),
				})
			}
			cs.Effects = append(cs.Effects, ce)
		}
		secs[i] = cs
	}
	jsonOut(w, secs)
}

func (g *gui) list(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	recs, _, err := g.d.s.ReadAll(g.d.sp)
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	live := 0
	if f, err := g.d.s.ExchangeRead(g.d.sp.ReadCurrentCmd, []byte{0}, g.d.sp.ReadCurrentReply); err == nil && len(f.Data) > 0 {
		live = int(f.Data[0])
	}
	type item struct {
		N    int    `json:"n"`
		Name string `json:"name"`
		User bool   `json:"user"`
	}
	items := make([]item, 0, len(recs))
	for n := 1; n <= g.d.sp.Presets; n++ {
		it := item{N: n, Name: "(no data)", User: g.d.sp.IsUserSlot(n)}
		if rec, ok := recs[n]; ok {
			if p, err := preset.DecodeRecord(g.d.sp, rec); err == nil {
				it.Name = p.Name
			}
		}
		items = append(items, it)
	}
	jsonOut(w, map[string]any{"live": live, "items": items})
}

func (g *gui) getPreset(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot := r.URL.Query().Get("slot")
	var (
		p   *preset.Preset
		err error
	)
	if slot == "live" || slot == "" {
		var raw []byte
		if raw, err = g.d.s.CurrentDump(g.d.sp); err == nil {
			p, err = preset.DecodeLive(g.d.sp, raw)
		}
		if err == nil {
			if stored, e2 := g.d.s.ReadPresetRaw(g.d.sp, p.Slot); e2 == nil {
				if sp2, e3 := preset.DecodeRecord(g.d.sp, stored); e3 == nil {
					p.Name = sp2.Name
				}
			}
		}
	} else {
		var n int
		if n, err = strconv.Atoi(slot); err != nil {
			jsonErr(w, 400, fmt.Errorf("bad slot %q", slot))
			return
		}
		var raw []byte
		if raw, err = g.d.s.ReadPresetRaw(g.d.sp, n); err == nil {
			p, err = preset.DecodeRecord(g.d.sp, raw)
		}
	}
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	jsonOut(w, toJ(p))
}

func (g *gui) savePreset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		jsonErr(w, 405, fmt.Errorf("POST only"))
		return
	}
	var body struct {
		jPreset
		AllowFactory bool `json:"allowFactory"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonErr(w, 400, err)
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	p, err := fromJ(body.jPreset, g.d.sp)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	if !g.d.sp.IsUserSlot(p.Slot) && !body.AllowFactory {
		jsonErr(w, 403, fmt.Errorf("P%03d is a factory slot (tick factory-unlock to override)", p.Slot))
		return
	}
	rec, err := preset.EncodeRecord(g.d.sp, p)
	if err != nil {
		jsonErr(w, 400, err)
		return
	}
	if err := g.d.s.WriteRecord(g.d.sp, rec); err != nil {
		jsonErr(w, 500, err)
		return
	}
	jsonOut(w, map[string]any{"ok": true, "verified": true})
}

func (g *gui) selectPreset(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Slot int `json:"slot"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonErr(w, 400, err)
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.d.s.SelectPreset(g.d.sp, body.Slot); err != nil {
		jsonErr(w, 500, err)
		return
	}
	jsonOut(w, map[string]any{"ok": true})
}

func (g *gui) ai(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt  string `json:"prompt"`
		Offline bool   `json:"offline"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		jsonErr(w, 400, err)
		return
	}
	res, err := ai.Generate(r.Context(), g.d.cat, g.d.sp, ai.Options{
		Prompt: body.Prompt, Offline: body.Offline,
	})
	if err != nil {
		jsonErr(w, 500, err)
		return
	}
	jsonOut(w, map[string]any{
		"preset":   toJ(res.Preset),
		"source":   res.Source,
		"warnings": res.Warnings,
	})
}

func jsonOut(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func jsonErr(w http.ResponseWriter, code int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
