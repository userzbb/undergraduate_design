// Wrapper-level contract test bench for `audio_dsp_top` (hw-dsp-hls-ip),
// using the behavioral `audio_dsp_core` stub (scripts/hw-dsp-verify/
// stub_audio_dsp_core.sv). Covers:
//   * AXI4-Lite register map, RO/RW, clamps, WSTRB merge, unmapped = 0,
//     CTRL[7] W1P reads 0, CTRL[6] reads 0, read no-side-effects, AW/W
//     ordering, B/R backpressure
//   * AXI4-Stream enable gating, tlast every 128 frames, TVALID/data stable
//     under m_axis backpressure, no loss, reset tready=0, state retained
//     across enable toggles
//   * double soft reset idempotence + config preservation + SPECTRUM_SEQ /
//     progress / error-sticky clear
//   * CTRL[5] learning: 0->1 start, 1->1 no reset, 1->0 abort freezes
//     progress / ready=0, 375-hop completion auto-clear + no restart
//   * SPECTRUM double buffer: 512-word read consistency, old bank retained
//     during new snapshot emission, atomic SEQ/bank swap, mid-scan swap
//     detectable by SEQ re-read
//   * per-hop config capture (strength/CTRL write mid-hop takes effect on
//     the next hop only)
//   * soft reset while an in-flight hop is emitting a 512-beat m_spec
//     snapshot (checks wrapper drains/discards it; deadlocks otherwise)
//
// Prints `CHECK <name> PASS|FAIL detail` lines and a final SUMMARY line.
`timescale 1ns/1ps
module tb_wrapper;

    logic clk = 1'b0;
    always #5 clk = ~clk;
    logic rst_n = 1'b0;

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
    logic [31:0] s_axis_tdata = 0;
    logic        s_axis_tvalid = 0;
    logic        s_axis_tready;
    logic        s_axis_tlast = 0;
    logic [31:0] m_axis_tdata;
    logic        m_axis_tvalid;
    logic        m_axis_tready = 0;
    logic        m_axis_tlast;

    audio_dsp_top dut (
        .s_axi_aclk(clk), .s_axi_aresetn(rst_n),
        .s_axi_awaddr(awaddr), .s_axi_awprot(awprot), .s_axi_awvalid(awvalid),
        .s_axi_awready(awready),
        .s_axi_wdata(wdata), .s_axi_wstrb(wstrb), .s_axi_wvalid(wvalid),
        .s_axi_wready(wready),
        .s_axi_bresp(bresp), .s_axi_bvalid(bvalid), .s_axi_bready(bready),
        .s_axi_araddr(araddr), .s_axi_arprot(arprot), .s_axi_arvalid(arvalid),
        .s_axi_arready(arready),
        .s_axi_rdata(rdata), .s_axi_rresp(rresp), .s_axi_rvalid(rvalid),
        .s_axi_rready(rready),
        .s_axis_tdata(s_axis_tdata), .s_axis_tvalid(s_axis_tvalid),
        .s_axis_tready(s_axis_tready), .s_axis_tlast(s_axis_tlast),
        .m_axis_tdata(m_axis_tdata), .m_axis_tvalid(m_axis_tvalid),
        .m_axis_tready(m_axis_tready), .m_axis_tlast(m_axis_tlast)
    );

    // ------------------------------------------------------------------
    // Output monitor (tlast / TVALID stability / captured words)
    // ------------------------------------------------------------------
    localparam int MAXOUT = 80000;
    logic [31:0] out_data [0:MAXOUT-1];
    logic        out_last [0:MAXOUT-1];
    int          out_count = 0;
    int          tlast_err = 0;
    int          stab_err = 0;
    logic        mon_clr = 0;
    logic        wait_flag = 0;
    logic [31:0] wait_data = 0;
    logic        wait_last = 0;

    always @(posedge clk) begin
        if (!rst_n || mon_clr) begin
            out_count <= 0;
            wait_flag <= 0;
        end else begin
            if (m_axis_tvalid && !m_axis_tready) begin
                if (wait_flag && (m_axis_tdata !== wait_data || m_axis_tlast !== wait_last))
                    stab_err <= stab_err + 1;
                wait_flag <= 1'b1;
                wait_data <= m_axis_tdata;
                wait_last <= m_axis_tlast;
            end else if (m_axis_tvalid && m_axis_tready) begin
                if (wait_flag && (m_axis_tdata !== wait_data || m_axis_tlast !== wait_last))
                    stab_err <= stab_err + 1;
                wait_flag <= 1'b0;
                if (out_count < MAXOUT) begin
                    out_data[out_count] <= m_axis_tdata;
                    out_last[out_count] <= m_axis_tlast;
                end
                if (m_axis_tlast !== ((out_count % 128) == 127))
                    tlast_err <= tlast_err + 1;
                out_count <= out_count + 1;
            end else begin
                if (wait_flag) stab_err <= stab_err + 1; // valid dropped without handshake
                wait_flag <= 1'b0;
            end
        end
    end

    // ------------------------------------------------------------------
    // Check helpers
    // ------------------------------------------------------------------
    int n_pass = 0;
    int n_fail = 0;

    task automatic check(input string name, input bit cond, input string detail = "");
        if (cond) begin
            n_pass++;
            $display("CHECK %s PASS %s", name, detail);
        end else begin
            n_fail++;
            $display("CHECK %s FAIL %s", name, detail);
        end
    endtask

    // ------------------------------------------------------------------
    // AXI4-Lite tasks
    // ------------------------------------------------------------------
    task automatic axil_write(input [15:0] addr, input [31:0] data, input [3:0] strb);
        bit aw_done, w_done;
        @(negedge clk);
        awaddr = addr; awvalid = 1'b1;
        wdata = data; wstrb = strb; wvalid = 1'b1;
        bready = 1'b1;
        aw_done = 0; w_done = 0;
        while (!(aw_done && w_done)) begin
            @(posedge clk);
            if (awvalid && awready) aw_done = 1;
            if (wvalid && wready) w_done = 1;
            @(negedge clk);
            if (aw_done) awvalid = 1'b0;
            if (w_done) wvalid = 1'b0;
        end
        while (!bvalid) @(posedge clk);
        @(posedge clk);
        @(negedge clk);
        bready = 1'b0;
    endtask

    task automatic axil_read(input [15:0] addr, output [31:0] data);
        @(negedge clk);
        araddr = addr; arvalid = 1'b1; rready = 1'b1;
        do @(posedge clk); while (!(arvalid && arready));
        @(negedge clk);
        arvalid = 1'b0;
        do @(posedge clk); while (!rvalid);
        data = rdata;
        @(negedge clk);
        rready = 1'b0;
    endtask

    task automatic write_w_first(input [15:0] addr, input [31:0] data, input [3:0] strb);
        @(negedge clk);
        wdata = data; wstrb = strb; wvalid = 1'b1; bready = 1'b1;
        do @(posedge clk); while (!(wvalid && wready));
        @(negedge clk);
        wvalid = 1'b0;
        repeat (3) @(negedge clk);
        awaddr = addr; awvalid = 1'b1;
        do @(posedge clk); while (!(awvalid && awready));
        @(negedge clk);
        awvalid = 1'b0;
        while (!bvalid) @(posedge clk);
        @(posedge clk);
        @(negedge clk);
        bready = 1'b0;
    endtask

    task automatic write_bready_backpressure(input [15:0] addr, input [31:0] data,
                                             input [3:0] strb, output bit ok);
        bit aw_done, w_done;
        ok = 1'b1;
        @(negedge clk);
        awaddr = addr; awvalid = 1'b1;
        wdata = data; wstrb = strb; wvalid = 1'b1;
        bready = 1'b0;
        aw_done = 0; w_done = 0;
        while (!(aw_done && w_done)) begin
            @(posedge clk);
            if (awvalid && awready) aw_done = 1;
            if (wvalid && wready) w_done = 1;
            @(negedge clk);
            if (aw_done) awvalid = 1'b0;
            if (w_done) wvalid = 1'b0;
        end
        begin : wait_b
            int c;
            c = 0;
            while (!bvalid && c < 50) begin @(posedge clk); c++; end
            if (!bvalid) ok = 1'b0;
        end
        repeat (5) begin
            @(posedge clk);
            if (!bvalid) ok = 1'b0;
            if (awready || wready) ok = 1'b0;
        end
        @(negedge clk);
        bready = 1'b1;
        @(posedge clk);
        @(negedge clk);
        bready = 1'b0;
    endtask

    task automatic read_rready_backpressure(input [15:0] addr, output [31:0] data,
                                            output bit ok);
        ok = 1'b1;
        @(negedge clk);
        araddr = addr; arvalid = 1'b1; rready = 1'b0;
        do @(posedge clk); while (!(arvalid && arready));
        @(negedge clk);
        arvalid = 1'b0;
        begin : wait_r
            int c;
            c = 0;
            while (!rvalid && c < 50) begin @(posedge clk); c++; end
            if (!rvalid) ok = 1'b0;
        end
        data = rdata;
        repeat (5) begin
            @(posedge clk);
            if (!rvalid || rdata !== data) ok = 1'b0;
        end
        @(negedge clk);
        rready = 1'b1;
        @(posedge clk);
        @(negedge clk);
        rready = 1'b0;
    endtask

    // ------------------------------------------------------------------
    // Stream helpers
    // ------------------------------------------------------------------
    task automatic clear_mon();
        @(negedge clk);
        mon_clr = 1'b1;
        @(posedge clk);
        @(negedge clk);
        mon_clr = 1'b0;
        tlast_err = 0;
        stab_err = 0;
    endtask

    task automatic send_frames(input int n, input int base);
        int sent;
        sent = 0;
        @(negedge clk);
        while (sent < n) begin
            s_axis_tvalid = 1'b1;
            s_axis_tdata = base + sent;
            s_axis_tlast = (((sent % 128) == 127) ? 1'b1 : 1'b0);
            @(posedge clk);
            if (s_axis_tready) sent = sent + 1;
            @(negedge clk);
        end
        s_axis_tvalid = 1'b0;
        s_axis_tlast = 1'b0;
    endtask

    task automatic wait_out(input int target, input int max_cycles, output bit ok);
        int c;
        c = 0;
        while (out_count < target && c < max_cycles) begin
            @(posedge clk);
            c = c + 1;
        end
        ok = (out_count >= target);
    endtask

    task automatic reset_dut();
        s_axis_tvalid = 1'b0;
        s_axis_tlast = 1'b0;
        awvalid = 1'b0; wvalid = 1'b0; bready = 1'b0;
        arvalid = 1'b0; rready = 1'b0;
        m_axis_tready = 1'b0;
        mon_clr = 1'b0;
        @(negedge clk);
        rst_n = 1'b0;
        dut.u_core.force_spec = 1'b0;
        dut.u_core.force_error = 1'b0;
        dut.u_core.spec_base = 16'h1000;
        repeat (6) @(posedge clk);
        @(negedge clk);
        rst_n = 1'b1;
        repeat (4) @(posedge clk);
        @(negedge clk);
    endtask

    task automatic wait_soft_reset(output bit ok);
        int c;
        ok = 1'b0;
        @(posedge clk);
        for (c = 0; c < 5000; c = c + 1) begin
            if (!dut.soft_reset_req) begin
                ok = 1'b1;
                break;
            end
            @(posedge clk);
        end
    endtask

    task automatic poll_reg(input [15:0] addr, input [31:0] exp_val,
                            input int max_tries, output bit ok);
        logic [31:0] d;
        ok = 1'b0;
        for (int i = 0; i < max_tries; i = i + 1) begin
            axil_read(addr, d);
            if (d === exp_val) begin
                ok = 1'b1;
                break;
            end
        end
    endtask

    task automatic poll_status_mask(input [31:0] mask, input [31:0] exp_val,
                                    input int max_tries, output bit ok);
        logic [31:0] d;
        ok = 1'b0;
        for (int i = 0; i < max_tries; i = i + 1) begin
            axil_read(16'h000C, d);
            if ((d & mask) === exp_val) begin
                ok = 1'b1;
                break;
            end
        end
    endtask

    // ------------------------------------------------------------------
    // Test 1: AXI4-Lite register map / WSTRB / ordering / backpressure
    // ------------------------------------------------------------------
    task automatic test_regs();
        logic [31:0] d;
        bit ok;
        $display("--- TEST regs_axil ---");
        reset_dut();

        axil_read(16'h0000, d); check("regs.id", d === 32'h48574453, $sformatf("got=%08x", d));
        axil_read(16'h0004, d); check("regs.version", d === 32'h00010000, $sformatf("got=%08x", d));
        axil_read(16'h0008, d); check("regs.ctrl_reset", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h000C, d); check("regs.status_reset", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h0010, d); check("regs.strength_reset", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h0014, d); check("regs.block_reset_240", d === 32'd240, $sformatf("got=%0d", d));
        axil_read(16'h0018, d); check("regs.progress_reset", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h001C, d); check("regs.spectrum_seq_reset", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h0098, d); check("regs.capabilities_0", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h009C, d); check("regs.reserved_9c_0", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h0020, d); check("regs.coef0_identity", d === 32'h00800000, $sformatf("got=%08x", d));
        axil_read(16'h0024, d); check("regs.coef1_zero", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h0094, d); check("regs.coef29_zero", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h0020, d); // repeat: read has no side effect
        axil_read(16'h0020, d); check("regs.read_no_side_effect", d === 32'h00800000);
        axil_read(16'h3000, d); check("regs.spectrum_before_seq_zero", d === 32'h0);
        axil_read(16'h37FC, d); check("regs.spectrum_last_before_seq_zero", d === 32'h0);
        axil_read(16'h2000, d); check("regs.unmapped_read_2000", d === 32'h0);
        axil_read(16'hFFFC, d); check("regs.unmapped_read_fffc", d === 32'h0);

        axil_write(16'h0000, 32'hDEADBEEF, 4'hF);
        axil_read(16'h0000, d); check("regs.id_ro", d === 32'h48574453);
        axil_write(16'h2000, 32'hDEADBEEF, 4'hF);
        axil_read(16'h2000, d); check("regs.unmapped_write_ignored", d === 32'h0);
        axil_write(16'h009C, 32'hFFFFFFFF, 4'hF);
        axil_read(16'h009C, d); check("regs.reserved_9c_write_ignored", d === 32'h0);

        // WSTRB merge + clamp on DENOISE_STRENGTH.
        axil_write(16'h0010, 32'h00000102, 4'hF);
        axil_write(16'h0010, 32'h000000AA, 4'b0001);
        axil_read(16'h0010, d); check("regs.strength_wstrb_merge", d === 32'h1AA, $sformatf("got=%0d", d));
        axil_write(16'h0010, 32'hFFFFFFFF, 4'hF);
        axil_read(16'h0010, d); check("regs.strength_clamp_ffffffff", d === 32'd32768, $sformatf("got=%0d", d));
        axil_write(16'h0010, 32'h00008001, 4'hF);
        axil_read(16'h0010, d); check("regs.strength_clamp_8001", d === 32'd32768, $sformatf("got=%0d", d));
        axil_write(16'h0010, 32'h00008000, 4'hF);
        axil_read(16'h0010, d); check("regs.strength_32768_ok", d === 32'd32768, $sformatf("got=%0d", d));
        axil_write(16'h0010, 32'h00001234, 4'hF);
        axil_read(16'h0010, d); check("regs.strength_rw", d === 32'h1234, $sformatf("got=%0d", d));

        // BLOCK_FRAMES clamp 1..240.
        axil_write(16'h0014, 32'd0, 4'hF);
        axil_read(16'h0014, d); check("regs.block_clamp_0_to_1", d === 32'd1, $sformatf("got=%0d", d));
        axil_write(16'h0014, 32'd241, 4'hF);
        axil_read(16'h0014, d); check("regs.block_clamp_241_to_240", d === 32'd240, $sformatf("got=%0d", d));
        axil_write(16'h0014, 32'hFFFFFFFF, 4'hF);
        axil_read(16'h0014, d); check("regs.block_clamp_max", d === 32'd240, $sformatf("got=%0d", d));
        axil_write(16'h0014, 32'd100, 4'hF);
        axil_read(16'h0014, d); check("regs.block_rw", d === 32'd100, $sformatf("got=%0d", d));

        // BIQUAD_COEF sign extension and WSTRB merge.
        axil_write(16'h0020, 32'hFFFFFFFF, 4'hF);
        axil_read(16'h0020, d); check("regs.coef_sign_extend", d === 32'hFFFFFFFF, $sformatf("got=%08x", d));
        axil_write(16'h0020, 32'h00000012, 4'b0001);
        axil_read(16'h0020, d); check("regs.coef_wstrb_merge", d === 32'hFFFFFF12, $sformatf("got=%08x", d));

        // CTRL reserved bits / WSTRB / W1P.
        axil_write(16'h0008, 32'h0000000E, 4'hF);
        axil_read(16'h0008, d); check("regs.ctrl_rw", d === 32'h0E, $sformatf("got=%08x", d));
        axil_write(16'h0008, 32'h00000000, 4'b0000);
        axil_read(16'h0008, d); check("regs.ctrl_wstrb_zero_no_change", d === 32'h0E, $sformatf("got=%08x", d));
        axil_write(16'h0008, 32'hFFFFFF00, 4'b0010);
        axil_read(16'h0008, d); check("regs.ctrl_reserved_byte_ignored", d === 32'h0E, $sformatf("got=%08x", d));
        axil_write(16'h0008, 32'h00000040, 4'hF);
        axil_read(16'h0008, d); check("regs.ctrl_bit6_reads_0", d === 32'h0, $sformatf("got=%08x", d));
        axil_write(16'h0008, 32'h00000084, 4'hF); // bit7 W1P + bit2 denoise, enable=0
        axil_read(16'h0008, d); check("regs.ctrl_bit7_w1p_reads_0", d === 32'h04, $sformatf("got=%08x", d));
        wait_soft_reset(ok);
        check("regs.ctrl_softreset_call_done", ok);
        axil_read(16'h0008, d); check("regs.ctrl_preserved_after_softreset", d === 32'h04, $sformatf("got=%08x", d));

        // AW/W ordering + backpressure.
        write_w_first(16'h0010, 32'h00000111, 4'hF);
        axil_read(16'h0010, d); check("regs.aw_w_order_w_first", d === 32'h111, $sformatf("got=%0d", d));
        write_bready_backpressure(16'h0010, 32'h00000222, 4'hF, ok);
        axil_read(16'h0010, d); check("regs.bready_backpressure", ok && d === 32'h222, $sformatf("ok=%0d got=%0d", ok, d));
        read_rready_backpressure(16'h0000, d, ok);
        check("regs.rready_backpressure", ok && d === 32'h48574453, $sformatf("ok=%0d got=%08x", ok, d));
    endtask

    // ------------------------------------------------------------------
    // Test 2: AXI4-Stream gating, tlast, backpressure, reset
    // ------------------------------------------------------------------
    task automatic test_stream();
        bit ok;
        logic [31:0] d;
        $display("--- TEST stream_axis ---");
        reset_dut();
        check("stream.disabled_tready0", s_axis_tready === 1'b0);
        check("stream.disabled_mvalid0", m_axis_tvalid === 1'b0);

        axil_write(16'h0008, 32'h1, 4'hF);
        m_axis_tready = 1'b1;
        clear_mon();
        send_frames(4 * 128, 32'h1000);
        wait_out(128, 20000, ok);
        check("stream.first_output_after_4_hops", ok && out_count == 128, $sformatf("out=%0d", out_count));
        check("stream.tlast_first_hop", tlast_err == 0, $sformatf("err=%0d", tlast_err));
        check("stream.tvalid_stable_hop0", stab_err == 0, $sformatf("err=%0d", stab_err));
        begin : chk_pass0
            bit data_ok;
            data_ok = 1;
            for (int i = 2; i < 128; i++)
                if (out_data[i] !== (32'h1000 + i)) data_ok = 0;
            check("stream.passthrough_hop0", data_ok);
        end

        // Disable: s_axis_tready=0, no consume, state retained.
        axil_write(16'h0008, 32'h0, 4'hF);
        @(posedge clk);
        check("stream.disabled_after_disable_tready0", s_axis_tready === 1'b0);
        @(negedge clk);
        s_axis_tvalid = 1'b1; s_axis_tdata = 32'hDEAD0000;
        ok = 1;
        repeat (5) begin @(posedge clk); if (s_axis_tready) ok = 0; end
        @(negedge clk);
        s_axis_tvalid = 1'b0;
        check("stream.disabled_no_consume", ok && out_count == 128, $sformatf("out=%0d", out_count));

        // Re-enable: state retained (4 more hops -> 5 output hops = 640 total).
        axil_write(16'h0008, 32'h1, 4'hF);
        send_frames(4 * 128, 32'h1000 + 4 * 128);
        wait_out(640, 20000, ok);
        check("stream.resume_total_640", ok && out_count == 640, $sformatf("ok=%0d out=%0d", ok, out_count));
        check("stream.tlast_all_640", tlast_err == 0, $sformatf("err=%0d", tlast_err));
        begin : chk_pass_all
            bit all_ok;
            all_ok = 1;
            for (int k = 0; k < 5; k++)
                for (int i = 2; i < 128; i++)
                    if (out_data[128 * k + i] !== (32'h1000 + 128 * k + i)) all_ok = 0;
            check("stream.data_order_640", all_ok);
        end

        // Backpressure: hold m_axis_tready low for 1500 cycles, then toggle.
        reset_dut();
        axil_write(16'h0008, 32'h1, 4'hF);
        m_axis_tready = 1'b0;
        clear_mon();
        fork
            send_frames(4 * 128, 32'h2000);
            begin : bp_ctl
                int c;
                c = 0;
                while (!m_axis_tvalid && c < 20000) begin @(posedge clk); c = c + 1; end
                repeat (1500) @(posedge clk);
                check("stream.bp_valid_held_1500", m_axis_tvalid === 1'b1 && out_count == 0,
                      $sformatf("valid=%0d out=%0d", m_axis_tvalid, out_count));
                for (int i = 0; i < 600 && out_count < 128; i = i + 1) begin
                    @(negedge clk);
                    m_axis_tready = ((i % 3) != 0) ? 1'b1 : 1'b0;
                    @(posedge clk);
                end
                @(negedge clk);
                m_axis_tready = 1'b1;
            end
        join
        wait_out(128, 20000, ok);
        check("stream.bp_no_loss_tlast_stable", ok && out_count == 128 && tlast_err == 0 && stab_err == 0,
              $sformatf("ok=%0d out=%0d tlast=%0d stab=%0d", ok, out_count, tlast_err, stab_err));
        begin : chk_bp_data
            bit data_ok;
            data_ok = 1;
            for (int i = 2; i < 128; i++)
                if (out_data[i] !== (32'h2000 + i)) data_ok = 0;
            check("stream.bp_data_preserved", data_ok);
        end

        // Reset during idle/stream: tready/tvalid go 0 and registers reset.
        @(negedge clk);
        rst_n = 1'b0;
        repeat (3) @(posedge clk);
        check("stream.reset_tready0_mvalid0", s_axis_tready === 1'b0 && m_axis_tvalid === 1'b0);
        @(negedge clk);
        rst_n = 1'b1;
        repeat (3) @(posedge clk);
        axil_read(16'h0008, d); check("stream.reset_clears_ctrl", d === 32'h0, $sformatf("got=%08x", d));
        axil_read(16'h0010, d); check("stream.reset_clears_strength", d === 32'h0, $sformatf("got=%08x", d));
        check("stream.reset_tready0_after_release_disabled", s_axis_tready === 1'b0);
    endtask

    // ------------------------------------------------------------------
    // Test 3: double soft reset idempotence + config preservation
    // ------------------------------------------------------------------
    logic [31:0] savedA [0:2047];

    task automatic test_soft_reset();
        bit ok;
        logic [31:0] d;
        int base_count;
        $display("--- TEST soft_reset_preserve ---");
        reset_dut();
        axil_write(16'h0010, 32'd12345, 4'hF);
        axil_write(16'h0014, 32'd123, 4'hF);
        axil_write(16'h0020, 32'h00400000, 4'hF); // 0.5
        axil_write(16'h0024, 32'hFFFFF000, 4'hF); // negative b1
        axil_write(16'h0094, 32'h00012345, 4'hF); // last coef
        axil_write(16'h0008, 32'h0000001D, 4'hF); // enable|denoise|spectrum|biquad
        axil_read(16'h0010, d); check("srst.strength_cfg", d === 32'd12345);
        axil_read(16'h0014, d); check("srst.block_cfg", d === 32'd123);
        axil_read(16'h0020, d); check("srst.coef0_cfg", d === 32'h00400000);
        axil_read(16'h0024, d); check("srst.coef1_cfg", d === 32'hFFFFF000, $sformatf("got=%08x", d));
        axil_read(16'h0094, d); check("srst.coef29_cfg", d === 32'h00012345);
        axil_read(16'h0008, d); check("srst.ctrl_cfg", d === 32'h1D, $sformatf("got=%08x", d));

        m_axis_tready = 1'b1;
        clear_mon();
        dut.u_core.spec_base = 16'h6000;
        dut.u_core.force_spec = 1'b1;
        send_frames(8 * 128, 32'h4000);
        wait_out(640, 40000, ok);
        check("srst.run1_outputs_640", ok && out_count == 640, $sformatf("ok=%0d out=%0d", ok, out_count));
        poll_status_mask(32'h0, 32'h0, 10, ok);
        begin : save_a
            for (int i = 0; i < 640; i++) savedA[i] = out_data[i];
        end
        axil_read(16'h001C, d); check("srst.seq_nonzero_before_reset", d != 0, $sformatf("seq=%0d", d));

        // Two consecutive soft resets (with preserved mode bits written back).
        axil_write(16'h0008, 32'h0000009D, 4'hF);
        wait_soft_reset(ok);
        check("srst.reset1_done", ok);
        axil_write(16'h0008, 32'h0000009D, 4'hF);
        wait_soft_reset(ok);
        check("srst.reset2_done", ok);

        // Config preserved, state cleared.
        axil_read(16'h0008, d); check("srst.ctrl_preserved", d === 32'h1D, $sformatf("got=%08x", d));
        axil_read(16'h0010, d); check("srst.strength_preserved", d === 32'd12345, $sformatf("got=%0d", d));
        axil_read(16'h0014, d); check("srst.block_preserved", d === 32'd123, $sformatf("got=%0d", d));
        axil_read(16'h0020, d); check("srst.coef0_preserved", d === 32'h00400000, $sformatf("got=%08x", d));
        axil_read(16'h0024, d); check("srst.coef1_preserved", d === 32'hFFFFF000, $sformatf("got=%08x", d));
        axil_read(16'h0094, d); check("srst.coef29_preserved", d === 32'h00012345, $sformatf("got=%08x", d));
        axil_read(16'h001C, d); check("srst.seq_cleared", d === 32'h0, $sformatf("got=%0d", d));
        axil_read(16'h0018, d); check("srst.progress_cleared", d === 32'h0, $sformatf("got=%0d", d));
        axil_read(16'h000C, d); check("srst.status_noise_cleared", (d & 32'hE) === 0, $sformatf("got=%08x", d));

        // Rerun identical input: output must be bit-identical.
        clear_mon();
        send_frames(8 * 128, 32'h4000);
        wait_out(640, 40000, ok);
        check("srst.run2_outputs_640", ok && out_count == 640, $sformatf("ok=%0d out=%0d", ok, out_count));
        begin : compare_a
            bit same;
            same = 1;
            for (int i = 0; i < 640; i++)
                if (out_data[i] !== savedA[i]) same = 0;
            check("srst.rerun_bit_identical", same);
        end
        dut.u_core.force_spec = 1'b0;
    endtask

    // ------------------------------------------------------------------
    // Test 4: CTRL[5] noise learning semantics (start / 1->1 / abort /
    // completion auto-clear at 375 hops)
    // ------------------------------------------------------------------
    task automatic test_learning();
        bit ok;
        logic [31:0] d;
        $display("--- TEST noise_learning ---");
        reset_dut();
        m_axis_tready = 1'b1;
        clear_mon();
        axil_write(16'h0008, 32'h00000021, 4'hF); // enable | noise_learn
        poll_status_mask(32'h06, 32'h04, 200, ok);
        check("learn.start_learning_status", ok, $sformatf("status ok=%0d", ok));
        axil_read(16'h0018, d); check("learn.start_progress_0", d === 32'd0, $sformatf("got=%0d", d));

        send_frames(128, 32'h5000);
        poll_reg(16'h0018, 32'd1, 2000, ok);
        check("learn.progress_1", ok);
        axil_read(16'h000C, d); check("learn.status_learning_1", (d & 32'h06) === 32'h04, $sformatf("status=%08x", d));

        send_frames(128, 32'h5000 + 128);
        poll_reg(16'h0018, 32'd2, 2000, ok);
        check("learn.progress_2", ok);

        // CTRL[5] 1->1 write must not reset progress/restart learning.
        axil_write(16'h0008, 32'h00000021, 4'hF);
        repeat (80) @(posedge clk);
        axil_read(16'h0018, d); check("learn.1to1_progress_stays_2", d === 32'd2, $sformatf("got=%0d", d));
        axil_read(16'h000C, d); check("learn.1to1_still_learning", (d & 32'h06) === 32'h04, $sformatf("status=%08x", d));

        send_frames(128, 32'h5000 + 256);
        poll_reg(16'h0018, 32'd3, 2000, ok);
        check("learn.progress_3", ok);

        // CTRL[5] 1->0 abort: progress freezes at 3, noise_ready=0.
        axil_write(16'h0008, 32'h00000001, 4'hF);
        repeat (80) @(posedge clk);
        axil_read(16'h0018, d); check("learn.abort_progress_frozen_3", d === 32'd3, $sformatf("got=%0d", d));
        axil_read(16'h000C, d); check("learn.abort_status_ready0_learn0", (d & 32'h06) === 32'h0, $sformatf("status=%08x", d));
        axil_read(16'h0008, d); check("learn.abort_ctrl5_reads_0", d[5] === 1'b0, $sformatf("ctrl=%08x", d));
        send_frames(128, 32'h5000 + 384);
        repeat (300) @(posedge clk);
        axil_read(16'h0018, d); check("learn.abort_no_further_accum", d === 32'd3, $sformatf("got=%0d", d));

        // Start fresh, complete 375 hops; wrapper auto-clears CTRL[5].
        axil_write(16'h0008, 32'h00000021, 4'hF);
        repeat (80) @(posedge clk);
        axil_read(16'h0018, d); check("learn.restart_progress_0", d === 32'd0, $sformatf("got=%0d", d));
        clear_mon();
        send_frames(375 * 128, 32'h6000);
        poll_status_mask(32'h07, 32'h03, 20000, ok); // stream_active + noise_ready, learning=0
        check("learn.complete_ready_progress375", ok, $sformatf("ok=%0d", ok));
        axil_read(16'h0018, d); check("learn.complete_progress_375", d === 32'd375, $sformatf("got=%0d", d));
        axil_read(16'h000C, d); check("learn.complete_learning_0", ((d & 32'h06) === 32'h02), $sformatf("status=%08x", d));
        axil_read(16'h0008, d); check("learn.complete_ctrl5_autoclear", d[5] === 1'b0, $sformatf("ctrl=%08x", d));

        // One more hop: wrapper must have driven cfg_noise_learn=0 at launch,
        // so the core does not restart a new learning session.
        send_frames(128, 32'h6000 + 375 * 128);
        repeat (600) @(posedge clk);
        axil_read(16'h0018, d); check("learn.no_restart_progress_375", d === 32'd375, $sformatf("got=%0d", d));
        axil_read(16'h000C, d); check("learn.no_restart_ready1", (d & 32'h06) === 32'h02, $sformatf("status=%08x", d));

        // Soft reset clears progress/ready and error sticky.
        dut.u_core.force_error = 1'b1;
        send_frames(128, 32'h6000 + 376 * 128);
        repeat (400) @(posedge clk);
        axil_read(16'h000C, d); check("learn.error_sticky_set", d[3] === 1'b1, $sformatf("status=%08x", d));
        dut.u_core.force_error = 1'b0;
        axil_write(16'h0008, 32'h00000081, 4'hF); // soft reset | enable
        wait_soft_reset(ok);
        check("learn.softreset_done", ok);
        axil_read(16'h0018, d); check("learn.softreset_clears_progress", d === 32'd0, $sformatf("got=%0d", d));
        axil_read(16'h000C, d); check("learn.softreset_clears_error_ready", (d & 32'h0E) === 32'h0, $sformatf("status=%08x", d));
    endtask

    // ------------------------------------------------------------------
    // Test 5: SPECTRUM double-buffer read consistency / SEQ atomicity
    // ------------------------------------------------------------------
    task automatic test_spectrum();
        bit ok;
        logic [31:0] d;
        logic [31:0] specA [0:511];
        logic [31:0] scan  [0:511];
        int s1, s2;
        $display("--- TEST spectrum_double_buffer ---");
        reset_dut();
        axil_write(16'h0008, 32'h00000009, 4'hF); // enable | spectrum
        m_axis_tready = 1'b1;
        clear_mon();
        dut.u_core.spec_base = 16'h1000;
        dut.u_core.force_spec = 1'b1;
        send_frames(4 * 128, 32'h1000);
        poll_reg(16'h001C, 32'd1, 2000, ok);
        check("spec.seq_1_after_first_snapshot", ok);
        wait_out(128, 20000, ok);
        check("spec.first_outputs_128", ok && out_count == 128);
        begin : read_specA
            bit a_ok;
            a_ok = 1;
            for (int i = 0; i < 512; i++) begin
                axil_read(16'h3000 + i * 4, d);
                specA[i] = d;
                if (d !== (32'h1000 + i)) a_ok = 0;
            end
            check("spec.read_512_bins_pattern_A", a_ok);
        end
        axil_read(16'h001C, d); check("spec.seq_stable_after_full_read", d === 32'd1, $sformatf("got=%0d", d));

        // New snapshot emission: old bank must stay readable until the 512th
        // beat swaps the bank and increments SEQ.
        dut.u_core.spec_base = 16'h2000;
        dut.u_core.force_spec = 1'b1;
        send_frames(128, 32'h1000 + 128);
        begin : mid_spec_check
            int c;
            c = 0;
            while (!(dut.u_core.m_spec_TVALID && (dut.u_core.spec_idx >= 9'd100)) && c < 20000) begin
                @(posedge clk); c = c + 1;
            end
            axil_read(16'h001C, d);
            check("spec.seq_still_1_mid_snapshot", d === 32'd1, $sformatf("got=%0d", d));
            axil_read(16'h3000 + 10 * 4, d);
            check("spec.old_bank_retained_mid_snapshot", d === (32'h1000 + 10), $sformatf("got=%08x", d));
            axil_read(16'h3000 + 511 * 4, d);
            check("spec.old_bank_last_word_retained", d === (32'h1000 + 511), $sformatf("got=%08x", d));
        end
        poll_reg(16'h001C, 32'd2, 2000, ok);
        check("spec.seq_2_after_second_snapshot", ok);
        begin : read_specB
            bit b_ok;
            b_ok = 1;
            for (int i = 0; i < 512; i++) begin
                axil_read(16'h3000 + i * 4, d);
                if (d !== (32'h2000 + i)) b_ok = 0;
            end
            check("spec.read_512_bins_pattern_B", b_ok);
        end

        // Mid-scan swap: start a 512-word scan while a new snapshot is being
        // emitted. The scan may mix old/new bank words; the SEQ read before
        // and after must differ so software can detect and reread.
        dut.u_core.spec_base = 16'h3000;
        dut.u_core.force_spec = 1'b1;
        send_frames(128, 32'h1000 + 256);
        begin : mid_scan
            logic [31:0] tmp;
            axil_read(16'h001C, d); s1 = d;
            for (int i = 0; i < 512; i++) begin
                axil_read(16'h3000 + i * 4, tmp);
                scan[i] = tmp;
            end
            axil_read(16'h001C, d); s2 = d;
        end
        check("spec.mid_scan_seq_changed", (s1 == 2) && (s2 == 3), $sformatf("s1=%0d s2=%0d", s1, s2));
        begin : scan_mix
            bit each_ok, all_old, all_new, saw_old, saw_new;
            each_ok = 1; saw_old = 0; saw_new = 0; all_old = 1; all_new = 1;
            for (int i = 0; i < 512; i++) begin
                if (scan[i] === (32'h2000 + i)) begin saw_old = 1; all_new = 0; end
                else if (scan[i] === (32'h3000 + i)) begin saw_new = 1; all_old = 0; end
                else begin each_ok = 0; all_old = 0; all_new = 0; end
            end
            check("spec.mid_scan_each_word_from_a_bank", each_ok,
                  $sformatf("saw_old=%0d saw_new=%0d", saw_old, saw_new));
            // Wrapper defers snapshot publication while a 512-word scan is
            // open, so a scan must be a single coherent snapshot (no tearing).
            check("spec.mid_scan_no_tearing", all_old || all_new,
                  $sformatf("all_old=%0d all_new=%0d saw_old=%0d saw_new=%0d",
                            all_old, all_new, saw_old, saw_new));
        end
        // Software reread after SEQ=3 must be a single consistent snapshot.
        begin : reread_after_swap
            bit c_ok;
            c_ok = 1;
            for (int i = 0; i < 512; i++) begin
                axil_read(16'h3000 + i * 4, d);
                if (d !== (32'h3000 + i)) c_ok = 0;
            end
            check("spec.reread_after_swap_consistent", c_ok);
        end
        axil_read(16'h001C, d); check("spec.final_seq_3", d === 32'd3, $sformatf("got=%0d", d));
        dut.u_core.force_spec = 1'b0;
    endtask

    // ------------------------------------------------------------------
    // Test 6: per-hop config capture (mid-hop write applies next hop)
    // ------------------------------------------------------------------
    task automatic test_config_atomic();
        bit ok;
        logic [31:0] d;
        logic [31:0] exp_ctrl, exp_strength;
        $display("--- TEST config_per_hop ---");
        reset_dut();
        axil_write(16'h0010, 32'h00001111, 4'hF);
        axil_write(16'h0008, 32'h00000001, 4'hF); // enable
        m_axis_tready = 1'b1;
        clear_mon();
        send_frames(3 * 128, 32'h7000);
        // Hop 4: write new strength + CTRL mode while the hop is in progress.
        fork
            send_frames(128, 32'h7000 + 3 * 128);
            begin : cfg_write
                int c;
                c = 0;
                while (!(dut.u_core.state == 1 && dut.u_core.hop_num == 3 && dut.u_core.in_idx >= 8) && c < 20000) begin
                    @(posedge clk); c = c + 1;
                end
                axil_write(16'h0010, 32'h00002222, 4'hF);
                axil_write(16'h0008, 32'h00000003, 4'hF); // enable | vocal
            end
        join
        wait_out(128, 20000, ok);
        check("cfg.hop4_output_ready", ok && out_count == 128);
        check("cfg.hop4_stamped_old_ctrl",
              out_data[0] === {16'hC0DE, 11'b0, 5'h01},
              $sformatf("got=%08x exp=%08x", out_data[0], {16'hC0DE, 11'b0, 5'h01}));
        check("cfg.hop4_stamped_old_strength",
              out_data[1] === {16'hBEEF, 16'h1111},
              $sformatf("got=%08x", out_data[1]));

        // Next hop must pick up the new configuration.
        send_frames(128, 32'h7000 + 4 * 128);
        wait_out(256, 20000, ok);
        check("cfg.hop5_output_ready", ok && out_count >= 256);
        check("cfg.hop5_stamped_new_ctrl",
              out_data[128] === {16'hC0DE, 11'b0, 5'h03},
              $sformatf("got=%08x exp=%08x", out_data[128], {16'hC0DE, 11'b0, 5'h03}));
        check("cfg.hop5_stamped_new_strength",
              out_data[129] === {16'hBEEF, 16'h2222},
              $sformatf("got=%08x", out_data[129]));
        axil_read(16'h0010, d);
        check("cfg.strength_readback_new", d === 32'h2222, $sformatf("got=%08x", d));
    endtask

    // ------------------------------------------------------------------
    // Test 7: soft reset while an in-flight hop emits m_spec snapshot
    // ------------------------------------------------------------------
    task automatic test_soft_reset_snapshot();
        bit ok;
        logic [31:0] d;
        $display("--- TEST soft_reset_during_spec ---");
        reset_dut();
        axil_write(16'h0008, 32'h00000009, 4'hF);
        m_axis_tready = 1'b1;
        clear_mon();
        send_frames(4 * 128, 32'h8000); // build-up
        wait_out(128, 20000, ok);
        check("srst_spec.setup_outputs_128", ok && out_count == 128);

        // Trigger one snapshot on the next hop, then request soft reset while
        // the core is emitting the 512 m_spec beats.
        dut.u_core.spec_base = 16'h5000;
        dut.u_core.force_spec = 1'b1;
        send_frames(128, 32'h8000 + 4 * 128);
        begin : wait_spec_emit
            int c;
            c = 0;
            while (!dut.u_core.m_spec_TVALID && c < 20000) begin
                @(posedge clk); c = c + 1;
            end
            check("srst_spec.stub_emitting_spec", dut.u_core.m_spec_TVALID === 1'b1);
        end
        axil_write(16'h0008, 32'h00000089, 4'hF); // soft reset + enable + spectrum
        @(posedge clk);
        begin : wait_reset_done
            int c;
            ok = 1'b0;
            for (c = 0; c < 2000; c = c + 1) begin
                if (!dut.soft_reset_req) begin ok = 1'b1; break; end
                @(posedge clk);
            end
        end
        check("srst_spec.soft_reset_completes_during_spec", ok,
              $sformatf("soft_reset_req=%0d core_state=%0d stub_state=%0d spec_tready=%0d spec_tvalid=%0d",
                        dut.soft_reset_req, dut.core_state, dut.u_core.state,
                        dut.core_spec_tready, dut.u_core.m_spec_TVALID));
        if (!ok) begin
            $display("DEADLOCK soft_reset_req=1 core_spec_tready=%0d m_spec_TVALID=%0d stub_state=%0d",
                     dut.core_spec_tready, dut.u_core.m_spec_TVALID, dut.u_core.state);
        end
    endtask

    // ------------------------------------------------------------------
    // Main
    // ------------------------------------------------------------------
    initial begin
        reset_dut();
        test_regs();
        test_stream();
        test_soft_reset();
        test_learning();
        test_spectrum();
        test_config_atomic();
        test_soft_reset_snapshot();
        $display("SUMMARY checks=%0d pass=%0d fail=%0d", n_pass + n_fail, n_pass, n_fail);
        $finish;
    end

    // Global watchdog so a deadlocked DUT never hangs simulation forever.
    initial begin
        #40_000_000; // 4,000,000 cycles @ 10 ns
        $display("SUMMARY checks=%0d pass=%0d fail=%0d watchdog_timeout=1", n_pass + n_fail + 1, n_pass, n_fail + 1);
        $finish;
    end

endmodule