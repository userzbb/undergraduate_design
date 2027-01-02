// Behavioral stub of the Vitis HLS `audio_dsp_core` used by the wrapper-level
// contract test bench (scripts/hw-dsp-verify/tb_wrapper.sv).
//
// It models the documented HLS core invocation contract:
//   * ap_ctrl_hs start/done handshake, one call per control/reset/hop
//   * blocking 128-frame s_axis consume per hop, 0 or 128 m_axis frames
//     (hop 4 onward), optional 512-beat m_spec snapshot
//   * CTRL[5] 0->1 start / 1->0 abort learning edge, 375-frame completion
//     with g_prevLearn=0 (auto-clear is the wrapper's job), progress freeze
//   * config inputs latched at ap_start (matches C++ entry snapshot)
//   * output passes through the 4-hop-delayed input, with the first two frames
//     of every hop stamped with latched CTRL / DENOISE_STRENGTH so the wrapper
//     test bench can verify per-hop config capture and ordering.
//
// Test hooks (hierarchical regs, simulation only):
//   force_spec  - emit a 512-beat m_spec snapshot after the next emitted hop
//   spec_base   - first bin value of the next snapshot (increments by 1)
//   force_error - set stat_error_sticky on the next invocation
`timescale 1ns/1ps
module audio_dsp_core (
    input  logic         ap_clk,
    input  logic         ap_rst_n,
    input  logic         ap_start,
    output logic         ap_done,
    output logic         ap_idle,
    output logic         ap_ready,

    input  logic [31:0]  s_axis_TDATA,
    input  logic         s_axis_TVALID,
    output logic         s_axis_TREADY,
    input  logic [3:0]   s_axis_TKEEP,
    input  logic [3:0]   s_axis_TSTRB,
    input  logic         s_axis_TLAST,

    output logic [31:0]  m_axis_TDATA,
    output logic         m_axis_TVALID,
    input  logic         m_axis_TREADY,
    output logic [3:0]   m_axis_TKEEP,
    output logic [3:0]   m_axis_TSTRB,
    output logic         m_axis_TLAST,

    output logic [15:0]  m_spec_TDATA,
    output logic         m_spec_TVALID,
    input  logic         m_spec_TREADY,
    output logic [1:0]   m_spec_TKEEP,
    output logic [1:0]   m_spec_TSTRB,
    output logic         m_spec_TLAST,

    input  logic [4:0]   cfg_ctrl,
    input  logic         cfg_noise_learn,
    input  logic [15:0]  cfg_strength,
    input  logic [159:0] cfg_coef_s0,
    input  logic [159:0] cfg_coef_s1,
    input  logic [159:0] cfg_coef_s2,
    input  logic [159:0] cfg_coef_s3,
    input  logic [159:0] cfg_coef_s4,
    input  logic [159:0] cfg_coef_s5,
    input  logic         cfg_soft_reset,
    input  logic         cfg_hop_valid,
    output logic         stat_noise_ready,
    output logic         stat_noise_learning,
    output logic [8:0]   stat_learn_progress,
    output logic [31:0]  stat_spectrum_seq,
    output logic         stat_error_sticky
);

    localparam int ST_IDLE    = 0;
    localparam int ST_READ_IN = 1;
    localparam int ST_EMIT    = 2;
    localparam int ST_SPEC    = 3;
    localparam int ST_DONE    = 4;

    int          state = ST_IDLE;
    int          in_idx = 0;
    int          out_idx = 0;
    int          spec_idx = 0;
    logic [1:0]  wr_slot = 0;
    logic [1:0]  emit_slot = 0;
    logic [15:0] hop_num = 0;
    logic [4:0]  s_ctrl = 0;
    logic [15:0] s_strength = 0;
    logic        do_spec = 0;

    logic [31:0] inbuf [0:3][0:127];

    // Test hooks.
    logic        force_spec = 1'b0;
    logic [15:0] spec_base = 16'h1000;
    logic        force_error = 1'b0;

    logic        prev_learn = 1'b0;
    logic        learning = 1'b0;
    logic        ready = 1'b0;
    logic [8:0]  progress = 9'd0;
    logic [31:0] seq = 32'd0;
    logic        err_sticky = 1'b0;

    // Port drivers.
    always_comb begin
        ap_idle  = (state == ST_IDLE);
        ap_ready = (state == ST_IDLE);
        ap_done  = (state == ST_DONE);

        s_axis_TREADY = (state == ST_READ_IN);

        m_axis_TVALID = (state == ST_EMIT);
        m_axis_TDATA  = 32'h0;
        if (out_idx == 0)
            m_axis_TDATA = {16'hC0DE, 11'b0, s_ctrl};
        else if (out_idx == 1)
            m_axis_TDATA = {16'hBEEF, s_strength};
        else
            m_axis_TDATA = inbuf[emit_slot][out_idx[6:0]];
        m_axis_TKEEP = 4'hF;
        m_axis_TSTRB = 4'hF;
        m_axis_TLAST = 1'b0; // deliberately wrong: wrapper must regenerate tlast

        m_spec_TVALID = (state == ST_SPEC);
        m_spec_TDATA  = spec_base + spec_idx[15:0];
        m_spec_TKEEP  = 2'b11;
        m_spec_TSTRB  = 2'b11;
        m_spec_TLAST  = (state == ST_SPEC) && (spec_idx == 511);

        stat_noise_ready    = ready;
        stat_noise_learning = learning;
        stat_learn_progress = progress;
        stat_spectrum_seq    = seq;
        stat_error_sticky   = err_sticky;
    end

    always_ff @(posedge ap_clk or negedge ap_rst_n) begin
        if (!ap_rst_n) begin
            state <= ST_IDLE;
            in_idx <= 0;
            out_idx <= 0;
            spec_idx <= 0;
            wr_slot <= 0;
            emit_slot <= 0;
            hop_num <= 0;
            s_ctrl <= 0;
            s_strength <= 0;
            do_spec <= 0;
            prev_learn <= 1'b0;
            learning <= 1'b0;
            ready <= 1'b0;
            progress <= 9'd0;
            seq <= 32'd0;
            err_sticky <= 1'b0;
        end else begin
            case (state)
                ST_IDLE: begin
                    if (ap_start) begin
                        if ($test$plusargs("STUB_DEBUG"))
                            $display("STUB_START t=%0t hop=%0d ctrl=%02x strength=%04x hop_valid=%0b soft=%0b force_spec=%0b",
                                     $time, hop_num, cfg_ctrl, cfg_strength, cfg_hop_valid, cfg_soft_reset, force_spec);
                        s_ctrl <= cfg_ctrl;
                        s_strength <= cfg_strength;
                        if (force_error) err_sticky <= 1'b1;
                        if (cfg_soft_reset) begin
                            wr_slot <= 0;
                            hop_num <= 0;
                            prev_learn <= 1'b0;
                            learning <= 1'b0;
                            ready <= 1'b0;
                            progress <= 9'd0;
                            seq <= 32'd0;
                            err_sticky <= 1'b0;
                            state <= ST_DONE;
                        end else begin
                            // CTRL[5] edge handling (same as HLS core).
                            if (!prev_learn && cfg_noise_learn) begin
                                learning <= 1'b1;
                                ready <= 1'b0;
                                progress <= 9'd0;
                                prev_learn <= 1'b1;
                            end else if (prev_learn && !cfg_noise_learn) begin
                                // Abort: progress freezes at accumulated count.
                                learning <= 1'b0;
                                ready <= 1'b0;
                                prev_learn <= 1'b0;
                            end
                            if (!cfg_hop_valid || !cfg_ctrl[0]) begin
                                state <= ST_DONE;
                            end else begin
                                in_idx <= 0;
                                state <= ST_READ_IN;
                            end
                        end
                    end
                end
                ST_READ_IN: begin
                    if (s_axis_TVALID) begin // TREADY is 1 in this state
                        inbuf[wr_slot][in_idx[6:0]] <= s_axis_TDATA;
                        if (in_idx == 127) begin
                            in_idx <= 0;
                            if (learning) begin
                                if (progress == 9'd374) begin
                                    progress <= 9'd375;
                                    learning <= 1'b0;
                                    ready <= 1'b1;
                                    prev_learn <= 1'b0; // core auto-clear handoff
                                end else begin
                                    progress <= progress + 9'd1;
                                end
                            end
                            hop_num <= hop_num + 16'd1;
                            wr_slot <= wr_slot + 2'd1;
                            if (hop_num >= 16'd3) begin
                                emit_slot <= wr_slot + 2'd1;
                                out_idx <= 0;
                                do_spec <= force_spec && s_ctrl[3];
                                state <= ST_EMIT;
                            end else begin
                                state <= ST_DONE;
                            end
                        end else begin
                            in_idx <= in_idx + 1;
                        end
                    end
                end
                ST_EMIT: begin
                    if (m_axis_TREADY) begin
                        if (out_idx == 127) begin
                            out_idx <= 0;
                            if (do_spec) begin
                                spec_idx <= 0;
                                state <= ST_SPEC;
                            end else begin
                                state <= ST_DONE;
                            end
                        end else begin
                            out_idx <= out_idx + 1;
                        end
                    end
                end
                ST_SPEC: begin
                    if (m_spec_TREADY) begin
                        if (spec_idx == 511) begin
                            spec_idx <= 0;
                            seq <= seq + 32'd1;
                            state <= ST_DONE;
                        end else begin
                            spec_idx <= spec_idx + 1;
                        end
                    end
                end
                ST_DONE: begin
                    state <= ST_IDLE;
                end
                default: state <= ST_IDLE;
            endcase
        end
    end

endmodule
