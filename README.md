# dnafx-editor-go

Linux-native editor for the **Harley Benton DNAfx GiT** series (original, Core,
Advanced — USB `0483:5703`), written in Go. Recreation of the official
Windows/macOS "DNAfx GiT Advanced" editor plus AI-generated presets.

Design plan: [SPEC.md](SPEC.md) · Status: **M0 complete** (protocol core,
emulator, `scan`/`info`), M1 (hardware bring-up) next.

## Quick start

```sh
export PATH=$HOME/sdk/go/bin:$PATH   # userspace Go toolchain
go build -o dnafx ./cmd/dnafx

./dnafx version          # program version
./dnafx info --fake      # talk to the built-in emulator (no pedal needed)
./dnafx scan             # list connected pedals (read-only)
./dnafx info             # full handshake, prints model + FW versions
```

One-time device permission (otherwise `info` fails with permission denied):

```sh
sudo install -m644 docs/99-dnafx.rules /etc/udev/rules.d/99-dnafx.rules
sudo udevadm control --reload-rules && sudo udevadm trigger
# replug the pedal
```

## Layout

| path | what |
|---|---|
| `cmd/dnafx/` | CLI front-end |
| `device/protocol/` | frame codec, CRC, 64-byte report chunker, stream parser (golden-tested against official captures) |
| `device/transport/` | Linux hidraw (default) + libusb fallback (`-tags gousb`) |
| `device/` | command/session layer: retries, pacing, trace log, INFO parsing |
| `device/fake/` | in-process pedal emulator (tests + `--fake`) |
| `catalog/` | official Advanced effect/preset catalog (from the official app) |
| `testdata/` | official `Empty.phb` + community PHB fixtures |
| `docs/` | udev rule |
| `assets/` | official installers (reference, not shipped) |

## Non-destructive by design

Every shipped command so far (`scan`, `info`) writes **nothing** to the pedal's
flash. Later write verbs (`save`, `rename`, `restore`) require an explicit verb,
refuse factory slots P001–P150 by default, never auto-retry, and verify by
re-reading after each write (SPEC §3.2). Tuner & looper are physically-button
only — not USB-controllable (SPEC Appendix C).

## Tests

```sh
go test ./...                  # codec goldens, parser, session, emulator
go vet -tags gousb ./...       # libusb fallback type-check (needs libusb-1.0 headers)
```
