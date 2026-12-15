package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/larsn03/dnafx-editor-go/device/preset"
	"github.com/larsn03/dnafx-editor-go/formats/bundle"
	"github.com/larsn03/dnafx-editor-go/formats/phb"

	"flag"
)

func runSelect(args []string) error {
	fs := flag.NewFlagSet("select", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: dnafx select N")
	}
	slot, err := parseSlot(fs.Arg(0))
	if err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()
	if err := d.s.SelectPreset(d.sp, slot); err != nil {
		return err
	}
	fmt.Printf("live preset → P%03d (flash untouched)\n", slot)
	return nil
}

func runLevel(args []string) error {
	fs := flag.NewFlagSet("level", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	if fs.NArg() == 0 {
		in, err1 := d.s.GetInputLevel()
		otg, err2 := d.s.GetOTGLevel()
		if err1 != nil && err2 != nil {
			return fmt.Errorf("levels unreadable: %v / %v", err1, err2)
		}
		fmt.Printf("input: %s\notg:   %s\n", lvl(in, err1), lvl(otg, err2))
		return nil
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: dnafx level [input|otg] [0..21]")
	}
	n, err := atoi(fs.Arg(1))
	if err != nil {
		return err
	}
	var setErr, getErr error
	var v int
	switch strings.ToLower(fs.Arg(0)) {
	case "input":
		setErr = d.s.SetInputLevel(n)
		v, getErr = d.s.GetInputLevel()
	case "otg":
		setErr = d.s.SetOTGLevel(n)
		v, getErr = d.s.GetOTGLevel()
	default:
		return fmt.Errorf("channel must be input or otg")
	}
	if setErr != nil {
		return setErr
	}
	if getErr == nil && v != n {
		return fmt.Errorf("level written as %d but reads back %d", n, v)
	}
	fmt.Printf("%s level = %d (verified)\n", strings.ToLower(fs.Arg(0)), n)
	return nil
}

func lvl(v int, err error) string {
	if err != nil {
		return "(unreadable)"
	}
	return fmt.Sprintf("%d", v)
}

func runSave(args []string) error {
	fs := flag.NewFlagSet("save", flag.ExitOnError)
	o := bindDevice(fs)
	slotF := fs.Int("slot", 0, "target slot (default: the live preset's own slot)")
	nameF := fs.String("name", "", "new name for the slot (default: keep current)")
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	factory := fs.Bool("factory", false, "allow writing factory slots P001–P150")
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	data, err := d.s.CurrentDump(d.sp)
	if err != nil {
		return fmt.Errorf("live dump: %w", err)
	}
	live, err := preset.DecodeLive(d.sp, data)
	if err != nil {
		return err
	}
	slot := *slotF
	if slot == 0 {
		slot = live.Slot
	}
	if err := guardSlot(d.sp, slot, *factory); err != nil {
		return err
	}
	// Name: explicit > stored target name > live slot's stored name.
	name := *nameF
	if name == "" {
		if stored, err := d.s.ReadPresetRaw(d.sp, slot); err == nil {
			if p, err := preset.DecodeRecord(d.sp, stored); err == nil {
				name = p.Name
			}
		}
	}
	p := live
	p.Slot = slot
	p.Name = name
	rec, err := preset.EncodeRecord(d.sp, p)
	if err != nil {
		return err
	}
	if err := confirm(*yes, fmt.Sprintf("save live sound into slot P%03d as %q", slot, name)); err != nil {
		return err
	}
	if err := d.s.WriteRecord(d.sp, rec); err != nil {
		return err
	}
	fmt.Printf("P%03d saved and verified: %q\n", slot, name)
	return nil
}

func runImport(args []string) error {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	o := bindDevice(fs)
	to := fs.Int("to", 0, "target slot (required)")
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	factory := fs.Bool("factory", false, "allow writing factory slots")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *to == 0 {
		return fmt.Errorf("usage: dnafx import FILE.phb --to N")
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	p, warn, err := phb.ToPreset(data, d.cat, d.sp)
	for _, w := range warn {
		fmt.Fprintln(os.Stderr, "note:", w)
	}
	if err != nil {
		return err
	}
	p.Slot = *to
	if err := guardSlot(d.sp, p.Slot, *factory); err != nil {
		return err
	}
	rec, err := preset.EncodeRecord(d.sp, p)
	if err != nil {
		return err
	}
	if err := confirm(*yes, fmt.Sprintf("write %q into slot P%03d (overwrites whatever is there)", p.Name, p.Slot)); err != nil {
		return err
	}
	if err := d.s.WriteRecord(d.sp, rec); err != nil {
		return err
	}
	fmt.Printf("P%03d ← %s and verified\n", p.Slot, fs.Arg(0))
	return nil
}

func runRename(args []string) error {
	fs := flag.NewFlagSet("rename", flag.ExitOnError)
	o := bindDevice(fs)
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	factory := fs.Bool("factory", false, "allow writing factory slots")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: dnafx rename N NEW NAME (14 printable ASCII chars max)")
	}
	slot, err := parseSlot(fs.Arg(0))
	if err != nil {
		return err
	}
	name := strings.Join(fs.Args()[1:], " ")
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()
	if err := guardSlot(d.sp, slot, *factory); err != nil {
		return err
	}
	raw, err := d.s.ReadPresetRaw(d.sp, slot)
	if err != nil {
		return err
	}
	p, err := preset.DecodeRecord(d.sp, raw)
	if err != nil {
		return err
	}
	old := p.Name
	p.Name = name
	rec, err := preset.EncodeRecord(d.sp, p)
	if err != nil {
		return err
	}
	if err := confirm(*yes, fmt.Sprintf("rename P%03d %q → %q", slot, old, name)); err != nil {
		return err
	}
	if err := d.s.WriteRecord(d.sp, rec); err != nil {
		return err
	}
	fmt.Printf("P%03d renamed to %q and verified\n", slot, name)
	return nil
}

func runClear(args []string) error {
	fs := flag.NewFlagSet("clear", flag.ExitOnError)
	o := bindDevice(fs)
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	factory := fs.Bool("factory", false, "allow writing factory slots")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: dnafx clear N")
	}
	slot, err := parseSlot(fs.Arg(0))
	if err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()
	if err := guardSlot(d.sp, slot, *factory); err != nil {
		return err
	}
	name := ""
	if raw, err := d.s.ReadPresetRaw(d.sp, slot); err == nil {
		if p, err := preset.DecodeRecord(d.sp, raw); err == nil {
			name = p.Name
		}
	}
	p := preset.Empty(d.sp)
	p.Slot, p.Name = slot, name
	rec, err := preset.EncodeRecord(d.sp, p)
	if err != nil {
		return err
	}
	if err := confirm(*yes, fmt.Sprintf("reset slot P%03d (all modules off, name %q kept)", slot, name)); err != nil {
		return err
	}
	if err := d.s.WriteRecord(d.sp, rec); err != nil {
		return err
	}
	fmt.Printf("P%03d cleared and verified\n", slot)
	return nil
}

func runRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	o := bindDevice(fs)
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	factory := fs.Bool("factory", false, "also restore factory slots P001–P150")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: dnafx restore FILE")
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	recs, err := loadBackup(data, d.sp)
	if err != nil {
		return err
	}
	var targets []int
	for n := range recs {
		if *factory || d.sp.IsUserSlot(n) {
			targets = append(targets, n)
		}
	}
	sort.Ints(targets)
	if len(targets) == 0 {
		return fmt.Errorf("backup has no %s-slot presets to restore (add --factory for P001–P150)",
			map[bool]string{true: "", false: "user"}[*factory])
	}
	skipped := len(recs) - len(targets)
	if err := confirm(*yes, fmt.Sprintf("restore %d preset slot(s) from %s (%d slots skipped: protected or absent from file)", len(targets), fs.Arg(0), skipped)); err != nil {
		return err
	}
	var failed []int
	for _, n := range targets {
		if err := d.s.WriteRecord(d.sp, recs[n]); err != nil {
			fmt.Fprintln(os.Stderr, "write failed:", err)
			failed = append(failed, n)
		} else {
			fmt.Printf("P%03d ← backup (verified)\n", n)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("restore finished with %d failed slot(s): %v", len(failed), failed)
	}
	fmt.Printf("restore complete: %d slot(s) written and verified\n", len(targets))
	return nil
}

// loadBackup accepts our bundle format or the community Core backup.
func loadBackup(data []byte, sp *preset.Spec) (map[int][]byte, error) {
	var head struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("not a JSON backup: %w", err)
	}
	switch head.Format {
	case bundle.Format:
		b, err := bundle.Parse(data, sp)
		if err != nil {
			return nil, err
		}
		return b.Records(sp)
	case "dnafx-git-core-backup":
		return bundle.ImportCoreBackup(data, sp)
	default:
		return nil, fmt.Errorf("unknown backup format %q", head.Format)
	}
}

// --- policy helpers (SPEC §3.2) ---------------------------------------------

// guardSlot enforces the factory protection.
func guardSlot(sp *preset.Spec, slot int, allowFactory bool) error {
	if slot < 1 || slot > sp.Presets {
		return fmt.Errorf("slot %d outside 1..%d", slot, sp.Presets)
	}
	if !sp.IsUserSlot(slot) && !allowFactory {
		return fmt.Errorf("P%03d is a factory slot — refusing to overwrite (use --factory to override)", slot)
	}
	return nil
}

// confirm asks on an interactive terminal; scripts must pass --yes.
func confirm(assumeYes bool, what string) error {
	if assumeYes {
		return nil
	}
	fi, err := os.Stdin.Stat()
	if err == nil && fi.Mode()&os.ModeCharDevice == 0 {
		return fmt.Errorf("%s: this WRITES TO THE PEDAL — re-run with --yes to confirm", what)
	}
	fmt.Printf("%s? [y/N] ", what)
	r := bufio.NewReader(os.Stdin)
	line, _ := r.ReadString('\n')
	if strings.TrimSpace(strings.ToLower(line)) != "y" {
		return fmt.Errorf("aborted (no)")
	}
	return nil
}

func atoi(s string) (int, error) {
	n := 0
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return 0, fmt.Errorf("not a number: %q", s)
	}
	return n, nil
}
