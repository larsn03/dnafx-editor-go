// Package preset models DNAfx GiT presets: the stored 159-byte records that
// travel over WRITE_PRESET/READ_ALL, the live READ_CURRENT dump layout, and
// the per-model layout registry (SPEC §4.4). All word values are *raw* wire
// units (unsigned 16-bit LE; negative display ranges arrive pre-shifted by
// the catalog layer).
package preset

import (
	"fmt"
	"strings"
)

// Module section positions, record order.
var Sections = [9]string{"FX/COMP", "DS/OD", "AMP", "CAB", "NS GATE", "EQ", "MOD", "DELAY", "REVERB"}

// Spec is a model-specific layout registry. Record length and module word
// regions differ between generations, and the Advanced values are still
// assumptions until Phase 0 measures them (SPEC §4.4): the dump path adapts
// to the measured length and reports the difference.
type Spec struct {
	Model   string // canonical key: "advanced", "core", "git"
	Label   string // human label
	Presets int    // total preset slots

	RecordLen int    // stored record length (READ_ALL / WRITE_PRESET payload)
	NameLen   int    // name field bytes inside the record
	Words     [9]int // word region size per module, incl. [SWITCH, TYPE]
	UserFirst int    // first user-writable slot (factory guard, manual §6.1)

	ReadCurrentCmd   byte // READ_CURRENT quirks (model drift)
	ReadCurrentReply byte

	// .phb file-generation quirks (verified against official exports):
	PhbTimeRaw40 bool   // official HB80 editor writes delay TIME as raw-40
	DeviceTag    string // fileInfo.device
	Schema       string // fileInfo.schema
	DeviceVer    string // fileInfo.device_version
	AppVer       string // fileInfo.app_version of the official editor generation
}

// Core is the DNAfx GiT Core / MOOER HB80 generation — the layout
// hardware-verified by ekoppen's WebHID editor (159-byte records).
var Core = Spec{
	Model: "core", Label: "DNAfx GiT Core", Presets: 200,
	RecordLen: 159, NameLen: 14,
	Words:          [9]int{6, 5, 8, 7, 5, 11, 9, 9, 6}, // slot-span proven by types.json slots
	UserFirst:      151,
	ReadCurrentCmd: 0xb0, ReadCurrentReply: 0x30,

	PhbTimeRaw40: true,
	DeviceTag:    "HB80", Schema: "HB80 Preset", DeviceVer: "V1.0.0", AppVer: "V1.0.0",
}

// Advanced is the DNAfx GiT Advanced (MOOER HB100/HB120 firmware family).
// Seeded from the Core layout; record length is auto-detected on the first
// READ_ALL stream and any mismatch is surfaced (Phase 0, SPEC §11).
var Advanced = Spec{
	Model: "advanced", Label: "DNAfx GiT Advanced", Presets: 210,
	// 210, not the manual's "up to 200": live READ_ALL (2026-12-15) streams
	// slots 1..210 — 201..210 are user presets (device UI ends at P210) —
	// and READ_PRESET answers any slot byte up to 255 with RAM/flash data.
	RecordLen: 159, NameLen: 14,
	Words:          [9]int{6, 5, 8, 7, 5, 11, 9, 9, 6},
	UserFirst:      151,
	ReadCurrentCmd: 0xb0, ReadCurrentReply: 0x30,

	PhbTimeRaw40: false,
	DeviceTag:    "MOOER HB100", Schema: "HB120 Preset", DeviceVer: "V1.1.0", AppVer: "V1.1.0",
}

// Git is the original (first-generation) DNAfx GiT as implemented by
// lminiero's C editor: 184-byte storage with fixed 9-word module regions.
// Marked unverified here — community captures only cover command frames.
var Git = Spec{
	Model: "git", Label: "DNAfx GiT (original)", Presets: 200,
	RecordLen: 184, NameLen: 16,
	Words:          [9]int{4, 4, 7, 4, 4, 6, 9, 5, 4},
	UserFirst:      151,
	ReadCurrentCmd: 0x31, ReadCurrentReply: 0x31,

	PhbTimeRaw40: false,
	DeviceTag:    "DNAFX GiT", Schema: "DNAX GiT Preset", DeviceVer: "V1.0.0", AppVer: "V1.0.0",
}

// ForModel resolves a layout from the REPLY.INFO model string. The bool is
// false when the name was unrecognised and the Core default was chosen.
func ForModel(infoName string) (*Spec, bool) {
	n := strings.ToLower(infoName)
	switch {
	case strings.Contains(n, "advanced"):
		s := Advanced
		return &s, true
	case strings.Contains(n, "core") || strings.Contains(n, "hb80"):
		s := Core
		return &s, true
	case n == "dnafx git" || strings.Contains(n, "git"):
		s := Git
		return &s, true
	default:
		s := Core
		return &s, false
	}
}

// IsUserSlot is the factory guard: slots < UserFirst must never be written
// without an explicit user override (SPEC §3.2 policy 2).
func (s *Spec) IsUserSlot(slot int) bool {
	return slot >= s.UserFirst && slot <= s.Presets
}

// ParamWords returns the number of parameter words of module i.
func (s *Spec) ParamWords(i int) int { return s.Words[i] - 2 }

func (s *Spec) String() string {
	return fmt.Sprintf("%s layout: %d B record, %d B name, words %v, user slots P%03d+P%03d",
		s.Label, s.RecordLen, s.NameLen, s.Words, s.UserFirst, s.Presets)
}
