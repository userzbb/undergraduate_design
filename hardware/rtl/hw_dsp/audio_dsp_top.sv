`timescale 1ns / 1ps
// audio_dsp_top - thin contract wrapper around the Vitis HLS DSP core.
//
// Contract: specs/001-audio-studio/contracts/hw-dsp.md (v1.0, final)
//   - AXI4-Lite slave s_axi @ 0x4001_0000 (64 KB decode), 32-bit data
//   - AXI4-Stream slave s_axis / master m_axis, 32-bit packed stereo frames
//     ({R[15:0], L[15:0]}), tlast every 128-frame output hop
//   - Single clock s_axi_aclk (FCLK0 100 MHz), active-low reset s_axi_aresetn
//
// All DSP arithmetic, STFT/OLA, vocal, denoise/learning, biquad and spectrum
// FFTs live in the Vitis HLS C++ core (module audio_dsp_core, one call per
// STFT hop, ap_ctrl_hs). This wrapper only implements:
//   * the exact AXI4-Lite register map (ID/VERSION/CTRL/STATUS/STRENGTH/
//     BLOCK_FRAMES/PROGRESS/SPECTRUM_SEQ/BIQUAD_COEF/CAPABILITIES),
//   * the coherent double-buffered 512x16 SPECTRUM read window (0x3000..0x37FF)
//     fed by the core's 512-beat m_spec snapshot stream,
//   * AXI4-Stream gating for CTRL.enable, tlast generation on 128-frame
//     output hops, and core invocation scheduling (hop / control / reset),
//   * CTRL[5] learning start/abort edges and hardware auto-clear.
//
// Reset identity coefficients: b0 = 1.0 = 1<<23 = 28'h0800000 (sign-extended
// 32'h00800000), matching tools/hwdspmodel IdentityStages and the software
// driver. (The contract table prints 0x00080000 for b0, which is a typo for
// Q5.23 1.0; see docs/hw-dsp-hls-ip.md.)
module audio_dsp_top (
    (* X_INTERFACE_INFO = "xilinx.com:signal:clock:1.0 s_axi_aclk CLK" *)
    (* X_INTERFACE_PARAMETER = "XIL_INTERFACENAME s_axi_aclk, ASSOCIATED_BUSIF s_axi:s_axis:m_axis, ASSOCIATED_RESET s_axi_aresetn, FREQ_HZ 100000000, FREQ_TOLERANCE_HZ 0, PHASE 0.000, INSERT_VIP 0" *)
    input  logic        s_axi_aclk,
    (* X_INTERFACE_INFO = "xilinx.com:signal:reset:1.0 s_axi_aresetn RST" *)
    (* X_INTERFACE_PARAMETER = "XIL_INTERFACENAME s_axi_aresetn, POLARITY ACTIVE_LOW, INSERT_VIP 0" *)
    input  logic        s_axi_aresetn,

    // AXI4-Lite slave: write address
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi AWADDR" *)
    (* X_INTERFACE_PARAMETER = "XIL_INTERFACENAME s_axi, PROTOCOL AXI4LITE, DATA_WIDTH 32, ADDR_WIDTH 16, FREQ_HZ 100000000, ID_WIDTH 0, AWUSER_WIDTH 0, ARUSER_WIDTH 0, WUSER_WIDTH 0, RUSER_WIDTH 0, BUSER_WIDTH 0, HAS_BURST 0, HAS_LOCK 0, HAS_PROT 1, HAS_CACHE 0, HAS_QOS 0, HAS_REGION 0, HAS_WSTRB 1, HAS_BRESP 1, HAS_RRESP 1, SUPPORTS_NARROW_BURST 0, NUM_READ_OUTSTANDING 1, NUM_WRITE_OUTSTANDING 1, MAX_BURST_LENGTH 1" *)
    input  logic [15:0] s_axi_awaddr,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi AWPROT" *)
    input  logic [2:0]  s_axi_awprot,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi AWVALID" *)
    input  logic        s_axi_awvalid,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi AWREADY" *)
    output logic        s_axi_awready,
    // AXI4-Lite slave: write data
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi WDATA" *)
    input  logic [31:0] s_axi_wdata,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi WSTRB" *)
    input  logic [3:0]  s_axi_wstrb,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi WVALID" *)
    input  logic        s_axi_wvalid,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi WREADY" *)
    output logic        s_axi_wready,
    // AXI4-Lite slave: write response
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi BRESP" *)
    output logic [1:0]  s_axi_bresp,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi BVALID" *)
    output logic        s_axi_bvalid,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi BREADY" *)
    input  logic        s_axi_bready,
    // AXI4-Lite slave: read address
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi ARADDR" *)
    input  logic [15:0] s_axi_araddr,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi ARPROT" *)
    input  logic [2:0]  s_axi_arprot,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi ARVALID" *)
    input  logic        s_axi_arvalid,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi ARREADY" *)
    output logic        s_axi_arready,
    // AXI4-Lite slave: read data
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi RDATA" *)
    output logic [31:0] s_axi_rdata,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi RRESP" *)
    output logic [1:0]  s_axi_rresp,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi RVALID" *)
    output logic        s_axi_rvalid,
    (* X_INTERFACE_INFO = "xilinx.com:interface:aximm:1.0 s_axi RREADY" *)
    input  logic        s_axi_rready,

    // AXI4-Stream slave: packed stereo frames from AXI DMA MM2S
    (* X_INTERFACE_INFO = "xilinx.com:interface:axis:1.0 s_axis TDATA" *)
    (* X_INTERFACE_PARAMETER = "XIL_INTERFACENAME s_axis, TDATA_NUM_BYTES 4, TDEST_WIDTH 0, TID_WIDTH 0, TUSER_WIDTH 0, HAS_TREADY 1, HAS_TLAST 1, HAS_TKEEP 0, HAS_TSTRB 0, FREQ_HZ 100000000, PHASE 0.000" *)
    input  logic [31:0] s_axis_tdata,
    (* X_INTERFACE_INFO = "xilinx.com:interface:axis:1.0 s_axis TVALID" *)
    input  logic        s_axis_tvalid,
    (* X_INTERFACE_INFO = "xilinx.com:interface:axis:1.0 s_axis TREADY" *)
    output logic        s_axis_tready,
    (* X_INTERFACE_INFO = "xilinx.com:interface:axis:1.0 s_axis TLAST" *)
    input  logic        s_axis_tlast,

    // AXI4-Stream master: processed packed stereo frames to AXI DMA S2MM
    (* X_INTERFACE_INFO = "xilinx.com:interface:axis:1.0 m_axis TDATA" *)
    (* X_INTERFACE_PARAMETER = "XIL_INTERFACENAME m_axis, TDATA_NUM_BYTES 4, TDEST_WIDTH 0, TID_WIDTH 0, TUSER_WIDTH 0, HAS_TREADY 1, HAS_TLAST 1, HAS_TKEEP 0, HAS_TSTRB 0, FREQ_HZ 100000000, PHASE 0.000" *)
    output logic [31:0] m_axis_tdata,
    (* X_INTERFACE_INFO = "xilinx.com:interface:axis:1.0 m_axis TVALID" *)
    output logic        m_axis_tvalid,
    (* X_INTERFACE_INFO = "xilinx.com:interface:axis:1.0 m_axis TREADY" *)
    input  logic        m_axis_tready,
    (* X_INTERFACE_INFO = "xilinx.com:interface:axis:1.0 m_axis TLAST" *)
    output logic        m_axis_tlast
);

    // ------------------------------------------------------------------
    // Constants
    // ------------------------------------------------------------------
    localparam logic [31:0] DSP_ID      = 32'h48574453; // "HWDS"
    localparam logic [31:0] DSP_VERSION = 32'h00010000; // v1.0
    localparam int unsigned N_COEF      = 30;           // 6 stages x 5 coefs
    localparam logic [27:0] COEF_ONE    = 28'h0800000;  // Q5.23 1.0 = 1<<23

    // Word indices (addr[15:2])
    localparam logic [13:0] W_ID          = 14'h0000; // 0x0000
    localparam logic [13:0] W_VERSION     = 14'h0001; // 0x0004
    localparam logic [13:0] W_CTRL        = 14'h0002; // 0x0008
    localparam logic [13:0] W_STATUS      = 14'h0003; // 0x000C
    localparam logic [13:0] W_STRENGTH    = 14'h0004; // 0x0010
    localparam logic [13:0] W_BLOCK       = 14'h0005; // 0x0014
    localparam logic [13:0] W_PROGRESS    = 14'h0006; // 0x0018
    localparam logic [13:0] W_SPECTRUMSEQ = 14'h0007; // 0x001C
    localparam logic [13:0] W_COEF0       = 14'h0008; // 0x0020
    localparam logic [13:0] W_COEF_LAST   = 14'h0025; // 0x0094 (W_COEF0+29)
    localparam logic [13:0] W_CAPS        = 14'h0026; // 0x0098
    localparam logic [13:0] W_RESERVED    = 14'h0027; // 0x009C
    localparam logic [13:0] W_SPEC_FIRST  = 14'h0C00; // 0x3000
    localparam logic [13:0] W_SPEC_LAST   = 14'h0DFF; // 0x37FC (512 words)

    function automatic logic [31:0] merge_wstrb(
        input logic [31:0] old_v,
        input logic [31:0] new_v,
        input logic [3:0]  strb
    );
        logic [31:0] r;
        r = old_v;
        for (int b = 0; b < 4; b++) begin
            if (strb[b]) r[b*8 +: 8] = new_v[b*8 +: 8];
        end
        return r;
    endfunction

    function automatic logic in_spectrum(input logic [15:0] addr);
        logic [13:0] w;
        w = addr[15:2];
        return (w >= W_SPEC_FIRST) && (w <= W_SPEC_LAST);
    endfunction

    // ------------------------------------------------------------------
    // Register state (config preserved across soft reset)
    // ------------------------------------------------------------------
    logic [4:0]         ctrl_bits;        // CTRL[4:0]
    wire                ctrl_enable = ctrl_bits[0];
    logic               ctrl_learn_reg;   // CTRL[5] request level (to core)
    logic [15:0]        denoise_strength; // 0..32768
    logic [7:0]         block_frames;     // 1..240
    logic signed [27:0] coef_q [0:N_COEF-1];

    // Soft-reset / control-call requests and learning tracking
    logic               soft_reset_req;   // request a core reset call
    logic               ctrl_req;         // request a control-only call
    logic               learn_arm;        // learning requested, awaiting start
    logic               learn_seen;       // core reported noise_learning=1

    // Spectrum double buffer (512 x 16-bit x 2 banks)
    // A 512-word scan (word 0 .. word 511 read) latches the read bank for the
    // whole scan; a snapshot completing mid-scan is held pending and published
    // (bank swap + SPECTRUM_SEQ increment, same clock edge) after the scan
    // ends (word 511 read or idle timeout). Thus a scan never tears.
    (* ram_style = "block" *) logic [15:0] spec_bank0 [0:511];
    (* ram_style = "block" *) logic [15:0] spec_bank1 [0:511];
    logic               spec_rd_bank;
    logic [1:0]         spec_bank_valid;
    logic [8:0]         spec_waddr;
    logic [31:0]        spectrum_seq;
    logic               spec_rd_bank_q;
    logic               spec_rd_valid_q;
    logic [15:0]        spec_ram_q;
    logic [8:0]         ar_spec_addr_q;
    logic               scan_active;
    logic               scan_bank;
    logic               scan_valid;
    logic               swap_pending;
    logic [15:0]        scan_idle_cnt;

    // Input hop buffer (128 x 32-bit). A hop call is only launched once a
    // whole 128-frame hop is buffered, so an active core call never blocks
    // waiting for upstream input and config/control writes are never stuck
    // behind a partially filled hop.
    (* ram_style = "distributed" *) logic [31:0] in_mem [0:127];
    logic [6:0]         in_wptr;
    logic [6:0]         in_rptr;
    logic [7:0]         in_count;
    wire                fifo_full  = (in_count == 8'd128);
    wire                fifo_empty = (in_count == 8'd0);
    // Boundary beats delivered to the core for the current hop call (0..128).
    // Caps the hop call to exactly 128 beats so no prefetched/zero beats can
    // be left in the HLS core's s_axis regslice across calls or soft resets.
    logic [7:0]         hop_beat_cnt;

    // Output hop tlast counter
    logic [6:0]         out_beat_cnt;

    // AXI4-Lite read FSM
    typedef enum logic [1:0] {
        RD_IDLE  = 2'd0,
        RD_SPEC1 = 2'd1,
        RD_SPEC2 = 2'd2
    } rd_state_t;
    rd_state_t          rd_state;

    // Core invocation FSM
    typedef enum logic [1:0] {
        CS_IDLE   = 2'd0,
        CS_LAUNCH = 2'd1,
        CS_RUN    = 2'd2
    } core_state_t;
    core_state_t        core_state;
    logic               launch_hop;   // launched call is a hop (hop_valid=1)
    logic               launch_soft;  // launched call is a soft reset
    logic               launch_valid; // cfg_hop_valid for the launched call

    // Core interface signals
    logic               core_ap_done;
    logic               core_ap_idle;
    logic               core_ap_ready;
    logic               core_s_axis_tready;
    logic [31:0]        core_m_axis_tdata;
    logic               core_m_axis_tvalid;
    logic               core_m_axis_tlast;
    logic [15:0]        core_spec_tdata;
    logic               core_spec_tvalid;
    logic               core_spec_tready;
    logic               stat_noise_ready;
    logic               stat_noise_learning;
    logic [8:0]         stat_learn_progress;
    logic [31:0]        stat_spectrum_seq;
    logic               stat_error_sticky;
    logic [159:0]       coef_s [0:5];

    // Pack 30 signed 28-bit coefficients into six 5x32-bit stage buses
    // (bits [31:0]=b0, [63:32]=b1, [95:64]=b2, [127:96]=a1, [159:128]=a2).
    for (genvar gs = 0; gs < 6; gs++) begin : g_stage
        for (genvar gc = 0; gc < 5; gc++) begin : g_coef
            assign coef_s[gs][gc*32 +: 32] = {{4{coef_q[gs*5 + gc][27]}},
                                              coef_q[gs*5 + gc]};
        end
    end

    // ------------------------------------------------------------------
    // AXI4-Lite write channel (AW/W independent, commit when both present)
    // ------------------------------------------------------------------
    logic [15:0] awaddr_q;
    logic        aw_hold_q;
    logic [31:0] wdata_q;
    logic [3:0]  wstrb_q;
    logic        w_hold_q;
    logic        bvalid_q;

    assign s_axi_awready = s_axi_aresetn && !aw_hold_q && !bvalid_q;
    assign s_axi_wready  = s_axi_aresetn && !w_hold_q  && !bvalid_q;
    assign s_axi_bresp   = 2'b00;
    assign s_axi_bvalid  = bvalid_q;

    wire aw_fire   = s_axi_awvalid && s_axi_awready;
    wire w_fire    = s_axi_wvalid  && s_axi_wready;
    wire wr_commit = (aw_hold_q || aw_fire) && (w_hold_q || w_fire) && !bvalid_q;
    wire [15:0] wr_addr = aw_hold_q ? awaddr_q : s_axi_awaddr;
    wire [31:0] wr_data = w_hold_q  ? wdata_q  : s_axi_wdata;
    wire [3:0]  wr_strb = w_hold_q  ? wstrb_q  : s_axi_wstrb;
    wire [13:0] wr_word = wr_addr[15:2];

    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn) begin
            awaddr_q <= 16'h0000;
            aw_hold_q <= 1'b0;
            wdata_q <= 32'h0000_0000;
            wstrb_q <= 4'h0;
            w_hold_q <= 1'b0;
            bvalid_q <= 1'b0;
        end else begin
            if (bvalid_q && s_axi_bready)
                bvalid_q <= 1'b0;
            if (wr_commit) begin
                aw_hold_q <= 1'b0;
                w_hold_q <= 1'b0;
                bvalid_q <= 1'b1;
            end else begin
                if (aw_fire) begin
                    awaddr_q <= s_axi_awaddr;
                    aw_hold_q <= 1'b1;
                end
                if (w_fire) begin
                    wdata_q <= s_axi_wdata;
                    wstrb_q <= s_axi_wstrb;
                    w_hold_q <= 1'b1;
                end
            end
        end
    end

    // ------------------------------------------------------------------
    // Register decode / completion pulses
    // ------------------------------------------------------------------
    wire ctrl_wr = wr_commit && (wr_word == W_CTRL);
    // WSTRB merge base: CTRL[7] reads 0, CTRL[6] ignored (CAPABILITIES=0).
    wire [31:0] ctrl_cur    = {26'b0, ctrl_learn_reg, ctrl_bits};
    wire [31:0] ctrl_merged = merge_wstrb(ctrl_cur, wr_data, wr_strb);
    wire        soft_reset_evt = ctrl_wr && ctrl_merged[7];

    wire strength_wr = wr_commit && (wr_word == W_STRENGTH);
    wire [31:0] strength_cur = {16'b0, denoise_strength};
    wire [31:0] strength_merged = merge_wstrb(strength_cur, wr_data, wr_strb);

    wire block_wr = wr_commit && (wr_word == W_BLOCK);
    wire [31:0] block_cur = {24'b0, block_frames};
    wire [31:0] block_merged = merge_wstrb(block_cur, wr_data, wr_strb);

    wire coef_wr = wr_commit && (wr_word >= W_COEF0) && (wr_word <= W_COEF_LAST);
    wire [5:0] coef_idx = coef_wr ? (wr_word[5:0] - W_COEF0[5:0]) : 6'd0;
    wire [31:0] coef_old_ext = {{4{coef_q[coef_idx][27]}}, coef_q[coef_idx]};
    wire [31:0] coef_new_ext = merge_wstrb(coef_old_ext, wr_data, wr_strb);

    wire core_call_done = (core_state == CS_RUN) && core_ap_done;
    wire soft_reset_done = core_call_done && launch_soft;
    wire ctrl_done       = core_call_done && !launch_hop && !launch_soft;

    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn) begin
            ctrl_bits <= 5'h00;
            ctrl_learn_reg <= 1'b0;
            denoise_strength <= 16'd0;
            block_frames <= 8'd240;
            soft_reset_req <= 1'b0;
            ctrl_req <= 1'b0;
            learn_arm <= 1'b0;
            learn_seen <= 1'b0;
            for (int i = 0; i < N_COEF; i++) begin
                coef_q[i] <= ((i % 5) == 0) ? COEF_ONE : 28'h0;
            end
        end else begin
            // Completion of a control-only / reset core call.
            if (soft_reset_done) soft_reset_req <= 1'b0;
            if (ctrl_done)       ctrl_req <= 1'b0;

            // CTRL write / soft reset request.
            if (soft_reset_evt) begin
                // CTRL[7] W1P: streaming state cleared by the next core call;
                // CTRL[0..4] preserved/applied, CTRL[5] cleared then applied.
                // (SoftReset precedes the other bits of the same write.)
                ctrl_bits <= ctrl_merged[4:0];
                ctrl_learn_reg <= ctrl_merged[5];
                learn_arm <= ctrl_merged[5];
                learn_seen <= 1'b0;
                soft_reset_req <= 1'b1;
                ctrl_req <= 1'b0;
            end else if (ctrl_wr) begin
                ctrl_bits <= ctrl_merged[4:0];
                ctrl_req <= 1'b1;
                // CTRL[5]: level-driven to the core (core detects the
                // 0->1 start / 1->0 abort edges itself). A 1->1 rewrite
                // leaves ctrl_learn_reg/learn state untouched.
                if (ctrl_merged[5] && !ctrl_learn_reg) begin
                    ctrl_learn_reg <= 1'b1;
                    learn_arm <= 1'b1;
                    learn_seen <= 1'b0;
                end else if (!ctrl_merged[5] && ctrl_learn_reg) begin
                    ctrl_learn_reg <= 1'b0;
                    learn_arm <= 1'b0;
                    learn_seen <= 1'b0;
                end
            end

            // Noise learning completion: observe core status and auto-clear
            // CTRL[5] before the next core invocation (core sets g_prevLearn=0
            // and drops stat_noise_learning with progress==375).
            // Gated off on a CTRL write cycle so a same-cycle 0->1 write wins.
            if (ctrl_learn_reg && learn_arm && !soft_reset_evt && !ctrl_wr) begin
                if (stat_noise_learning) begin
                    learn_seen <= 1'b1;
                end else if (learn_seen && (stat_learn_progress == 9'd375)) begin
                    ctrl_learn_reg <= 1'b0;
                    learn_arm <= 1'b0;
                    learn_seen <= 1'b0;
                end
            end

            if (strength_wr) begin
                if ((strength_merged[31:16] != 16'h0) ||
                    (strength_merged[15:0] > 16'd32768))
                    denoise_strength <= 16'd32768;
                else
                    denoise_strength <= strength_merged[15:0];
            end

            if (block_wr) begin
                if (block_merged == 32'd0)
                    block_frames <= 8'd1;
                else if (block_merged > 32'd240)
                    block_frames <= 8'd240;
                else
                    block_frames <= block_merged[7:0];
            end

            if (coef_wr)
                coef_q[coef_idx] <= coef_new_ext[27:0];
        end
    end

    // ------------------------------------------------------------------
    // Core invocation scheduler (one ap_ctrl_hs call per hop / control)
    // ------------------------------------------------------------------
    // Priority when idle: soft-reset call > control-only call > hop call.
    // A launch is deferred for one cycle on any register write so config
    // registers are stable in the cycle ap_start is sampled by the core.
    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn) begin
            core_state <= CS_IDLE;
            launch_hop <= 1'b0;
            launch_soft <= 1'b0;
            launch_valid <= 1'b0;
        end else begin
            case (core_state)
                CS_IDLE: begin
                    if (!wr_commit) begin
                        if (soft_reset_req) begin
                            core_state <= CS_LAUNCH;
                            launch_hop <= 1'b0;
                            launch_soft <= 1'b1;
                            launch_valid <= 1'b0;
                        end else if (ctrl_req) begin
                            core_state <= CS_LAUNCH;
                            launch_hop <= 1'b0;
                            launch_soft <= 1'b0;
                            launch_valid <= 1'b0;
                        end else if (ctrl_enable && fifo_full) begin
                            // Never launch a hop call while CTRL[0]=0: the core
                            // would be invoked with cfg_ctrl[0]=0 and return
                            // without consuming the 128 input frames, leaving
                            // prefetched beats stuck in its s_axis regslice.
                            core_state <= CS_LAUNCH;
                            launch_hop <= 1'b1;
                            launch_soft <= 1'b0;
                            launch_valid <= 1'b1;
                        end
                    end
                end
                CS_LAUNCH: begin
                    core_state <= CS_RUN;
                end
                CS_RUN: begin
                    if (core_ap_done)
                        core_state <= CS_IDLE;
                end
                default: core_state <= CS_IDLE;
            endcase
        end
    end

    wire core_ap_start = (core_state == CS_LAUNCH);

    // ------------------------------------------------------------------
    // AXI4-Stream data path + input hop buffer + soft-reset drain
    // ------------------------------------------------------------------
    // While a soft reset is pending, an in-flight hop call (if any) is
    // drained: feed zero input frames, accept and discard output/spec beats.
    // The input FIFO is cleared and s_axis_tready is held low.
    wire discard = soft_reset_req;

    assign s_axis_tready = s_axi_aresetn && ctrl_enable && !discard && !fifo_full;
    wire in_push = s_axis_tvalid && s_axis_tready;

    // The exported HLS core's s_axis regslice raises s_axis_TREADY even while
    // the kernel is idle (skid buffer not full). Drive s_axis_TVALID only
    // during a hop call in CS_RUN; otherwise beats would be swallowed into the
    // core's skid buffer without a matching FIFO pop (duplicate/misaligned
    // first frame). During discard (soft reset interrupting a hop call) feed
    // zeros only up to 128 beats so the in-flight call can finish.
    wire        hop_in_fill        = (hop_beat_cnt < 8'd128);
    wire        core_s_axis_tvalid = (core_state == CS_RUN) && launch_hop &&
                                     hop_in_fill && (discard || !fifo_empty);
    wire [31:0] core_s_axis_tdata  = discard ? 32'h0000_0000 : in_mem[in_rptr];
    wire        core_s_axis_tlast  = 1'b0; // ignored by the core
    wire        hop_beat           = core_s_axis_tvalid && core_s_axis_tready;
    wire        in_pop             = !discard && hop_beat;

    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn)
            hop_beat_cnt <= 8'd0;
        else if (core_state == CS_LAUNCH)
            hop_beat_cnt <= 8'd0;
        else if (hop_beat && (hop_beat_cnt != 8'd128))
            hop_beat_cnt <= hop_beat_cnt + 8'd1;
    end

    always_ff @(posedge s_axi_aclk) begin
        if (in_push)
            in_mem[in_wptr] <= s_axis_tdata;
    end

    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn) begin
            in_wptr <= 7'd0;
            in_rptr <= 7'd0;
            in_count <= 8'd0;
        end else if (discard) begin
            in_wptr <= 7'd0;
            in_rptr <= 7'd0;
            in_count <= 8'd0;
        end else begin
            if (in_push) in_wptr <= in_wptr + 7'd1;
            if (in_pop)  in_rptr <= in_rptr + 7'd1;
            case ({in_push, in_pop})
                2'b10:   in_count <= in_count + 8'd1;
                2'b01:   in_count <= in_count - 8'd1;
                default: ;
            endcase
        end
    end

    assign m_axis_tdata  = core_m_axis_tdata;
    assign m_axis_tvalid = s_axi_aresetn && ctrl_enable && !discard &&
                           core_m_axis_tvalid;
    assign m_axis_tlast  = (out_beat_cnt == 7'd127);
    assign core_m_axis_tready = discard ? 1'b1 : (m_axis_tready && ctrl_enable);

    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn) begin
            out_beat_cnt <= 7'd0;
        end else if (discard) begin
            out_beat_cnt <= 7'd0;
        end else if (m_axis_tvalid && m_axis_tready) begin
            out_beat_cnt <= out_beat_cnt + 7'd1;
        end
    end

    // ------------------------------------------------------------------
    // Spectrum snapshot ingestion + double-buffered read window
    // ------------------------------------------------------------------
    // A snapshot always fills the bank opposite the published read bank.
    // Publication (swap read bank + SPECTRUM_SEQ increment) is deferred while
    // a 512-word read scan is active so the scan sees one coherent snapshot.
    wire ar_fire = s_axi_arvalid && s_axi_arready;
    wire spec_pending_stall = swap_pending;
    wire spec_fire = core_spec_tvalid && core_spec_tready && !discard;
    // During a pending soft reset drain (discard) any in-flight snapshot
    // beats are accepted and dropped so the core call cannot wedge.
    assign core_spec_tready = discard ? 1'b1 : !spec_pending_stall;
    wire spec_last_beat = spec_fire && (spec_waddr == 9'd511);

    wire ar_spec_any    = ar_fire && in_spectrum(s_axi_araddr);
    wire ar_spec_word0  = ar_spec_any && (s_axi_araddr[10:2] == 9'd0);
    wire ar_spec_word511 = ar_spec_any && (s_axi_araddr[10:2] == 9'd511);
    wire scan_timeout   = scan_active && (scan_idle_cnt == 16'hFFFF) && !ar_spec_any;
    wire scan_end       = scan_active && (ar_spec_word511 || scan_timeout);

    // Publication: immediate if no scan is open (and none starting this
    // cycle), or when the scan ends in the same cycle the snapshot finishes;
    // otherwise deferred until scan_end.
    wire publish_last      = spec_last_beat &&
                             ((!scan_active && !ar_spec_word0) || scan_end);
    wire publish_pending   = swap_pending && scan_end;
    wire publish_any       = publish_last || publish_pending;
    wire defer_last        = spec_last_beat && !publish_last;

    always_ff @(posedge s_axi_aclk) begin
        if (spec_fire) begin
            if (!spec_rd_bank) spec_bank1[spec_waddr] <= core_spec_tdata;
            else               spec_bank0[spec_waddr] <= core_spec_tdata;
        end
        spec_ram_q <= spec_rd_bank_q ? spec_bank1[ar_spec_addr_q]
                                     : spec_bank0[ar_spec_addr_q];
    end

    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn) begin
            spec_rd_bank <= 1'b0;
            spec_bank_valid <= 2'b00;
            spec_waddr <= 9'd0;
            spectrum_seq <= 32'd0;
            scan_active <= 1'b0;
            scan_bank <= 1'b0;
            scan_valid <= 1'b0;
            swap_pending <= 1'b0;
            scan_idle_cnt <= 16'd0;
        end else if (discard) begin
            spec_rd_bank <= 1'b0;
            spec_bank_valid <= 2'b00;
            spec_waddr <= 9'd0;
            spectrum_seq <= 32'd0;
            scan_active <= 1'b0;
            scan_bank <= 1'b0;
            scan_valid <= 1'b0;
            swap_pending <= 1'b0;
            scan_idle_cnt <= 16'd0;
        end else begin
            // Snapshot write address / completion.
            if (spec_fire) begin
                if (spec_last_beat) begin
                    spec_waddr <= 9'd0;
                    spec_bank_valid[~spec_rd_bank] <= 1'b1;
                end else begin
                    spec_waddr <= spec_waddr + 9'd1;
                end
            end

            // Atomic bank swap + sequence increment.
            if (publish_any) begin
                spec_rd_bank <= ~spec_rd_bank;
                spectrum_seq <= spectrum_seq + 32'd1;
                swap_pending <= 1'b0;
            end else if (defer_last) begin
                swap_pending <= 1'b1;
            end

            // Read-scan tracking: start at word 0, end at word 511 or idle
            // timeout. A new word 0 while a scan is active stays on the
            // latched snapshot (scan_bank) and restarts the idle timer.
            if (scan_active) begin
                if (ar_spec_any) scan_idle_cnt <= 16'd0;
                else             scan_idle_cnt <= scan_idle_cnt + 16'd1;
            end else begin
                scan_idle_cnt <= 16'd0;
            end

            if (!scan_active && ar_spec_word0) begin
                scan_active <= 1'b1;
                scan_bank <= spec_rd_bank;
                scan_valid <= spec_bank_valid[spec_rd_bank];
            end else if (scan_end) begin
                scan_active <= 1'b0;
            end
        end
    end

    // ------------------------------------------------------------------
    // AXI4-Lite read channel (1-cycle regs, 2 wait states for SPECTRUM)
    // ------------------------------------------------------------------
    logic [31:0] rdata_q;
    logic rvalid_q;

    assign s_axi_arready = s_axi_aresetn && (rd_state == RD_IDLE) && !rvalid_q;
    assign s_axi_rdata   = rdata_q;
    assign s_axi_rresp   = 2'b00;
    assign s_axi_rvalid  = rvalid_q;

    wire [13:0] rd_word = s_axi_araddr[15:2];

    // Status view: learning/status/progress/error read as 0 while a soft
    // reset is pending (cleared by the reset call).
    // A new learning session (0->1 write) reads progress=0 / ready=0
    // immediately, before the next control-only core call executes.
    wire        learn_start_pending = ctrl_learn_reg && learn_arm && !learn_seen &&
                                      !stat_noise_learning;
    wire        view_noise_ready    = !soft_reset_req && !learn_start_pending &&
                                      stat_noise_ready;
    // CTRL[5]/STATUS[2] reflect the wrapper's requested learning level
    // (write-through immediately); completion auto-clear is driven by the
    // core status below, so CTRL[5] reads 0 right after completion/abort.
    wire        view_noise_learning = !soft_reset_req && ctrl_learn_reg;
    wire        view_error_sticky   = !soft_reset_req && stat_error_sticky;
    wire [8:0]  view_progress       = (soft_reset_req || learn_start_pending) ?
                                      9'd0 : stat_learn_progress;

    logic [31:0] reg_rdata_comb;
    always_comb begin
        reg_rdata_comb = 32'h0000_0000;
        case (rd_word)
            W_ID:          reg_rdata_comb = DSP_ID;
            W_VERSION:     reg_rdata_comb = DSP_VERSION;
            W_CTRL:        reg_rdata_comb = {26'b0, view_noise_learning, ctrl_bits};
            W_STATUS:      reg_rdata_comb = {16'b0, 10'b0, 1'b0,
                                             s_axis_tready,      // bit4 input_ready
                                             view_error_sticky,  // bit3 error_sticky
                                             view_noise_learning,// bit2 noise_learning
                                             view_noise_ready,   // bit1 noise_ready
                                             ctrl_enable};       // bit0 stream_active
            W_STRENGTH:    reg_rdata_comb = {16'b0, denoise_strength};
            W_BLOCK:       reg_rdata_comb = {24'b0, block_frames};
            W_PROGRESS:    reg_rdata_comb = {23'b0, view_progress};
            W_SPECTRUMSEQ: reg_rdata_comb = spectrum_seq;
            W_CAPS:        reg_rdata_comb = 32'h0000_0000;
            W_RESERVED:    reg_rdata_comb = 32'h0000_0000;
            default: begin
                if ((rd_word >= W_COEF0) && (rd_word <= W_COEF_LAST))
                    reg_rdata_comb = {{4{coef_q[rd_word - W_COEF0][27]}},
                                      coef_q[rd_word - W_COEF0]};
            end
        endcase
    end

    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn) begin
            rd_state <= RD_IDLE;
            ar_spec_addr_q <= 9'd0;
            spec_rd_bank_q <= 1'b0;
            spec_rd_valid_q <= 1'b0;
            rdata_q <= 32'h0000_0000;
            rvalid_q <= 1'b0;
        end else begin
            if (rvalid_q && s_axi_rready)
                rvalid_q <= 1'b0;
            case (rd_state)
                RD_IDLE: begin
                    if (ar_fire) begin
                        if (in_spectrum(s_axi_araddr)) begin
                            ar_spec_addr_q <= s_axi_araddr[10:2];
                            if (scan_active) begin
                                spec_rd_bank_q <= scan_bank;
                                spec_rd_valid_q <= scan_valid;
                            end else begin
                                spec_rd_bank_q <= spec_rd_bank;
                                spec_rd_valid_q <= spec_bank_valid[spec_rd_bank];
                            end
                            rd_state <= RD_SPEC1;
                        end else begin
                            rdata_q <= reg_rdata_comb;
                            rvalid_q <= 1'b1;
                        end
                    end
                end
                RD_SPEC1: begin
                    rd_state <= RD_SPEC2;
                end
                RD_SPEC2: begin
                    rdata_q <= spec_rd_valid_q ? {16'b0, spec_ram_q} : 32'h0000_0000;
                    rvalid_q <= 1'b1;
                    rd_state <= RD_IDLE;
                end
                default: rd_state <= RD_IDLE;
            endcase
        end
    end

    // ------------------------------------------------------------------
    // HLS core (Vitis HLS generated module, one call per hop, ap_ctrl_hs)
    // ------------------------------------------------------------------
    audio_dsp_core u_core (
        .ap_clk              (s_axi_aclk),
        .ap_rst_n            (s_axi_aresetn),
        .ap_start            (core_ap_start),
        .ap_done             (core_ap_done),
        .ap_idle             (core_ap_idle),
        .ap_ready            (core_ap_ready),
        .s_axis_TDATA        (core_s_axis_tdata),
        .s_axis_TVALID       (core_s_axis_tvalid),
        .s_axis_TREADY       (core_s_axis_tready),
        .s_axis_TKEEP        (4'hF),
        .s_axis_TSTRB        (4'hF),
        .s_axis_TLAST        (core_s_axis_tlast),
        .m_axis_TDATA        (core_m_axis_tdata),
        .m_axis_TVALID       (core_m_axis_tvalid),
        .m_axis_TREADY       (core_m_axis_tready),
        .m_axis_TKEEP        (),
        .m_axis_TSTRB        (),
        .m_axis_TLAST        (core_m_axis_tlast),
        .m_spec_TDATA        (core_spec_tdata),
        .m_spec_TVALID       (core_spec_tvalid),
        .m_spec_TREADY       (core_spec_tready),
        .m_spec_TKEEP        (),
        .m_spec_TSTRB        (),
        .m_spec_TLAST        (),
        .cfg_ctrl            (ctrl_bits),
        .cfg_noise_learn     (ctrl_learn_reg),
        .cfg_strength        (denoise_strength),
        .cfg_coef_s0         (coef_s[0]),
        .cfg_coef_s1         (coef_s[1]),
        .cfg_coef_s2         (coef_s[2]),
        .cfg_coef_s3         (coef_s[3]),
        .cfg_coef_s4         (coef_s[4]),
        .cfg_coef_s5         (coef_s[5]),
        .cfg_soft_reset      (launch_soft),
        .cfg_hop_valid       (launch_valid),
        .stat_noise_ready    (stat_noise_ready),
        .stat_noise_learning (stat_noise_learning),
        .stat_learn_progress (stat_learn_progress),
        .stat_spectrum_seq   (stat_spectrum_seq),
        .stat_error_sticky   (stat_error_sticky)
    );

endmodule
