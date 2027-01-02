# Release Guide

How to publish a version of Zynq Audio Studio: one GitHub Release tag (for
example `v0.1.0`) that carries the Windows client, the PL/hardware handoff
artifacts, and the board image. Everything is built on GitHub Actions; the
Make targets only dispatch the workflows and wait for them.

## 1. What goes into a release

| Workflow | Assets | Built on |
|---|---|---|
| `release-client.yml` | `audio-link-windows-amd64.exe`, `audio-link-windows-amd64-installer.exe`, `SHA256SUMS.txt` | GitHub-hosted Windows runner (~2–3 min) |
| `build-hardware.yml` | `audio_routed.xsa`, `audio.xsa`, `audio_timing.rpt`, `audio_utilization.rpt`, `audio-sdt.zip` | self-hosted Windows runner `zcap-vivado-win11` (~25 min) |
| `build-image.yml` | `*.wic.xz`, `BOOT.BIN`, `SHA256SUMS` | self-hosted Ubuntu runner `zcap-edf-vm` (~6 min) |

Workflow triggers, runner setup and repository variables are documented in
`docs/ci.md` and `docs/build-env.md`.

## 2. Prerequisites

1. Both self-hosted runners are online:
   ```bash
   gh api repos/{owner}/{repo}/actions/runners \
     --jq '.runners[] | [.name, .status] | @tsv'
   ```
   `zcap-edf-vm` runs as a service; `zcap-vivado-win11` has no Windows
   service and must be started manually (`docs/build-env.md` §2.5).
2. Repository variables are set (`AUDIO_IMAGE_RUNNER_LABELS`,
   `AUDIO_EDF_SOURCES`, `AUDIO_PROJECT`, `AUDIO_BOARD_MACHINE`, runner labels)
   — see `docs/build-env.md` §4.
3. `gh` is authenticated on the host (`gh auth status`), the working tree is
   clean, and `main` is pushed.
4. Pick a tag: `vX.Y.Z` (the tag need not exist yet; the workflows create the
   GitHub Release on first upload if it is missing).

## 3. Full release (all artifacts)

```bash
make release TAG=v0.1.0
```

The target runs the three workflows in order, resolves each new run ID,
waits for it with `gh run watch`, and stops on the first failure:

1. `release-client.yml -f tag=$TAG` — builds the client and creates the
   Release if needed.
2. `build-hardware.yml -f release_tag=$TAG` — rebuilds `audio_ctrl` PL, XSA,
   reports and SDT, and uploads them to the same Release.
3. `build-image.yml -f release_tag=$TAG -f hardware_run_id=<hardware run>` —
   builds the EDF image from that hardware run's SDT and uploads `.wic.xz`,
   `BOOT.BIN`, `SHA256SUMS`.

On success it prints the Release URL. Expected wall time is about 35 minutes
dominated by Vivado.

Reuse an existing successful hardware run (skips the Vivado step; the image
uses that run's SDT, and hardware assets are not re-uploaded):

```bash
make release TAG=v0.1.0 HARDWARE_RUN=<hardware run id>
```

## 4. Partial releases

```bash
make release-client   TAG=v0.1.0  # client only (hosted)
make release-hardware TAG=v0.1.0  # PL/hardware only
make release-image    TAG=v0.1.0  # image only; uses newest successful build-hardware run
```

Pushing a `v*` tag triggers only `release-client.yml`:

```bash
git tag v0.1.0
git push origin v0.1.0
```

## 5. After the release

- Verify assets and hashes:
  ```bash
  gh release view v0.1.0 --json url,assets --jq '{url, names: [.assets[].name]}'
  gh release download v0.1.0 -D build/release
  ```
  Image hashes are listed in its `SHA256SUMS`; client hashes in `SHA256SUMS.txt`.
- Or fetch through the Make targets: `make download-client`,
  `make download-image`, `make download-hardware` (these read the newest
  successful workflow runs, not the Release).
- Flashing and first boot: `docs/board-setup.md`.

## 6. Release notes

What the workflows currently write:

- Whichever workflow creates the release first sets the initial body.
  `release-client.yml` uses `gh release create --generate-notes`; this
  repository largely commits directly to `main`, so GitHub's auto notes are
  usually just `**Full Changelog**: <compare URL>` and nothing else.
- `build-hardware.yml` / `build-image.yml` create the release with placeholder
  text (`Hardware artifacts from workflow run <id>` / `Board image artifacts
  from workflow run <id>`) if they run first. Later steps only upload assets
  with `--clobber`; they never rewrite the body.

Because the notes are written with AI instead, keep a single tracked
`CHANGELOG.md` (Keep a Changelog style: newest version first, one
`## [vX.Y.Z] - YYYY-MM-DD` section per release). `make release-notes`
extracts that version's section from `CHANGELOG.md` and sets it as the
GitHub Release body — no separate notes file to maintain:

```bash
# give the AI the change list for the range (previous tag..HEAD)
git log --no-merges --oneline <prev-tag>..HEAD

# 1) prepend the new version section to CHANGELOG.md (committed with the release)
# 2) set the release body to that section
make release-notes TAG=v0.1.0
# = awk-extracted section -> build/release-notes-v0.1.0.md -> gh release edit v0.1.0 --notes-file ...
```

The heading may be `## [v0.1.0]` or `## [0.1.0]` (the `v` is optional). Use
`NOTES=<markdown file>` to override with an explicit file; without it,
`CHANGELOG.md` is the single source. The extracted copy lives under the
gitignored `build/` directory.

Suggested content for AI-generated notes:

- summary of what changed in the client / PL / image;
- which asset to download and how to install/flash it;
- artifact hashes (`SHA256SUMS`, `SHA256SUMS.txt`) and the commit SHA;
- known limitations: ASR runs on the PC local service and needs TCP 8765 from
  the board; vocal extraction is stereo center masking; denoise is stationary
  spectral subtraction; audio is UDP-only; PL is the `audio_ctrl` LED/version
  block.

## 7. Failure handling

- A failed run leaves the Release without that workflow's assets. Fix the
  cause on `main`, push, and re-run the same `make release-*` command with the
  same `TAG`; uploads use `gh release upload --clobber`.
- A missing `gh` on the image runner fails the `Resolve SDT` step with exit
  code 127 (`docs/ci.md` §2).
