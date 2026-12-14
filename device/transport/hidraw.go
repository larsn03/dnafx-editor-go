//go:build linux

// hidraw transport (SPEC §3.1 T1). Implemented with plain os/encoding —
// no cgo, no detach, coexists with snd-usb-audio and PipeWire.
package transport

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/larsn03/dnafx-editor-go/device/protocol"
)

const sysfsHidraw = "/sys/class/hidraw"

// Discover lists hidraw nodes whose parent USB device matches vid:pid.
func Discover(vid, pid uint16) ([]Discovered, error) {
	entries, err := os.ReadDir(sysfsHidraw)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // no hidraw on this system
	}
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", sysfsHidraw, err)
	}
	var out []Discovered
	for _, e := range entries {
		name := e.Name() // hidrawN
		link := filepath.Join(sysfsHidraw, name, "device")
		phys, err := filepath.EvalSymlinks(link)
		if err != nil {
			continue // raced with unplug, or non-USB hid device
		}
		usbDir, iface, ok := findUSBParent(phys)
		if !ok {
			continue
		}
		v, p, ok2 := readHexPair(usbDir, "idVendor", "idProduct")
		if !ok2 || v != uint32(vid) || p != uint32(pid) {
			continue
		}
		d := Discovered{
			Node:        filepath.Join("/dev", name),
			Vendor:      vid,
			Product:     pid,
			ProductName: readTrimmed(filepath.Join(usbDir, "product")),
			Interface:   iface,
		}
		if base := filepath.Base(usbDir); strings.HasPrefix(base, "usb") {
			d.Bus, _ = strconv.Atoi(strings.TrimPrefix(base, "usb"))
		}
		d.DevNum, _ = atoiFile(filepath.Join(usbDir, "devnum"))
		out = append(out, d)
	}
	return out, nil
}

// Open claims a discovered hidraw node.
func Open(d Discovered) (Device, error) {
	// Go's os file descriptors are close-on-exec by runtime default.
	f, err := os.OpenFile(d.Node, os.O_RDWR, 0)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("open %s: %w (install the udev rule from docs/99-dnafx.rules or run as a member of the device group)", d.Node, err)
		}
		return nil, fmt.Errorf("open %s: %w", d.Node, err)
	}
	return &hidrawDevice{f: f, d: d}, nil
}

type hidrawDevice struct {
	f *os.File
	d Discovered
}

func (h *hidrawDevice) WriteReport(r []byte) error {
	if len(r) != protocol.ReportSize {
		return fmt.Errorf("hidraw write: need %d-byte report, got %d", protocol.ReportSize, len(r))
	}
	_, err := h.f.Write(r)
	return err
}

func (h *hidrawDevice) ReadReport() ([]byte, error) {
	buf := make([]byte, protocol.ReportSize)
	n, err := h.f.Read(buf)
	if err != nil {
		return nil, err // closed fd surfaces here in the reader goroutine
	}
	return buf[:n], nil
}

func (h *hidrawDevice) Close() error { return h.f.Close() }

func (h *hidrawDevice) Description() string {
	return fmt.Sprintf("hidraw %s (USB %04x:%04x, interface %d)", h.d.Node, h.d.Vendor, h.d.Product, h.d.Interface)
}

// findUSBParent walks up from a physical device directory (…/1-1:1.0)
// until a directory carrying idVendor (the USB device node) is reached.
// Returns that directory and the interface number parsed from the leaf.
func findUSBParent(phys string) (dir string, iface int, ok bool) {
	base := filepath.Base(phys)
	if _, colon, found := strings.Cut(base, ":"); found {
		iface, _ = strconv.Atoi(strings.TrimPrefix(colon, "."))
	} else {
		iface = -1
	}
	for dir := phys; dir != "/" && dir != ""; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "idVendor")); err == nil {
			return dir, iface, true
		}
	}
	return "", iface, false
}

func readHexPair(dir, fa, fb string) (uint32, uint32, bool) {
	a, ok1 := parseHexFile(filepath.Join(dir, fa))
	b, ok2 := parseHexFile(filepath.Join(dir, fb))
	return a, b, ok1 && ok2
}

func parseHexFile(path string) (uint32, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 16, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

func atoiFile(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

func readTrimmed(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
