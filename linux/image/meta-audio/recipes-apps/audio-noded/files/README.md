# audio-noded staged files

The prebuilt `audio-noded` binary is **not committed**. Generate it from the
repository root with:

```bash
scripts/build-board.sh
```

That script cross-compiles `./cmd/audio-noded` for `linux/arm` (GOARM=7,
CGO disabled) and writes `files/audio-noded`, which is ignored by
`.gitignore` here.

The recipe fails with an explanatory message if `files/audio-noded` is
missing when bitbake runs `do_install`.

## config.json keys

`files/config.json` mirrors the `audio-noded` CLI flags; these are the
defaults used by the systemd unit (which passes the same values explicitly on
the command line):

| Key | Default | Corresponding daemon flag |
|---|---|---|
| `udp` | `":9100"` | `--udp` |
| `devmem` | `"/dev/mem"` | `--devmem` |
| `pl_base` | `"0x40000000"` | `--pl-base` (PL `audio_ctrl` AXI4-Lite base for ID/VERSION/LEDS) |
| `asr_url` | `"http://192.168.7.1:8765"` | `--asr-url` (PC local ASR service; runs on the PC, not the board) |
| `asr_language` | `"auto"` | `--asr-language` (`auto`, `zh`, or `en`) |

`/etc/audio-noded/config.json` is passed to the daemon via `--config`.
The board image does **not** install Python or Whisper; ASR runs on the PC
and `audio-noded` calls it over HTTP. If `cmd/audio-noded` defines a different
JSON schema or key precedence, update this file and `audio-noded.service`
together.

## SSH key

`authorized_keys` contains only the project owner's **public** key
(`ssh-ed25519 ... zizimiku@outlook.com`). Never commit a private key. To
replace it, edit `files/authorized_keys` (one public key per line), rebuild
the image, or for a dev board update `/home/amd-edf/.ssh/authorized_keys`
(mode `0600`, `.ssh` dir mode `0700`, owned by `amd-edf`).

## Permissions

- `/usr/bin/audio-noded`: root:root, `0755`
- `/lib/systemd/system/audio-noded.service` (or `/usr/lib/systemd/system`): root:root, `0644`, enabled
- `/etc/audio-noded/config.json`: root:root, `0644`
- `/etc/systemd/network/10-eth0-static.network`: root:root, `0644`
- `/home/amd-edf/.ssh`: `amd-edf` (`AUDIO_SSH_UID`/`AUDIO_SSH_GID`, default `1000:1000`), `0700`
- `/home/amd-edf/.ssh/authorized_keys`: `amd-edf`, `0600`
