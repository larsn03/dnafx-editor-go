// Command dnafx is the Linux editor front-end for the Harley Benton
// DNAfx GiT series (SPEC.md). Read commands never touch flash; write commands
// require explicit verbs, confirm (or --yes), refuse factory slots, and are
// verified by re-reading (SPEC §3.2).
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/larsn03/dnafx-editor-go/catalog"
	"github.com/larsn03/dnafx-editor-go/device"
	"github.com/larsn03/dnafx-editor-go/device/fake"
	"github.com/larsn03/dnafx-editor-go/device/preset"
	"github.com/larsn03/dnafx-editor-go/device/protocol"
	"github.com/larsn03/dnafx-editor-go/device/transport"
	"github.com/larsn03/dnafx-editor-go/formats/phb"
)

const version = "0.2.0-m1m4"

const usage = `dnafx — Harley Benton DNAfx GiT editor (Go, Linux)

usage: dnafx <command> [flags]

read-only commands (never write flash):
  scan                    list connected DNAfx pedals
  info                    device identity            (read-only)
  sysinfo                 raw SYSTEM_GET payload (global settings, hex+text)
  list                    all 200 preset slots + names
  dump [slot]             live preset (or stored slot); --phb FILE exports
  diff A B                compare two stored presets
  backup FILE             full backup of every preset (+ integrity hash)
  irs                     installed impulse responses
  level                   show input / OTG levels

graphical editor:
  serve                   web GUI on http://127.0.0.1:8080/ (same rules apply)

device commands (change live sound, never flash):
  select N                switch preset (P###, flash untouched)
  page N                  switch display page
  knob M P V              live knob: module M param P (names ok) to value V
  exp N [K=V...]          read/set expression (function) assignments
  level input|otg N       set a global level
  ai -p BRIEF             generate a preset from text (offline bank or LLM)
  random [NAME]           random catalog-valid preset preview

flash commands (require --yes when not interactive):
  save [--slot N] [--name NAME]   store current live sound to flash
  import FILE.phb --to N          write a .phb preset into slot N
  rename N NAME                   rename a stored preset
  clear N                         reset slot N (keeps its name)
  restore FILE [--factory]        re-write user slots from a backup
  select does NOT write; factory slots P001–P150 are write-protected
  unless --factory is given.

common flags:
  --vid / --pid   override USB ids (default 0483:5703)
  --fake          talk to the built-in emulator instead of hardware
  --trace FILE    log every report frame (hex) to FILE
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	phb.ProgramVersion = version
	var err error
	switch os.Args[1] {
	case "scan":
		err = runScan(os.Args[2:])
	case "info":
		err = runInfo(os.Args[2:])
	case "sysinfo":
		err = runSysinfo(os.Args[2:])
	case "list":
		err = runList(os.Args[2:])
	case "dump":
		err = runDump(os.Args[2:])
	case "diff":
		err = runDiff(os.Args[2:])
	case "backup":
		err = runBackup(os.Args[2:])
	case "restore":
		err = runRestore(os.Args[2:])
	case "import":
		err = runImport(os.Args[2:])
	case "rename":
		err = runRename(os.Args[2:])
	case "clear":
		err = runClear(os.Args[2:])
	case "save":
		err = runSave(os.Args[2:])
	case "knob":
		err = runKnob(os.Args[2:])
	case "exp":
		err = runExp(os.Args[2:])
	case "random":
		err = runRandom(os.Args[2:])
	case "select":
		err = runSelect(os.Args[2:])
	case "level":
		err = runLevel(os.Args[2:])
	case "page":
		err = runPage(os.Args[2:])
	case "irs":
		err = runIrs(os.Args[2:])
	case "ai":
		err = runAI(os.Args[2:])
	case "serve":
		err = runServe(os.Args[2:])
	case "version":
		fmt.Println("dnafx", version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func runScan(args []string) error {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	vid := fs.Uint("vid", protocol.VID, "USB vendor id")
	pid := fs.Uint("pid", protocol.PID, "USB product id")
	if err := fs.Parse(args); err != nil {
		return err
	}
	list, err := transport.Discover(uint16(*vid), uint16(*pid))
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Printf("no DNAfx pedal found (looked for %04x:%04x)\nconnect the pedal via USB-C and retry\n", *vid, *pid)
		return nil
	}
	for _, d := range list {
		fmt.Println(d)
	}
	return nil
}

func runInfo(args []string) error {
	fs := flag.NewFlagSet("info", flag.ExitOnError)
	o := bindDevice(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := o.open()
	if err != nil {
		return err
	}
	defer d.s.Close()
	fmt.Printf("Model:     %s\n", d.info.Name)
	printIf("Firmware:", d.info.Firmware)
	printIf("Hardware:", d.info.Hardware)
	printIf("Software:", d.info.Software)
	fmt.Printf("Layout:    %s\n", d.sp)
	if d.knownModel {
		fmt.Print("Model is recognised and its layout registry is seeded.\n")
	} else {
		fmt.Printf("WARNING: model %q unknown — assuming Core layout; report this string (SPEC Phase 0).\n", d.info.Name)
	}
	fmt.Printf("Transport: %s\n", d.s.Description())
	if rawHex := strings.TrimSpace(fmt.Sprintf("%X", d.info.Raw)); rawHex != "" {
		fmt.Printf("Info raw:  %s\n", wrapHex(rawHex))
	}
	return nil
}

// --- shared device plumbing -------------------------------------------------

type dev struct {
	s          *device.Session
	info       *device.DeviceInfo
	sp         *preset.Spec
	cat        *catalog.Catalog
	knownModel bool
}

func bindDevice(fs *flag.FlagSet) *deviceFlags {
	o := &deviceFlags{}
	o.vid = fs.Uint("vid", protocol.VID, "USB vendor id")
	o.pid = fs.Uint("pid", protocol.PID, "USB product id")
	o.node = fs.String("node", "", "open this hidraw node directly")
	o.fake = fs.Bool("fake", false, "use the built-in emulator (no hardware needed)")
	o.trace = fs.String("trace", "", "log raw frames to this file")
	return o
}

type deviceFlags struct {
	vid, pid    *uint
	node, trace *string
	fake        *bool
}

func (f *deviceFlags) open() (*dev, error) {
	return openSession(*f.fake, *f.node, uint16(*f.vid), uint16(*f.pid), *f.trace)
}

func openSession(useFake bool, node string, vid, pid uint16, tracePath string) (*dev, error) {
	dv, err := openDevice(useFake, node, vid, pid)
	if err != nil {
		return nil, err
	}
	sess := device.New(dv)
	if tracePath != "" {
		f, err := os.Create(tracePath)
		if err != nil {
			sess.Close()
			return nil, err
		}
		sess.SetTrace(f)
	}
	info, err := sess.Connect()
	if err != nil {
		sess.Close()
		return nil, err
	}
	sp, known := preset.ForModel(info.Name)
	d := &dev{s: sess, info: info, sp: sp, knownModel: known}
	d.cat, err = catalogFor(sp.Model)
	if err != nil {
		sess.Close()
		return nil, err
	}
	if !known {
		fmt.Fprintf(os.Stderr, "note: unknown model %q, assuming %s layout\n", info.Name, sp.Label)
	}
	return d, nil
}

// catalogFor picks the effect catalogue matching the pedal generation.
func catalogFor(model string) (*catalog.Catalog, error) {
	if model == "core" {
		return catalog.Core()
	}
	return catalog.Official()
}

func openDevice(useFake bool, node string, vid, pid uint16) (transport.Device, error) {
	if useFake {
		return fake.New(), nil
	}
	if node != "" {
		return transport.Open(transport.Discovered{Node: node})
	}
	list, err := transport.Discover(vid, pid)
	if err != nil {
		return nil, err
	}
	switch len(list) {
	case 0:
		return nil, fmt.Errorf("%w (%04x:%04x): connect the pedal via USB-C, or use --fake", transport.ErrNotFound, vid, pid)
	case 1:
		return transport.Open(list[0])
	default:
		fmt.Fprintf(os.Stderr, "note: %d matching interfaces, using %s\n", len(list), list[0].Node)
		return transport.Open(list[0])
	}
}

func printIf(label, v string) {
	if v != "" {
		fmt.Printf("%-10s %s\n", label, v)
	}
}

// wrapHex groups a long hex dump into 32-byte lines for readability.
func wrapHex(s string) string {
	const per = 64 // 32 bytes = 64 hex chars
	var b strings.Builder
	for i := 0; i < len(s); i += per {
		end := min(i+per, len(s))
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(group(s[i:end]))
	}
	return b.String()
}

func group(s string) string {
	var sb strings.Builder
	sb.Grow(len(s) + len(s)/2)
	for i := range s {
		if i > 0 && i%4 == 0 {
			sb.WriteByte(' ')
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}
