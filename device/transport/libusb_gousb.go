//go:build gousb

// T2 fallback transport (SPEC §3.1): raw libusb bulk endpoints, the sequence
// proven by the lminiero C editor — detach kernel driver, claim, bulk
// OUT 0x02 / IN 0x81, release on exit. Requires libusb-1.0 headers; build
// with -tags gousb. Deliberately NOT doing a USB bus reset (SPEC §9 policy
// 4). Untested until a Phase-0 run builds it against libusb-devel + hardware.
package transport

import (
	"fmt"

	"github.com/google/gousb"

	"github.com/larsn03/dnafx-editor-go/device/protocol"
)

const (
	epInNum  = 1 // bulk IN  endpoint 0x81 (lminiero/usb.c)
	epOutNum = 2 // bulk OUT endpoint 0x02
)

func openLibUSB(d Discovered) (transportDevice, error) {
	ctx := gousb.NewContext()
	defer ctx.Close()
	dev, err := ctx.OpenDeviceWithVIDPID(gousb.ID(protocol.VID), gousb.ID(protocol.PID))
	if err != nil {
		return nil, fmt.Errorf("libusb open %04x:%04x: %w", protocol.VID, protocol.PID, err)
	}
	if dev == nil {
		return nil, ErrNotFound
	}
	if err := dev.SetAutoDetach(true); err != nil {
		dev.Close()
		return nil, fmt.Errorf("auto-detach: %w", err)
	}
	cfgNum, err := dev.ActiveConfigNum()
	if err != nil {
		dev.Close()
		return nil, fmt.Errorf("active config: %w", err)
	}
	cfg, err := dev.Config(cfgNum) // claims the device, detaches kernel drivers
	if err != nil {
		dev.Close()
		return nil, fmt.Errorf("config %d: %w", cfgNum, err)
	}
	iface, err := cfg.Interface(d.Interface, 0)
	if err != nil {
		cfg.Close()
		dev.Close()
		return nil, fmt.Errorf("interface %d: %w", d.Interface, err)
	}
	out, err := iface.OutEndpoint(epOutNum)
	if err != nil {
		iface.Close()
		cfg.Close()
		dev.Close()
		return nil, fmt.Errorf("bulk OUT endpoint %d: %w", epOutNum, err)
	}
	in, err := iface.InEndpoint(epInNum)
	if err != nil {
		iface.Close()
		cfg.Close()
		dev.Close()
		return nil, fmt.Errorf("bulk IN endpoint %d: %w", epInNum, err)
	}
	return &libusbDevice{
		iface: iface, cfg: cfg, dev: dev, ctx: ctx,
		in: in, out: out, n: d,
	}, nil
}

type transportDevice = Device

type libusbDevice struct {
	iface *gousb.Interface
	cfg   *gousb.Config
	dev   *gousb.Device
	ctx   *gousb.Context
	in    *gousb.InEndpoint
	out   *gousb.OutEndpoint
	n     Discovered
}

func (l *libusbDevice) WriteReport(r []byte) error {
	if len(r) != protocol.ReportSize {
		return fmt.Errorf("libusb write: need %d-byte report, got %d", protocol.ReportSize, len(r))
	}
	_, err := l.out.Write(r)
	return err
}

func (l *libusbDevice) ReadReport() ([]byte, error) {
	buf := make([]byte, protocol.ReportSize)
	n, err := l.in.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

// Close unwinds in reverse order; gousb re-attaches kernel drivers on release
// so the audio/HID stack gets the device back.
func (l *libusbDevice) Close() error {
	l.iface.Close()
	l.cfg.Close()
	l.dev.Close()
	return l.ctx.Close()
}

func (l *libusbDevice) Description() string {
	return fmt.Sprintf("libusb %04x:%04x (interface %d, bulk %02x/%02x)", protocol.VID, protocol.PID, l.n.Interface, 0x80|epInNum, epOutNum)
}
