# G5 stage 5 — image and boot artifacts verification (2027-01-03)

Built on Ubuntu EDF 2026.2 VM with the regenerated `zynq-ax7z020-zcap`
machine config (SDT bitstream
`1bfe033c6f2698cdf8aad02d00e003ff02b77cb6d7a410a9988d0e2a27e2932d`) and the
fixed `meta-audio` layer.

## Build commands (exit 0)

```bash
MACHINE=zynq-ax7z020-zcap bitbake edf-linux-disk-image
MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts
```

- `edf-linux-disk-image`: `Attempted 10337 tasks ... all succeeded`, `IMAGE_RC=0`
- `packagegroup-boot-artifacts`: `Attempted 7994 tasks ... all succeeded`, `BOOT_RC=0`

## Artifacts (deployed under VM `sources/build/tmp/deploy/images/zynq-ax7z020-zcap/`)

Timestamps in build filenames: `20270102182749` (new build; previous build was
`20270102130847` / wic `13:11`). No old artifact was reused.

| Artifact | Bytes | sha256 |
|---|---:|---|
| `edf-linux-disk-image-zynq-ax7z020-zcap.rootfs-20270102182749.wic.xz` | 79167580 | `f97672f67ae369d27ac9b8e4bc14e49a6c2654c62c9aaa0ca2dd8f0051f7be45` |
| `BOOT-zynq-ax7z020-zcap-20270102182749.bin` → `BOOT.BIN` | 5258584 | `363266f88e81755038520ce6e263faf144cab00f32979e216fb76b05b5371d76` |

`BOOT.BIN` manifest (`boot.bin.manifest.json`) records
`bitstream.sha256 = 1bfe033c6f2698cdf8aad02d00e003ff02b77cb6d7a410a9988d0e2a27e2932d`,
matching the new XSA bitstream (PL changed), and
`device-tree.sha256 = c6ec0d644d813e1bd759e0f9c5f6086b4248876525dca4b4775c7c3e2ec8a149`.

## Local handoff (`build/image/`, gitignored)

Absolute path: `E:/Users/zizim/orca/workspaces/audio-link/hw-dsp-image/build/image/`

- `edf-linux-disk-image-zynq-ax7z020-zcap.rootfs-20270102182749.wic.xz` — 79167580 bytes
- `BOOT.BIN` — 5258584 bytes
- `SHA256SUMS` — 209 bytes

Checks: `xz -t` OK on the VM; local `sha256sum -c SHA256SUMS` → both `OK`;
`BOOT.BIN` is the renamed `boot.bin` symlink target from the same build.
