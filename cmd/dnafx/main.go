// Command dnafx is the Linux editor front-end for the Harley Benton
// DNAfx GiT series (SPEC.md). M0 scope: scan, info, version.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/larsn03/dnafx-editor-go/device"
	"github.com/larsn03/dnafx-editor-go/device/fake"
	"github.com/larsn03/dnafx-editor-go/device/protocol"
	"github.com/larsn03/dnafx-editor-go/device/transport"
)

const version = "0.1.0-m0"

const usage = `dnafx — Harley Benton DNAfx GiT editor (Go, Linux)

usage: dnafx <command> [flags]

commands:
  scan    list connected DNAfx pedals (writes nothing to the device)
  info    connect and print device identity      (read-only)
  version print program version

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
	var err error
	switch os.Args[1] {
	case "scan":
		err = runScan(os.Args[2:])
	case "info":
		err = runInfo(os.Args[2:])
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
	vid := fs.Uint("vid", protocol.VID, "USB vendor id")
	pid := fs.Uint("pid", protocol.PID, "USB product id")
	node := fs.String("node", "", "open this hidraw node directly")
	fakeFlag := fs.Bool("fake", false, "use the built-in emulator (no hardware needed)")
	tracePath := fs.String("trace", "", "log raw frames to this file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	dev, err := openDevice(*fakeFlag, *node, uint16(*vid), uint16(*pid))
	if err != nil {
		return err
	}
	sess := device.New(dev)
	defer sess.Close()

	if *tracePath != "" {
		f, err := os.Create(*tracePath)
		if err != nil {
			return err
		}
		defer f.Close()
		sess.SetTrace(f)
	}

	info, err := sess.Connect()
	if err != nil {
		return err
	}
	fmt.Printf("Model:     %s\n", info.Name)
	printIf("Firmware:", info.Firmware)
	printIf("Hardware:", info.Hardware)
	printIf("Software:", info.Software)
	fmt.Printf("Transport: %s\n", sess.Description())
	if rawHex := strings.TrimSpace(fmt.Sprintf("%X", info.Raw)); rawHex != "" {
		fmt.Printf("Info raw:  %s\n", wrapHex(rawHex))
	}
	return nil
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

var _ io.Writer = (*os.File)(nil)
