// Package bundle implements full-device backup files: a JSON manifest with
// every raw preset record (base64) plus provenance and an integrity hash.
// It also imports the community "dnafx-git-core-backup" format for interop.
package bundle

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/larsn03/dnafx-editor-go/device/preset"
)

const Format = "dnafx-editor-go-backup"

// Slot is one stored preset: raw record bytes, base64 encoded.
type Slot struct {
	N      int    `json:"n"`
	Name   string `json:"name"`
	Record string `json:"record"`
}

// Backup is the on-disk document.
type Backup struct {
	Format    string `json:"format"`
	Version   int    `json:"version"`
	Created   string `json:"created"`
	Model     string `json:"model"`
	Label     string `json:"label"`
	Firmware  string `json:"firmware,omitempty"`
	RecordLen int    `json:"recordLen"`
	SHA256    string `json:"sha256"`
	Slots     []Slot `json:"slots"`
}

// Build assembles a backup from raw records keyed by slot.
func Build(sp *preset.Spec, firmware string, recs map[int][]byte, now time.Time) (*Backup, error) {
	b := &Backup{
		Format: Format, Version: 1, Created: now.UTC().Format(time.RFC3339),
		Model: sp.Model, Label: sp.Label, Firmware: firmware, RecordLen: sp.RecordLen,
	}
	for n := 1; n <= sp.Presets; n++ {
		rec, ok := recs[n]
		if !ok {
			continue
		}
		if len(rec) < sp.RecordLen {
			return nil, fmt.Errorf("slot %d: record %d B, layout wants %d B", n, len(rec), sp.RecordLen)
		}
		p, err := preset.DecodeRecord(sp, rec)
		if err != nil {
			return nil, fmt.Errorf("slot %d: %w", n, err)
		}
		b.Slots = append(b.Slots, Slot{
			N: n, Name: p.Name, Record: base64.StdEncoding.EncodeToString(rec[:sp.RecordLen]),
		})
	}
	sort.Slice(b.Slots, func(i, j int) bool { return b.Slots[i].N < b.Slots[j].N })
	b.SHA256 = digest(b.Slots)
	return b, nil
}

// Bytes renders the document.
func (b *Backup) Bytes() ([]byte, error) { return json.MarshalIndent(b, "", "\t") }

// Parse validates a backup document against a layout spec (lengths, slot
// numbers, integrity hash). Parse is the integrity check: a tampered or
// truncated record fails here, before anything is ever written to the pedal.
func Parse(data []byte, sp *preset.Spec) (*Backup, error) {
	var b Backup
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("backup: %w", err)
	}
	if b.Format != Format {
		return nil, fmt.Errorf("backup: unexpected format %q (want %q)", b.Format, Format)
	}
	if b.Version != 1 {
		return nil, fmt.Errorf("backup: unsupported version %d", b.Version)
	}
	rl := b.RecordLen
	if rl == 0 {
		rl = sp.RecordLen
	}
	if rl != sp.RecordLen {
		return nil, fmt.Errorf("backup: record length %d does not match pedal layout %d", rl, sp.RecordLen)
	}
	seen := map[int]bool{}
	for _, s := range b.Slots {
		if s.N < 1 || s.N > sp.Presets {
			return nil, fmt.Errorf("backup: slot number %d out of range", s.N)
		}
		if seen[s.N] {
			return nil, fmt.Errorf("backup: duplicate slot %d", s.N)
		}
		seen[s.N] = true
		rec, err := base64.StdEncoding.DecodeString(s.Record)
		if err != nil {
			return nil, fmt.Errorf("backup: slot %d: bad base64: %w", s.N, err)
		}
		if len(rec) != sp.RecordLen {
			return nil, fmt.Errorf("backup: slot %d: record %d B, want %d B", s.N, len(rec), sp.RecordLen)
		}
		if _, err := preset.DecodeRecord(sp, rec); err != nil {
			return nil, fmt.Errorf("backup: slot %d: %w", s.N, err)
		}
	}
	if got := digest(b.Slots); got != b.SHA256 {
		return nil, fmt.Errorf("backup: sha256 mismatch (file %s, computed %s) — file corrupt or modified", b.SHA256, got)
	}
	return &b, nil
}

// Records returns the raw record bytes keyed by slot.
func (b *Backup) Records(sp *preset.Spec) (map[int][]byte, error) {
	out := make(map[int][]byte, len(b.Slots))
	for _, s := range b.Slots {
		rec, err := base64.StdEncoding.DecodeString(s.Record)
		if err != nil {
			return nil, err
		}
		out[s.N] = rec
	}
	_ = sp
	return out, nil
}

// UserSlots returns the slots a restore may write without a factory override
// (SPEC §3.2 policy 2: P001–P150 are never touched by default).
func (b *Backup) UserSlots(sp *preset.Spec) []Slot {
	var out []Slot
	for _, s := range b.Slots {
		if sp.IsUserSlot(s.N) {
			out = append(out, s)
		}
	}
	return out
}

// --- interop: community backup format --------------------------------------

// ImportCoreBackup converts the ekoppen WebHID editor format
// ("dnafx-git-core-backup", decoded word records) into raw records keyed by
// slot, using the given layout.
func ImportCoreBackup(data []byte, sp *preset.Spec) (map[int][]byte, error) {
	var doc struct {
		Format  string `json:"format"`
		Version int    `json:"version"`
		Presets []struct {
			Preset  int            `json:"preset"`
			Name    string         `json:"name"`
			Modules [][]int        `json:"modules"`
			Exp     map[string]int `json:"exp"`
		} `json:"presets"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("core backup: %w", err)
	}
	if doc.Format != "dnafx-git-core-backup" {
		return nil, fmt.Errorf("core backup: unexpected format %q", doc.Format)
	}
	out := make(map[int][]byte, len(doc.Presets))
	for _, p := range doc.Presets {
		if p.Preset < 1 || p.Preset > sp.Presets {
			return nil, fmt.Errorf("core backup: slot %d out of range", p.Preset)
		}
		pr := &preset.Preset{Slot: p.Preset, Name: p.Name, Exp: [6]int{
			p.Exp["MODULE_CTRL"], p.Exp["PARA_CTRL"], p.Exp["FUN_SWITCH"],
			p.Exp["VOL_SWITCH"], p.Exp["VOL_MIN"], p.Exp["VOL_MAX"],
		}}
		for i := range sp.Words {
			if i >= len(p.Modules) {
				return nil, fmt.Errorf("core backup: slot %d lacks module %d", p.Preset, i)
			}
			w := p.Modules[i]
			if len(w) != sp.Words[i] {
				return nil, fmt.Errorf("core backup: slot %d module %d has %d words, layout wants %d", p.Preset, i, len(w), sp.Words[i])
			}
			pr.Modules[i].On = w[0] != 0
			pr.Modules[i].Type = w[1]
			pr.Modules[i].Words = append([]int(nil), w[2:]...)
		}
		rec, err := preset.EncodeRecord(sp, pr)
		if err != nil {
			return nil, fmt.Errorf("core backup: slot %d: %w", p.Preset, err)
		}
		out[p.Preset] = rec
	}
	return out, nil
}

func digest(slots []Slot) string {
	h := sha256.New()
	for _, s := range slots {
		fmt.Fprintf(h, "%d:%s:%s\n", s.N, s.Name, s.Record)
	}
	return hex.EncodeToString(h.Sum(nil))
}
