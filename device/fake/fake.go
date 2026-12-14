// Package fake provides an in-process pedal emulator used by tests and by
// `dnafx info --fake` on machines without hardware (SPEC §7 principle 3).
// It decodes host frames and answers with the hardware-verified grammar.
package fake

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/larsn03/dnafx-editor-go/device"
	"github.com/larsn03/dnafx-editor-go/device/protocol"
)

// Device is a transport.Device that answers like a DNAfx GiT Advanced.
type Device struct {
	replies chan []byte // 64-byte reports headed to the host
	parser  protocol.Parser

	mu       sync.Mutex
	selected int

	closed atomic.Bool
}

// New returns a running emulator.
func New() *Device {
	return &Device{replies: make(chan []byte, 512)}
}

// Selected reports the slot last selected by the host (for assertions).
func (f *Device) Selected() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.selected
}

func (f *Device) WriteReport(r []byte) error {
	if f.closed.Load() {
		return errors.New("fake device closed")
	}
	for _, fr := range f.parser.Push(protocol.UnwrapReport(r)) {
		f.respond(fr)
	}
	return nil
}

func (f *Device) ReadReport() ([]byte, error) {
	r, ok := <-f.replies
	if !ok {
		return nil, errors.New("fake device closed")
	}
	return r, nil
}

func (f *Device) Close() error {
	if f.closed.CompareAndSwap(false, true) {
		close(f.replies)
	}
	return nil
}

func (f *Device) Description() string { return "fake pedal emulator (DNAfx GiT Advanced)" }

func (f *Device) respond(fr protocol.Frame) {
	var reply []byte
	switch fr.Cmd {
	case device.CmdConnect:
		reply = protocol.Build(device.ReplyInfo, infoPayload())
	case device.CmdSelectPreset:
		if len(fr.Data) >= 1 {
			f.mu.Lock()
			f.selected = int(fr.Data[0])
			f.mu.Unlock()
		}
		reply = protocol.Build(device.ReplyPreset, fr.Data[:1])
	case device.CmdWritePreset, device.CmdSaveCurrent, device.CmdSaveOther:
		reply = protocol.Build(device.ReplyWriteOK, []byte{0x00})
	}
	if reply == nil {
		return
	}
	for _, r := range protocol.Chunk(reply) {
		f.replies <- r
	}
}

// infoPayload mimics the CONNECT reply: 32-byte name + three 7-byte version
// fields. Exact widths on real Advanced hardware are a Phase-0 item (SPEC R1).
func infoPayload() []byte {
	p := make([]byte, 32+21)
	copy(p[0:], "DNAfx GiT Advanced")
	copy(p[32:], "V1.0.0") // firmware
	copy(p[39:], "1.0.0")  // hardware
	copy(p[46:], "V1.0.0") // software
	return p
}
