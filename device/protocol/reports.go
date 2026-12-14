package protocol

// Chunk splits a frame into fixed 64-byte output reports:
//
//	[chunkLen (1)] [frame bytes ≤ 63] [zero pad to 64]
//
// This single rule explains the ubiquitous "08" prefix seen in all legacy
// captures (it is the chunk length, not a report ID; SPEC §4.3).
func Chunk(frame []byte) [][]byte {
	var out [][]byte
	for len(frame) > 0 {
		n := min(len(frame), MaxChunk)
		r := make([]byte, ReportSize)
		r[0] = byte(n)
		copy(r[1:], frame[:n])
		out = append(out, r)
		frame = frame[n:]
	}
	return out
}

// UnwrapReport returns the frame bytes carried by an input report, applying
// the same chunk-length rule in reverse. If the header is implausible
// (device/firmware sends bare payloads on some paths) the report is passed
// through unchanged — the Parser resynchronises on the magic anyway.
func UnwrapReport(r []byte) []byte {
	if n := len(r); n > 1 && r[0] > 0 && int(r[0]) < n {
		return r[1 : 1+int(r[0])]
	}
	return r
}
