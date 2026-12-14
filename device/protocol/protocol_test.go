package protocol_test

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"

	"github.com/larsn03/dnafx-editor-go/device/protocol"
)

func hx(s string) []byte { // "aa 55 02" -> bytes
	var b []byte
	for i := 0; i < len(s); i += 3 {
		var v int
		fmt.Sscanf(s[i:i+2], "%02x", &v)
		b = append(b, byte(v))
	}
	return b
}

// TestBuildGolden pins Build against byte-exact captures of official traffic
// (SPEC.md Appendix A). These frames were verified against the pedal.
func TestBuildGolden(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		cmd  byte
		data []byte
		want string // full frame, no report header
	}{
		{"CONNECT", 0x00, []byte{0x00}, "aa 55 02 00 00 00 12 97"},
		{"READ_CURRENT", 0x31, []byte{0x01}, "aa 55 02 00 31 01 34 12"},
		{"READ_ALL", 0xa0, []byte{0x01}, "aa 55 02 00 a0 01 1f c8"},
		{"IR_NAMES", 0xc1, []byte{0x01}, "aa 55 02 00 c1 01 27 d3"},
		{"SYSTEM_GET", 0x8c, []byte{0x01}, "aa 55 02 00 8c 01 5c 43"},
		{"PAGE_5", 0xb4, []byte{0x05, 0x00}, "aa 55 03 00 b4 05 00 cc e7"},
		{"SELECT_1", 0x96, []byte{0x01}, "aa 55 02 00 96 01 b0 fb"},
		{"SELECT_2", 0x96, []byte{0x02}, "aa 55 02 00 96 02 80 98"},
		{"SELECT_3", 0x96, []byte{0x03}, "aa 55 02 00 96 03 90 b9"},
		{"SELECT_95", 0x96, []byte{0x5f}, "aa 55 02 00 96 5f 0b c0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := protocol.Build(c.cmd, c.data)
			if want := hx(c.want); !bytes.Equal(got, want) {
				t.Fatalf("frame mismatch:\n got % X\nwant % X", got, want)
			}
		})
	}
}

// TestCRCVectors checks the raw CRC values behind the Appendix A captures.
func TestCRCVectors(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		body []byte
		want uint16
	}{
		{hx("02 00 00 00"), 0x1297},
		{hx("02 00 a0 01"), 0x1fc8},
		{hx("02 00 96 01"), 0xb0fb},
		{hx("03 00 b4 05 00"), 0xcce7},
	} {
		if got := protocol.CRC16(c.body); got != c.want {
			t.Errorf("CRC16(% X) = %04x, want %04x", c.body, got, c.want)
		}
	}
}

// TestChunkGolden reproduces the 64-byte OUT report shape: [chunkLen] [frame] [pad].
func TestChunkGolden(t *testing.T) {
	t.Parallel()
	frame := hx("aa 55 02 00 96 01 b0 fb")
	reports := protocol.Chunk(frame)
	if len(reports) != 1 {
		t.Fatalf("want 1 report, got %d", len(reports))
	}
	r := reports[0]
	if len(r) != protocol.ReportSize {
		t.Fatalf("report size %d", len(r))
	}
	if r[0] != 0x08 {
		t.Errorf("chunk header = %#02x, want 08", r[0])
	}
	if !bytes.Equal(r[1:9], frame) {
		t.Errorf("payload mismatch: % X", r[1:9])
	}
	for i := 9; i < len(r); i++ {
		if r[i] != 0 {
			t.Fatalf("padding byte %d = %#02x", i, r[i])
		}
	}
}

// TestParseCapturedReports decodes every well-formed Appendix A capture from
// its full 64-byte report form (the SPEC M0 acceptance criterion).
func TestParseCapturedReports(t *testing.T) {
	t.Parallel()
	captures := []struct {
		report string // full 64-byte report hex
		cmd    byte
		data   []byte
	}{
		{captureReport("aa 55 02 00 00 00 12 97"), 0x00, []byte{0x00}},
		{captureReport("aa 55 02 00 31 01 34 12"), 0x31, []byte{0x01}},
		{captureReport("aa 55 02 00 a0 01 1f c8"), 0xa0, []byte{0x01}},
		{captureReport("aa 55 02 00 c1 01 27 d3"), 0xc1, []byte{0x01}},
		{captureReport("aa 55 02 00 8c 01 5c 43"), 0x8c, []byte{0x01}},
		{captureReport("aa 55 02 00 96 01 b0 fb"), 0x96, []byte{0x01}},
		{captureReport("aa 55 02 00 96 02 80 98"), 0x96, []byte{0x02}},
		{captureReport("aa 55 02 00 96 03 90 b9"), 0x96, []byte{0x03}},
	}
	for _, c := range captures {
		var p protocol.Parser
		fs := p.Push(hx(c.report))
		if len(fs) != 1 {
			t.Fatalf("captured report parsed to %d frames", len(fs))
		}
		if fs[0].Cmd != c.cmd || !bytes.Equal(fs[0].Data, c.data) {
			t.Errorf("decoded %v, want cmd %02x data % X", fs[0], c.cmd, c.data)
		}
		if p.BadCRC != 0 {
			t.Errorf("BadCRC = %d, want 0", p.BadCRC)
		}
	}
}

// TestBadCRCDetected proves the parser counts and drops frames whose CRC
// does not match, then resynchronises cleanly on the next frame. (The
// "stale checksum" mystery of earlier analyses was an analysis artefact:
// all official captures fit the init-0 rule exactly.)
func TestBadCRCDetected(t *testing.T) {
	t.Parallel()
	good := protocol.Build(0x96, []byte{0x01})
	bad := protocol.Build(0x96, []byte{0x02})
	bad[len(bad)-1] ^= 0xff // corrupt low CRC byte
	var p protocol.Parser
	fs := p.Push(append(append([]byte{}, bad...), good...))
	if len(fs) != 1 || fs[0].Data[0] != 0x01 {
		t.Fatalf("frames = %v, want the good one only", fs)
	}
	if p.BadCRC != 1 {
		t.Fatalf("BadCRC = %d, want 1", p.BadCRC)
	}
}

// TestRoundTripThroughReports is the SPEC §10.1 property test:
// parse(reports(build(f))) == f for payload sizes spanning chunk boundaries.
func TestRoundTripThroughReports(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(20260709))
	for _, n := range []int{0, 1, 2, 61, 62, 63, 64, 127, 159, 160, 300, 1000} {
		data := make([]byte, n)
		rng.Read(data)
		cmd := byte(rng.Intn(0x100))
		frame := protocol.Build(cmd, data)

		var p protocol.Parser
		var got []protocol.Frame
		for _, r := range protocol.Chunk(frame) {
			got = append(got, p.Push(protocol.UnwrapReport(r))...)
		}
		if len(got) != 1 {
			t.Fatalf("n=%d: %d frames, want 1 (badcrc %d)", n, len(got), p.BadCRC)
		}
		if got[0].Cmd != cmd || !bytes.Equal(got[0].Data, data) {
			t.Fatalf("n=%d round-trip mismatch (cmd %02x vs %02x)", n, got[0].Cmd, cmd)
		}
		if p.BadCRC != 0 {
			t.Fatalf("n=%d BadCRC = %d", n, p.BadCRC)
		}
	}
}

// TestInBandMagic verifies the bogus-length guard: an AA 55 pair inside
// record data (e.g. preset bytes) never hijacks framing when the stream is
// in sync, and a desynchronised AA 55 with an insane length is skipped.
func TestInBandMagic(t *testing.T) {
	t.Parallel()
	var p protocol.Parser
	// garbage AA55 claiming a huge length, followed by a real frame
	garbage := hx("aa 55 aa 55")
	frame := protocol.Build(0x96, []byte{0x2a})
	fs := p.Push(append(garbage, frame...))
	if len(fs) != 1 || fs[0].Cmd != 0x96 || fs[0].Data[0] != 0x2a {
		t.Fatalf("in-band magic not skipped: %v", fs)
	}
}

// TestSplitAcrossReports feeds one large frame through byte-by-byte delivery.
func TestSplitAcrossReports(t *testing.T) {
	t.Parallel()
	data := make([]byte, 200)
	for i := range data {
		data[i] = byte(i)
	}
	frame := protocol.Build(0xc3, data)

	var p protocol.Parser
	var fs []protocol.Frame
	for _, r := range protocol.Chunk(frame) {
		payload := protocol.UnwrapReport(r)
		for i := 0; i < len(payload); i++ { // drip one byte at a time
			fs = append(fs, p.Push(payload[i:i+1])...)
		}
	}
	if len(fs) != 1 || !bytes.Equal(fs[0].Data, data) {
		t.Fatalf("drip-fed parse failed: %d frames", len(fs))
	}
}

// captureReport wraps frame bytes in a plausible 64-byte OUT capture.
func captureReport(frameHex string) string {
	f := hx(frameHex)
	r := protocol.Chunk(f)[0]
	var sb []byte
	for i, b := range r {
		if i > 0 {
			sb = append(sb, ' ')
		}
		sb = append(sb, fmt.Sprintf("%02x", b)...)
	}
	return string(sb)
}
