// Package protocol implements the DNAfx GiT wire framing (SPEC.md §4).
//
// Frame grammar (hardware-verified against core/GiT captures):
//
//	AA 55 | len (u16 LE) | cmd (1) | data (len-1 bytes) | crc_hi crc_lo
//
// len counts cmd+data; total frame size is len+6. The CRC is
// CRC-16/CCITT-FALSE-shaped (poly 0x1021, no reflection) over
// [len_lo len_hi cmd data...], **init 0x0000**, final XOR 0xFFFF,
// transmitted big-endian. Verified against every official-app capture:
// all ten canned frames in lminiero's C editor and 95 of the 201
// DNAfx_Hack captures (the remaining 106 were synthesized with a buggy
// incrementer; the pedal demonstrably does not validate TX CRC — the C
// editor sends SELECT frames with the CRC bytes missing entirely).
// The same rule was field-validated on device RX by the WebHID editor.
package protocol

// USB identity of the whole DNAfx GiT series (original, Core, Advanced).
const (
	VID = 0x0483
	PID = 0x5703
)

// Report geometry (§4.3): frames travel inside fixed 64-byte HID reports,
// each prefixed by a chunk-length byte.
const (
	ReportSize  = 64
	MaxChunk    = ReportSize - 1 // payload bytes per report (header byte takes one)
	MaxBodyLen  = 4096           // sanity bound for the length field
	FrameHeader = 4              // AA 55 len len
	FrameCRC    = 2
)

var crcTable [256]uint16

func init() {
	for i := range crcTable {
		c := uint16(i) << 8
		for range 8 {
			if c&0x8000 != 0 {
				c = (c << 1) ^ 0x1021
			} else {
				c <<= 1
			}
		}
		crcTable[i] = c
	}
}

// CRC16 returns the on-wire CRC value for data: CCITT-FALSE with init 0x0000
// and final XOR 0xFFFF (i.e. the inverted running register).
func CRC16(data []byte) uint16 {
	c := uint16(0x0000)
	for _, b := range data {
		c = (c << 8) ^ crcTable[byte(c>>8)^b]
	}
	return ^c
}

// Build assembles a frame for cmd with the given data payload.
func Build(cmd byte, data []byte) []byte {
	n := 1 + len(data) // cmd + data, as counted by the length field
	f := make([]byte, 0, n+FrameHeader+FrameCRC)
	f = append(f, 0xAA, 0x55, byte(n), byte(n>>8), cmd)
	f = append(f, data...)
	c := CRC16(f[2:])
	return append(f, byte(c>>8), byte(c))
}
