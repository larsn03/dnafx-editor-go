# SPEC.md — dnafx-editor-go

Implementation plan for a **Linux-native recreation of the "DNAfx GiT Advanced" editor in Go**,
plus **AI-generated presets** for the device.

Status: draft v1 (2026-07-09). Companion to the reference material in `assets/` and the
research notes appended in §13 (Appendix).

---

## 1. Product overview

**Device:** Harley Benton DNAfx GiT Advanced (Thomann brand), USB-C to host, 9V PSU.
It is an OEM of the **Mooer HB1xx family** — the firmware image is tagged
`Mooer_TAGDNAfx_GiT_Advanced`, and the official PHB files carry `device: "MOOER HB100"` /
`schema: "HB120 Preset"`. Every editor (official and community) descends from this Mooer platform.

Key facts (official product data + official app resources):

| Feature | Value |
|---|---|
| Presets | 200 (factory + user; see §7.4 protection model) |
| Effect chain | 9 modules, one per section: FX/COMP, DS/OD, AMP, CAB, NS GATE, EQ, MOD, DELAY, REVERB |
| Effect catalog (Advanced app) | FX/COMP 8, DS/OD 20, AMP 65, CAB 36 (26 built-in IR cabs + 10 custom IR slots), NS GATE 3, EQ 4, MOD 19, DELAY 9, REVERB 7 |
| Expression pedal | built-in; per-preset EXP assignment (module ctrl, para ctrl, fun switch, vol min/max) |
| Other device features | BPM/tap tempo, drum machine (40 patterns), 80 s looper, LED tuner, input level, OTG output level, XLR/jack/phones outputs with ground lift |
| Editing transport | USB-C: vendor/HID-style control channel + USB audio class (coexists) |
| Firmware updates | delivered as `.mr` file via the editor (`Mooer_TAG` framed, ~1.2 MB) |

**Goal:** a Go application for Linux that connects over USB and can **read everything without
ever writing**, edit/backup/restore presets, import/export official `.phb` files, and
**generate presets with an LLM** — while treating writes to the device as explicit,
confirmed, non-factory-only operations.

**Non-goals (v1):** firmware upload (read/verify only; upload behind a separate flag),
looper audio export (the pedal does not store loop audio and cannot be triggered over USB —
confirmed by community projects), drum-machine pattern editing (read-only if protocol allows),
Windows/macOS builds (nice-to-have, not designed for).

---

## 2. Prior art studied (all open source)

| Project | Language / transport | What we take from it |
|---|---|---|
| **official Win editor** (Qt5 + `libusb-1.0.dll`) / **official Mac app** (Cocoa + IOHIDManager) inside `assets/` setup exe + `DNAfx_GiT_Advanced_V1.0.0.dmg.zip` | raw USB / HID reports | The complete **feature matrix** (§5), the **effect catalog with parameter ranges** (`preset.json`, `effects.json` resources), the empty preset format (`Empty.phb`), the firmware container (`.mr`), the backup container (`Mo_Backup` ObjC struct) |
| **lminiero/dnafx-editor** (C++, libusb + Qt/web frontend) | raw bulk USB EPs; tested on **Core**, untested on Advanced | The **command framing** (`08` length-prefixed reports, `AA 55 …` frames), 64-byte report padding, device-info layout (268 B), rename = write-record-with-new-name, task/worker architecture. Proves the pedal is drivable on Linux with libusb after kernel detach |
| **ekoppen/dnafx-git-core-editor** (browser WebHID editor + AI "sound assistant") | WebHID; tested on **Core** hardware | The **decoded frame grammar + CRC algorithm** (verified §3.2, §4), the **preset record layout** for the Core (159 B), per-module word counts, the **factory-preset write protection model** (P001–P150 never written), backup/restore UX, the **AI assistant design** (catalog-in-prompt → strict JSON), and `types.json` as the canonical parameter schema |
| **jblackiex/DNAfx_Hack** (Python/pyusb) | raw USB, tested on original **GiT** | Byte-exact **frame captures** for several commands (Appendix A), the "send twice / 2 ms spacing" timing habit, and the finding that **tuner & looper are NOT USB-controllable** |
| **DNAfx_GiT_CLI** (Python) | raw USB | All 200 preset-select payloads as canned frames; same tuner/looper limitation |
| Official Mac binary strings | — | Full command surface of the official editor: save/rename/add/clear preset, backup ("justBackUp", `Mo_Backup`), IR import/export/delete, rhythm export, system (`HB120_SYSTEM`), EXP (`sendExpDataModule`, `sendExpvol`), firmware update (`com.hid.update`, progress callbacks) |

The Go project supersedes all of these with one native binary, a typed data model, and
AI preset generation with hard validation.

---

## 3. USB transport

### 3.1 Device identity & topology

* `idVendor = 0x0483` (STMicroelectronics), `idProduct = 0x5703` — **same for the whole GiT series**
  (original GiT, Core, and — as far as known — Advanced). Phase 0 must confirm for Advanced.
* Known endpoints (from lminiero's libusb code, verified on Core/GiT): **OUT 0x02 (bulk),
  IN 0x81 (bulk), interface 0**, kernel driver may need detaching.
* The device is **composite**: the official Mac app talks to it through the **HID manager**,
  and ekoppen talks to it through **WebHID** — so interface 0 is a HID-class interface
  driven by `hid-generic`/`usbhid` on Linux. A **USB audio class** interface also exists
  (the pedal doubles as audio interface and is used for tuning by ekoppen).
* The separate micro-USB **OTG port** is for phones/tablets and is *not* the editor port.

Two working transports therefore exist; the Go app supports both, hidraw first:

**T1 — `/dev/hidraw` (recommended default)**

* Find all `hidraw` nodes whose device attributes carry `0483:5703`.
* No kernel detach → **USB audio and the OS stay undisturbed**, no bus resets, no
  "device disappeared from the DAW" side effects.
* Write: one `write()` per 64-byte output report (report ID 0 is implicit on hidraw; the
  first payload byte is the chunk-length byte, §4.3 — *not* a report ID).
* Read: `read()` returns input reports; feed to the frame Parser, which resynchronises on
  `AA 55` and therefore tolerates leading/interleaved report framing.
* Implementation: `golang.org/x/sys/unix` (`open`, `read`, `write`, `ioctl` for
  `IOCG_HIDRAW_DESC` to match VID/PID and report sizes). Pure stdlib/syscall, no cgo.

**T2 — `libusb` via `github.com/google/gousb` (fallback)**

* Needed if the Advanced's interface layout differs, or for environments without hidraw.
* Steps: `Init` → open device → `DetachKernelDriver(0)` if active → `ClaimInterface(0)` →
  `SetInterface(0, alt)` if needed → loop `WriteBulk(0x02)` / `ReadBulk(0x81)` with
  **64-byte report buffers**; `ReleaseInterface` + re-`AttachKernelDriver` on exit.
* This is exactly the lminiero sequence and is proven to work on the Core and original GiT.
* gousb pulls in libusb-1.0 via cgo (acceptable fallback; the binary degrades to T1-only
  builds with a build tag if libusb headers are missing).

**T3 (out of scope, noted):** USB-MIDI. The Core reportedly exposes MIDI over USB
(lminiero blog title). MIDI PCM program change may be able to switch presets (bank
select + PC is the standard Mooer/HB behavior, unverified here). Keep as an optional
future transport for preset *selection only*.

### 3.2 Linux integration

* **udev rule** (ships with the repo, install optional):
  ```
  # /etc/udev/rules.d/99-dnafx.rules
  SUBSYSTEM=="hidraw", ATTRS{idVendor}=="0483", ATTRS{idProduct}=="5703", MODE="0660", GROUP="plugdev"
  SUBSYSTEM=="usb", ATTR{idVendor}=="0483", ATTR{idProduct}=="5703", MODE="0660", GROUP="plugdev"
  ```
* **Coexistence rules:** never call `libusb_reset_device` / `device.reset()` on connect
  (DNAfx_Hack does; we deliberately don't — reset disturbs audio and is a side effect the
  user didn't ask for). Retry logic must not require resets.
* **Concurrency:** one reader goroutine per connection; writes serialized by a request
  mutex with a per-command response window; **2 ms minimum spacing** between consecutive
  writes (community habit) and one automatic retry of a timed-out *idempotent read*
  command. Write commands are never auto-retried.
* **Timeouts:** 500 ms first-response timeout, 3× retries for reads; the 200-preset
  `READ_ALL` stream is expected to arrive continuously (parser handles arbitrary chunking).

---

## 4. Wire protocol (decoded & cross-verified)

### 4.1 Frame

```
AA 55 | len (u16 LE) | cmd (1) | data (len-1 bytes) | crc_hi crc_lo
```

* `len` counts **cmd + data** (i.e. everything between the length field and the CRC).
* Total frame size = `len + 6`.
* **Checksum = CRC-16/CCITT‑FALSE shape** (poly `0x1021`, no reflection) with
  **init `0x0000`**, **final XOR `0xFFFF`**, computed over `len_lo len_hi cmd data…`,
  transmitted **big-endian**.
  This exact rule matches **all six checksum-bearing canned frames** of lminiero's C editor (incl. the
  `0xB4` PAGE and the `0x31` READ_CURRENT frames — the previously suspected "stale
  checksum" was an analysis artefact of the wrong init value) and 95 of the 201
  `presets.json` SELECT captures. The 106 non-matching captures (slots ≥ 96) were
  **synthesized** by the DNAfx_Hack author with a buggy incremental checksum — proof:
  the pedal accepts them, and the C editor sends SELECT frames with the CRC bytes
  **missing entirely** and write frames with `00 00`. Conclusion: **TX CRC is advisory
  (device does not validate it); RX frames are validated with the same rule** (the
  WebHID editor field-validated it against real Core RX streams). Our implementation
  emits correct CRCs and validates every received frame, so it is strict in a direction
  where strictness is real.
* Replies: request `cmd | 0x80` ⇒ reply `cmd & 0x7F` (e.g. `0x96` → `0x16`).

### 4.2 Command map

Requests (from ekoppen, hardware-verified on Core; jblackiex captures corroborate most):

| cmd | name | data | notes |
|---|---|---|---|
| `0x00` | CONNECT / hello | `[0]` | device answers `REPLY.INFO` |
| `0x96` | SELECT_PRESET | `[slot 1..200]` | live preview switch, no flash write |
| `0x97` / `0xa3` | SAVE_CURRENT / SAVE_OTHER | `[slot, name(14)]` | writes flash; `a3` = save *other* slot |
| `0x98` | FUNCTION (exp assign) | 3 LE words: MODULE_CTRL, PARA_CTRL, FUN_SWITCH | |
| `0xb3` | EXP_VOL | 3 LE words: VOL_SWITCH, VOL_MIN, VOL_MAX | |
| `0xb4` | PAGE | `[page, 0]` (page 5 = preset screen; module pages = 6+index) | |
| `0xb0` | READ_CURRENT | `[0]` → `REPLY.DUMP` | C reference instead uses request `0x31 01` on original GiT (reply opcode `0x31`?) — **model-dependent, Phase 0 confirms** |
| `0xc1` | NAMES (IR names) | `[0]` → `REPLY.IR_NAMES` (`0x41`) | |
| `0xa0` | READ_ALL | `[0]` → streams `REPLY.PRESET_DATA` (`0x20`) per preset | big transfer |
| `0xa1` | READ_PRESET | `[slot]` → `REPLY.PRESET_DATA_ONE` (`0x21`) | |
| `0xc3` | WRITE_PRESET | full preset record (159 B on Core; Advanced TBD) → `REPLY.WRITE_OK` (`0x43`) | rename = write same record with new name |
| `0x82+i` | MODULE_PAGE | module `i` word payload | live knob changes go to device RAM |
| `0xa4` | INPUT_LEVEL | `[level 0..21, 0]` | global system setting |
| `0xa7` | OTG_LEVEL | `[level 0..21, 0]` | |

Replies: `INFO 0x01`, `MODULE_CHANGED 0x02..0x0A`, `PRESET 0x16`, `DUMP 0x30`,
`EXP 0x33`, `INPUT_LEVEL 0x24`, `OTG_LEVEL 0x27`, `PRESET_DATA 0x20/0x21`,
`IR_NAMES 0x41`, `WRITE_OK 0x43`. (Backup/firmware/system/IR-data opcodes observed in
the official Mac binary as selectors but not yet byte-captured — Phase 0 records them
with the official editor or by probing; see §11 risk R4.)

### 4.3 Report chunking

Frames of any size travel over fixed **64-byte reports**:

```
OUT report: [chunkLen (1)] [frame bytes ≤ 63] [zero pad to 64]   (repeat per ≤63-byte chunk)
IN  reports: concatenated; parser must resync on AA 55 and reassemble via len field
```

This single rule explains every legacy quirk: the ubiquitous `08` first byte in old Python/C
snippets (chunk length of an 8-byte frame, **not** a report ID), the `3f` rename prefix
(63-byte chunk), and the 64-byte zero padding in the C editor.

Chunking of the 166-byte `WRITE_PRESET` frame is pinned by the C editor's 3-stage upload:
report headers `3F` (frame start + record[0..57]), `3F` (record[58..120]), `28` = 40
(record[121..158] + 2 CRC bytes). The **rename** command is a deliberate shortcut: a
*single* 64-byte report declaring `len = 0xA0` that carries only header + slot + 14-byte
name, zero-padded — accepted by the device (frame CRC ignored).

### 4.4 Preset record layout

* **Core (verified):** 159 bytes =
  `[slot (1)] [name (14 B ASCII)] [9 × module words (132 B)] [6 exp/function LE words (12 B)]`.
  Module words per section (Core): `[6, 5, 8, 7, 5, 11, 9, 9, 6]`, each module =
  `[SW, TYPE, params…]` as **16-bit LE words** (param count = words−2).
* **Original GiT (lminiero):** 184 bytes with different word counts
  (`[4,4,7,4,4,6,9,5,4]`, fixed 9 param slots per module, name 16 B region).
* **Advanced — VERIFIED LIVE 2026-12-15 (Appendix D): identical to Core.**
  READ_PRESET replies carry `len = 0x00A0`, i.e. exactly a **159-byte record**
  with the Core word map `[6, 5, 8, 7, 5, 11, 9, 9, 6]`; every decoded value
  (types, enums, negative-range EQ at raw 16, delay ms) is sane. The decoder
  stays layout-driven regardless — a `ModelSpec` struct (record length,
  module word counts, opcode quirks, name length) resolved at CONNECT from
  `REPLY.INFO` (model string) + measured stream lengths.

---

## 5. Official editor feature matrix (recreation target)

Extracted from the official Mac/Windows app binaries and resources. Parity tiers:
**M** = must have in v1, **S** = should have, **L** = later, **–** = out of scope.

| Official feature | Go app | Notes |
|---|---|---|
| Device connect + model/firmware info | **M** | `REPLY.INFO`, device name + FW/HW/SW versions |
| Preset list (200, names) | **M** | fast path: `READ_ALL` names only |
| Read current preset | **M** | `READ_CURRENT` dump |
| Live editing: module on/off, type, all knobs | **M** | `0x82+i` page writes + `PAGE` switching |
| Save preset (user slot, with name) | **M** | `SAVE_CURRENT`/`WRITE_PRESET`, factory-guarded |
| Rename preset | **M** | write record with new name (14 printable chars) |
| Select preset on device | **M** | `SELECT_PRESET`, no flash write |
| Backup all presets → file / restore | **M** | our JSON container; official `Mo_Backup` container **L** |
| Import/export single preset `.phb` (official JSON) | **M** | schema §6.5, interop with official editor |
| EXP pedal settings (fun switch / ctrl assign / vol min-max) | **M** | `0x98`, `0xb3`, `REPLY.EXP` |
| Input level, OTG output level | **S** | `0xa4` / `0xa7` |
| IR: list names, import/export/delete custom IR slots | **S** | `0xc1`/`0x41`; IR data opcodes need Phase-0 capture; WAV import/export |
| Clear preset (empty slot) | **S** | writes `Empty` record; user slot only |
| Drum machine / rhythm export | **S**/**L** | `sendRhythm`/`exportRhythm` exist in official app |
| System settings page (`HB120_SYSTEM`) | **S** | JSON schema exists in app; opcodes TBD |
| Add preset (duplicate to slot) | **S** | = read + write other slot, no unique protocol op |
| AI sound assistant (ekoppen has one; official doesn't) | **M** | §8 — this is our differentiator |
| Firmware update | **L** | explicit `firmware upload --i-know-what-im-doing`; verify `.mr` header in v1 |
| Tuner view, looper control | **–** | tuner is device-side (audio out only); looper/tuner buttons not USB-triggerable |

---

## 6. Data model

### 6.1 Catalog (source of truth, shipped as embedded Go assets)

Two JSON catalogs, extracted from the official Advanced app (already in hand:
`Contents/Resources/preset.json` + `effects.json`, to be committed under `catalog/`):

* `catalog/advanced.json` — per section: effect list (order **is** the `TYPE` index, names
  carry an `NN:` prefix) with, per parameter: `typeName`, `minValue`, `maxValue`,
  `current` (factory default). Observed ranges: `0..100` (most), `-16..16` (EQ bands),
  `0..18000` / `0..2500` / `0..500` (delay/reverb times in ms), `0..120`, `40..100`, etc.
* `catalog/expressions.json` — for each module, groups of parameter names per EXP
  `PARA_CTRL` slot.
* Cross-check against ekoppen's `types.json` (Core catalog) → `catalog/core.json`.
* AMP entries also carry a "modelled-on" brand map (from ekoppen) for display only.

### 6.2 In-memory preset (Go)

```go
type Param  struct { Name string; Raw uint16; Val float64 }      // Val via display scaling
type Module struct { Section Section; On bool; Type int; Params []Param }
type Exp    struct { ModuleCtrl, ParaCtrl, FunSwitch, VolSwitch, VolMin, VolMax uint16 }
type Preset struct { Slot int; Name string; Modules [9]Module; Exp Exp } // + layout id
```

Binary codec `device/codec` is driven by a `ModelSpec` (§4.4): encode/decode =
`[slot][name][module words…][exp words]`. Display scaling rules (raw ↔ UI) belong to
`model/scale` and are derived per parameter from catalog ranges + observed raw values
(e.g. delay `TIME 600` raw = 600 ms → often 2× or 10× raw; confirmed by Phase-0 diffs of
known knobs).

### 6.3 File formats

* **`phb/`**: official import/export — `{ "fileInfo": {app, app_version, device,
  device_version, schema: "HB120 Preset"}, "effectModule": {SECTION: {Data:{…}, SWITCH,
  TYPE}}, "Exp": {…} }` (exact shape = official `Empty.phb`). Our export writes
  `device: "DNAfx GiT Advanced"`, app `"dnafx-editor-go"`, same schema string so official
  imports keep working.
* **`presetstore/`**: native JSON, one file per preset or one bundle; plus **backup
  container**: `{version, device, firmware, presets[200], system?, created}`.
* `Mo_Backup` official container (magic `Mooer\0…`, 32 B product, 32 B version, 4 B
  type, 117×u64 section index, u64 checksum): recognized + parsed read-only in v1,
  full support L.

### 6.4 Safety-critical naming rules

Name = ASCII printable, **≤14 chars**, non-empty after trim; `0xFF` runs / nulls are
padding on read. Non-conforming names rejected on write, sanitized on display.

### 6.5 Factory/user split (write model)

On Core, **P001–P150 factory, P151–P200 user** (official manual, enforced by ekoppen).
On **Advanced** the firmware bank is larger than the manual's "up to 200":
live READ_ALL streams **slots 1–210** — P201–P210 are user presets (device UI
ends at P210) — and READ_PRESET answers any slot byte 1–255 with a 159-B
record (211+ hold blank RAM). User region is therefore P151–P210.
`ModelSpec` carries the boundary; the Go app refuses writes below it by default
(`--allow-factory` overrides with a second confirmation). **Confirmed live on Advanced
2026-12-15:** slots 1–150 carry the official factory bank names (“US Clean”, “JET
SOLO”, …), 151–200 carry the owner’s names — the boundary is identical.

---

## 7. Go architecture

Module `github.com/<user>/dnafx-editor-go`. No cgo in the default build (T1 only);
libusb fallback behind `-tags gousb`.

```
cmd/dnafx/            CLI (cobra) — primary UI v1; GUI later
  scan | info | dump | get | select | save | rename | gen | backup | restore | import | export | ir | serve
device/transport/     hidraw + libusb implementations (interface Device{Open,Write,Read,Close})
device/protocol/      frame codec: buildFrame/parseFrame, CRC16-CCITT-FALSE-inv,
                      stream Parser (AA55 resync, badCrc counter), report chunker
device/session.go     connect handshake, command dispatch (mutex + 2ms pacing + retries),
                      model auto-detection from INFO + probe, typed commands
model/spec.go         ModelSpec registry (advanced / core / git), ModelSpec = record layout,
                      module word counts, opcode table deltas, factory boundary
model/catalog.go      embedded catalog JSON (go:embed), validation helpers
model/preset.go       Preset/Module/Exp types, codec glue, display scaling, diff
model/phb.go          official .phb <-> Preset
presetstore/          JSON bundle, backup/restore, factory snapshot cache
gen/ai.go             LLM preset generation (OpenAI-compatible client)
gen/recipes.go        offline genre-recipe generator + randomizer (no-API path)
gen/validate.go       catalog-driven validation/clamping of any generated preset
ui/ (later)           Fyne GUI mirroring the pedalboard metaphor; `serve` exposes the
                      same engine over a local web UI (websocket) — thin layer on session
```

**Principles**

1. `session` exposes only typed, catalog-validated operations — never raw byte pokes,
   except an explicit `dnafx raw` debugging command.
2. **Every command that writes flash is a distinct verb** (`save`, `rename`, `restore`,
   `ir import`) and requires confirmation; everything else is read/display.
3. Determinism & testability: protocol codec is pure; `device/fake` implements a **full
   device emulator** (200 canned records incl. the official `Empty.phb` + captured
   firmware-version strings) so CLI/GUI/AI flows run in CI without hardware.
4. Version-skew tolerant: unknown reply commands are logged, not fatal; catalog is
   embedded but overridable (`--catalog dir`) for future models.

---

## 8. AI preset generation

Design rule: **the LLM only produces a validated, catalog-qualified JSON blob. It never
touches the wire.** All device writes remain explicit user actions.

### 8.1 Flow

```
prompt ("80s hair metal rhythm, tight low end") 
  → build system prompt = catalog digest (sections, NN-numbered effects, param min/max/default)
  → chat completion (temperature ~0.8, response_format=json)
  → strict JSON out (schema below)
  → gen/validate: unknown effects → fuzzy-match or error; params clamped into [min,max];
    ≤9 modules, section order fixed; name ≤14 chars sanitized
  → preview: rendered like the CLI would display + diff vs current preset
  → user confirms → dnafx save <slot>   (or write .phb / bundle)
```

### 8.2 Generation schema (LLM I/O)

```json
{
  "name": "TIGHTM",
  "bpm": 120,
  "modules": {
    "FX/COMP": {"type": "08:BLUE COMP", "on": true, "params": {"PEAK": 35, "LEVEL": 45}},
    "AMP":     {"type": "55:MTL JOINT", "params": {"GAIN": 78, "MST": 55}},
    "CAB":     {"type": "26:MESA 412 V", "params": {"MIC": 1, "DISTANCE": 50}},
    "DELAY":   {"on": false}
  },
  "notes": "why these choices"
}
```

Param names must come from the catalog; the validator rejects unknown *sections*,
unknown *effects*, out-of-range *params* (after clamping, warns), and >9 active modules.

### 8.3 Providers

* Default: any **OpenAI-compatible** `/v1/chat/completions` endpoint (`--ai-base`,
  `--ai-model`, `--ai-key` / env `DNAFX_AI_*`) → works with OpenAI, OpenRouter, Groq,
  **Ollama** (`http://localhost:11434/v1`) for fully offline AI.
* Optional Anthropic mode (`/v1/messages`, like ekoppen's assistant).
* Streaming not needed; single-shot, ≤3 retries with repair prompt ("your JSON was
  invalid: …; fix it").

### 8.4 Offline generator (no API key)

`gen/recipes.go`: a hand-built **genre recipe bank** (blues, classic rock, hard rock,
metal, ambient, funk, jazz, country, grunge, shoegaze…) — each recipe is a validated
preset skeleton (module chain + sane values from catalog defaults) + constrained
randomization (jitter within ±20 % of range). Doubles as: unit-test fixtures, AI-prompt
few-shot examples, and the `dnafx gen random` command.

### 8.5 Evaluation harness

`testdata/golden/`: a handful of official-style PHB files (incl. `Empty.phb` and
ekoppen's `JEM 800 OD.phb`) round-tripped PHB → binary → PHB with 0 diff; generated
presets scored by validator only (no ML eval theater).

---

## 9. Non-destructive operation policy (hard requirements)

The brief: *read freely, never delete/overwrite on the device unless explicitly asked.*

1. **Default = read-only.** `scan`, `info`, `dump`, `get`, `backup`, `gen`, `import`
   never send any flash-writing command. `SELECT_PRESET` (changes live sound, not flash)
   still counts as a device write verb and announces itself.
2. **Explicit write verbs only:** `save`, `rename`, `restore`, `clear`, `ir import`,
   `level set`. Each one: prints exact before→after, then requires `--yes` (scripted) or
   an interactive `y/N` (TTY). No write verb ever targets a factory slot without
   `--allow-factory` + second confirmation.
3. **Backup-before-restore** is automatic: `restore` refuses unless a readable backup of
   the same model exists (or `--no-backup` with loud warning).
4. **No side effects on connect:** no USB bus reset, no kernel detach under T1, no
   `SET_CONFIGURATION` calls beyond reading descriptors, no firmware logic unless
   `firmware` subcommand used.
5. **Crash safety:** writes are single-record; a partially interrupted `restore` re-runs
   idempotently. Writes are verified: after `WRITE_OK`, `READ_PRESET` the slot and diff —
   mismatch is a hard error shown to the user.
6. `--dry-run` prints the exact frames (hex) any write verb *would* send.

---

## 10. Testing strategy

### 10.1 Without hardware (CI)

* Golden-frame tests: buildFrame/parse against every capture in Appendix A; CRC known
  vectors; chunker/reassembler fuzz (property: `parse(chunk(build(f))) == f`).
* Codec round-trip: catalog-random presets → binary (all three ModelSpecs) → struct →
  deep-equal; PHB round-trip vs official files.
* Emulator tests: full CLI commands against `device/fake`, including backup/restore,
  factory guard, validation failures, AI JSON fixtures.
* Race detector + `-count=N` for session concurrency.

### 10.2 Hardware bring-up (the "USB test plan"), in strict order

Each step lists the only frames sent — so it doubles as the audit trail.

1. **Enumerate, don't touch:** `dnafx scan` → print interfaces, endpoints, class, HID
   report sizes (sysfs/hidraw descriptors). No writes at all.
2. **Open + handshake:** T1 hidraw open; CONNECT (`08 AA55 0200 0000 1297` + padding) →
   expect `REPLY.INFO`; record model/FW strings; auto-detect ModelSpec.
   (If hidraw fails → T2 libusb path with detach; log the detach and re-attach on exit.)
3. **Read-only survey:** `READ_PRESET` for slot 1, compare to canned captures' shape;
   `READ_ALL` → dump 200 records + names to `backup.json`; `READ_CURRENT`; `NAMES` (IRs).
   **Zero bytes written to flash.** Cross-check names vs the pedal's own display.
4. **Probe the uncertain ops (Advanced):** with one *user* slot, run rename→verify,
   save→verify, select→verify; also record official-editor sessions (Wireshark `usbmon`)
   for backup/system/IR/firmware opcode discovery. Anything unknown → logged, not guessed.
5. **Write battery (user slot only):** save modified preset, verify by re-read; rename
   back; restore from backup file; confirm factory slot still byte-identical (compare to
   step-3 dump).
6. **Long-run soak:** continuous `READ_ALL` ×50 with CRC-error counter at zero;
   disconnect-mid-stream recovery test.

### 10.3 Tooling

`usbmon` + Wireshark captures for every anomaly; the CLI keeps a `--trace
trace.log` (every report hex, timestamped, direction-tagged) — this log format *is* the
replay format for the emulator (capture → fixture is one command: `dnafx replay`).

---

## 11. Risks & open questions

| # | Risk / unknown | Mitigation |
|---|---|---|
| R1 | Advanced may use a **different record size / module word map / opcode** (`0xb1` READ_CURRENT on original GiT vs `0xb0` on Core proves drift) | `ModelSpec` registry + Phase-0 probe; catalog + spec are data, not code |
| R2 | hidraw report sizes / report-ID handling on Advanced unverified | Phase 0 step 1–2; T2 libusb fallback is proven on siblings |
| R3 | TX checksum is not validated by the device (C editor omits it) → a corrupt TX frame is silently executed | app computes correct CRCs, verifies every RX frame, and re-reads after every write (verify-after-write §3.2) |
| R4 | Backup/system/IR/firmware **opcodes** not yet captured byte-exact | Phase 0 usbmon capture with official editor; those features ship behind "confirmed" gates |
| R5 | Factory boundary (150/50?) may differ on Advanced | confirm vs manual/device before enabling any factory write; default protects all 200 |
| R6 | Two official editors exist (Qt/Win, Cocoa/Mac) with slightly different op surface | Mac app is the superset reference (has backup/EXP/rhythm); treat its selector list as the parity checklist |
| R7 | Go toolchain not yet installed on this machine | §12 prerequisite step 0 |
| R8 | USB audio interface claimed by PipeWire during libusb fallback | prefer hidraw; document `fuser`/audio app close order; never reset bus |

---

## 12. Environment & prerequisites

* **Go ≥ 1.23** — ✅ installed at `~/sdk/go` (go1.27.5, userspace tarball, PATH:
  `~/sdk/go/bin`); module targets `go 1.23`.
* No cgo for default build; libusb fallback needs libusb-1.0 headers (✅ present on this
  box) when built with `-tags gousb` (vet+build verified).
* `github.com/google/gousb` (fallback only, tagged). CLI currently uses stdlib `flag`
  instead of cobra (zero-dependency M0; cobra may be added once subcommands grow).
  hidraw uses plain stdlib `os` — no `golang.org/x/sys` needed.
* `assets/` in-repo: Windows setup exe, Mac DMG zip, extracted `preset.json`,
  `effects.json`, `Empty.phb`, `types.json`, firmware `.mr` (read-only reference,
  already downloaded into the workspace).
* Development hardware: the user's Advanced + a USB-C cable + another machine with the
  official Windows editor (for opcode capture) — optional but recommended for R4.

## 13. Milestones

| Milestone | Deliverable | Acceptance |
|---|---|---|
| **M0 — protocol core** ✅ | transport (hidraw+libusb), frame codec, parser, chunker, emulator, golden tests | **Done:** all captures in Appendix A decode; `go test ./...` green; `dnafx scan` finds the real Advanced on `/dev/hidraw4`; real-handshake pending one-time udev permission |
| **M1 — bring-up on Advanced** ✅ | `scan/info/dump` on real device, first `backup.json`, ModelSpec for Advanced confirmed | **Done 2026-12-15:** 200/200 names + records read with **zero** flash writes; 159-B layout + factory boundary + opcodes confirmed (Appendix D) |
| **M2 — safe writes** | `select/save/rename/clear` + verify-after-write + factory guard + confirmations | Implemented + fake-tested; **device** write step (§10.2 step 5) not yet run — needs explicit user go-ahead |
| **M3 — formats** | `.phb` import/export, bundle backup/restore, diff/patch display | phb roundtrip proven against **official** files; backup written + self-verified on real device; restore-to-device pending |
| **M4 — AI generation** | `gen ai` (OpenAI-compat + Ollama), validator, recipe bank, `gen random` | Implemented (offline bank + OpenAI-compatible provider); device save pending |
| **M5 — extras & polish** ◐ | EXP settings UI, input/OTG levels, IR list/import (post-capture), `serve` web view | Done: `serve` web GUI (bank sidebar, 9 module cards, live view, EXP, AI box, guarded save — proven against emulator **and** real device), `knob` (0x82+i), `exp` (0x98/0xb3), `diff`, `random`. Open: IR data import/export (opcodes need capture), levels blocked by Advanced drift, `select/save/rename/restore` on real hardware pending go-ahead |
| **M6 — GUI (stretch)** ◐ early | Fyne pedalboard editor | Delivered `cmd/dnafx-gui`: bank list, 9 module cards (catalog-driven sliders/enums), Live/Random/AI, guarded Save with factory-confirm dialog; verified rendering against emulator and real Advanced (reads). Web GUI (`serve`) remains the zero-dependency option |

---

## 14. Appendix

### D. Phase-0 live bring-up results — DNAfx GiT Advanced, 2026-12-15

First real-hardware session via `/dev/hidraw4` (udev rule from `docs/99-dnafx.rules`,
no driver detach, no bus reset). **All commands read-only; zero flash writes.**

| Probe | Result |
|---|---|
| CONNECT `0x00` → `0x01` | model string `DNAfx_GiT_Advanced` (underscores!); versions at offsets 32/39/46 (7 B each, `V1.0.0`), extra `A` at 53, another `V1.0.0` at 55 |
| READ_PRESET `0xA1 [151]` → `0x21` | `len = 0xA0` ⇒ **159-byte record**, byte-compatible with the Core layout; values decode sanely (name “BIG OD”, CAB enums `EL34`/`U47`, EQ at raw 16) |
| READ_CURRENT `0xB0` → `0x30` | live dump decodes with the Core live layout (`[slot, page] + modules + exp`) |
| READ_ALL `0xA0` → `0x20` burst | **210/210 presets**: 194+ streamed (incl. P201–P210 user presets), rest filled via per-slot `0xA1` reads (gap-fill works). Initial 200-slot assumption corrected by live probe: firmware streams its whole bank; P210 = last preset ("HAN DS C") |
| IR NAMES `0xC1` → `0x41` | **20 IR slots**, all “EMPTY” (fixed-width 32 B entries) |
| CRC | every device→host frame passes the strict CCITT(init 0)/invert check — RX rule 100 % confirmed |
| Factory boundary | 1–150 official factory names, 151–200 user names ⇒ Core’s 150/50 split holds |
| SYSTEM_GET `0x8C 01` → `0x0C` | **answers on Advanced**: 6 bytes `00 00 00 0A 78 00` (LE word[2] = 120 = drum tempo BPM; global-settings block, layout TBD) |
| Level GET `0xA4`/`0xA7` | **no reply on Advanced V1.0.0** (Core-community opcode doesn’t answer — model drift confirmed; needs usbmon capture before level features ship) |

Full backup: `backups/advanced-20261215-1709.json`, sha256
`29bf3b77…b374a9f`, self-verified by re-parse. **Not yet exercised on the device:**
`select/save/rename/clear/restore`, EXP writes, level writes, PAGE — all implemented
and emulator-tested, waiting for an explicit go-ahead (§10.2 steps 4–5).


### A. Verified frame captures (OUT direction, 64-byte report, zeros trimmed)

| Command | bytes | Checksum (CCITT-FALSE shape, init 0, XOR out, BE) |
|---|---|---|
| hello/init | `08 00×8` | (unframed keepalive/empty chunk) |
| CONNECT | `08 AA 55 02 00 00 00 12 97` | **matches** |
| READ_ALL | `08 AA 55 02 00 A0 01 1F C8` | **matches** |
| IR NAMES | `08 AA 55 02 00 C1 01 27 D3` | **matches** |
| system get | `08 AA 55 02 00 8C 01 5C 43` | **matches** |
| PAGE (show page 5) | `09 AA 55 03 00 B4 05 00 CC E7` | **matches** |
| READ_CURRENT (GiT) | `08 AA 55 02 00 31 01 34 12` | **matches** (earlier "stale" verdict was an init-value artefact) |
| SELECT slot 1/2/3 | `08 AA 55 02 00 96 01 B0 FB` / `… 96 02 80 98` / `… 96 03 90 B9` | **all match** |
| SELECT slots 96–200 | e.g. slot 95: `… 96 5F 0B C0` ✓, slot 96: `… 96 60 FB 9E` ✗ | slots 1–95 match; 96–200 **synthesized** by DNAfx_Hack with a buggy incremental checksum (still accepted by the pedal) |
| SELECT (C editor) | `08 AA 55 02 00 96 <slot>` — **7 bytes, no CRC at all** | device accepts → TX checksum not validated |
| rename (prefix) | `3F AA 55 A0 00 C3 00 <name…>` | single 64-B report, declared len 160, no CRC bytes sent |
| WRITE_PRESET chunk 1 | `3F AA 55 A0 00 C3 <record[0..57]>` | headers `3F`,`3F`,`28`(=40) per C editor upload stages |

Sources: jblackiex/DNAfx_Hack `server/config/presets.json` (200 SELECT captures — see
synthetic caveat), lminiero/dnafx-editor `usb.c` templates, ekoppen `protocol.js`
(grammar + RX checksum validation, field-tested on real Core hardware).

### B. Official app data extracted (reference for `catalog/`)

* Mac app: `preset.json` (full Advanced catalog with min/max/default per parameter),
  `effects.json` (EXP param groups), `Empty.phb` (factory-default preset, official JSON),
  `types.json`-equivalent, firmware `DNAfx_GiT_Advanced_V1.0.0.mr`
  (`Mooer_TAGDNAfx_GiT_Advanced…` + 1,235,072 B).
* Effect counts per section: 8 / 20 / 65 / 36 / 3 / 4 / 19 / 9 / 7.
* PHB fileInfo template: `app "HB100 Edit"`, `device "MOOER HB100"`,
  `schema "HB120 Preset"`.

### C. Commands the pedal *cannot* receive (confirmed by two independent projects)

Tuner start/stop, looper start/stop/record — no USB payload exists; those are physical
buttons only (DNAfx_Hack resorted to relays on the pedal's footswitches). Plan the UI
around this.
