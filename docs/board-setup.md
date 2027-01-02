# Board Setup — AX7Z020 (Zynq Audio Studio)

Target: AX7Z020 non-B board (`xc7z020clg400-2`, 1 GB DDR3), boot from SD card
and run `audio-noded` as a root systemd service.

## 1. Required artifacts

From the `build-image.yml` artifact `audio-edf-<run_number>`:

- `<image>.wic.xz` — EDF root filesystem image (contains `audio-noded`,
  `audio-noded.service`, static network config, SSH key, optional KWS model).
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

Four board LEDs are driven by PL Bank 35 from the `audio_npu` top-level
`led_n[3:0]` outputs. **They are active low**: the FPGA pin outputs `0` to
light an LED and `1` to turn it off. The AXI4-Lite `LEDS` register at
`0x000C` (`0x4000_000C`) uses logical values (`1` = lit); the PL inverts them:
`led_n[3:0] = ~LEDS[3:0]`. Reset value is `0` (all LEDs off), writes keep only
the low 4 bits, reads return the last written value. `audio-noded` writes the
LED bits independently of NPU inference state.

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
- **bit1 — processing**: `has_enabled_eq_stage || vocal_enable || denoise_active` (`denoise_active` means denoise enabled and noise profile learned).
- **bit2 — KWS**: `kws_enable && kws_ready` (`kws_ready` means PL NPU available or `--software-kws`).
- **bit3 — attention/error**: `last_ack_error != 0`, or `denoise_enable && !noise_ready`, or `kws_enable && !kws_ready`; cleared by the next successful CONFIG ACK or successful noise-learn/state recovery.

All 16 combinations (`LED4 LED3 LED2 LED1`; `1` = LED lit, i.e. `led_n` pin low):

| Bit pattern | State |
|---|---|
| `0000` | Idle/no stream, no processing, no KWS, no attention |
| `0001` | Stream active, bypass |
| `0010` | No stream, processing configured (debug/transition) |
| `0011` | Stream + processing (EQ/vocal/denoise) |
| `0100` | No stream, KWS ready |
| `0101` | Stream + KWS |
| `0110` | No stream, processing + KWS |
| `0111` | Stream + processing + KWS |
| `1000` | Idle + attention |
| `1001` | Stream bypass + attention |
| `1010` | No stream + processing + attention |
| `1011` | Stream + processing + attention |
| `1100` | No stream + KWS + attention |
| `1101` | Stream + KWS + attention |
| `1110` | No stream + processing + KWS + attention |
| `1111` | Stream + processing + KWS + attention |

Remember the warning when probing with a multimeter or scope: a lit LED reads
**low** (0 V) at the FPGA ball, not high.

## 7. Services and runtime checks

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
  `devmem: "/dev/mem"`, `npu_base: "0x40000000"`,
  `model: "/usr/share/audio-noded/models/kws"`, `software_kws: false`.
- Model: `/usr/share/audio-noded/models/kws/` (populated when
  `scripts/build-board.sh` staged `models/kws` before BitBake; otherwise the
  service logs that the model is absent and `kws_ready` stays false).
- UDP: listening on port `9100` (`ss -lunp | grep 9100`).
- Logs should show `pl_ready` truthfully (`VERSION == 0x0001_0000` at
  `0x4000_0008`); if `/dev/mem` is inaccessible or NPU version mismatches,
  KWS is disabled while other audio functions continue.

## 8. Development SCP deploy vs final image

`scripts/deploy-board.ps1` is for **development only**:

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
- SCP deployment does not validate the image layer (systemd unit, network,
  SSH key, model staging, PHY DTS). Final acceptance requires flashing the
  `.wic.xz` + `BOOT.BIN` built by `build-image.yml` and confirming the service
  starts automatically with no manual steps.
