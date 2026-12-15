// Command dnafx-gui is the M6 native pedalboard editor (SPEC §13): a Fyne
// front end over the same session/flows/catalog as the CLI and web GUI.
// Writes follow the SPEC §3.2 policy: explicit action, factory confirmation
// dialog, and verification by re-read.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/larsn03/dnafx-editor-go/ai"
	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device"
	"github.com/larsn03/dnafx-editor-go/device/fake"
	"github.com/larsn03/dnafx-editor-go/device/preset"
	"github.com/larsn03/dnafx-editor-go/device/protocol"
	"github.com/larsn03/dnafx-editor-go/device/transport"
)

const guiversion = "0.2.0-m6"

// --- device plumbing (mirrors cmd/dnafx, which a main package cannot import)

type pedal struct {
	s    *device.Session
	info *device.DeviceInfo
	sp   *preset.Spec
	cat  *catalog.Catalog
	mu   sync.Mutex
}

func connect(fakeMode bool, node string, vid, pid uint16) (*pedal, error) {
	var dv transport.Device
	var err error
	switch {
	case fakeMode:
		dv = fake.New()
	case node != "":
		dv, err = transport.Open(transport.Discovered{Node: node})
	default:
		var list []transport.Discovered
		if list, err = transport.Discover(vid, pid); err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("no pedal %04x:%04x found — plug it in, or use --fake", vid, pid)
		}
		dv, err = transport.Open(list[0])
	}
	if err != nil {
		return nil, err
	}
	s := device.New(dv)
	info, err := s.Connect()
	if err != nil {
		s.Close()
		return nil, err
	}
	sp, _ := preset.ForModel(info.Name)
	cat, err := catalogFor(sp.Model)
	if err != nil {
		s.Close()
		return nil, err
	}
	return &pedal{s: s, info: info, sp: sp, cat: cat}, nil
}

func catalogFor(model string) (*catalog.Catalog, error) {
	if model == "core" {
		return catalog.Core()
	}
	return catalog.Official()
}

// --- UI ---------------------------------------------------------------------

type gui struct {
	p     *pedal
	win   fyne.Window
	list  *widget.List
	names []string

	cards    [9]*modCard
	cur      *preset.Preset
	slot     int // where Save would write (0 = not yet placed)
	selected int

	nameEnt *widget.Entry
	status  *widget.Label
	prompt  *widget.Entry
}

type modCard struct {
	g      *gui
	sec    int
	check  *widget.Check
	sel    *widget.Select
	params *fyne.Container
}

func main() {
	fs := flag.NewFlagSet("dnafx-gui", flag.ContinueOnError)
	fakeMode := fs.Bool("fake", false, "use the built-in emulator")
	node := fs.String("node", "", "hidraw node to open")
	vid := fs.Uint("vid", protocol.VID, "USB vendor id")
	pid := fs.Uint("pid", protocol.PID, "USB product id")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	p, err := connect(*fakeMode, *node, uint16(*vid), uint16(*pid))
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	defer p.s.Close()

	a := app.NewWithID("de.larsnieswandt.dnafxgui")
	w := a.NewWindow("dnafx-editor-go " + guiversion + " — " + p.info.Name)
	g := &gui{p: p, win: w}
	g.build()
	w.Resize(fyne.NewSize(1220, 860))
	w.ShowAndRun()
}

func (g *gui) build() {
	g.names = make([]string, g.p.sp.Presets)
	for i := range g.names {
		g.names[i] = fmt.Sprintf("P%03d  …", i+1)
	}
	g.list = widget.NewList(
		func() int { return len(g.names) },
		func() fyne.CanvasObject { return widget.NewLabel("P000  template") },
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			obj.(*widget.Label).SetText(g.names[id])
		})
	g.list.OnSelected = func(id widget.ListItemID) {
		g.selected = id + 1
		g.loadSlot(id + 1)
	}

	left := container.NewBorder(widget.NewLabel("Preset bank"), nil, nil, nil, g.list)

	g.nameEnt = widget.NewEntry()
	g.nameEnt.SetPlaceHolder("preset name (14 chars)")
	g.status = widget.NewLabel("connecting…")
	g.prompt = widget.NewEntry()
	g.prompt.SetPlaceHolder("AI brief… e.g. 80s metal rhythm, tight gate, big hall")

	actions := container.NewHBox(
		widget.NewButton("Load live", g.loadLive),
		widget.NewButton("Reload bank", g.reloadBank),
		widget.NewButton("Random", func() { g.apply(ai.Random(g.p.cat, g.p.sp, time.Now().UnixNano()).Preset) }),
	)
	saveRow := container.NewHBox(
		widget.NewButton("Save to flash", func() { g.save(false) }),
		widget.NewButton("Listen (select)", g.selectNow),
	)
	nameRow := container.NewBorder(nil, nil, actions, saveRow, g.nameEnt)
	aiRow := container.NewBorder(nil, nil, widget.NewLabel("AI brief"),
		widget.NewButton("Generate", g.generate), g.prompt)
	top := container.NewVBox(nameRow, aiRow)

	grid := make([]fyne.CanvasObject, 9)
	for i := range grid {
		g.cards[i] = &modCard{g: g, sec: i,
			params: container.NewVBox(),
			check:  widget.NewCheck("on", nil),
			sel:    widget.NewSelect(g.effectNames(i), nil)}
		mc := g.cards[i]
		mc.check.OnChanged = func(on bool) {
			if g.cur != nil {
				g.cur.Modules[i].On = on
			}
		}
		mc.sel.OnChanged = func(s string) {
			if g.cur == nil {
				return
			}
			for j, o := range g.effectNames(i) {
				if o == s {
					g.cur.Modules[i].Type = j
					break
				}
			}
			g.rebuildParams(mc)
		}
		title := canvas.NewText(fmt.Sprintf("%d · %s", i+1, catalog.Sections[i]), theme.ForegroundColor())
		title.TextStyle = fyne.TextStyle{Bold: true}
		title.TextSize = 15
		header := container.NewBorder(nil, nil, container.NewHBox(title, mc.check), nil, mc.sel)
		// empty card title on purpose: widget.Card renders huge headline titles,
		// the compact bold label above is ours.
		grid[i] = widget.NewCard("", "", container.NewVBox(header, mc.params))
	}

	editor := container.NewScroll(container.NewGridWithColumns(3, grid...))
	split := container.NewHSplit(left, editor)
	split.Offset = 0.16
	g.win.SetContent(container.NewBorder(top, g.status, nil, nil, split))

	g.setStatus(fmt.Sprintf("%s · FW %s · %s — reads are free; Save writes flash and re-reads to verify",
		g.p.info.Name, g.p.info.Firmware, g.p.s.Description()))
	go func() {
		fyne.Do(g.reloadBank) // blocking USB reads, applied on the UI thread
		fyne.Do(g.loadLive)
	}()
}

func (g *gui) effectNames(i int) []string {
	sec := g.p.cat.Sections[i]
	if sec == nil {
		return []string{"—"}
	}
	out := make([]string, len(sec.Effects))
	for j, e := range sec.Effects {
		out[j] = fmt.Sprintf("%02d:%s", e.ID, e.Name)
	}
	return out
}

// apply pushes a preset into the editor widgets.
func (g *gui) apply(p *preset.Preset) {
	g.cur = p
	g.slot = p.Slot
	g.nameEnt.SetText(p.Name)
	for i := range g.cur.Modules {
		mc := g.cards[i]
		m := &g.cur.Modules[i]
		mc.check.SetChecked(m.On)
		if names := g.effectNames(i); m.Type >= 0 && m.Type < len(names) {
			mc.sel.SetSelected(names[m.Type]) // triggers rebuildParams
		} else {
			g.rebuildParams(mc)
		}
	}
	if p.Slot == 0 {
		g.setStatus("generated — click a bank slot to choose where Save writes, then Save")
	} else {
		g.setStatus(fmt.Sprintf("editing P%03d", p.Slot))
	}
}

func (g *gui) rebuildParams(mc *modCard) {
	mc.params.Objects = nil
	if g.cur == nil {
		mc.params.Refresh()
		return
	}
	sec := g.p.cat.Sections[mc.sec]
	m := &g.cur.Modules[mc.sec]
	if sec == nil || m.Type < 0 || m.Type >= len(sec.Effects) {
		mc.params.Refresh()
		return
	}
	for _, par := range sec.Effects[m.Type].Params {
		if par.Slot >= len(m.Words) {
			continue
		}
		mc.params.Objects = append(mc.params.Objects, g.paramRow(m, par))
	}
	mc.params.Refresh()
}

func (g *gui) paramRow(m *preset.Module, par catalog.Param) fyne.CanvasObject {
	name := widget.NewLabel(par.Name)
	value := widget.NewLabel("")
	set := func(raw int) {
		m.Words[par.Slot] = raw
		if par.Items != nil && raw >= 0 && raw < len(par.Items) {
			value.SetText(par.Items[raw])
		} else {
			value.SetText(fmtVal(par, raw-par.Shift()))
		}
		value.Refresh()
	}
	if par.Items != nil {
		sel := widget.NewSelect(append([]string{}, par.Items...), func(s string) {
			for j, o := range par.Items {
				if o == s {
					set(j)
					break
				}
			}
		})
		sel.SetSelectedIndex(clampIdx(m.Words[par.Slot], len(par.Items)))
		if v := m.Words[par.Slot]; v >= 0 && v < len(par.Items) {
			value.SetText(par.Items[v])
		}
		return container.NewBorder(nil, nil, name, value, sel)
	}
	sl := widget.NewSlider(float64(par.Min), float64(par.Max))
	sl.Step = 1
	sl.OnChanged = func(v float64) { set(int(v) + par.Shift()) }
	sl.SetValue(float64(m.Words[par.Slot] - par.Shift()))
	value.SetText(fmtVal(par, m.Words[par.Slot]-par.Shift()))
	return container.NewBorder(nil, nil, name, value, sl)
}

// --- device actions ----------------------------------------------------------

func (g *gui) loadSlot(n int) {
	g.p.mu.Lock()
	defer g.p.mu.Unlock()
	raw, err := g.p.s.ReadPresetRaw(g.p.sp, n)
	if err != nil {
		g.setStatus("read P" + pad(n) + " failed: " + err.Error())
		return
	}
	p, err := preset.DecodeRecord(g.p.sp, raw)
	if err != nil {
		g.setStatus("decode P" + pad(n) + " failed: " + err.Error())
		return
	}
	g.apply(p)
}

func (g *gui) loadLive() {
	g.p.mu.Lock()
	defer g.p.mu.Unlock()
	raw, err := g.p.s.CurrentDump(g.p.sp)
	if err != nil {
		g.setStatus("live read failed: " + err.Error())
		return
	}
	p, err := preset.DecodeLive(g.p.sp, raw)
	if err != nil {
		g.setStatus("live decode failed: " + err.Error())
		return
	}
	if stored, e2 := g.p.s.ReadPresetRaw(g.p.sp, p.Slot); e2 == nil {
		if sp2, e3 := preset.DecodeRecord(g.p.sp, stored); e3 == nil {
			p.Name = sp2.Name
		}
	}
	g.apply(p)
}

func (g *gui) reloadBank() {
	g.p.mu.Lock()
	defer g.p.mu.Unlock()
	recs, _, err := g.p.s.ReadAll(g.p.sp)
	if err != nil {
		g.setStatus("bank read failed: " + err.Error())
		return
	}
	for n := 1; n <= g.p.sp.Presets; n++ {
		name := "(no data)"
		if rec, ok := recs[n]; ok {
			if p, err := preset.DecodeRecord(g.p.sp, rec); err == nil {
				name = p.Name
			}
		}
		mark := " "
		if g.p.sp.IsUserSlot(n) {
			mark = "U"
		}
		g.names[n-1] = fmt.Sprintf("P%03d %s %s", n, mark, name)
	}
	g.list.Refresh()
}

// save writes the edited preset to flash through the verified path.
func (g *gui) save(forceFactory bool) {
	if g.cur == nil {
		g.setStatus("nothing loaded")
		return
	}
	slot := g.slot
	if slot == 0 {
		slot = g.selected // generated preset: place at the clicked bank slot
	}
	if slot < 1 || slot > g.p.sp.Presets {
		g.setStatus("pick a target slot in the bank first")
		return
	}
	p := *g.cur
	p.Slot = slot
	p.Name = g.nameEnt.Text
	if !g.p.sp.IsUserSlot(slot) && !forceFactory {
		dialog.NewConfirm("Factory slot",
			fmt.Sprintf("P%03d is a factory preset. Overwrite it?", slot),
			func(ok bool) {
				if ok {
					g.save(true)
				} else {
					g.setStatus("cancelled — nothing was written")
				}
			}, g.win).Show()
		return
	}
	g.p.mu.Lock()
	defer g.p.mu.Unlock()
	rec, err := preset.EncodeRecord(g.p.sp, &p)
	if err != nil {
		g.setStatus("encode: " + err.Error())
		return
	}
	if err := g.p.s.WriteRecord(g.p.sp, rec); err != nil {
		g.setStatus("write: " + err.Error())
		return
	}
	g.slot = slot
	g.reloadBank()
	g.setStatus(fmt.Sprintf("P%03d saved and verified by re-read ✓", slot))
}

func (g *gui) selectNow() {
	if g.cur == nil {
		return
	}
	g.p.mu.Lock()
	defer g.p.mu.Unlock()
	slot := g.slot
	if slot == 0 {
		slot = g.cur.Slot
	}
	if err := g.p.s.SelectPreset(g.p.sp, slot); err != nil {
		g.setStatus("select: " + err.Error())
		return
	}
	g.setStatus("listening to P" + pad(slot) + " (flash untouched)")
}

func (g *gui) generate() {
	prompt := g.prompt.Text
	if prompt == "" {
		g.setStatus("type an AI brief first")
		return
	}
	g.setStatus("generating…")
	go func() {
		res, err := ai.Generate(context.Background(), g.p.cat, g.p.sp, ai.Options{Prompt: prompt})
		if err != nil {
			fyne.Do(func() { g.setStatus("AI: " + err.Error()) })
			return
		}
		fyne.Do(func() {
			for _, w := range res.Warnings {
				fmt.Fprintln(os.Stderr, "ai note:", w)
			}
			g.apply(res.Preset)
		})
	}()
}

func (g *gui) setStatus(s string) {
	g.status.SetText(s)
	g.status.Refresh()
}

// --- helpers -----------------------------------------------------------------

func fmtVal(p catalog.Param, disp int) string {
	unit := p.Unit
	if unit != "" && unit != "%" {
		unit = " " + unit
	}
	return fmt.Sprintf("%d%s", disp, unit)
}

func clampIdx(v, n int) int {
	if v < 0 {
		return 0
	}
	if v >= n {
		return n - 1
	}
	return v
}

func pad(n int) string { return fmt.Sprintf("%03d", n) }
