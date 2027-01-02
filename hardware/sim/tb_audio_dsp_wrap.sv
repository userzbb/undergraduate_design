`timescale 1ns / 1ps
// Protocol test bench for the audio_dsp_top wrapper (Vitis HLS IP wrapper).
//
// The real HLS core (hardware/hls/audio_dsp_core.cpp) is NOT compiled here;
// a behavioural module `audio_dsp_core` with the identical port list models
// the core's invocation protocol (ap_ctrl_hs, one call per hop, 128-frame
// stream hop, 512-beat m_spec snapshot, learn edges, status outputs). This
// isolates the wrapper's contract behaviour:
//   * AXI4-Lite register map, WSTRB merge, AW/W ordering, read no side effects,
//     unmapped reads 0 / writes ignored, OKAY responses, W1P soft reset
//   * CTRL[5] 0->1 / 1->1 / 1->0 / completion auto-clear
//   * AXI4-Stream tlast on 128-frame hops, TVALID/TDATA stability under
//     backpressure, enable gating, soft-reset gating/discard
//   * SPECTRUM double buffer: a 512-word scan is coherent across a mid-scan
//     snapshot swap; SPECTRUM_SEQ and bank swap are atomic
//   * config writes only take effect at hop boundaries (core snapshots config
//     at invocation start)
//   * two consecutive soft resets are idempotent and preserve config
//
// Run: pwsh -NoProfile -File scripts/sim-hw-dsp-wrap.ps1

// ---------------------------------------------------------------------------
// Behavioural core model (protocol stub; NOT synthesizable)
// ---------------------------------------------------------------------------
module audio_dsp_core (
    input  logic        ap_clk,
    input  logic        ap_rst_n,
    input  logic        ap_start,
    output logic        ap_done,
    output logic        ap_idle,
    output logic        ap_ready,
    input  logic [31:0] s_axis_TDATA,
    input  logic        s_axis_TVALID,
    output logic        s_axis_TREADY,
    input  logic [3:0]  s_axis_TKEEP,
    input  logic [3:0]  s_axis_TSTRB,
    input  logic [0:0]  s_axis_TLAST,
    output logic [31:0] m_axis_TDATA,
    output logic        m_axis_TVALID,
    input  logic        m_axis_TREADY,
    output logic [3:0]  m_axis_TKEEP,
    output logic [3:0]  m_axis_TSTRB,
    output logic [0:0]  m_axis_TLAST,
    output logic [15:0] m_spec_TDATA,
    output logic        m_spec_TVALID,
    input  logic        m_spec_TREADY,
    output logic [1:0]  m_spec_TKEEP,
    output logic [1:0]  m_spec_TSTRB,
    output logic [0:0]  m_spec_TLAST,
    input  logic [4:0]  cfg_ctrl,
    input  logic [0:0]  cfg_noise_learn,
    input  logic [15:0] cfg_strength,
    input  logic [159:0] cfg_coef_s0,
    input  logic [159:0] cfg_coef_s1,
    input  logic [159:0] cfg_coef_s2,
    input  logic [159:0] cfg_coef_s3,
    input  logic [159:0] cfg_coef_s4,
    input  logic [159:0] cfg_coef_s5,
    input  logic [0:0]  cfg_soft_reset,
    input  logic [0:0]  cfg_hop_valid,
    output logic [0:0]  stat_noise_ready,
    output logic [0:0]  stat_noise_learning,
    output logic [8:0]  stat_learn_progress,
    output logic [31:0] stat_spectrum_seq,
    output logic [0:0]  stat_error_sticky
);
    localparam int C_IDLE  = 0;
    localparam int C_APPLY = 1;
    localparam int C_READ  = 2;
    localparam int C_PROC  = 3;
    localparam int C_WRITE = 4;
    localparam int C_SPEC  = 5;
    localparam int C_DONE  = 6;

    int cst;
    int rd_cnt, wr_cnt, sp_cnt;
    logic [31:0] in_buf  [0:127];
    logic [31:0] out_buf [0:127];
    logic [31:0] hop_buf [0:3][0:127];

    logic l_soft, l_hop;
    logic [4:0] l_ctrl;
    logic l_learn;
    logic [15:0] l_strength;
    logic [159:0] l_coef0;
    int frame_idx;
    logic emit_hop;
    logic do_spec;
    logic [15:0] spec_id_cur;

    // AXI-Stream input regslice model: 2-deep skid FIFO in front of the
    // kernel. s_axis_TREADY is high whenever the skid FIFO is not full,
    // including while the kernel FSM is idle; beats accepted there persist
    // into the next kernel invocation (the real exported HLS core behaves
    // this way and is what exposes wrapper valid-gating bugs).
    logic [31:0] skid_mem [0:1];
    logic        skid_wptr, skid_rptr;
    logic [1:0]  skid_cnt;
    wire         skid_push = s_axis_TVALID && s_axis_TREADY && ap_rst_n;
    wire         skid_pop  = (cst == C_READ) && (skid_cnt != 2'd0) && ap_rst_n;

    // Model status (driven continuously, like the HLS core outputs)
    logic model_ready, model_learning;
    int model_progress;
    int model_spec_seq;
    logic model_err;
    logic prev_learn;

    // TB-controllable hooks
    int spec_arm = 0;       // arm one spectrum snapshot on the next emitted hop
    int learn_frames = 375;
    int start_edges = 0;
    int abort_edges = 0;
    logic err_force = 0;

    assign stat_noise_ready    = model_ready;
    assign stat_noise_learning = model_learning;
    assign stat_learn_progress = model_progress[8:0];
    assign stat_spectrum_seq   = model_spec_seq[31:0];
    assign stat_error_sticky   = model_err;

    assign ap_idle  = (cst == C_IDLE) && !ap_start;
    assign ap_done  = (cst == C_DONE);
    assign ap_ready = (cst == C_DONE);

    assign s_axis_TREADY = ap_rst_n && (skid_cnt < 2'd2);
    assign m_axis_TVALID = (cst == C_WRITE);
    assign m_axis_TDATA  = out_buf[wr_cnt];
    assign m_axis_TKEEP  = 4'hF;
    assign m_axis_TSTRB  = 4'hF;
    assign m_axis_TLAST  = (wr_cnt == 127);

    assign m_spec_TVALID = (cst == C_SPEC);
    assign m_spec_TDATA  = spec_id_cur;
    assign m_spec_TKEEP  = 2'b11;
    assign m_spec_TSTRB  = 2'b11;
    assign m_spec_TLAST  = (sp_cnt == 511);

    // unused config/stream sidebands
    logic unused;
    assign unused = &{1'b0, s_axis_TKEEP, s_axis_TSTRB, s_axis_TLAST,
                      cfg_coef_s0, cfg_coef_s1, cfg_coef_s2, cfg_coef_s3,
                      cfg_coef_s4, cfg_coef_s5};

    always @(posedge ap_clk or negedge ap_rst_n) begin
        if (!ap_rst_n) begin
            cst <= C_IDLE;
            rd_cnt <= 0; wr_cnt <= 0; sp_cnt <= 0;
            skid_wptr <= 0; skid_rptr <= 0; skid_cnt <= 0;
            l_soft <= 0; l_hop <= 0; l_ctrl <= 0; l_learn <= 0; l_strength <= 0;
            l_coef0 <= 0;
            frame_idx <= 0;
            emit_hop <= 0; do_spec <= 0; spec_id_cur <= 0;
            model_ready <= 0; model_learning <= 0; model_progress <= 0;
            model_spec_seq <= 0; model_err <= 0; prev_learn <= 0;
        end else begin
            // Input regslice: accepts beats whenever the skid FIFO has room,
            // independent of the kernel FSM state. Only ap_rst_n flushes it;
            // cfg_soft_reset is a kernel-internal reset and leaves the
            // regslice contents untouched.
            if (skid_push) begin
                skid_mem[skid_wptr] <= s_axis_TDATA;
                skid_wptr <= ~skid_wptr;
            end
            if (skid_pop)
                skid_rptr <= ~skid_rptr;
            case ({skid_push, skid_pop})
                2'b10: skid_cnt <= skid_cnt + 2'd1;
                2'b01: skid_cnt <= skid_cnt - 2'd1;
                default: ;
            endcase

            case (cst)
                C_IDLE: begin
                    if (ap_start) begin
                        l_soft     <= cfg_soft_reset;
                        l_hop      <= cfg_hop_valid;
                        l_ctrl     <= cfg_ctrl;
                        l_learn    <= cfg_noise_learn;
                        l_strength <= cfg_strength;
                        l_coef0    <= cfg_coef_s0;
                        cst <= C_APPLY;
                    end
                end
                C_APPLY: begin
                    if (err_force) model_err <= 1'b1;
                    if (l_soft) begin
                        // core reset_state(): clear streaming/DSP state
                        frame_idx <= 0;
                        model_ready <= 0;
                        model_learning <= 0;
                        model_progress <= 0;
                        model_spec_seq <= 0;
                        model_err <= 0;
                        prev_learn <= 0;
                    end
                    // Learn edges (after soft reset, like the core's code)
                    if (!(l_soft ? 1'b0 : prev_learn) && l_learn) begin
                        model_learning <= 1'b1;
                        model_progress <= 0;
                        start_edges <= start_edges + 1;
                    end else if ((l_soft ? 1'b0 : prev_learn) && !l_learn) begin
                        model_learning <= 1'b0;
                        abort_edges <= abort_edges + 1;
                    end
                    if (!l_soft) prev_learn <= l_learn;
                    else if (l_learn) prev_learn <= 1'b1;
                    if (l_soft || !l_ctrl[0] || !l_hop) begin
                        cst <= C_DONE;
                    end else begin
                        rd_cnt <= 0;
                        cst <= C_READ;
                    end
                end
                C_READ: begin
                    if (skid_pop) begin
                        in_buf[rd_cnt] <= skid_mem[skid_rptr];
                        if (rd_cnt == 127) begin
                            rd_cnt <= 0;
                            cst <= C_PROC;
                        end else begin
                            rd_cnt <= rd_cnt + 1;
                        end
                    end
                end
                C_PROC: begin
                    frame_idx <= frame_idx + 1;
                    emit_hop <= ((frame_idx + 1) >= 4);
                    // learning accumulation per processed hop
                    if (model_learning) begin
                        if ((model_progress + 1) >= learn_frames) begin
                            model_progress <= learn_frames;
                            model_learning <= 1'b0;
                            model_ready <= 1'b1;
                            prev_learn <= 1'b0; // CTRL[5] auto-clear in core
                        end else begin
                            model_progress <= model_progress + 1;
                        end
                    end
                    // Store this hop's input; output hop c is content-aligned
                    // with input hop c (3-hop lookahead => 512-frame latency).
                    for (int i = 0; i < 128; i++)
                        hop_buf[frame_idx & 3][i] = in_buf[i];
                    if ((frame_idx + 1) >= 4) begin
                        for (int i = 0; i < 128; i++)
                            out_buf[i] = hop_buf[(frame_idx - 3) & 3][i];
                        wr_cnt <= 0;
                        if (spec_arm != 0 && l_ctrl[3]) begin
                            do_spec <= 1'b1;
                            spec_arm <= 0;
                            spec_id_cur <= (model_spec_seq + 1) & 16'hFFFF;
                        end else begin
                            do_spec <= 1'b0;
                        end
                        cst <= C_WRITE;
                    end else begin
                        do_spec <= 1'b0;
                        cst <= C_DONE;
                    end
                end
                C_WRITE: begin
                    if (m_axis_TVALID && m_axis_TREADY) begin
                        if (wr_cnt == 127) begin
                            wr_cnt <= 0;
                            if (do_spec) begin
                                sp_cnt <= 0;
                                cst <= C_SPEC;
                            end else begin
                                cst <= C_DONE;
                            end
                        end else begin
                            wr_cnt <= wr_cnt + 1;
                        end
                    end
                end
                C_SPEC: begin
                    if (m_spec_TVALID && m_spec_TREADY) begin
                        if (sp_cnt == 511) begin
                            sp_cnt <= 0;
                            model_spec_seq <= model_spec_seq + 1;
                            cst <= C_DONE;
                        end else begin
                            sp_cnt <= sp_cnt + 1;
                        end
                    end
                end
                C_DONE: begin
                    cst <= C_IDLE;
                end
                default: cst <= C_IDLE;
            endcase
        end
    end
endmodule

// ---------------------------------------------------------------------------
// Test bench top
// ---------------------------------------------------------------------------
module tb_audio_dsp_wrap;
    logic clk = 0;
    always #5 clk = ~clk;

    logic rst_n = 0;

    // AXI4-Lite
    logic [15:0] awaddr = 0;
    logic [2:0]  awprot = 0;
    logic        awvalid = 0;
    logic        awready;
    logic [31:0] wdata = 0;
    logic [3:0]  wstrb = 0;
    logic        wvalid = 0;
    logic        wready;
    logic [1:0]  bresp;
    logic        bvalid;
    logic        bready = 0;
    logic [15:0] araddr = 0;
    logic [2:0]  arprot = 0;
    logic        arvalid = 0;
    logic        arready;
    logic [31:0] rdata;
    logic [1:0]  rresp;
    logic        rvalid;
    logic        rready = 0;

    // AXI4-Stream
    logic [31:0] s_tdata = 0;
    logic        s_tvalid = 0;
    logic        s_tready;
    logic        s_tlast = 0;
    logic [31:0] m_tdata;
    logic        m_tvalid;
    logic        m_tready = 1;
    logic        m_tlast;

    audio_dsp_top dut (
        .s_axi_aclk    (clk),
        .s_axi_aresetn (rst_n),
        .s_axi_awaddr  (awaddr),
        .s_axi_awprot  (awprot),
        .s_axi_awvalid (awvalid),
        .s_axi_awready (awready),
        .s_axi_wdata   (wdata),
        .s_axi_wstrb   (wstrb),
        .s_axi_wvalid  (wvalid),
        .s_axi_wready  (wready),
        .s_axi_bresp   (bresp),
        .s_axi_bvalid  (bvalid),
        .s_axi_bready  (bready),
        .s_axi_araddr  (araddr),
        .s_axi_arprot  (arprot),
        .s_axi_arvalid (arvalid),
        .s_axi_arready (arready),
        .s_axi_rdata   (rdata),
        .s_axi_rresp   (rresp),
        .s_axi_rvalid  (rvalid),
        .s_axi_rready  (rready),
        .s_axis_tdata  (s_tdata),
        .s_axis_tvalid (s_tvalid),
        .s_axis_tready (s_tready),
        .s_axis_tlast  (s_tlast),
        .m_axis_tdata  (m_tdata),
        .m_axis_tvalid (m_tvalid),
        .m_axis_tready (m_tready),
        .m_axis_tlast  (m_tlast)
    );

    // ------------------------------------------------------------------
    // Scoreboard / monitors
    // ------------------------------------------------------------------
    int errors = 0;
    task automatic fail(input string msg);
        errors++;
        $display("TEST_FAIL: %s (t=%0t)", msg, $time);
    endtask
    task automatic check(input logic cond, input string msg);
        if (!cond) fail(msg);
    endtask

    // Input frame queue driven onto s_axis (one beat per handshake).
    logic [31:0] in_q[$];
    logic        in_drive_en = 1'b1;
    always @(negedge clk) begin
        if (in_drive_en && in_q.size() > 0) begin
            s_tvalid = 1'b1;
            s_tdata  = in_q[0];
        end else begin
            s_tvalid = 1'b0;
            s_tdata  = 32'h0;
        end
        s_tlast = 1'b0;
    end
    always @(posedge clk) begin
        if (rst_n && s_tvalid && s_tready) begin
            void'(in_q.pop_front());
        end
    end

    // Output capture + AXI-Stream stability / tlast checks.
    logic [31:0] out_q[$];
    logic        out_last_q[$];
    int          out_seen = 0;
    logic        capture_en = 1'b1;
    logic        prev_m_valid = 0;
    logic        prev_m_ready = 0;
    logic [31:0] prev_m_data = 0;
    logic        prev_m_last = 0;
    logic        prev_reset_req = 0;

    always @(posedge clk) begin
        if (!rst_n) begin
            prev_m_valid <= 0;
            prev_m_ready <= 0;
            prev_reset_req <= 0;
        end else begin
            // TVALID once raised must stay high with stable TDATA/TLAST
            // until accepted (unless the wrapper is in soft-reset discard,
            // where TVALID is required to be 0).
            if (prev_m_valid && !prev_m_ready && !dut.soft_reset_req) begin
                if (!m_tvalid) fail("m_axis_tvalid dropped before handshake");
                if (m_tdata !== prev_m_data) fail("m_axis_tdata changed while stalled");
                if (m_tlast !== prev_m_last) fail("m_axis_tlast changed while stalled");
            end
            // Soft reset gating contract
            if (dut.soft_reset_req) begin
                if (s_tready !== 1'b0) fail("s_axis_tready not 0 during soft-reset discard");
                if (m_tvalid !== 1'b0) fail("m_axis_tvalid not 0 during soft-reset discard");
            end
            // Handshake
            if (m_tvalid && m_tready) begin
                if (m_tlast !== ((out_seen % 128) == 127))
                    fail($sformatf("m_axis_tlast mismatch at output beat %0d", out_seen));
                out_seen++;
                if (capture_en) begin
                    out_q.push_back(m_tdata);
                    out_last_q.push_back(m_tlast);
                end
            end
            prev_m_valid <= m_tvalid;
            prev_m_ready <= m_tready;
            prev_m_data  <= m_tdata;
            prev_m_last  <= m_tlast;
            prev_reset_req <= dut.soft_reset_req;
        end
    end

    // ------------------------------------------------------------------
    // AXI4-Lite helpers (drive on negedge, sample on posedge)
    // ------------------------------------------------------------------
    task automatic axi_write(input logic [15:0] addr, input logic [31:0] data,
                             input logic [3:0] strb = 4'hF);
        logic aw_done, w_done;
        aw_done = 0; w_done = 0;
        @(negedge clk);
        awaddr = addr; awvalid = 1'b1;
        wdata = data; wstrb = strb; wvalid = 1'b1;
        bready = 1'b1;
        while (!(aw_done && w_done)) begin
            @(posedge clk);
            if (awvalid && awready) aw_done = 1;
            if (wvalid && wready) w_done = 1;
            @(negedge clk);
            if (aw_done) awvalid = 1'b0;
            if (w_done)  wvalid  = 1'b0;
        end
        // wait for B response
        while (1) begin
            @(posedge clk);
            if (bvalid && bready) begin
                if (bresp !== 2'b00) fail($sformatf("BRESP not OKAY on write 0x%04h", addr));
                break;
            end
        end
        @(negedge clk);
        bready = 1'b0;
    endtask

    task automatic axi_read(input logic [15:0] addr, output logic [31:0] data);
        @(negedge clk);
        araddr = addr; arvalid = 1'b1; rready = 1'b1;
        while (1) begin
            @(posedge clk);
            if (arvalid && arready) break;
        end
        @(negedge clk);
        arvalid = 1'b0;
        while (1) begin
            @(posedge clk);
            if (rvalid && rready) begin
                data = rdata;
                if (rresp !== 2'b00) fail($sformatf("RRESP not OKAY on read 0x%04h", addr));
                break;
            end
        end
        @(negedge clk);
        rready = 1'b0;
    endtask

    task automatic expect_reg(input logic [15:0] addr, input logic [31:0] exp,
                              input string name);
        logic [31:0] got;
        axi_read(addr, got);
        if (got !== exp)
            fail($sformatf("%s @0x%04h got 0x%08h expected 0x%08h", name, addr, got, exp));
    endtask

    task automatic wait_cycles(input int n);
        repeat (n) @(posedge clk);
    endtask

    // Wait until the wrapper/core has settled: input queue drained, all
    // queued hops processed, and the next hop call (if enabled) is waiting
    // for fresh input, or the wrapper is idle when disabled.
    task automatic wait_settled(input int max_cycles = 200000);
        int c = 0;
        while (c < max_cycles) begin
            @(posedge clk);
            if (in_q.size() == 0 && !dut.soft_reset_req && !dut.ctrl_req &&
                dut.core_state == 2'd0 && dut.u_core.cst == 0 &&
                dut.in_count == 0 && dut.u_core.skid_cnt == 0)
                break;
            c++;
        end
        if (c >= max_cycles)
            fail($sformatf("timeout waiting for wrapper/core to settle (in_q=%0d soft=%0b ctrl=%0b cs=%0d cst=%0d in_cnt=%0d skid=%0d hopbeats=%0d m_tready=%0b)",
                           in_q.size(), dut.soft_reset_req, dut.ctrl_req, dut.core_state,
                           dut.u_core.cst, dut.in_count, dut.u_core.skid_cnt,
                           dut.hop_beat_cnt, m_tready));
        wait_cycles(2);
    endtask

    task automatic wait_ctrl_idle(input int max_cycles = 2000);
        int c = 0;
        while (c < max_cycles) begin
            @(posedge clk);
            if (dut.core_state == 2'd0 && !dut.soft_reset_req && !dut.ctrl_req &&
                dut.u_core.cst == 0)
                break;
            c++;
        end
        if (c >= max_cycles) fail("timeout waiting for wrapper idle");
    endtask

    task automatic push_frames(input int n, input int base = 0);
        for (int i = 0; i < n; i++) begin
            int idx = base + i;
            in_q.push_back({~idx[15:0], idx[15:0]});
        end
    endtask

    // Drain captured outputs and verify echo + tlast.
    task automatic check_echo(input int n, input int base, input string tag);
        int c = 0;
        while (out_q.size() < n && c < 400000) begin
            @(posedge clk);
            c++;
        end
        if (out_q.size() < n) begin
            fail($sformatf("%s: timeout waiting outputs (%0d of %0d)", tag, out_q.size(), n));
            return;
        end
        for (int i = 0; i < n; i++) begin
            logic [31:0] exp;
            int idx = base + i;
            exp = {~idx[15:0], idx[15:0]};
            if (out_q[0] !== exp) begin
                fail($sformatf("%s: frame %0d got 0x%08h expected 0x%08h",
                               tag, i, out_q[0], exp));
                break;
            end
            if (out_last_q[0] !== ((i % 128) == 127))
                fail($sformatf("%s: tlast wrong at frame %0d", tag, i));
            void'(out_q.pop_front());
            void'(out_last_q.pop_front());
        end
    endtask

    // ------------------------------------------------------------------
    // Main test sequence
    // ------------------------------------------------------------------
    logic [31:0] rd;
    int start_edges_base, abort_edges_base;
    int out_base;

    initial begin
        $display("TB audio_dsp_wrap start");
        rst_n = 0;
        wait_cycles(5);
        rst_n = 1;
        wait_cycles(5);

        // ---------------- A. reset register map ----------------
        expect_reg(16'h0000, 32'h48574453, "ID");
        expect_reg(16'h0004, 32'h00010000, "VERSION");
        expect_reg(16'h0008, 32'h00000000, "CTRL reset");
        expect_reg(16'h000C, 32'h00000000, "STATUS reset");
        expect_reg(16'h0010, 32'd0,        "DENOISE_STRENGTH reset");
        expect_reg(16'h0014, 32'd240,      "BLOCK_FRAMES reset");
        expect_reg(16'h0018, 32'd0,        "NOISE_LEARN_PROGRESS reset");
        expect_reg(16'h001C, 32'd0,        "SPECTRUM_SEQ reset");
        expect_reg(16'h0020, 32'h00800000, "BIQUAD stage0 b0 identity");
        expect_reg(16'h0024, 32'h00000000, "BIQUAD stage0 b1 reset");
        expect_reg(16'h0034, 32'h00800000, "BIQUAD stage1 b0 identity");
        expect_reg(16'h0084, 32'h00800000, "BIQUAD stage5 b0 identity");
        expect_reg(16'h0098, 32'h00000000, "CAPABILITIES");
        expect_reg(16'h009C, 32'h00000000, "reserved 0x9C");
        expect_reg(16'h0100, 32'h00000000, "unmapped 0x100");
        expect_reg(16'h3000, 32'h00000000, "SPECTRUM before snapshot");
        expect_reg(16'h37FC, 32'h00000000, "SPECTRUM last word before snapshot");

        // ---------------- B. register write semantics ----------------
        // unmapped write ignored
        axi_write(16'h0100, 32'hDEADBEEF);
        expect_reg(16'h0100, 32'h00000000, "unmapped write ignored");
        // RO registers ignore writes
        axi_write(16'h0000, 32'h12345678);
        expect_reg(16'h0000, 32'h48574453, "ID read-only");
        axi_write(16'h0098, 32'hFFFFFFFF);
        expect_reg(16'h0098, 32'h00000000, "CAPABILITIES read-only");

        // DENOISE_STRENGTH clamp + WSTRB merge
        axi_write(16'h0010, 32'h12345678);
        expect_reg(16'h0010, 32'd32768, "STRENGTH clamp high");
        axi_write(16'h0010, 32'h00008001);
        expect_reg(16'h0010, 32'd32768, "STRENGTH clamp 32769");
        axi_write(16'h0010, 32'h00004000); // 16384
        expect_reg(16'h0010, 32'd16384, "STRENGTH 16384");
        axi_write(16'h0010, 32'h000000AB, 4'b0001);
        expect_reg(16'h0010, 32'h000040AB, "STRENGTH byte0 WSTRB");
        axi_write(16'h0010, 32'h00002000, 4'b0010);
        expect_reg(16'h0010, 32'h000020AB, "STRENGTH byte1 WSTRB");
        axi_write(16'h0010, 32'h00000000);

        // BLOCK_FRAMES clamp + WSTRB
        axi_write(16'h0014, 32'd0);
        expect_reg(16'h0014, 32'd1, "BLOCK_FRAMES clamp low");
        axi_write(16'h0014, 32'd500);
        expect_reg(16'h0014, 32'd240, "BLOCK_FRAMES clamp high");
        axi_write(16'h0014, 32'd120);
        expect_reg(16'h0014, 32'd120, "BLOCK_FRAMES 120");
        axi_write(16'h0014, 32'h00000005, 4'b0001);
        expect_reg(16'h0014, 32'd5, "BLOCK_FRAMES byte0 WSTRB");
        axi_write(16'h0014, 32'd240);

        // BIQUAD_COEF signed 28-bit payload sign-extended, WSTRB merge
        axi_write(16'h0024, 32'hFFFFFFF1);
        expect_reg(16'h0024, 32'hFFFFFFF1, "COEF negative sign-extend");
        axi_write(16'h0024, 32'h00ABCDEF);
        expect_reg(16'h0024, 32'h00ABCDEF, "COEF positive");
        axi_write(16'h0024, 32'h00000011, 4'b0001);
        expect_reg(16'h0024, 32'h00ABCD11, "COEF byte0 WSTRB");
        axi_write(16'h0024, 32'h00000000);

        // Read idempotency: repeated reads do not change state
        axi_read(16'h000C, rd);
        repeat (3) begin
            logic [31:0] rd2;
            axi_read(16'h000C, rd2);
            check(rd2 === rd, "STATUS read not idempotent");
            axi_read(16'h001C, rd2);
            check(rd2 === 32'd0, "SPECTRUM_SEQ changed by reads");
            axi_read(16'h3000, rd2);
            check(rd2 === 32'd0, "SPECTRUM read changed state");
        end

        // AW/W ordering: write only commits once both AW and W arrived
        begin
            // AW first, delay W; register must keep old value until W.
            axi_write(16'h0010, 32'h000020AB);
            @(negedge clk);
            awaddr = 16'h0010; awvalid = 1'b1;
            bready = 1'b1;
            while (1) begin
                @(posedge clk);
                if (awvalid && awready) break;
            end
            @(negedge clk); awvalid = 1'b0;
            wait_cycles(4);
            expect_reg(16'h0010, 32'h000020AB, "STRENGTH unchanged before W");
            // Now send W
            @(negedge clk);
            wdata = 32'h00001111; wstrb = 4'hF; wvalid = 1'b1;
            while (1) begin
                @(posedge clk);
                if (wvalid && wready) break;
            end
            @(negedge clk); wvalid = 1'b0;
            while (1) begin
                @(posedge clk);
                if (bvalid && bready) break;
            end
            @(negedge clk); bready = 1'b0;
            expect_reg(16'h0010, 32'h00001111, "STRENGTH committed after AW+W");
        end
        // W first, delay AW
        begin
            @(negedge clk);
            wdata = 32'h00002222; wstrb = 4'hF; wvalid = 1'b1; bready = 1'b1;
            while (1) begin
                @(posedge clk);
                if (wvalid && wready) break;
            end
            @(negedge clk); wvalid = 1'b0;
            wait_cycles(4);
            expect_reg(16'h0010, 32'h00001111, "STRENGTH unchanged before AW");
            @(negedge clk);
            awaddr = 16'h0010; awvalid = 1'b1;
            while (1) begin
                @(posedge clk);
                if (awvalid && awready) break;
            end
            @(negedge clk); awvalid = 1'b0;
            while (1) begin
                @(posedge clk);
                if (bvalid && bready) break;
            end
            @(negedge clk); bready = 1'b0;
            expect_reg(16'h0010, 32'h00002222, "STRENGTH committed after W+AW");
        end
        axi_write(16'h0010, 32'h0);

        // CTRL[7] W1P reads 0; same-write bits applied; config preserved
        axi_write(16'h0010, 32'h00001234);
        axi_write(16'h0014, 32'd100);
        axi_write(16'h0024, 32'h00012345);
        axi_write(16'h0008, 32'h00000080 | 32'h0000001F);
        expect_reg(16'h0008, 32'h0000001F, "CTRL soft-reset same-write bits");
        expect_reg(16'h0010, 32'h00001234, "STRENGTH preserved by soft reset");
        expect_reg(16'h0014, 32'd100,       "BLOCK preserved by soft reset");
        expect_reg(16'h0024, 32'h00012345, "COEF preserved by soft reset");
        // CTRL.6 (ASR tap) ignored / reads 0
        axi_write(16'h0008, 32'h00000040);
        expect_reg(16'h0008, 32'h00000000, "CTRL.6 ignored (CAPABILITIES=0)");
        // Disable and wait for the in-flight hop call to be held/idle.
        axi_write(16'h0008, 32'h00000000);
        wait_cycles(4);
        check(s_tready === 1'b0, "s_axis_tready must be 0 when disabled");

        // ---------------- C. streaming, tlast, backpressure ----------------
        out_q.delete(); out_last_q.delete();
        out_seen = 0;
        axi_write(16'h0008, 32'h00000001); // enable
        wait_settled(2000);
        wait_cycles(5);
        // feed 1408 frames = 11 hops -> 1024 outputs (O(N)=128*max(0,11-3))
        push_frames(1408);
        // Toggle backpressure on m_axis for part of the run
        fork
            begin : bp
                for (int k = 0; k < 400; k++) begin
                    @(negedge clk);
                    m_tready = (k % 7) != 0 && (k % 7) != 1;
                    if (k > 250) m_tready = 1'b1;
                end
                m_tready = 1'b1;
            end
            begin : chk
                check_echo(1024, 0, "streaming");
            end
        join
        wait_cycles(20);
        // Ensure all 11 hops consumed; no extra outputs (O(1408)=1024)
        check(out_q.size() == 0, "unexpected extra output frames");
        check(out_seen == 1024, $sformatf("expected 1024 outputs, saw %0d", out_seen));

        // Config change during a hop: core must keep old value for this hop,
        // next hop sees new value (no mid-frame tear).
        wait_settled(5000);
        axi_write(16'h0010, 32'd0); // ensure old
        push_frames(128, 1408);
        begin
            int c = 0;
            while (!(dut.core_state == 2'd2 && dut.u_core.cst == 2) && c < 5000) begin
                @(posedge clk); c++;
            end
            check(dut.u_core.cst == 2, "core did not enter read state");
        end
        axi_write(16'h0010, 32'h00002BCD);
        // current call must still hold captured strength 0
        check(dut.u_core.l_strength == 16'd0, "config write tore current hop");
        wait_settled(5000);
        check(dut.u_core.l_strength == 16'd0, "in-flight hop strength changed");
        // next hop captures new strength at invocation start
        push_frames(128, 1536);
        begin
            int c = 0;
            while (!(dut.core_state == 2'd2 && dut.u_core.cst == 2) && c < 5000) begin
                @(posedge clk); c++;
            end
        end
        check(dut.u_core.l_strength == 16'h2BCD, "next hop did not capture new config");
        wait_settled(5000);
        check_echo(256, 1024, "config-boundary-hop");
        axi_write(16'h0010, 32'd0);

        // disable: tready/tvalid low, state retained
        axi_write(16'h0008, 32'h00000000);
        wait_cycles(4);
        check(s_tready === 1'b0, "s_axis_tready low when disabled");
        check(m_tvalid === 1'b0, "m_axis_tvalid low when disabled");

        // ---------------- D. CTRL[5] learning semantics ----------------
        // reset to clean state first
        axi_write(16'h0008, 32'h00000080);
        wait_settled(5000);
        expect_reg(16'h0018, 32'd0, "PROGRESS cleared by reset");
        start_edges_base = dut.u_core.start_edges;
        abort_edges_base = dut.u_core.abort_edges;
        axi_write(16'h0008, 32'h00000021); // enable + learn
        expect_reg(16'h0008, 32'h00000021, "CTRL[5] reads 1 after write");
        wait_settled(2000);
        wait_cycles(5);
        check(dut.u_core.model_learning == 1, "core learning not started");
        axi_read(16'h000C, rd);
        check((rd & 32'h1F) === 32'h15, $sformatf("STATUS streaming+learning got 0x%08h", rd));
        check(dut.u_core.start_edges == start_edges_base + 1, "one learn start edge");
        // 1->1 rewrite must not restart learning
        axi_write(16'h0008, 32'h00000021);
        expect_reg(16'h0008, 32'h00000021, "CTRL[5] 1->1 rewrite");
        wait_settled(2000);
        wait_cycles(5);
        check(dut.u_core.start_edges == start_edges_base + 1, "1->1 rewrite created edge");
        // 2 hops -> progress 2
        push_frames(256);
        wait_settled(5000);
        wait_cycles(5);
        expect_reg(16'h0018, 32'd2, "PROGRESS after 2 hops");
        // abort
        axi_write(16'h0008, 32'h00000001);
        expect_reg(16'h0008, 32'h00000001, "CTRL[5] cleared after abort write");
        wait_settled(2000);
        wait_cycles(5);
        check(dut.u_core.model_learning == 0, "learning not aborted");
        check(dut.u_core.abort_edges == abort_edges_base + 1, "one abort edge");
        expect_reg(16'h0018, 32'd2, "PROGRESS frozen on abort");
        axi_read(16'h000C, rd);
        check((rd & 32'h17) === 32'h11, $sformatf("STATUS after abort got 0x%08h", rd));
        // new session restarts progress at 0
        axi_write(16'h0008, 32'h00000021);
        wait_settled(2000);
        wait_cycles(5);
        check(dut.u_core.start_edges == start_edges_base + 2, "new learn start edge");
        expect_reg(16'h0008, 32'h00000021, "CTRL[5] set for new session");
        // complete 375 frames (feed 375 hops); capture off to save memory
        capture_en = 0;
        out_q.delete(); out_last_q.delete();
        out_seen = 0;
        wait_settled(2000);
        push_frames(375 * 128);
        begin
            int c = 0;
            while (!(dut.u_core.model_ready && !dut.u_core.model_learning) && c < 200000) begin
                @(posedge clk); c++;
            end
            check(c < 200000, "learning completion timeout");
        end
        wait_settled(20000);
        wait_cycles(20);
        expect_reg(16'h0018, 32'd375, "PROGRESS 375 after completion");
        expect_reg(16'h0008, 32'h00000001, "CTRL[5] auto-cleared on completion");
        check(dut.u_core.model_learning == 0, "core learning should be done");
        check(dut.u_core.start_edges == start_edges_base + 2, "auto-clear restarted learning");
        axi_read(16'h000C, rd);
        check(rd[1] === 1'b1, "STATUS.noise_ready set after completion");
        check(rd[2] === 1'b0, "STATUS.noise_learning cleared after completion");
        capture_en = 1;

        // ---------------- E. SPECTRUM scan coherence across swap ------------
        axi_write(16'h0008, 32'h00000080); // soft reset, disabled
        wait_settled(5000);
        out_q.delete(); out_last_q.delete();
        out_seen = 0;
        axi_write(16'h0008, 32'h00000009); // enable + spectrum
        wait_settled(2000);
        wait_cycles(10);
        // Arm snapshot 1 on the 4th hop (first emitting hop)
        // Feed 3 hops (no output), then arm + 4th hop -> snapshot id 1.
        push_frames(3 * 128);
        wait_settled(10000);
        wait_cycles(10);
        check(dut.u_core.model_spec_seq == 0, "unexpected snapshot before arming");
        dut.u_core.spec_arm = 1;
        push_frames(128, 3 * 128);
        begin
            int c = 0;
            while (dut.u_core.model_spec_seq < 1 && c < 20000) begin @(posedge clk); c++; end
            check(c < 20000, "snapshot 1 not emitted");
        end
        wait_settled(5000);
        wait_cycles(5);
        expect_reg(16'h001C, 32'd1, "SPECTRUM_SEQ after snapshot 1");
        expect_reg(16'h3000, 32'd1, "SPECTRUM[0] snapshot 1");
        expect_reg(16'h37FC, 32'd1, "SPECTRUM[511] snapshot 1");

        // Now start a 512-word scan. While scanning, arm snapshot 2 and feed
        // a hop so the snapshot completes mid-scan; the scan must still see
        // only snapshot 1, and SPECTRUM_SEQ must stay 1 until the scan ends.
        begin
            logic [31:0] w512 [0:511];
            logic [31:0] seq_mid;
            int scan_err = 0;
            fork
                begin : scan_proc
                    for (int k = 0; k < 512; k++) begin
                        logic [31:0] v;
                        axi_read(16'h3000 + k * 4, v);
                        w512[k] = v;
                        if (k == 100) begin
                            // snapshot 2 should be in progress/complete now
                            axi_read(16'h001C, seq_mid);
                            if (seq_mid !== 32'd1) begin
                                scan_err = 1;
                                fail($sformatf("SPECTRUM_SEQ changed mid-scan (%0d)", seq_mid));
                            end
                        end
                    end
                end
                begin : swap_proc
                    wait_cycles(30);
                    dut.u_core.spec_arm = 1;
                    push_frames(128, 4 * 128);
                end
            join
            wait_cycles(20);
            for (int k = 0; k < 512; k++) begin
                if (w512[k] !== 32'd1) begin
                    fail($sformatf("torn spectrum read word %0d = %0d (expected 1)", k, w512[k]));
                    break;
                end
            end
            expect_reg(16'h001C, 32'd2, "SPECTRUM_SEQ after deferred swap");
            // Fresh scan now reads snapshot 2
            for (int k = 0; k < 512; k += 127) begin
                expect_reg(16'h3000 + k * 4, 32'd2, $sformatf("SPECTRUM[%0d] snapshot 2", k));
            end
            expect_reg(16'h37FC, 32'd2, "SPECTRUM[511] snapshot 2");
        end

        // ---------------- F. soft reset gating & idempotency ----------------
        // reset then configure, verify two consecutive soft resets equivalent
        axi_write(16'h0008, 32'h00000080);
        wait_settled(5000);
        axi_write(16'h0010, 32'h00002345);
        axi_write(16'h0014, 32'd77);
        axi_write(16'h0024, 32'h00023456);
        // start streaming to have state, then partial hop
        axi_write(16'h0008, 32'h00000001);
        wait_settled(2000);
        wait_cycles(5);
        push_frames(640, 0);
        check_echo(128, 0, "pre-reset stream"); // 5 hops -> 1 output hop
        // partial hop frames (50 frames) sit in the input hop buffer; a soft
        // reset clears them without starting a core call.
        push_frames(50, 640);
        begin
            int c = 0;
            while (dut.in_count != 8'd50 && c < 5000) begin @(posedge clk); c++; end
            check(dut.in_count == 8'd50, "partial hop frames not buffered");
        end
        wait_cycles(20); // idle with data ready but no hop launched
        check(dut.u_core.skid_cnt == 2'd0,
              "core s_axis skid prefetched beats while idle (wrapper drove TVALID before launch)");
        in_q.delete(); // drop unsent frames (none expected)
        axi_write(16'h0008, 32'h00000081); // soft reset with enable=1
        // second soft reset immediately after
        wait_cycles(2);
        axi_write(16'h0008, 32'h00000081);
        wait_settled(10000);
        wait_cycles(10);
        check(dut.in_count == 8'd0, "input buffer not cleared by soft reset");
        check(dut.u_core.skid_cnt == 2'd0,
              "soft reset in idle state prefetched zeros into the core s_axis skid");
        expect_reg(16'h0008, 32'h00000001, "CTRL preserved (bit5 cleared) after resets");
        expect_reg(16'h0010, 32'h00002345, "STRENGTH preserved after resets");
        expect_reg(16'h0014, 32'd77,       "BLOCK preserved after resets");
        expect_reg(16'h0024, 32'h00023456, "COEF preserved after resets");
        expect_reg(16'h0018, 32'd0,        "PROGRESS cleared after resets");
        expect_reg(16'h001C, 32'd0,        "SPECTRUM_SEQ cleared after resets");
        expect_reg(16'h3000, 32'd0,        "SPECTRUM cleared after resets");
        check(dut.u_core.model_ready == 0, "noise ready cleared by soft reset");
        check(dut.u_core.model_err == 0, "error sticky cleared by soft reset");
        check(dut.u_core.frame_idx == 0, "core streaming state cleared by soft reset");
        // After reset with enable=1, stream 5 hops cleanly again (echo).
        out_q.delete(); out_last_q.delete();
        out_seen = 0;
        wait_cycles(20);
        push_frames(640, 2000);
        check_echo(128, 2000, "post-reset stream");
        // stream enable=0 -> tready/tvalid low
        axi_write(16'h0008, 32'h00000000);
        wait_cycles(4);
        check(s_tready === 1'b0, "s_axis_tready low at end");
        check(m_tvalid === 1'b0, "m_axis_tvalid low at end");

        // ---------------- F2. soft reset while hop blocked on output ----------
        axi_write(16'h0008, 32'h00000080); // reset + disable
        wait_settled(10000);
        out_q.delete(); out_last_q.delete();
        out_seen = 0;
        m_tready = 1'b0;
        axi_write(16'h0008, 32'h00000001); // enable
        wait_cycles(5);
        push_frames(5 * 128, 5000); // 4 hops processed; hop4 stalls on output, hop5 fills FIFO
        begin
            int c = 0;
            while ((dut.u_core.cst != 4 || dut.in_count != 8'd128) && c < 20000) begin
                @(posedge clk); c++;
            end
            check(dut.u_core.cst == 4, "core did not reach output write state");
            check(dut.in_count == 8'd128, "hop6 frames did not fill the input FIFO");
        end
        wait_cycles(5);
        check(m_tvalid === 1'b1, "m_axis_tvalid should be held while stalled");
        check(out_seen == 0, "no output handshake expected while stalled");
        // Soft reset: wrapper must drop tvalid, drain/discard the held core
        // output and the buffered hop, and clear state.
        axi_write(16'h0008, 32'h00000081);
        wait_settled(20000);
        wait_cycles(10);
        check(dut.u_core.frame_idx == 0, "core state not cleared after in-flight reset");
        check(out_seen == 0, "discarded output leaked during soft reset");
        expect_reg(16'h0008, 32'h00000001, "CTRL preserved after in-flight reset");
        expect_reg(16'h001C, 32'd0, "SPECTRUM_SEQ cleared after in-flight reset");
        m_tready = 1'b1;
        // wrapper still works after the reset
        out_q.delete(); out_last_q.delete();
        out_seen = 0;
        push_frames(5 * 128, 6000);
        check_echo(2 * 128, 6000, "post-in-flight-reset stream");
        axi_write(16'h0008, 32'h00000000);
        wait_cycles(5);

        // ---------------- H1. idle FIFO must not be swallowed by core ----------
        // Fill a partial hop while the wrapper is idle; the core's s_axis
        // regslice TREADY is high while idle, so the wrapper must keep TVALID
        // low until the hop launches. After completing the hop and three more
        // hops the echo must match frame-for-frame (no duplicate/shift).
        axi_write(16'h0008, 32'h00000080); // reset + disable
        wait_settled(5000);
        out_q.delete(); out_last_q.delete(); out_seen = 0;
        axi_write(16'h0008, 32'h00000001); // enable (no hop until 128 frames)
        wait_settled(2000);
        push_frames(100, 7000);
        begin
            int c = 0;
            while (dut.in_count != 8'd100 && c < 5000) begin @(posedge clk); c++; end
            check(dut.in_count == 8'd100, "H1: partial hop not buffered");
        end
        wait_cycles(40); // idle cycles with FIFO data available
        check(dut.u_core.skid_cnt == 2'd0,
              "H1: core skid swallowed beats while no hop call was launched");
        check(dut.in_count == 8'd100, "H1: FIFO count changed while idle");
        check(out_seen == 0, "H1: unexpected output while idle");
        push_frames(28 + 3 * 128, 7100); // complete hop + 3 more hops
        check_echo(128, 7000, "H1: idle FIFO continuity");
        wait_settled(20000);
        check(dut.u_core.skid_cnt == 2'd0, "H1: skid left dirty after hops");

        // ---------------- H3. soft reset mid-hop (discard) --------------------
        // Soft reset while the core is in the middle of reading a hop: wrapper
        // feeds zero beats to finish the in-flight call (capped at 128 boundary
        // beats), discards the would-be output, and never leaves beats in the
        // core's s_axis skid buffer.
        axi_write(16'h0008, 32'h00000080); // reset + disable
        wait_settled(5000);
        out_q.delete(); out_last_q.delete(); out_seen = 0;
        axi_write(16'h0008, 32'h00000001);
        wait_settled(2000);
        push_frames(3 * 128, 8000); // build up 3 hops (no output yet)
        wait_settled(20000);
        check(out_seen == 0, "H3: unexpected output during build-up");
        push_frames(128, 8384); // 4th hop would emit output hop 0
        begin
            int c = 0;
            while (!(dut.u_core.cst == 2 && dut.u_core.rd_cnt >= 8 &&
                     dut.u_core.rd_cnt < 80) && c < 5000) begin
                @(posedge clk); c++;
            end
            check(dut.u_core.cst == 2 && dut.u_core.rd_cnt >= 8 && dut.u_core.rd_cnt < 80,
                  "H3: did not catch core mid-read");
        end
        in_q.delete();
        axi_write(16'h0008, 32'h00000081); // soft reset + enable, mid-hop
        wait_settled(20000);
        wait_cycles(10);
        check(dut.u_core.frame_idx == 0, "H3: core state not reset after mid-hop discard");
        check(out_seen == 0, "H3: discarded hop output leaked");
        check(dut.u_core.skid_cnt == 2'd0, "H3: zero feed left beats in core skid");
        // Recovery: fresh 4-hop stream must be frame-exact.
        out_q.delete(); out_last_q.delete(); out_seen = 0;
        push_frames(4 * 128, 9000);
        check_echo(128, 9000, "H3: post-discard recovery");
        wait_settled(20000);
        axi_write(16'h0008, 32'h00000000);
        wait_cycles(5);

        // ---------------- G. error sticky bit ----------------
        // Clean start (drains the held hop call from the disabled state).
        axi_write(16'h0008, 32'h00000080);
        wait_settled(5000);
        wait_cycles(5);
        dut.u_core.err_force = 1;
        axi_write(16'h0008, 32'h00000001); // control call latches error
        wait_cycles(20);
        axi_read(16'h000C, rd);
        check(rd[3] === 1'b1, "STATUS.error_sticky not visible");
        dut.u_core.err_force = 0;
        axi_write(16'h0008, 32'h00000001); // another CTRL write / control call
        wait_cycles(20);
        axi_read(16'h000C, rd);
        check(rd[3] === 1'b1, "STATUS.error_sticky should stay sticky");
        axi_write(16'h0008, 32'h00000080); // soft reset clears
        wait_settled(5000);
        wait_cycles(5);
        axi_read(16'h000C, rd);
        check(rd[3] === 1'b0, "STATUS.error_sticky cleared by soft reset");

        wait_cycles(20);
        if (errors == 0) begin
            $display("TEST_PASS");
        end else begin
            $display("TEST_FAIL: %0d error(s)", errors);
        end
        $finish;
    end

    // Global timeout
    initial begin
        #200_000_000;
        $display("TEST_FAIL: global timeout");
        $finish;
    end
endmodule
