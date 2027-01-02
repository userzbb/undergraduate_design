# G5 stage 5 — image and boot artifacts verification (2027-01-03)

Built on Ubuntu EDF 2026.2 VM with the regenerated `zynq-ax7z020-zcap`
machine config and the fixed `meta-audio` layer.

## Manual build (first proof, PL bitstream sha256 `1bfe033c...`)

```bash
MACHINE=zynq-ax7z020-zcap bitbake edf-linux-disk-image
MACHINE=zynq-ax7z020-zcap bitbake packagegroup-boot-artifacts
```

- `edf-linux-disk-image`: `Attempted 10337 tasks ... all succeeded`, `IMAGE_RC=0`
- `packagegroup-boot-artifacts`: `Attempted 7994 tasks ... all succeeded`, `BOOT_RC=0`
- Deployed `edf-linux-disk-image-zynq-ax7z020-zcap.rootfs-20270102182749.wic.xz`
  (79167580 bytes, sha256 `f97672f67ae369d27ac9b8e4bc14e49a6c2654c62c9aaa0ca2dd8f0051f7be45`)
  and `BOOT-zynq-ax7z020-zcap-20270102182749.bin` / `BOOT.BIN`
  (5258584 bytes, sha256 `363266f88e81755038520ce6e263faf144cab00f32979e216fb76b05b5371d76`).
- `boot.bin.manifest.json` recorded
  `bitstream.sha256 = 1bfe033c6f2698cdf8aad02d00e003ff02b77cb6d7a410a9988d0e2a27e2932d`
  and `device-tree.sha256 = c6ec0d644d813e1bd759e0f9c5f6086b4248876525dca4b4775c7c3e2ec8a149`.
- Previous build artifacts were `20270102130847` / wic `13:11` (old PL bitstream
  `dbacc323...`); none were reused.

## Latest CI build (production path, run 53346248400 / #10)

`build-image.yml` on `userzbb/hw-dsp-image` (commit `2196768`) with
`hardware_run_id=53340377478`: downloaded `audio-sdt`, rsynced it into the
machine `SDT_URI`, reran `gen-machine-conf --force parse-sdt`, verified
`ethernet-phy@3`/`phy-handle`, then ran both BitBake targets. Green in 9m27s.

- `edf-linux-disk-image-zynq-ax7z020-zcap.rootfs-20270102192756.wic.xz`
  — 79157732 bytes, sha256 `9ae8460de575079ba0ef45516d01baa16962471eed3699a187ae0119f8e4dad4`
- `BOOT.BIN` — 5258584 bytes, sha256 `363266f88e81755038520ce6e263faf144cab00f32979e216fb76b05b5371d76`
  (same bytes as the manual build; its manifest records the CI hardware
  run's rebuilt bitstream sha256 `53e321e9687b751305c830bbcd35505908e97b89172c1aa2036819c9e15059af`,
  and the resulting BOOT.BIN is byte-identical to the manual one).
- Artifact `audio-edf-10` downloaded from GitHub; `sha256sum -c SHA256SUMS` → both `OK`.

## Local handoff (`build/image/`, gitignored)

Absolute path: `E:/Users/zizim/orca/workspaces/audio-link/hw-dsp-image/build/image/`

- `edf-linux-disk-image-zynq-ax7z020-zcap.rootfs-20270102192756.wic.xz` — 79157732 bytes
- `BOOT.BIN` — 5258584 bytes
- `SHA256SUMS` — 209 bytes

Checks: local `sha256sum -c SHA256SUMS` → both `OK`; VM `xz -t` OK for the
deployed image; both `.wic.xz` and `BOOT.BIN` have new build timestamps
(`20270102192756`) and new PL payload hashes relative to the pre-G5 images.
