package protocol

import "fmt"

// Frame is a decoded device→host frame.
type Frame struct {
	Cmd  byte
	Data []byte
}

func (f Frame) String() string { return fmt.Sprintf("cmd %#02x data % X", f.Cmd, f.Data) }

// Parser reassembles frames from an arbitrary byte stream (input reports,
// possibly chunked, possibly with a chunk-length header already removed or
// still present — it resynchronises on the AA 55 magic).
//
// Semantics mirror the field-verified reference implementation: the length
// field drives framing; a frame failing its CRC is dropped whole and counted
// (the device itself tolerates stale checksums, so are we on TX).
type Parser struct {
	buf    []byte
	BadCRC int
}

// Push feeds bytes and returns every frame newly completed by them.
func (p *Parser) Push(b []byte) []Frame {
	p.buf = append(p.buf, b...)
	var out []Frame
	for {
		i := indexMagic(p.buf)
		if i < 0 {
			// A trailing 0xAA could start a frame whose 0x55 hasn't arrived.
			if n := len(p.buf); n > 0 && p.buf[n-1] == 0xAA {
				p.buf = p.buf[n-1:]
			} else {
				p.buf = p.buf[:0]
			}
			break
		}
		p.buf = p.buf[i:]
		if len(p.buf) < FrameHeader {
			break
		}
		n := int(p.buf[2]) | int(p.buf[3])<<8
		if n < 1 || n > MaxBodyLen {
			// Bogus length: the AA55 we found is in-band noise, skip it.
			p.buf = p.buf[2:]
			continue
		}
		total := n + FrameHeader + FrameCRC
		if len(p.buf) < total {
			break
		}
		f := p.buf[:total]
		want := uint16(f[n+4])<<8 | uint16(f[n+5])
		if got := CRC16(f[2 : n+4]); got != want {
			p.BadCRC++
			p.buf = p.buf[total:] // drop the frame whole (reference behavior)
			continue
		}
		d := make([]byte, n-1)
		copy(d, f[5:n+4])
		out = append(out, Frame{Cmd: f[4], Data: d})
		p.buf = p.buf[total:]
	}
	return out
}

func indexMagic(b []byte) int {
	for i := range len(b) - 1 {
		if b[i] == 0xAA && b[i+1] == 0x55 {
			return i
		}
	}
	return -1
}
