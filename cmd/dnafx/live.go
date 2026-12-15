package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/larsn03/dnafx-editor-go/ai"
	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device/preset"
)

// runKnob pushes one live parameter change (opcode 0x82+i) — the same thing
// the pedal's physical knobs do. RAM/screen only; flash is never touched.
func runKnob(args []string) error {
	fs := flag.NewFlagSet("knob", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 3 {
		return fmt.Errorf("usage: dnafx knob MODULE PARAM VALUE\n" +
			"  MODULE 1..9 or name (amp, cab, mod, …); PARAM effect param name or slot number")
	}
	mi, err := parseModule(fs.Arg(0))
	if err != nil {
		return err
	}
	val, err := atoi(fs.Arg(2))
	if err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	data, err := d.s.CurrentDump(d.sp)
	if err != nil {
		return err
	}
	live, err := preset.DecodeLive(d.sp, data)
	if err != nil {
		return err
	}
	m := live.Modules[mi]
	eff := effectAt(d.cat, mi, m.Type)
	if eff == nil {
		return fmt.Errorf("module %d has unknown effect type %d", mi+1, m.Type)
	}
	par, err := findParam(eff, fs.Arg(1))
	if err != nil {
		return err
	}
	if par.Slot >= len(m.Words) {
		return fmt.Errorf("%s/%s: slot %d outside module region", catalog.Sections[mi], par.Name, par.Slot)
	}
	raw := par.ClampRaw(val + par.Shift())
	m.Words[par.Slot] = raw

	// The module page expects the whole region: [SW, TYPE, params…] LE-words.
	region := make([]int, 0, 2+len(m.Words))
	region = append(region, b2i(m.On), m.Type)
	region = append(region, m.Words...)
	payload := make([]byte, 2*len(region))
	for i, w := range region {
		binary.LittleEndian.PutUint16(payload[2*i:], uint16(w))
	}
	if err := d.s.SetModuleWords(mi, payload); err != nil {
		return err
	}
	unit := par.Unit
	if unit != "" && unit != "%" {
		unit = " " + unit
	}
	label := fmt.Sprintf("%d%s", raw-par.Shift(), unit)
	if par.Items != nil && raw >= 0 && raw < len(par.Items) {
		label = par.Items[raw]
	}
	fmt.Printf("live: %s/%s → %s  (knobs/screen update; flash untouched)\n",
		catalog.Sections[mi], par.Name, label)
	return nil
}

// runExp reads or writes the expression-pedal function assignments (0x98 /
// 0xb3). These are live-RAM settings: they only reach flash via `save`.
func runExp(args []string) error {
	fs := flag.NewFlagSet("exp", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	readExp := func() ([6]int, error) {
		data, err := d.s.CurrentDump(d.sp)
		if err != nil {
			return [6]int{}, err
		}
		p, err := preset.DecodeLive(d.sp, data)
		if err != nil {
			return [6]int{}, err
		}
		return p.Exp, nil
	}
	cur, err := readExp()
	if err != nil {
		return err
	}

	if fs.NArg() == 0 {
		for i, k := range preset.ExpKeys {
			fmt.Printf("%-12s %d\n", k, cur[i])
		}
		fmt.Println("(live RAM; use `save` to persist into a preset)")
		return nil
	}

	want := cur
	var fnChange, volChange bool
	for _, kv := range fs.Args() {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("bad assignment %q (want KEY=VALUE, keys: %s)", kv, strings.Join(preset.ExpKeys[:], ", "))
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
		switch strings.ToUpper(k) {
		case "MODULE_CTRL":
			want[0], fnChange = n, true
		case "PARA_CTRL":
			want[1], fnChange = n, true
		case "FUN_SWITCH":
			want[2], fnChange = n, true
		case "VOL_SWITCH":
			want[3], volChange = n, true
		case "VOL_MIN":
			want[4], want[3], volChange = n, 1, true
		case "VOL_MAX":
			want[5], want[3], volChange = n, 1, true
		default:
			return fmt.Errorf("unknown key %q (keys: %s)", k, strings.Join(preset.ExpKeys[:], ", "))
		}
	}
	if fnChange {
		if err := d.s.SetFunction([3]int{want[0], want[1], want[2]}); err != nil {
			return err
		}
	}
	if volChange {
		if err := d.s.SetExpVol([3]int{want[3], want[4], want[5]}); err != nil {
			return err
		}
	}
	got, err := readExp() // verify by read-back
	if err != nil {
		return fmt.Errorf("written, but read-back failed: %w", err)
	}
	for i, k := range preset.ExpKeys {
		flag := " "
		if want[i] != got[i] {
			flag = "!"
		}
		fmt.Printf("%s %-12s %d\n", flag, k, got[i])
	}
	if got != want {
		return fmt.Errorf("expression read-back mismatch (device may reject some values)")
	}
	fmt.Println("expression settings live (flash untouched until `save`)")
	return nil
}

// runDiff prints a human-readable, parameter-named comparison of two stored
// presets (M3 "diff/patch display").
func runDiff(args []string) error {
	fs := flag.NewFlagSet("diff", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: dnafx diff SLOT_A SLOT_B")
	}
	a, err := parseSlot(fs.Arg(0))
	if err != nil {
		return err
	}
	b, err := parseSlot(fs.Arg(1))
	if err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	pa, err := d.readSlot(a)
	if err != nil {
		return err
	}
	pb, err := d.readSlot(b)
	if err != nil {
		return err
	}
	fmt.Printf("P%03d %q  →  P%03d %q\n", a, pa.Name, b, pb.Name)
	n := 0
	if pa.Name != pb.Name {
		fmt.Printf("  name %q → %q\n", pa.Name, pb.Name)
		n++
	}
	for i := range pa.Modules {
		x, y := pa.Modules[i], pb.Modules[i]
		sec := catalog.Sections[i]
		if x.On != y.On || x.Type != y.Type {
			ex, ey := effectAt(d.cat, i, x.Type), effectAt(d.cat, i, y.Type)
			nx, ny := fmt.Sprintf("type %d", x.Type), fmt.Sprintf("type %d", y.Type)
			if ex != nil {
				nx = ex.Name
			}
			if ey != nil {
				ny = ey.Name
			}
			fmt.Printf("  %-8s %s%s → %s%s\n", sec,
				map[bool]string{true: "", false: "off "}[x.On], nx,
				map[bool]string{true: "", false: "off "}[y.On], ny)
			n++
			continue // parameter names differ between effects; skip words
		}
		if !x.On {
			continue
		}
		if eff := effectAt(d.cat, i, x.Type); eff != nil {
			for _, par := range eff.Params {
				if par.Slot >= len(x.Words) || par.Slot >= len(y.Words) || x.Words[par.Slot] == y.Words[par.Slot] {
					continue
				}
				fmt.Printf("  %-8s %-9s %s → %s\n", sec, par.Name,
					dispVal(par, x.Words[par.Slot]), dispVal(par, y.Words[par.Slot]))
				n++
			}
		}
	}
	for i, k := range preset.ExpKeys {
		if pa.Exp[i] != pb.Exp[i] {
			fmt.Printf("  EXP      %s: %d → %d\n", k, pa.Exp[i], pb.Exp[i])
			n++
		}
	}
	if n == 0 {
		fmt.Println("  (identical)")
	}
	return nil
}

func (d *dev) readSlot(n int) (*preset.Preset, error) {
	raw, err := d.s.ReadPresetRaw(d.sp, n)
	if err != nil {
		return nil, err
	}
	return preset.DecodeRecord(d.sp, raw)
}

// runRandom is the M4 "gen random": a catalog-valid noise preset.
func runRandom(args []string) error {
	fs := flag.NewFlagSet("random", flag.ExitOnError)
	o := bindDevice(fs)
	seed := fs.Int64("seed", time.Now().UnixNano(), "deterministic seed")
	to := fs.Int("to", 0, "write directly into this user slot")
	out := fs.String("out", "", "write as .phb")
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *to == 0 {
		cat, err := catalogFor(preset.Advanced.Model)
		if err != nil {
			return err
		}
		res := ai.Random(cat, &preset.Advanced, *seed)
		return emit(res, nil, &preset.Advanced, cat, *out, 0, *yes, false)
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()
	res := ai.Random(d.cat, d.sp, *seed)
	if err := guardSlot(d.sp, *to, false); err != nil {
		return err
	}
	return emit(res, d, d.sp, d.cat, *out, *to, *yes, false)
}

// --- lookups ----------------------------------------------------------------

func parseModule(s string) (int, error) {
	if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= 9 {
		return n - 1, nil
	}
	for i, sec := range catalog.Sections {
		if strings.EqualFold(sec, s) {
			return i, nil
		}
	}
	// friendly aliases
	alias := map[string]int{"amp": 2, "cab": 3, "drive": 1, "od": 1, "comp": 0,
		"fx": 0, "gate": 4, "ns": 4, "mod": 6, "delay": 7, "reverb": 8, "rv": 8, "eq": 5}
	if i, ok := alias[strings.ToLower(s)]; ok {
		return i, nil
	}
	return 0, fmt.Errorf("unknown module %q (1..9 or fx/comp, ds/od, amp, cab, ns gate, eq, mod, delay, reverb)", s)
}

func findParam(eff *catalog.Effect, s string) (*catalog.Param, error) {
	for i := range eff.Params {
		if strings.EqualFold(eff.Params[i].Name, s) {
			return &eff.Params[i], nil
		}
	}
	if n, err := strconv.Atoi(s); err == nil {
		for i := range eff.Params {
			if eff.Params[i].Slot == n {
				return &eff.Params[i], nil
			}
		}
		return nil, fmt.Errorf("no parameter with slot %d in %s", n, eff.Name)
	}
	var names []string
	for _, p := range eff.Params {
		names = append(names, p.Name)
	}
	return nil, fmt.Errorf("%s has no parameter %q (choices: %s)", eff.Name, s, strings.Join(names, ", "))
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// dispVal formats one raw wire value in the units the pedal screen uses.
func dispVal(par catalog.Param, raw int) string {
	if par.Items != nil {
		if raw >= 0 && raw < len(par.Items) {
			return par.Items[raw]
		}
		return "idx " + strconv.Itoa(raw)
	}
	unit := par.Unit
	if unit != "" && unit != "%" {
		unit = " " + unit
	}
	return fmt.Sprintf("%d%s", raw-par.Shift(), unit)
}
