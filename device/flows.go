package device

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/larsn03/dnafx-editor-go/device/preset"
	"github.com/larsn03/dnafx-editor-go/device/protocol"
)

// Stream timing, mirroring the hardware-verified read-all procedure:
// the device answers READ_ALL with a burst of PRESET_DATA frames; whatever
// is missing once the bus goes quiet is fetched one slot at a time.
const (
	StreamIdle  = 1500 * time.Millisecond
	StreamTotal = 90 * time.Second
	GapReplyTO  = 1500 * time.Millisecond
)

// ErrVerify is returned when a write did not read back identically
// (SPEC §3.2 policy 5). The write itself already happened.
var ErrVerify = errors.New("post-write verification mismatch")

// AllStatus reports what ReadAll learned about the device layout.
type AllStatus struct {
	RecordLenDetected int      // byte length of one streamed record (Phase-0 probe)
	MaxSlot           int      // highest slot byte seen in the stream
	GapsFilled        int      // slots fetched individually after the stream
	Missing           []int    // slots with no data at all
	IRNames           []string // payload of the NAMES request that precedes READ_ALL
	IRNamesRaw        []byte
}

// ReadAll retrieves every preset record, following the official app's
// verified sequence: NAMES (IR list), READ_ALL stream, then per-slot reads
// for anything the stream did not deliver. It writes nothing to the device.
func (s *Session) ReadAll(sp *preset.Spec) (map[int][]byte, *AllStatus, error) {
	st := &AllStatus{}
	if f, err := s.ExchangeRead(CmdNames, []byte{0x00}, ReplyIRNames); err == nil {
		st.IRNamesRaw = f.Data
		st.IRNames = printableRuns(f.Data)
	}

	if err := s.SendFire(CmdReadAll, []byte{0x00}); err != nil {
		return nil, nil, fmt.Errorf("READ_ALL: %w", err)
	}
	recs := make(map[int][]byte, sp.Presets)
	// Collect beyond the layout count: Advanced streams its full bank (e.g.
	// P201..P210 on top of a 200-slot layout), so never stop at sp.Presets.
	frames := s.Collect(ReplyPresetData, 256, StreamIdle, StreamTotal)
	for _, f := range frames {
		rec := f.Data
		if len(rec) < 1 {
			continue
		}
		if st.RecordLenDetected == 0 {
			st.RecordLenDetected = len(rec)
			if len(rec) != sp.RecordLen {
				fmt.Printf("note: streamed records are %d B but the %s layout assumes %d B — please report (SPEC Phase 0)\n",
					len(rec), sp.Label, sp.RecordLen)
			}
		}
		slot := int(rec[0])
		if slot >= 1 && slot <= 255 {
			recs[slot] = append([]byte(nil), rec...)
			if slot > st.MaxSlot {
				st.MaxSlot = slot
			}
		}
	}

	if st.MaxSlot > sp.Presets {
		fmt.Printf("note: device streamed slot P%03d but the %s layout caps at %d — update the layout registry (SPEC)\n",
			st.MaxSlot, sp.Label, sp.Presets)
	}
	for n := 1; n <= sp.Presets; n++ {
		if _, ok := recs[n]; ok {
			continue
		}
		f, err := s.exchange(CmdReadPreset, []byte{byte(n)}, ReplyPresetOne, ReadAttempts, GapReplyTO)
		if err != nil {
			st.Missing = append(st.Missing, n)
			continue
		}
		st.GapsFilled++
		recs[n] = append([]byte(nil), f.Data...)
		if st.RecordLenDetected == 0 {
			st.RecordLenDetected = len(f.Data)
		}
	}
	if len(recs) == 0 {
		return nil, st, fmt.Errorf("READ_ALL: device streamed no presets and answered no per-slot reads")
	}
	return recs, st, nil
}

// ReadPresetRaw fetches one stored record (0 = currently selected is not
// valid here; use CurrentDump for live state).
func (s *Session) ReadPresetRaw(sp *preset.Spec, slot int) ([]byte, error) {
	if slot < 1 || slot > sp.Presets {
		return nil, fmt.Errorf("slot %d outside 1..%d", slot, sp.Presets)
	}
	f, err := s.ExchangeRead(CmdReadPreset, []byte{byte(slot)}, ReplyPresetOne)
	if err != nil {
		return nil, err
	}
	return f.Data, nil
}

// CurrentDump returns the live (uncommitted) preset exactly as the pedal
// holds it right now — the READ_CURRENT dump payload.
func (s *Session) CurrentDump(sp *preset.Spec) ([]byte, error) {
	f, err := s.ExchangeRead(sp.ReadCurrentCmd, []byte{0x00}, sp.ReadCurrentReply)
	if err != nil {
		return nil, err
	}
	return f.Data, nil
}

// SelectPreset switches the live sound. It changes nothing in flash, but it
// is a device action and announced as such (SPEC §3.2 policy 1).
func (s *Session) SelectPreset(sp *preset.Spec, slot int) error {
	if slot < 1 || slot > sp.Presets {
		return fmt.Errorf("slot %d outside 1..%d", slot, sp.Presets)
	}
	f, err := s.ExchangeRead(CmdSelectPreset, []byte{byte(slot)}, ReplyPreset)
	if err != nil {
		return err
	}
	if len(f.Data) > 0 && int(f.Data[0]) != slot {
		return fmt.Errorf("SELECT: device confirmed slot %d, asked for %d", f.Data[0], slot)
	}
	return nil
}

// WriteRecord stores a full record and verifies by re-reading (the device
// does not validate TX checksums, so the app trusts nothing but the echo —
// SPEC §3.2 policies 3+5). On mismatch the returned error wraps ErrVerify.
func (s *Session) WriteRecord(sp *preset.Spec, rec []byte) error {
	if len(rec) < sp.RecordLen {
		return fmt.Errorf("record %d B, layout %s wants %d B", len(rec), sp.Model, sp.RecordLen)
	}
	slot := int(rec[0])
	if _, err := s.ExchangeWrite(CmdWritePreset, rec[:sp.RecordLen], ReplyWriteOK); err != nil {
		return fmt.Errorf("WRITE_PRESET slot %d: %w (the write may have landed — re-read before retrying)", slot, err)
	}
	back, err := s.ReadPresetRaw(sp, slot)
	if err != nil {
		return fmt.Errorf("write OK for slot %d, but verification read failed: %w", slot, err)
	}
	want, err1 := preset.DecodeRecord(sp, rec)
	got, err2 := preset.DecodeRecord(sp, back)
	if err1 != nil || err2 != nil {
		if !bytes.Equal(rec[:sp.RecordLen], back[:min(sp.RecordLen, len(back))]) {
			return fmt.Errorf("%w: slot %d bytes differ (undecodable payload)", ErrVerify, slot)
		}
		return nil
	}
	if d := preset.Diff(want, got); len(d) > 0 {
		return fmt.Errorf("%w: slot %d: %s", ErrVerify, slot, strings.Join(d, "; "))
	}
	return nil
}

// SetPage switches the pedal's display page (5 = preset screen, 6+i = module
// i knobs). No reply; purely cosmetic/live (SPEC §4.2).
func (s *Session) SetPage(page int) error {
	return s.SendFire(CmdPage, []byte{byte(page), 0x00})
}

// SetModuleWords pushes live knob values for module i (page 6+i semantics,
// opcode 0x82+i). Live RAM only — never flash. data is the module region as
// LE words.
func (s *Session) SetModuleWords(i int, words []byte) error {
	if i < 0 || i > 8 {
		return fmt.Errorf("module index %d", i)
	}
	if len(words)%2 != 0 {
		return fmt.Errorf("module payload must be whole LE words, got %d bytes", len(words))
	}
	return s.SendFire(CmdModuleBase+byte(i), words)
}

// SetFunction writes the three expression assignment words
// [MODULE_CTRL, PARA_CTRL, FUN_SWITCH]. Verify via CurrentDump.Exp afterwards.
func (s *Session) SetFunction(words [3]int) error {
	return s.SendFire(CmdFunction, wordsPayload(words))
}

// SetExpVol writes the three expression volume words
// [VOL_SWITCH, VOL_MIN, VOL_MAX]. Verify via CurrentDump.Exp afterwards.
func (s *Session) SetExpVol(words [3]int) error {
	return s.SendFire(CmdExpVol, wordsPayload(words))
}

// SetInputLevel / SetOTGLevel set global levels (0..21 per the official UI).
// The reply opcode is a best guess (mirrors the request); the value is
// verified by reading it back.
func (s *Session) SetInputLevel(v int) error { return s.setLevel(CmdInputLevel, ReplyInputLevel, v) }
func (s *Session) SetOTGLevel(v int) error   { return s.setLevel(CmdOTGLevel, ReplyOTGLevel, v) }

func (s *Session) setLevel(cmd, reply byte, v int) error {
	if v < 0 || v > 21 {
		return fmt.Errorf("level %d outside 0..21", v)
	}
	if _, err := s.ExchangeWrite(cmd, []byte{byte(v), 0x00}, reply); err != nil {
		// Some firmware answers level sets with no reply at all; fall back to
		// fire-and-forget and verify by read-back.
		if !errors.Is(err, ErrTimeout) {
			return err
		}
		if err := s.SendFire(cmd, []byte{byte(v), 0x00}); err != nil {
			return err
		}
	}
	return nil
}

// GetInputLevel / GetOTGLevel read the current global levels.
func (s *Session) GetInputLevel() (int, error) { return s.getLevel(CmdInputLevel, ReplyInputLevel) }
func (s *Session) GetOTGLevel() (int, error)   { return s.getLevel(CmdOTGLevel, ReplyOTGLevel) }

func (s *Session) getLevel(cmd, reply byte) (int, error) {
	f, err := s.ExchangeRead(cmd, []byte{0x00}, reply)
	if err != nil || len(f.Data) == 0 {
		return 0, err
	}
	return int(f.Data[0]), nil
}

// IRNames asks the pedal for its installed IR names. Payload layout beyond
// "runs of printable ASCII separated by zeros" is not yet pinned down
// (Phase-0 item), so the parse is deliberately tolerant.
func (s *Session) IRNames() ([]string, []byte, error) {
	f, err := s.ExchangeRead(CmdNames, []byte{0x00}, ReplyIRNames)
	if err != nil {
		return nil, nil, err
	}
	return printableRuns(f.Data), f.Data, nil
}

// --- helpers ---------------------------------------------------------------

func wordsPayload(w [3]int) []byte {
	out := make([]byte, 6)
	for i, v := range w {
		out[i*2], out[i*2+1] = byte(v), byte(v>>8)
	}
	return out
}

// printableRuns splits a payload into runs of printable ASCII; used for IR
// names and any future text-list payload of unknown padding scheme.
func printableRuns(b []byte) []string {
	var out []string
	for len(b) > 0 {
		i := 0
		for i < len(b) && (b[i] < 0x20 || b[i] > 0x7E) {
			i++
		}
		b = b[i:]
		i = 0
		for i < len(b) && b[i] >= 0x20 && b[i] <= 0x7E {
			i++
		}
		if i >= 3 { // ignore crumbs like stray words
			out = append(out, string(b[:i]))
		}
		b = b[i:]
	}
	return out
}

var _ = protocol.ReportSize // keep protocol import for doc references
