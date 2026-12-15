# dnafx-editor-go

Linux-native editor for the **Harley Benton DNAfx GiT** series (original, Core,
Advanced — USB `0483:5703`), written in Go. Recreation of the official
Windows/macOS "DNAfx GiT Advanced" editor plus AI-generated presets.

Design plan: [SPEC.md](SPEC.md) · Status: **M1 + M5-web complete** — verified
live on a real DNAfx GiT Advanced (all 210 presets read, zero flash writes;
SPEC Appendix D). Web GUI via `serve`; write verbs and AI are implemented and
emulator-tested; the device-write steps await an explicit go-ahead.

## Quick start

```sh
export PATH=$HOME/sdk/go/bin:$PATH   # userspace Go toolchain
go build -o dnafx ./cmd/dnafx

./dnafx scan             # list connected pedals (read-only)
./dnafx info             # handshake: model, firmware, layout registry
./dnafx list             # all preset slots (U = user-writable, > = live)
./dnafx dump             # live preset as the pedal screen shows it
./dnafx dump 151         # stored preset 151
./dnafx dump --phb x.phb 151    # export official-compatible .phb
./dnafx backup mypedal.json    # full backup + sha256 (read-only)
./dnafx diff 151 152           # parameter-named comparison of two slots
./dnafx irs                    # installed impulse responses
./dnafx ai -p "80s metal solo" # generate (offline bank, or LLM w/ API key)
./dnafx random --seed 7        # catalog-valid noise preset
./dnafx info --fake      # everything works against the built-in emulator
```

### Web GUI

```sh
./dnafx serve                  # http://127.0.0.1:8080/ in your browser
./dnafx serve --fake           # same GUI against the emulator
```

Nine module cards with real effect names, enums and parameter ranges (from
the official catalog), bank sidebar, live-preset view, EXP assignments, AI
box. **Save to flash** goes through the exact same guarded path as the CLI
(factory lock, verify-by-re-read).

### Native GUI (Fyne)

```sh
go build -o dnafx-gui ./cmd/dnafx-gui
./dnafx-gui            # real pedal
./dnafx-gui --fake     # emulator
```

A native pedalboard window: bank list, nine module cards with sliders and
effect dropdowns, Live/Random/AI buttons, and Save with a factory-overwrite
confirmation dialog. Needs a C toolchain + X/Wayland dev headers
(Fedora: `sudo dnf install gcc libXxf86vm-devel libXrandr-devel
libXcursor-devel libXi-devel libXinerama-devel mesa-libGL-devel
wayland-devel libxkbcommon-devel`). Without sudo, a runtime-only
`libXxf86vm.so.1` can be shimmed:

```sh
mkdir -p ~/.local/lib/dnafx-shim
ln -sf /usr/lib64/libXxf86vm.so.1 ~/.local/lib/dnafx-shim/libXxf86vm.so
CGO_LDFLAGS="-L$HOME/.local/lib/dnafx-shim" go build -o dnafx-gui ./cmd/dnafx-gui
```

Note: Go's stdlib flag parser requires **flags before positional arguments**
(`dnafx dump --raw 151`, not `dnafx dump 151 --raw`).

One-time device permission (otherwise commands fail with permission denied):

```sh
sudo install -m644 docs/99-dnafx.rules /etc/udev/rules.d/99-dnafx.rules
sudo udevadm control --reload-rules && sudo udevadm trigger
# replug the pedal
```

## Flash writes (explicit verbs)

```sh
./dnafx select 42                      # live switch, never writes flash
./dnafx knob amp gain 77               # live knob move (RAM + screen only)
./dnafx exp PARA_CTRL=12               # expression assignments (live RAM)
./dnafx save --slot 152 --name "MY PATCH"   # store live sound (confirm/--yes)
./dnafx import tone.phb --to 153
./dnafx rename 153 NEW NAME
./dnafx clear 153
./dnafx restore mypedal.json           # re-write user slots from a backup
```

Every write: explicit verb → interactive confirm (or `--yes`) → factory slots
P001–P150 refused unless `--factory` → no auto-retry → **post-write verify by
re-reading** (SPEC §3.2). AI generation is catalog-constrained: the model only
emits validated JSON, never wire bytes; without `DNAFX_API_KEY` a built-in
recipe bank answers offline.

## Layout

| path | what |
|---|---|
| `cmd/dnafx/` | CLI front-end (stdlib flags, zero dependencies) |
| `cmd/dnafx-gui/` | native Fyne pedalboard editor (needs cgo/GL) |
| `cmd/dnafx/web/` | embedded web GUI (served by `dnafx serve`) |
| `device/protocol/` | frame codec, CRC, 64-byte report chunker, stream parser (golden-tested against official captures) |
| `device/transport/` | Linux hidraw (default) + libusb fallback (`-tags gousb`) |
| `device/` | command/session layer, flows (read-all, write+verify), INFO parsing |
| `device/preset/` | model layout registry (Core/Advanced/GiT) + record encode/decode |
| `device/fake/` | in-process pedal emulator (tests + `--fake`) |
| `catalog/` | official Advanced effect/preset catalog (from the official app) |
| `formats/phb/` | official `.phb` JSON ↔ device presets (incl. editor quirks) |
| `formats/bundle/` | integrity-checked backup bundles + community backup import |
| `ai/` | AI preset generation (OpenAI-compatible API + offline recipe bank) |
| `testdata/` | official `Empty.phb` + community PHB fixtures |
| `backups/` | real-device backups (git-ignored, contains personal preset names) |
| `docs/` | udev rule |
| `assets/` | official installers (reference, not shipped) |

## Tests

```sh
go test ./...                  # codec goldens, parser, session, emulator, flows, phb, ai
go vet -tags gousb ./...       # libusb fallback type-check (needs libusb-1.0 headers)
```

Tuner & looper are physically-button only — not USB-controllable
(SPEC Appendix C).
