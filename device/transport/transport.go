// Package transport provides byte-level 64-byte-report pipes to the pedal.
// T1 (hidraw) is the default Linux path (SPEC §3.1): no kernel detach, no
// USB bus reset, USB audio stays undisturbed.
package transport

import (
	"errors"
	"fmt"
)

// ErrNotFound is returned when no matching device is present.
var ErrNotFound = errors.New("no DNAfx device found")

// Discovered describes one candidate editor interface of a connected pedal.
type Discovered struct {
	Node        string // e.g. /dev/hidraw0
	Vendor      uint16
	Product     uint16
	ProductName string // product string from sysfs, may be empty
	Interface   int    // USB interface number backing this node
	Bus         int
	DevNum      int
}

func (d Discovered) String() string {
	name := d.ProductName
	if name == "" {
		name = "?"
	}
	return fmt.Sprintf("%-16s iface %d  USB %04x:%04x  bus %d dev %d  %q",
		d.Node, d.Interface, d.Vendor, d.Product, d.Bus, d.DevNum, name)
}

// Device is a pipe of fixed-size reports. Implementations must be safe for
// one concurrent reader and one concurrent writer.
type Device interface {
	WriteReport(r []byte) error
	ReadReport() ([]byte, error)
	Close() error
	Description() string
}
