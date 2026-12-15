// Package fake provides an in-process pedal emulator used by tests and by
// `dnafx … --fake`, following the behaviours the community tools verified
// against real hardware: INFO handshake, live select, READ_CURRENT dumps,
// the READ_ALL burst, per-slot reads, and full-record writes answered with
// WRITE_OK. It stores Core-generation (159 B) records.
package fake

import (
	"fmt"
	"io"
	"sync"

	"github.com/larsn03/dnafx-editor-go/device"
	"github.com/larsn03/dnafx-editor-go/device/preset"
	"github.com/larsn03/dnafx-editor-go/device/protocol"
)

// Device is a transport.Device emulating a pedal.
type Device struct {
	mu      sync.Mutex
	recs    [256][]byte // 1-based slot → 159-byte record (real firmware answers any slot byte 1..255)
	current int
	page    int
	levels  [2]int // input, otg
	replies chan []byte
	parser  protocol.Parser
	closed  bool

	sent []protocol.Frame // debug: all valid host frames received
}

// New builds an emulator with 200 plausible presets plus blank records from
// 201 on — mirroring the live Advanced, whose firmware replies to READ_PRESET
// for every slot byte up to 255.
func New() *Device {
	f := &Device{current: 1, page: 5, replies: make(chan []byte, 64), levels: [2]int{10, 10}}
	for n := 1; n <= 255; n++ {
		p := preset.Empty(&preset.Core)
		p.Slot = n
		if n <= 200 {
			p.Name = fmt.Sprintf("P%03d", n)
		}
		if n == 1 {
			p.Modules[0] = preset.Module{On: true, Type: 0, Words: []int{50, 50, 50, 50}}
		}
		if n == 151 {
			p.Name = "USER A"
			p.Modules[2] = preset.Module{On: true, Type: 27, Words: []int{50, 50, 50, 50, 70, 100}}
		}
		rec, err := preset.EncodeRecord(&preset.Core, p)
		if err != nil {
			panic(err)
		}
		f.recs[n] = rec
	}
	return f
}

func (f *Device) Description() string { return "fake pedal emulator (DNAfx GiT Advanced)" }

func (f *Device) WriteReport(r []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return io.ErrClosedPipe
	}
	frames := f.parser.Push(protocol.UnwrapReport(r))
	if len(frames) == 0 {
		return nil // partial report or noise: ignore like the device does
	}
	for i := range frames {
		f.sent = append(f.sent, frames[i])
		f.respond(&frames[i])
	}
	return nil
}

func (f *Device) ReadReport() ([]byte, error) {
	r, ok := <-f.replies
	if !ok {
		return nil, io.EOF
	}
	return r, nil
}

func (f *Device) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.replies)
	}
	return nil
}

// Sent returns every valid frame the host has sent (for assertions).
func (f *Device) Sent() []protocol.Frame {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]protocol.Frame(nil), f.sent...)
}

// Selected returns the currently selected slot.
func (f *Device) Selected() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current
}

func (f *Device) respond(fr *protocol.Frame) {
	switch fr.Cmd {
	case device.CmdConnect:
		f.queue(device.ReplyInfo, infoPayload())
	case device.CmdSelectPreset:
		if len(fr.Data) > 0 {
			if n := int(fr.Data[0]); n >= 1 && n <= 255 {
				f.current = n
			}
		}
		f.queue(device.ReplyPreset, []byte{byte(f.current)})
	case device.CmdReadCurrent:
		f.queue(device.ReplyDump, liveDump(f))
	case device.CmdReadPreset:
		n := 0
		if len(fr.Data) > 0 {
			n = int(fr.Data[0])
		}
		if n >= 1 && n <= 255 && f.recs[n] != nil {
			f.queue(device.ReplyPresetOne, f.recs[n])
		} else {
			f.queue(device.ReplyPresetOne, []byte{byte(n), 0xFF}) // error-ish marker
		}
	case device.CmdReadAll:
		for n := 1; n <= 200; n++ {
			f.queue(device.ReplyPresetData, f.recs[n])
		}
	case device.CmdWritePreset, device.CmdSaveCurrent, device.CmdSaveOther:
		if len(fr.Data) >= preset.Core.RecordLen {
			slot := int(fr.Data[0])
			if slot >= 1 && slot <= 255 {
				f.recs[slot] = append([]byte(nil), fr.Data[:preset.Core.RecordLen]...)
			}
		}
		f.queue(device.ReplyWriteOK, []byte{fr.Data[0], 0})
	case device.CmdNames:
		f.queue(device.ReplyIRNames, irPayload())
	case device.CmdSystemGet:
		f.queue(device.ReplySystemGet, systemPayload())
	case device.CmdInputLevel:
		f.level(&f.levels[0], fr)
		f.queue(device.ReplyInputLevel, []byte{byte(f.levels[0]), 0})
	case device.CmdOTGLevel:
		f.level(&f.levels[1], fr)
		f.queue(device.ReplyOTGLevel, []byte{byte(f.levels[1]), 0})
	case device.CmdPage:
		if len(fr.Data) > 0 {
			f.page = int(fr.Data[0])
		}
		// no reply, like the real thing
	case device.CmdFunction:
		f.patchExp(fr.Data, 0)
		f.queue(device.ReplyExp, fr.Data)
	case device.CmdExpVol:
		f.patchExp(fr.Data, 3)
		f.queue(device.ReplyExp, fr.Data)
	}
}

func (f *Device) level(slot *int, fr *protocol.Frame) {
	// get = bare [0x00]; set = [value, 0]. Only a two-byte payload writes.
	if len(fr.Data) >= 2 && fr.Data[0] <= 21 {
		*slot = int(fr.Data[0])
	}
}

// patchExp writes expression words into the *live* record of the current
// slot (RAM semantics; the CLI verifies via the READ_CURRENT dump).
func (f *Device) patchExp(data []byte, base int) {
	rec := f.recs[f.current]
	off := 1 + preset.Core.NameLen + 2*wordTotal() + base*2
	for i := 0; i+1 < len(data); i += 2 {
		if off+i+1 < len(rec) {
			rec[off+i], rec[off+i+1] = data[i], data[i+1]
		}
	}
}

func (f *Device) queue(cmd byte, payload []byte) {
	for _, r := range protocol.Chunk(protocol.Build(cmd, payload)) {
		f.replies <- r
	}
}

// liveDump builds the READ_CURRENT payload: [slot, page] + module words + exp.
func liveDump(f *Device) []byte {
	p, err := preset.DecodeRecord(&preset.Core, f.recs[f.current])
	if err != nil {
		return []byte{byte(f.current), 0}
	}
	p.Page = f.page
	p.Slot = f.current
	out := make([]byte, 0, 146)
	out = append(out, byte(p.Slot), byte(p.Page))
	for i := range preset.Core.Words {
		m := p.Modules[i]
		if m.On {
			out = append(out, 1, 0)
		} else {
			out = append(out, 0, 0)
		}
		out = append(out, byte(m.Type), byte(m.Type>>8))
		for _, w := range m.Words {
			out = append(out, byte(w), byte(w>>8))
		}
	}
	for _, v := range p.Exp {
		out = append(out, byte(v), byte(v>>8))
	}
	return out
}

func wordTotal() int {
	t := 0
	for _, n := range preset.Core.Words {
		t += n
	}
	return t
}

func irPayload() []byte {
	b := make([]byte, 4*32)
	names := []string{"FACTORY 01", "FACTORY 02", "USER IR-A", "EMPTY"}
	for i, n := range names {
		copy(b[i*32:], n)
	}
	return b
}

// systemPayload fakes the SYSTEM_GET global-settings block: a few plausible
// bytes plus a device tag, mirroring what the real reply is expected to hold.
func systemPayload() []byte {
	b := make([]byte, 40)
	b[0] = 0x01
	b[1], b[2] = 12, 12 // guitar / output trim
	b[3] = 9            // drum volume
	b[4], b[5] = 120, 0 // drum tempo (LE word, 120 bpm)
	copy(b[8:], []byte("HB120"))
	return b
}

func infoPayload() []byte {
	b := make([]byte, 96)
	copy(b, []byte("DNAfx GiT Advanced"))
	copy(b[32:], []byte("V1.0.0"))
	copy(b[48:], []byte("1.0.0"))
	copy(b[64:], []byte("V1.0.0"))
	return b
}
