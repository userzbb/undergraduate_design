# Board Setup — AX7Z020 (Zynq Audio Studio)

Target: AX7Z020 non-B board (`xc7z020clg400-2`, 1 GB DDR3), boot from SD card
and run `audio-noded` as a root systemd service.

## 1. Required artifacts

From the `build-image.yml` artifact `audio-edf-<run_number>`:

- `<image>.wic.xz` — EDF root filesystem image (contains `audio-noded`,
  `audio-noded.service`, config, static network config, SSH key, and the
  `audio_dma.ko` coherent DMA buffer kernel module auto-loaded for
  `/dev/audio_dma`; ASR runs on the PC, not on the board).
- `BOOT.BIN` — FSBL + bitstream + U-Boot + DTB (must be uppercase).
- `SHA256SUMS` — hashes for the above.

Verify hashes before flashing:

```bash
sha256sum -c SHA256SUMS
```

PowerShell equivalent: `Get-FileHash -Algorithm SHA256 <file>`.

## 2. SD card flashing

1. Insert the SD card and identify the raw device (for example `/dev/sdX`;
   confirm with `lsblk` — **all data on that device is erased**).
2. Write the decompressed image:

   ```bash
   xzcat <image>.wic.xz | sudo dd of=/dev/sdX bs=4M conv=fsync status=progress
   sync
   ```

   On Windows, extract the `.wic` from `.wic.xz` (for example with 7-Zip) and
   write the raw `.wic` image with balenaEtcher/Rufus/Win32DiskImager. Do not
   copy the `.wic` file onto a FAT filesystem; write it as a raw disk image.

3. Mount the FAT boot partition and copy `BOOT.BIN` (uppercase, exact name) to
   its root directory, replacing any lower-case `boot.bin`. The Zynq-7000
   BootROM looks for `BOOT.BIN` in the FAT root; `boot.bin` is not recognized.
4. Flush/unmount safely (`sync`, eject in Windows).

## 3. Boot switches and first power-on

- Set **SW1 = OFF/OFF** (SD boot, as specified by the board flow).
- Insert the SD card, connect Ethernet directly between the board and the PC
  (optional UART console for boot logs), then power on.

## 4. PC network and SSH

Configure the PC Ethernet adapter:

| Setting | Value |
|---|---|
| IPv4 address | `192.168.7.1` |
| Subnet mask | `255.255.255.0` (i.e. `/24`) |
| Gateway / DNS | leave empty for direct link |

The board configures `eth0` through
`/etc/systemd/network/10-eth0-static.network`:

```ini
[Match]
Name=eth0

[Network]
Address=192.168.7.2/24
LinkLocalAddressing=no
```

Verify:

```bash
ping 192.168.7.2
ssh amd-edf@192.168.7.2
```

On the board: `ip addr show eth0` must show `192.168.7.2/24`.

### SSH authorized key

`linux/image/meta-audio/recipes-apps/audio-noded/files/authorized_keys`
contains only this public key (no private key is committed):

```text
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIE+HH2lnW9jhK8sA+EDWl9ksTu+ERvXl1f7zYFici7VM zizimiku@outlook.com
```

- To replace it for a new image, edit that file with the new public key, then
  rebuild the image.
- For a dev board, replace `/home/amd-edf/.ssh/authorized_keys` on the board
  (or `ssh-copy-id`). Directory `/home/amd-edf/.ssh` must be `0700`,
  `authorized_keys` must be `0600`, and both must be owned by `amd-edf`
  (`chown -R amd-edf:amd-edf /home/amd-edf/.ssh`). OpenSSH rejects keys when
  the directory/file is group/world-writable or owned by the wrong user.
- The recipe installs them owned by `AUDIO_SSH_UID:AUDIO_SSH_GID` (default
  `1000:1000`); override in `local.conf` if the EDF image gives `amd-edf`
  different IDs.

If SSH is refused, check `ls -ld /home/amd-edf /home/amd-edf/.ssh`, `id amd-edf`,
`journalctl -u sshd` and that the PC key matches.

## 5. GEM0 PHY address 3 (board reality)

The AX7Z020 GEM0 Ethernet PHY is at **MDIO address 3** (not 0 or 1). The layer
provides `linux/image/meta-audio/recipes-bsp/audio-dts/files/audio-board.dtsi`:

```dts
&gem0 {
	status = "okay";
	phy-mode = "rgmii-id";
	phy-handle = <&gem0_phy3>;
	mdio {
		#address-cells = <1>;
		#size-cells = <0>;
		gem0_phy3: ethernet-phy@3 {
			reg = <3>;
		};
	};
};
```

Integration path: Vivado XSA → `sdtgen` → `gen-machine-conf parse-sdt` →
machine configuration / machine DTSI. Merge the fragment (or its
`phy-handle`/`ethernet-phy@3` properties) into the generated machine device
tree as described in
`linux/image/meta-audio/recipes-bsp/audio-dts/README.md`. Verify `phy-mode`
(RGMII delays) against the board/BD if Ethernet does not come up.

Board-side checks:

```bash
ip link show eth0
cat /sys/class/net/eth0/address
dmesg | grep -i -E 'phy|gem|cadence'
systemctl status systemd-networkd
networkctl status eth0
```

No carrier or no PHY on `eth0` usually means the DTS `phy-handle`/`reg = <3>`
was not merged, or the `phy-mode` does not match the RGMII wiring.

## 6. Board LEDs (4-LED status, active low)

Four board LEDs are driven by PL Bank 35 from the `audio_ctrl` top-level
`led_n[3:0]` outputs. Under architecture B the PL only contains the small
AXI4-Lite `audio_ctrl` controller at `0x40000000`
(`0x4000_0000` ID = `0x41554449` "AUDI", `0x4000_0004` STATUS read 0,
`0x4000_0008` VERSION = `0x0001_0000`, `0x4000_000C` LEDS).

**The LEDs are active low**: the FPGA pin outputs `0` to light an LED and `1`
to turn it off. The `LEDS` register at `0x000C` (`0x4000_000C`) uses logical
values (`1` = lit); the PL inverts them: `led_n[3:0] = ~LEDS[3:0]`. Reset value
is `0` (all LEDs off), writes keep only the low 4 bits, reads return the last
written value, and writes take effect immediately. `audio-noded` writes the LED
bits on every state change.

| Logical bit | Silkscreen | FPGA ball | Bank | Lit level |
|---|---|---|---|---|
| bit0 | LED1 | J14 | 35 | 0 (active low) |
| bit1 | LED2 | K14 | 35 | 0 (active low) |
| bit2 | LED3 | J18 | 35 | 0 (active low) |
| bit3 | LED4 | H18 | 35 | 0 (active low) |

XDC constraints (Bank 35 defaults to 3.3 V; update IOSTANDARD if Bank 35
voltage changes):

```tcl
set_property PACKAGE_PIN J14 [get_ports {led_n[0]}]
set_property PACKAGE_PIN K14 [get_ports {led_n[1]}]
set_property PACKAGE_PIN J18 [get_ports {led_n[2]}]
set_property PACKAGE_PIN H18 [get_ports {led_n[3]}]
set_property IOSTANDARD LVCMOS33 [get_ports {led_n[*]}]
```

Status bit meanings (`bit3..bit0` = LED4..LED1):

- **bit0 — stream**: `stream_active` (a session is currently receiving audio packets).
- **bit1 — processing**: `has_enabled_eq_stage || vocal_enable || denoise_active` (`denoise_active` means denoise enabled and the noise profile is learned).
- **bit2 — ASR**: `asr_enable && asr_ready` (`asr_ready` means `--asr-url` is configured and there has been no recent unrecoverable ASR error; it shows ready even before the first request).
- **bit3 — attention/error**: `last_config_error != 0`, or `denoise_enable && !noise_ready`, or `asr_enable && !asr_ready`, or the latest ASR request failed/timed out; cleared by the next successful CONFIG ACK, successful ASR result, or state recovery.

All 16 combinations (`LED4 LED3 LED2 LED1`; `1` = LED lit, i.e. `led_n` pin low):

| Bit pattern | State |
|---|---|
| `0000` | Idle/no stream, no processing, no ASR, no attention |
| `0001` | Stream active, bypass |
| `0010` | No stream, processing configured (debug/transition) |
| `0011` | Stream + processing (EQ/vocal/denoise) |
| `0100` | No stream, ASR ready |
| `0101` | Stream + ASR |
| `0110` | No stream, processing + ASR |
| `0111` | Stream + processing + ASR |
| `1000` | Idle + attention |
| `1001` | Stream bypass + attention |
| `1010` | No stream + processing + attention |
| `1011` | Stream + processing + attention |
| `1100` | No stream + ASR + attention |
| `1101` | Stream + ASR + attention |
| `1110` | No stream + processing + ASR + attention |
| `1111` | Stream + processing + ASR + attention |

Remember the warning when probing with a multimeter or scope: a lit LED reads
**low** (0 V) at the FPGA ball, not high.

## 7. PC local ASR service (architecture B, Chinese / English)

Speech recognition runs on the **PC**, not on the board. The board image does
not install Python, Whisper, or any ASR model; `audio-noded` only calls the PC
service over HTTP and forwards results to the PC client as UDP `ASR_RESULT`
(type 11) for the rolling subtitle page.

1. Set the PC Ethernet adapter to `192.168.7.1/24` (see section 4).
2. Start the local ASR service from the repository's `asr/` directory (Python +
   `faster-whisper` or compatible; follow `asr/README.md` and its `uv` setup).
   It must listen on TCP **8765** on `192.168.7.1` (or `0.0.0.0`), not only on
   `127.0.0.1`, so the board can reach it. The model is configurable on the PC
   (default/recommended sizes are in `asr/README.md`; a GPU can use larger
   models, CPU can use smaller ones).
3. Allow inbound TCP 8765 through Windows Firewall for the direct link (run in
   an elevated PowerShell; restrict to the link subnet):

   ```powershell
   New-NetFirewallRule -DisplayName "Zynq Audio Studio local ASR (TCP 8765)" `
     -Direction Inbound -Protocol TCP -LocalPort 8765 `
     -RemoteAddress 192.168.7.0/24 -Action Allow -Profile Private,Public
   ```

4. Verify from the PC: `curl http://192.168.7.1:8765/health`; from the board:
   `wget -qO- http://192.168.7.1:8765/health` (or `curl` if installed).

Board configuration (already in `audio-noded.service` and `config.json`):

- `--asr-url http://192.168.7.1:8765` (or `asr_url` in config.json); empty URL
  means ASR is unavailable. Enabling ASR in CONFIG with an empty/unreachable
  URL returns ACK status 6 (ASR service unavailable) or `ASR_RESULT` status 1
  with the attention LED bit set; audio streaming/DSP keep running.
- `--asr-language auto|zh|en` (or `asr_language`): `auto` auto-detects Chinese /
  English; `zh` and `en` force the language. Subtitle results carry language
  `zh`, `en`, or `unknown` and preserve UTF-8 text.
- Every 2 s, the board POSTs the latest 10 s window (8 s overlap) as S16LE to
  `${asr-url}/v1/transcribe?start_ms=...&rate=48000&channels=<1|2>&language=...`
  with a 30 s timeout.
- **Optional FPGA hardware acceleration**: CONFIG `flags` bit4 (`HW_ACCEL`,
  default `0`). `0` (or a board without the PL DSP accelerator) keeps the
  existing CPU DSP path. `1` asks the board to process audio DSP on PL via the
  AXI4-Stream/AXI DMA accelerator; any hardware-unavailable, overflow, timeout
  or mapping error falls back to the CPU DSP automatically, and the board
  clears the HW status bits. STATUS `flags` bit8 (`hw_ready`) means hardware
  is ready, bit9 (`hw_active`) means DSP is currently running in hardware;
  older firmware never sets them and the Windows client shows `CPU 回退`.
  The client toggle is **系统 → 硬件加速 → 启用板端硬件加速** (board mode
  only; local mode never sends the flag); the same page lists the hardware
  (Zynq-7020 PL DSP engine `audio_dsp_top` generated with Vitis HLS,
  AXI4-Stream + AXI DMA at 0x40020000, AXI4-Lite
  `audio_dsp` at 0x40010000, PS7 `S_AXI_HP0`, FCLK0 100 MHz, unchanged
  `audio_ctrl` LEDs at 0x40000000), PL modules, algorithms and the
  non-accelerated parts (ASR/Whisper on the PC; PS ARM Cortex-A9 runs the Go
  CPU DSP fallback). Feature pages (均衡与滤波, 人声与降噪, 实时频谱, 播放) show
  a read-only acceleration status badge with algorithm attribution; 歌词字幕
  stays on the PC ASR service with no hardware switch. The board also falls
  back to CPU DSP as a whole and clears the HW status bits on any failure.
- **Optional vocal-fed ASR**: CONFIG `flags` bit3 (`ASR_VOCAL_SOURCE`, default
  `0`) selects the ASR tap. Default `0` sends the raw input and is independent
  of the vocal-extraction button. Set bit3 to `1` (recommended for songs) to
  feed the ASR tap with vocal-extracted audio (and denoise when enabled) before
  the biquad EQ; if vocal extraction is not enabled for playback, the board
  still computes the vocal STFT for the ASR tap without changing playback
  output.
- Keep the PC ASR service running while subtitles/ASR are enabled; if it stops,
  expect `ASR_RESULT` status 1 (error/timeout), LED attention bit 3, and
  continued audio playback.

## 8. Services and runtime checks

`audio-noded.service` runs as root after `network-online.target` with
`Restart=always` and `RestartSec=1`:

```bash
systemctl is-enabled audio-noded
systemctl status audio-noded
journalctl -u audio-noded -b --no-pager
```

Expected configuration:

- Binary: `/usr/bin/audio-noded` (static linux/arm).
- Config: `/etc/audio-noded/config.json` — defaults `udp: ":9100"`,
  `devmem: "/dev/mem"`, `pl_base: "0x40000000"`,
  `asr_url: "http://192.168.7.1:8765"`, `asr_language: "auto"`,
  `dsp_hw: "auto"`, `hw_dsp_base: "0x40010000"`,
  `hw_dma_base: "0x40020000"`, `hw_dma_dev: "/dev/audio_dma"`.
- Unit `ExecStart`: `/usr/bin/audio-noded --udp :9100 --devmem /dev/mem
  --pl-base 0x40000000 --config /etc/audio-noded/config.json
  --asr-url http://192.168.7.1:8765 --asr-language auto --dsp-hw auto
  --hw-dsp-base 0x40010000 --hw-dma-base 0x40020000 --hw-dma-dev /dev/audio_dma`.
- UDP: listening on port `9100` (`ss -lunp | grep 9100`).
- PL `audio_ctrl`: `pl_ready` requires ID == `0x41554449` at `0x4000_0000`
  and VERSION == `0x0001_0000` at `0x4000_0008`; `LEDS` is at `0x4000_000C`.
  If `/dev/mem` is inaccessible or ID/VERSION mismatches, `pl_ready=0` and the
  4 LEDs are not controllable (logged truthfully); audio/DSP and ASR HTTP calls
  still continue. ASR additionally requires the PC service from section 7.

### 8.1 Hardware DSP acceleration (optional, board hardware)

The Go daemon can offload vocal/denoise/biquad to the PL `audio_dsp_top`
(`0x40010000`, ID `0x48574453`, VERSION `0x0001_0000`) through Xilinx AXI DMA
(`0x40020000`) over the kernel coherent buffer `/dev/audio_dma` (`audio_dma`
module, 64 KB = 16 × 4 KB slots, `mmap` + `ioctl` physical address/size).
The CPU DSP chain stays in place and is used whenever the client does not set
CONFIG `FlagHWAccel` (`1<<4`), or when the hardware probe fails, or after any
runtime fault.

Board-side checks:

```bash
lsmod | grep audio_dma                       # module loaded (KERNEL_MODULE_AUTOLOAD)
ls -l /dev/audio_dma                         # char device node
dmesg | grep audio_dma                       # "audio_dma ready: phys=0x... size=65536 ..."
journalctl -u audio-noded -b | grep -i "HW DSP"
# expect: "HW DSP ready: id=0x48574453 version=0x00010000 caps=0x... (dsp_base=0x40010000 dma_base=0x40020000 dev=/dev/audio_dma via /dev/mem)"
# or:     "HW DSP unavailable: ...; using CPU DSP (hw_ready=0)" / "HW DSP not ready: ..."
```

Flags: `--dsp-hw auto|off` (default `auto`; `off` never touches hardware),
`--hw-dsp-base 0x40010000`, `--hw-dma-base 0x40020000`,
`--hw-dma-dev /dev/audio_dma` (also `dsp_hw`, `hw_dsp_base`, `hw_dma_base`,
`hw_dma_dev` in `config.json`). `--dsp-hw auto` probes once at startup; a
faulted device is re-probed when a new session/config asks for HW accel.

Protocol status flags: `FlagHWReady` (STATUS bit 8) = probe OK and device not
faulted; `FlagHWActive` (STATUS bit 9) = current stream processed by hardware.

Fallback behaviour (transparent to playback):

- Probe/ID/VERSION mismatch or `/dev/audio_dma` missing → CPU DSP,
  `hw_ready=0`, `hw_active=0`; CONFIG with `HWAccel` still ACK OK.
- DMA timeout/error, `audio_dsp` overflow sticky bit, status error, or
  `HWAccel` cleared mid-stream → the daemon logs
  `hw dsp fallback to CPU: ...`, clears `hw_active` (and `hw_ready` if the
  device faulted), restarts the CPU chain for the next block and keeps sending
  audio blocks with the same sequence numbers. If denoise was active, CPU noise
  learning restarts automatically (about 1 s); LED attention shows until done.
  Audio is never blocked.
- Fixed 512-frame algorithmic latency matches the CPU STFT path
  (`out[f] = proc(in[f-512])`); no extra buffering in the daemon.
- LED2 ("processing") already lights for enabled EQ/vocal/denoise (and thus
  covers hardware processing); `audio_ctrl` at `0x40000000` is unchanged.
- ASR: the optional hardware ASR-tap context is not used. With `VocalEnabled`
  the ASR tap is fed from the main hardware output (mono, post-EQ). The
  `ASRVocalSource && !VocalEnabled` edge case keeps the CPU STFT vocal path
  for ASR only. Raw ASR tap (`ASRVocalSource` clear) is unaffected.

See `docs/hw-dsp-sw.md` for the register/DMA details, module recipe/compile
status and assumptions that still need a real-board check.

## 9. Development SCP deploy vs final image

`scripts/deploy-board.ps1` is for **development only** (or `make deploy`,
which passes `BOARD`, `BOARD_USER`, `NODED_BIN`, `DEPLOY_ARGS`):

```powershell
scripts/deploy-board.ps1 -Board 192.168.7.2 -User amd-edf -Binary dist/audio-noded
```

It builds nothing; cross-build first (`scripts/build-board.sh` writes the
layer copy and `dist/audio-noded` can be produced with
`GOOS=linux GOARCH=arm GOARM=7 CGO_ENABLED=0 go build -o dist/audio-noded ./cmd/audio-noded`).
The script SCPs the binary to `/tmp/audio-noded`, runs `chmod +x`, and either
installs it to `/usr/bin/audio-noded` and restarts `audio-noded.service`, or
runs `/tmp/audio-noded` in the background if no unit exists.

- **SSH is not part of the real-time audio path.** Audio and control flow only
  over UDP `:9100` directly between the PC and board; SSH is used only for
  deployment and diagnostics.
-- SCP deployment does not validate the image layer (systemd unit, network,
  SSH key, config, PHY DTS). Final acceptance requires flashing the
  `.wic.xz` + `BOOT.BIN` built by `build-image.yml` and confirming the service
  starts automatically with no manual steps.
- The PC local ASR service is independent of SCP deployment; start it on the
  PC and allow TCP 8765 as described in section 7.
