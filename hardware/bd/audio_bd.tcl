# Block design for the AX7Z020 audio-pl architecture B hardware:
#   PS7 (DDR3, UART1 MIO48/49, GEM0 MIO16-27 + MDIO MIO52/53, SD0 MIO40-45,
#        FCLK0 = 100 MHz, M_AXI_GP0, S_AXI_HP0) ->
#   M_AXI_GP0 -> AXI Interconnect (1 SI / 3 MI) ->
#       audio_ctrl_top (AXI4-Lite @ 0x4000_0000, 64 KB, 4-bit led_n port)
#       audio_dsp_top  (AXI4-Lite @ 0x4001_0000, 64 KB, HLS DSP core + wrapper)
#       axi_dma        (AXI4-Lite @ 0x4002_0000, 64 KB, simple/direct mode)
#   AXI DMA MM2S/S2MM masters -> SmartConnect (2 SI / 1 MI) -> PS7 S_AXI_HP0
#   AXI DMA M_AXIS_MM2S -> audio_dsp/s_axis, audio_dsp/m_axis -> S_AXIS_S2MM
#   No new PL external pins; XDC is unchanged (led_n[3:0] only).
#
# GEM0 PHY address 3 is a board strap / Linux device-tree property
# (audio-board.dtsi: ethernet-phy@3); the Zynq-7000 PS7 has no PHY-address
# configuration parameter, only the RGMII/MDIO MIO mapping configured here.

proc create_root_design {} {
    create_bd_design "audio_bd"

    # ---------------------------------------------------------------
    # PS7: values mirror the AX7Z020 (non-B) board preset
    # (hardware/bd/boards/ax7z020_non_b/1.0/preset.xml).
    # ---------------------------------------------------------------
    set ps7 [create_bd_cell -type ip -vlnv xilinx.com:ip:processing_system7 ps7]
    set_property -dict [list \
        CONFIG.PCW_ACT_APU_PERIPHERAL_FREQMHZ {666.666687} \
        CONFIG.PCW_ACT_CAN_PERIPHERAL_FREQMHZ {10.000000} \
        CONFIG.PCW_ACT_DCI_PERIPHERAL_FREQMHZ {10.158730} \
        CONFIG.PCW_ACT_ENET0_PERIPHERAL_FREQMHZ {125.000000} \
        CONFIG.PCW_ACT_ENET1_PERIPHERAL_FREQMHZ {10.000000} \
        CONFIG.PCW_ACT_FPGA0_PERIPHERAL_FREQMHZ {100.000000} \
        CONFIG.PCW_ACT_FPGA1_PERIPHERAL_FREQMHZ {10.000000} \
        CONFIG.PCW_ACT_FPGA2_PERIPHERAL_FREQMHZ {10.000000} \
        CONFIG.PCW_ACT_FPGA3_PERIPHERAL_FREQMHZ {10.000000} \
        CONFIG.PCW_ACT_PCAP_PERIPHERAL_FREQMHZ {200.000000} \
        CONFIG.PCW_ACT_QSPI_PERIPHERAL_FREQMHZ {10.000000} \
        CONFIG.PCW_ACT_SDIO_PERIPHERAL_FREQMHZ {100.000000} \
        CONFIG.PCW_ACT_SMC_PERIPHERAL_FREQMHZ {10.000000} \
        CONFIG.PCW_ACT_SPI_PERIPHERAL_FREQMHZ {10.000000} \
        CONFIG.PCW_ACT_TPIU_PERIPHERAL_FREQMHZ {200.000000} \
        CONFIG.PCW_ACT_TTC0_CLK0_PERIPHERAL_FREQMHZ {111.111115} \
        CONFIG.PCW_ACT_TTC0_CLK1_PERIPHERAL_FREQMHZ {111.111115} \
        CONFIG.PCW_ACT_TTC0_CLK2_PERIPHERAL_FREQMHZ {111.111115} \
        CONFIG.PCW_ACT_TTC1_CLK0_PERIPHERAL_FREQMHZ {111.111115} \
        CONFIG.PCW_ACT_TTC1_CLK1_PERIPHERAL_FREQMHZ {111.111115} \
        CONFIG.PCW_ACT_TTC1_CLK2_PERIPHERAL_FREQMHZ {111.111115} \
        CONFIG.PCW_ACT_UART_PERIPHERAL_FREQMHZ {100.000000} \
        CONFIG.PCW_ACT_WDT_PERIPHERAL_FREQMHZ {111.111115} \
        CONFIG.PCW_CLK0_FREQ {100000000} \
        CONFIG.PCW_CLK1_FREQ {10000000} \
        CONFIG.PCW_CLK2_FREQ {10000000} \
        CONFIG.PCW_CLK3_FREQ {10000000} \
        CONFIG.PCW_CRYSTAL_PERIPHERAL_FREQMHZ {33.333333} \
        CONFIG.PCW_DDR_RAM_BASEADDR {0x00100000} \
        CONFIG.PCW_DDR_RAM_HIGHADDR {0x3FFFFFFF} \
        CONFIG.PCW_ENET0_ENET0_IO {MIO 16 .. 27} \
        CONFIG.PCW_ENET0_GRP_MDIO_ENABLE {1} \
        CONFIG.PCW_ENET0_GRP_MDIO_IO {MIO 52 .. 53} \
        CONFIG.PCW_ENET0_PERIPHERAL_ENABLE {1} \
        CONFIG.PCW_ENET0_PERIPHERAL_FREQMHZ {1000 Mbps} \
        CONFIG.PCW_EN_CLK0_PORT {1} \
        CONFIG.PCW_EN_DDR {1} \
        CONFIG.PCW_EN_ENET0 {1} \
        CONFIG.PCW_EN_RST0_PORT {1} \
        CONFIG.PCW_EN_SDIO0 {1} \
        CONFIG.PCW_EN_UART1 {1} \
        CONFIG.PCW_FCLK0_PERIPHERAL_CLKSRC {IO PLL} \
        CONFIG.PCW_FCLK_CLK0_BUF {FALSE} \
        CONFIG.PCW_FPGA0_PERIPHERAL_FREQMHZ {100} \
        CONFIG.PCW_FPGA_FCLK0_ENABLE {1} \
        CONFIG.PCW_MIO_16_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_16_PULLUP {enabled} \
        CONFIG.PCW_MIO_16_SLEW {fast} \
        CONFIG.PCW_MIO_17_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_17_PULLUP {enabled} \
        CONFIG.PCW_MIO_17_SLEW {fast} \
        CONFIG.PCW_MIO_18_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_18_PULLUP {enabled} \
        CONFIG.PCW_MIO_18_SLEW {fast} \
        CONFIG.PCW_MIO_19_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_19_PULLUP {enabled} \
        CONFIG.PCW_MIO_19_SLEW {fast} \
        CONFIG.PCW_MIO_20_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_20_PULLUP {enabled} \
        CONFIG.PCW_MIO_20_SLEW {fast} \
        CONFIG.PCW_MIO_21_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_21_PULLUP {enabled} \
        CONFIG.PCW_MIO_21_SLEW {fast} \
        CONFIG.PCW_MIO_22_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_22_PULLUP {enabled} \
        CONFIG.PCW_MIO_22_SLEW {fast} \
        CONFIG.PCW_MIO_23_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_23_PULLUP {enabled} \
        CONFIG.PCW_MIO_23_SLEW {fast} \
        CONFIG.PCW_MIO_24_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_24_PULLUP {enabled} \
        CONFIG.PCW_MIO_24_SLEW {fast} \
        CONFIG.PCW_MIO_25_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_25_PULLUP {enabled} \
        CONFIG.PCW_MIO_25_SLEW {fast} \
        CONFIG.PCW_MIO_26_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_26_PULLUP {enabled} \
        CONFIG.PCW_MIO_26_SLEW {fast} \
        CONFIG.PCW_MIO_27_IOTYPE {HSTL 1.8V} \
        CONFIG.PCW_MIO_27_PULLUP {enabled} \
        CONFIG.PCW_MIO_27_SLEW {fast} \
        CONFIG.PCW_MIO_40_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_40_PULLUP {enabled} \
        CONFIG.PCW_MIO_40_SLEW {slow} \
        CONFIG.PCW_MIO_41_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_41_PULLUP {enabled} \
        CONFIG.PCW_MIO_41_SLEW {slow} \
        CONFIG.PCW_MIO_42_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_42_PULLUP {enabled} \
        CONFIG.PCW_MIO_42_SLEW {slow} \
        CONFIG.PCW_MIO_43_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_43_PULLUP {enabled} \
        CONFIG.PCW_MIO_43_SLEW {slow} \
        CONFIG.PCW_MIO_44_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_44_PULLUP {enabled} \
        CONFIG.PCW_MIO_44_SLEW {slow} \
        CONFIG.PCW_MIO_45_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_45_PULLUP {enabled} \
        CONFIG.PCW_MIO_45_SLEW {slow} \
        CONFIG.PCW_MIO_47_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_47_PULLUP {enabled} \
        CONFIG.PCW_MIO_47_SLEW {slow} \
        CONFIG.PCW_MIO_48_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_48_PULLUP {enabled} \
        CONFIG.PCW_MIO_48_SLEW {slow} \
        CONFIG.PCW_MIO_49_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_49_PULLUP {enabled} \
        CONFIG.PCW_MIO_49_SLEW {slow} \
        CONFIG.PCW_MIO_52_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_52_PULLUP {enabled} \
        CONFIG.PCW_MIO_52_SLEW {slow} \
        CONFIG.PCW_MIO_53_IOTYPE {LVCMOS 1.8V} \
        CONFIG.PCW_MIO_53_PULLUP {enabled} \
        CONFIG.PCW_MIO_53_SLEW {slow} \
        CONFIG.PCW_MIO_TREE_PERIPHERALS {unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#Enet\
0#Enet 0#Enet 0#Enet 0#Enet 0#Enet 0#Enet 0#Enet 0#Enet 0#Enet 0#Enet 0#Enet 0#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#SD\
0#SD 0#SD 0#SD 0#SD 0#SD 0#unassigned#SD 0#UART 1#UART 1#unassigned#unassigned#Enet 0#Enet 0}\
        CONFIG.PCW_MIO_TREE_SIGNALS {unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#tx_clk#txd[0]#txd[1]#txd[2]#txd[3]#tx_ctl#rx_clk#rxd[0]#rxd[1]#rxd[2]#rxd[3]#rx_ctl#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#unassigned#clk#cmd#data[0]#data[1]#data[2]#data[3]#unassigned#cd#tx#rx#unassigned#unassigned#mdc#mdio}\
        CONFIG.PCW_PRESET_BANK0_VOLTAGE {LVCMOS 3.3V} \
        CONFIG.PCW_PRESET_BANK1_VOLTAGE {LVCMOS 1.8V} \
        CONFIG.PCW_SD0_GRP_CD_ENABLE {1} \
        CONFIG.PCW_SD0_GRP_CD_IO {MIO 47} \
        CONFIG.PCW_SD0_GRP_POW_ENABLE {0} \
        CONFIG.PCW_SD0_GRP_WP_ENABLE {0} \
        CONFIG.PCW_SD0_PERIPHERAL_ENABLE {1} \
        CONFIG.PCW_SD0_SD0_IO {MIO 40 .. 45} \
        CONFIG.PCW_SDIO_PERIPHERAL_FREQMHZ {100} \
        CONFIG.PCW_SDIO_PERIPHERAL_VALID {1} \
        CONFIG.PCW_UART1_GRP_FULL_ENABLE {0} \
        CONFIG.PCW_UART1_PERIPHERAL_ENABLE {1} \
        CONFIG.PCW_UART1_UART1_IO {MIO 48 .. 49} \
        CONFIG.PCW_UART_PERIPHERAL_FREQMHZ {100} \
        CONFIG.PCW_UART_PERIPHERAL_VALID {1} \
        CONFIG.PCW_UIPARAM_ACT_DDR_FREQ_MHZ {533.333374} \
        CONFIG.PCW_UIPARAM_DDR_BL {8} \
        CONFIG.PCW_UIPARAM_DDR_BOARD_DELAY0 {0.25} \
        CONFIG.PCW_UIPARAM_DDR_BOARD_DELAY1 {0.25} \
        CONFIG.PCW_UIPARAM_DDR_BOARD_DELAY2 {0.25} \
        CONFIG.PCW_UIPARAM_DDR_BOARD_DELAY3 {0.25} \
        CONFIG.PCW_UIPARAM_DDR_BUS_WIDTH {32 Bit} \
        CONFIG.PCW_UIPARAM_DDR_CLOCK_STOP_EN {0} \
        CONFIG.PCW_UIPARAM_DDR_DQS_TO_CLK_DELAY_0 {0.0} \
        CONFIG.PCW_UIPARAM_DDR_DQS_TO_CLK_DELAY_1 {0.0} \
        CONFIG.PCW_UIPARAM_DDR_DQS_TO_CLK_DELAY_2 {0.0} \
        CONFIG.PCW_UIPARAM_DDR_DQS_TO_CLK_DELAY_3 {0.0} \
        CONFIG.PCW_UIPARAM_DDR_ENABLE {1} \
        CONFIG.PCW_UIPARAM_DDR_FREQ_MHZ {533.333333} \
        CONFIG.PCW_UIPARAM_DDR_MEMORY_TYPE {DDR 3} \
        CONFIG.PCW_UIPARAM_DDR_PARTNO {MT41J256M16 RE-125} \
        CONFIG.PCW_UIPARAM_DDR_TRAIN_DATA_EYE {1} \
        CONFIG.PCW_UIPARAM_DDR_TRAIN_READ_GATE {1} \
        CONFIG.PCW_UIPARAM_DDR_TRAIN_WRITE_LEVEL {1} \
        CONFIG.PCW_UIPARAM_DDR_USE_INTERNAL_VREF {0} \
        CONFIG.PCW_USE_M_AXI_GP0 {1} \
        CONFIG.PCW_USE_S_AXI_HP0 {1} \
    ] $ps7

    # ---------------------------------------------------------------
    # audio_ctrl RTL module reference (AXI4-Lite slave, led_n[3:0])
    # ---------------------------------------------------------------
    set audio_ctrl [create_bd_cell -type module -reference audio_ctrl_top audio_ctrl]

    # ---------------------------------------------------------------
    # audio_dsp_top: thin wrapper around the Vitis HLS DSP core
    # (hardware/rtl/hw_dsp/audio_dsp_top.sv). AXI4-Lite @ 0x4001_0000,
    # AXI4-Stream s_axis (from DMA MM2S) and m_axis (to DMA S2MM).
    # ---------------------------------------------------------------
    set audio_dsp [create_bd_cell -type module -reference audio_dsp_top audio_dsp]

    # ---------------------------------------------------------------
    # Xilinx AXI DMA: simple (direct register) mode, no scatter-gather,
    # 32-bit MM data and 32-bit AXI4-Stream on both MM2S and S2MM.
    # Control/status registers via S_AXI_LITE @ 0x4002_0000.
    # ---------------------------------------------------------------
    set axi_dma [create_bd_cell -type ip -vlnv xilinx.com:ip:axi_dma axi_dma]
    set_property -dict [list \
        CONFIG.c_include_sg {0} \
        CONFIG.c_include_mm2s {1} \
        CONFIG.c_include_s2mm {1} \
        CONFIG.c_m_axi_mm2s_data_width {32} \
        CONFIG.c_m_axis_mm2s_tdata_width {32} \
        CONFIG.c_m_axi_s2mm_data_width {32} \
        CONFIG.c_s_axis_s2mm_tdata_width {32} \
        CONFIG.c_addr_width {32} \
        CONFIG.c_micro_dma {0} \
    ] $axi_dma

    # audio_dsp_top streams have no TKEEP (every 32-bit beat carries all 4
    # bytes). Tie AXI DMA S2MM TKEEP high so no byte lane is ever masked.
    set tkeep_const [create_bd_cell -type ip -vlnv xilinx.com:ip:xlconstant tkeep_const]
    set_property -dict [list CONFIG.CONST_WIDTH {4} CONFIG.CONST_VAL {0xF}] $tkeep_const

    # Control interconnect: PS7 M_AXI_GP0 (1 SI) -> 3 MI
    set axi_ic [create_bd_cell -type ip -vlnv xilinx.com:ip:axi_interconnect axi_ic]
    set_property -dict [list CONFIG.NUM_MI {3} CONFIG.NUM_SI {1}] $axi_ic

    # Data interconnect: DMA M_AXI_MM2S + M_AXI_S2MM (2 SI) -> PS7 S_AXI_HP0
    # (1 MI, 64-bit); SmartConnect converts the 32-bit DMA data path to the
    # 64-bit HP port.
    set data_ic [create_bd_cell -type ip -vlnv xilinx.com:ip:smartconnect data_ic]
    set_property -dict [list CONFIG.NUM_SI {2} CONFIG.NUM_MI {1}] $data_ic

    # Processor system reset for the 100 MHz FCLK0 domain (shared by
    # audio_ctrl, audio_dsp, AXI DMA and both interconnects)
    set rst_ps7 [create_bd_cell -type ip -vlnv xilinx.com:ip:proc_sys_reset rst_ps7]

    # External interfaces/ports: PS DDR + fixed IO, plus the 4 LEDs
    set ddr [create_bd_intf_port -mode Master -vlnv xilinx.com:interface:ddrx_rtl:1.0 DDR]
    set fixed_io [create_bd_intf_port -mode Master -vlnv xilinx.com:display_processing_system7:fixedio_rtl:1.0 FIXED_IO]
    create_bd_port -dir O -from 3 -to 0 led_n

    # Interface connections: PS7 / DDR / control plane
    connect_bd_intf_net [get_bd_intf_ports DDR] [get_bd_intf_pins ps7/DDR]
    connect_bd_intf_net [get_bd_intf_ports FIXED_IO] [get_bd_intf_pins ps7/FIXED_IO]
    connect_bd_intf_net [get_bd_intf_pins ps7/M_AXI_GP0] [get_bd_intf_pins axi_ic/S00_AXI]
    connect_bd_intf_net [get_bd_intf_pins axi_ic/M00_AXI] [get_bd_intf_pins audio_ctrl/s_axi]
    connect_bd_intf_net [get_bd_intf_pins axi_ic/M01_AXI] [get_bd_intf_pins audio_dsp/s_axi]
    connect_bd_intf_net [get_bd_intf_pins axi_ic/M02_AXI] [get_bd_intf_pins axi_dma/S_AXI_LITE]

    # Interface connections: DMA data plane -> HP0
    connect_bd_intf_net [get_bd_intf_pins axi_dma/M_AXI_MM2S] [get_bd_intf_pins data_ic/S00_AXI]
    connect_bd_intf_net [get_bd_intf_pins axi_dma/M_AXI_S2MM] [get_bd_intf_pins data_ic/S01_AXI]
    connect_bd_intf_net [get_bd_intf_pins data_ic/M00_AXI] [get_bd_intf_pins ps7/S_AXI_HP0]

    # Interface connections: AXI4-Stream loop through the DSP
    if {[llength [get_bd_intf_pins -quiet audio_dsp/s_axis]] != 1} {
        error "audio_dsp_top is missing AXI4-Stream slave interface s_axis"
    }
    if {[llength [get_bd_intf_pins -quiet audio_dsp/m_axis]] != 1} {
        error "audio_dsp_top is missing AXI4-Stream master interface m_axis"
    }
    connect_bd_intf_net [get_bd_intf_pins axi_dma/M_AXIS_MM2S] [get_bd_intf_pins audio_dsp/s_axis]
    connect_bd_intf_net [get_bd_intf_pins audio_dsp/m_axis] [get_bd_intf_pins axi_dma/S_AXIS_S2MM]
    connect_bd_net [get_bd_pins tkeep_const/dout] [get_bd_pins axi_dma/s_axis_s2mm_tkeep]

    # Clock: PS FCLK0 = 100 MHz feeds every AXI/AXIS/DMA/control port and reset
    connect_bd_net [get_bd_pins ps7/FCLK_CLK0] \
        [get_bd_pins ps7/M_AXI_GP0_ACLK] \
        [get_bd_pins ps7/S_AXI_HP0_ACLK] \
        [get_bd_pins axi_ic/ACLK] \
        [get_bd_pins axi_ic/S00_ACLK] \
        [get_bd_pins axi_ic/M00_ACLK] \
        [get_bd_pins axi_ic/M01_ACLK] \
        [get_bd_pins axi_ic/M02_ACLK] \
        [get_bd_pins data_ic/aclk] \
        [get_bd_pins axi_dma/s_axi_lite_aclk] \
        [get_bd_pins axi_dma/m_axi_mm2s_aclk] \
        [get_bd_pins axi_dma/m_axi_s2mm_aclk] \
        [get_bd_pins audio_ctrl/s_axi_aclk] \
        [get_bd_pins audio_dsp/s_axi_aclk] \
        [get_bd_pins rst_ps7/slowest_sync_clk]

    # Reset: PS FCLK_RESET0_N -> proc_sys_reset -> active-low peripheral reset
    connect_bd_net [get_bd_pins ps7/FCLK_RESET0_N] [get_bd_pins rst_ps7/ext_reset_in]
    connect_bd_net [get_bd_pins rst_ps7/peripheral_aresetn] \
        [get_bd_pins axi_ic/ARESETN] \
        [get_bd_pins axi_ic/S00_ARESETN] \
        [get_bd_pins axi_ic/M00_ARESETN] \
        [get_bd_pins axi_ic/M01_ARESETN] \
        [get_bd_pins axi_ic/M02_ARESETN] \
        [get_bd_pins data_ic/aresetn] \
        [get_bd_pins axi_dma/axi_resetn] \
        [get_bd_pins audio_ctrl/s_axi_aresetn] \
        [get_bd_pins audio_dsp/s_axi_aresetn]

    # LED output (bound to Bank 35 pins by hardware/constraints/audio_ctrl.xdc)
    connect_bd_net [get_bd_ports led_n] [get_bd_pins audio_ctrl/led_n]

    # ---------------------------------------------------------------
    # Address map (all control slaves 64 KB on PS7 M_AXI_GP0, no overlap):
    #   0x4000_0000 audio_ctrl/s_axi
    #   0x4001_0000 audio_dsp/s_axi
    #   0x4002_0000 axi_dma/S_AXI_LITE
    # DMA M_AXI_MM2S / M_AXI_S2MM address spaces see PS DDR via S_AXI_HP0.
    # ---------------------------------------------------------------
    set ps7_data [get_bd_addr_spaces ps7/Data]
    set led_seg [get_bd_addr_segs -quiet audio_ctrl/s_axi/reg0]
    if {[llength $led_seg] != 1} {
        set led_seg [get_bd_addr_segs -quiet audio_ctrl/s_axi/Reg]
    }
    if {[llength $led_seg] != 1} {
        error "Could not find AXI address segment for audio_ctrl/s_axi"
    }
    assign_bd_address -offset 0x40000000 -range 0x00010000 \
        -target_address_space $ps7_data $led_seg -force

    set dsp_seg [get_bd_addr_segs -quiet audio_dsp/s_axi/reg0]
    if {[llength $dsp_seg] != 1} {
        set dsp_seg [get_bd_addr_segs -quiet audio_dsp/s_axi/Reg]
    }
    if {[llength $dsp_seg] != 1} {
        error "Could not find AXI address segment for audio_dsp/s_axi"
    }
    assign_bd_address -offset 0x40010000 -range 0x00010000 \
        -target_address_space $ps7_data $dsp_seg -force

    set dma_seg [get_bd_addr_segs -quiet axi_dma/S_AXI_LITE/Reg]
    if {[llength $dma_seg] != 1} {
        error "Could not find AXI address segment for axi_dma/S_AXI_LITE"
    }
    assign_bd_address -offset 0x40020000 -range 0x00010000 \
        -target_address_space $ps7_data $dma_seg -force

    # DMA masters reach PS DDR through S_AXI_HP0 (64-bit HP0, 32-bit DMA).
    set hp0_ddr [get_bd_addr_segs -quiet ps7/S_AXI_HP0/HP0_DDR_LOWOCM]
    if {[llength $hp0_ddr] != 1} {
        error "Could not find PS7 S_AXI_HP0 DDR segment"
    }
    assign_bd_address -target_address_space [get_bd_addr_spaces axi_dma/Data_MM2S] $hp0_ddr -force
    assign_bd_address -target_address_space [get_bd_addr_spaces axi_dma/Data_S2MM] $hp0_ddr -force

    validate_bd_design
    regenerate_bd_layout
    save_bd_design
}

create_root_design
