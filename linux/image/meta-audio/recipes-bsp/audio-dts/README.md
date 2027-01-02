# audio-dts — GEM0 PHY address 3 fragment

`files/audio-board.dtsi` describes the AX7Z020 GEM0 Ethernet PHY at MDIO
address 3:

- `phy-handle = <&gem0_phy3>`
- `gem0_phy3: ethernet-phy@3 { reg = <3>; }`
- `phy-mode = "rgmii-id"` (verify against the board/BD RGMII configuration)

## Integration into the EDF SDT / machine flow

This layer intentionally does **not** patch the kernel or overwrite the
machine DTB behind BitBake's back. The fragment is an input to the board
bring-up flow:

1. Hardware workflow exports `build/vivado/audio_routed.xsa`.
2. SDT generation consumes that XSA (`sdtgen -xsa audio_routed.xsa -dir build/sdt`);
   SDTGen can take a user DTSI overlay (`-user_dts audio-board.dtsi` via its
   Tcl driver) when the machine DTS does not already set the PHY.
3. `gen-machine-conf parse-sdt` turns the SDT into the machine configuration
   used by EDF BitBake. Merge or append this fragment into the generated
   machine device tree (or include it through the machine `.conf`/DTSI
   include mechanism supported by the EDF release).
4. Rebuild the boot artifacts (`BOOT.BIN`) and `.wic.xz`; verify on the board
   that `ethernet-phy@3` is probed and eth0 reaches `192.168.7.2/24`.

If the EDF machine DTS already declares `&gem0` and its MDIO bus, merge only
the `status`, `phy-handle`, and `ethernet-phy@3` properties to avoid duplicate
labels. The authoritative board fact is PHY address 3; if RGMII delay settings
differ, adjust `phy-mode` from board evidence and record it.
