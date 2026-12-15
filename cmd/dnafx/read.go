package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/larsn03/dnafx-editor-go/device"
	"github.com/larsn03/dnafx-editor-go/device/preset"
	"github.com/larsn03/dnafx-editor-go/formats/bundle"
	"github.com/larsn03/dnafx-editor-go/formats/phb"
)

// runSysinfo dumps the SYSTEM_GET (0x8C) payload: the official editor's
// global-settings read. Layout is not decoded yet, so we print hex plus any
// printable runs; every byte is read-only information for Phase-0 records.
func runSysinfo(args []string) error {
	fs := flag.NewFlagSet("sysinfo", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()
	f, err := d.s.ExchangeRead(device.CmdSystemGet, []byte{0x01}, device.ReplySystemGet)
	if err != nil {
		return err
	}
	fmt.Printf("SYSTEM_GET reply 0x%02X, %d bytes:\n%s\n",
		f.Cmd, len(f.Data), wrapHex(hexString(f.Data)))
	if runs := printableRunsLocal(f.Data); len(runs) > 0 {
		fmt.Println("strings:", strings.Join(runs, ", "))
	}
	return nil
}

// printableRunsLocal extracts runs of ≥3 printable ASCII (IR/serial hints).
func printableRunsLocal(b []byte) []string {
	var out []string
	start := -1
	for i, v := range b {
		ok := v >= 0x20 && v < 0x7f
		if ok && start < 0 {
			start = i
		}
		if (!ok || i == len(b)-1) && start >= 0 {
			end := i
			if ok && i == len(b)-1 {
				end = i + 1
			}
			if end-start >= 3 {
				out = append(out, string(b[start:end]))
			}
			start = -1
		}
	}
	return out
}

func runList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	recs, st, err := d.s.ReadAll(d.sp)
	if err != nil {
		return err
	}
	live := -1
	if f, err := d.s.ExchangeRead(d.sp.ReadCurrentCmd, []byte{0}, d.sp.ReadCurrentReply); err == nil && len(f.Data) > 0 {
		live = int(f.Data[0])
	}
	for n := 1; n <= d.sp.Presets; n++ {
		rec, ok := recs[n]
		if !ok {
			fmt.Printf("P%03d  %-16s %s\n", n, "—", "(no data)")
			continue
		}
		name := "?"
		if p, err := preset.DecodeRecord(d.sp, rec); err == nil {
			name = p.Name
		}
		mark := " "
		if d.sp.IsUserSlot(n) {
			mark = "U" // user-writable
		}
		if n == live {
			mark += ">"
		}
		fmt.Printf("P%03d %s %-16s\n", n, mark, name)
	}
	fmt.Printf("\n%d of %d presets read; gaps filled individually: %d", len(recs), d.sp.Presets, st.GapsFilled)
	if len(st.Missing) > 0 {
		fmt.Printf(", missing: %v", st.Missing)
	}
	fmt.Println()
	return nil
}

func runDump(args []string) error {
	fs := flag.NewFlagSet("dump", flag.ExitOnError)
	o := bindDevice(fs)
	phbOut := fs.String("phb", "", "write an official-compatible .phb file")
	raw := fs.Bool("raw", false, "print the raw record hex")
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	var (
		p    *preset.Preset
		rec  []byte
		slot int
	)
	if rest := fs.Args(); len(rest) > 0 {
		if slot, err = parseSlot(rest[0]); err != nil {
			return err
		}
		rec, err = d.s.ReadPresetRaw(d.sp, slot)
		if err != nil {
			return err
		}
		p, err = preset.DecodeRecord(d.sp, rec)
	} else {
		rec, err = d.s.CurrentDump(d.sp)
		if err != nil {
			return err
		}
		p, err = preset.DecodeLive(d.sp, rec)
		if err == nil {
			// live dumps carry no name; borrow it from the stored record
			if stored, err2 := d.s.ReadPresetRaw(d.sp, p.Slot); err2 == nil {
				if sp2, err3 := preset.DecodeRecord(d.sp, stored); err3 == nil {
					p.Name = sp2.Name
				}
			}
		}
	}
	if err != nil {
		return err
	}
	if *raw {
		fmt.Println(wrapHex(hexString(rec)))
	}
	if *phbOut != "" {
		data, err := phb.FromPreset(p, d.cat, d.sp)
		if err != nil {
			return err
		}
		if err := os.WriteFile(*phbOut, data, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "wrote %s\n", *phbOut)
	}
	if !*raw || *phbOut != "" {
		renderPreset(os.Stdout, p, d.cat)
	}
	return nil
}

func runBackup(args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	o := bindDevice(fs)
	force := fs.Bool("force", false, "overwrite an existing file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: dnafx backup FILE")
	}
	out := fs.Arg(0)
	if _, err := os.Stat(out); err == nil && !*force {
		return fmt.Errorf("%s exists (use --force to overwrite)", out)
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()

	recs, st, err := d.s.ReadAll(d.sp)
	if err != nil {
		return err
	}
	b, err := bundle.Build(d.sp, d.info.Firmware, recs, time.Now())
	if err != nil {
		return err
	}
	data, err := b.Bytes()
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return err
	}
	// Parse it straight back: the file must satisfy its own integrity hash.
	if _, err := bundle.Parse(data, d.sp); err != nil {
		return fmt.Errorf("backup written but failed self-check: %w", err)
	}
	fmt.Printf("backed up %d presets (%d B records) to %s\n", len(b.Slots), b.RecordLen, out)
	fmt.Printf("sha256: %s\n", b.SHA256)
	if len(st.Missing) > 0 {
		fmt.Printf("warning: %d slots unreadable: %v\n", len(st.Missing), st.Missing)
	}
	return nil
}

func runIrs(args []string) error {
	fs := flag.NewFlagSet("irs", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()
	names, raw, err := d.s.IRNames()
	if err != nil {
		return err
	}
	for i, n := range names {
		fmt.Printf("IR %02d  %s\n", i+1, n)
	}
	if len(names) == 0 {
		fmt.Printf("(payload had no printable names; %d raw bytes — inspect with --trace)\n", len(raw))
	}
	return nil
}

func runPage(args []string) error {
	fs := flag.NewFlagSet("page", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: dnafx page N   (5 = preset screen, 6+i = module i)")
	}
	n, err := strconv.Atoi(fs.Arg(0))
	if err != nil || n < 0 || n > 14 {
		return fmt.Errorf("page must be 0..14")
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()
	if err := d.s.SetPage(n); err != nil {
		return err
	}
	fmt.Printf("display page → %d (screen only, nothing in flash)\n", n)
	return nil
}

// --- small shared helpers ---------------------------------------------------

func parseSlot(s string) (int, error) {
	n := 0
	if _, err := fmt.Sscanf(s, "P%d", &n); err != nil || n == 0 {
		var e error
		n, e = strconv.Atoi(s)
		if e != nil {
			return 0, fmt.Errorf("bad slot %q (use N or PNNN)", s)
		}
	}
	return n, nil
}

func hexString(b []byte) string {
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, len(b)*2)
	for _, v := range b {
		out = append(out, digits[v>>4], digits[v&0xF])
	}
	return string(out)
}
