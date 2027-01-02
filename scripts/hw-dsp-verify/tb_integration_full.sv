// Full integration test bench: `audio_dsp_top` wrapper (fixed eafe547) +
// exported/synthesized `audio_dsp_core` RTL (final optimized core).
//
// Parts:
//   A. Golden bypass vector (first 4 hops) with m_axis backpressure stall
//      (500 cycles) + toggled ready: first 128 output frames bit-exact vs
//      bypass.vec, tlast on 128th frame, TVALID/TDATA stable under stall.
//   B. Soft reset (two consecutive CTRL[7] W1P) idempotence + config
//      preservation (CTRL[0], STRENGTH, BLOCK_FRAMES, BIQUAD_COEF), SEQ/
//      PROGRESS cleared; re-run same 4 hops -> output bit-identical.
//   C. CTRL[5] noise learn: 0->1 start, 2-hop progress, 1->1 rewrite leaves
//      progress unchanged, 1->0 abort freezes progress and ready=0, soft reset
//      clears progress.
//   D. Golden spectrum vector: 2816 frames (22 hops); SPECTRUM_SEQ==1, 512
//      SPECTRUM bins bit-exact, output window [1920,2432) bit-exact.
`timescale 1ns/1ps
module tb_integration_full;

    logic clk = 1'b0;
    always #5 clk = ~clk;
    logic rst_n = 1'b0;
    longint cyc = 0;
    always @(posedge clk) cyc <= cyc + 1;

    logic [15:0] awaddr = 0; logic [2:0] awprot = 0; logic awvalid = 0; logic awready;
    logic [31:0] wdata = 0; logic [3:0] wstrb = 0; logic wvalid = 0; logic wready;
    logic [1:0] bresp; logic bvalid; logic bready = 0;
    logic [15:0] araddr = 0; logic [2:0] arprot = 0; logic arvalid = 0; logic arready;
    logic [31:0] rdata; logic [1:0] rresp; logic rvalid; logic rready = 0;
    logic [31:0] s_axis_tdata = 0; logic s_axis_tvalid = 0; logic s_axis_tready; logic s_axis_tlast = 0;
    logic [31:0] m_axis_tdata; logic m_axis_tvalid; logic m_axis_tready = 0; logic m_axis_tlast;

    audio_dsp_top dut (
        .s_axi_aclk(clk), .s_axi_aresetn(rst_n),
        .s_axi_awaddr(awaddr), .s_axi_awprot(awprot), .s_axi_awvalid(awvalid), .s_axi_awready(awready),
        .s_axi_wdata(wdata), .s_axi_wstrb(wstrb), .s_axi_wvalid(wvalid), .s_axi_wready(wready),
        .s_axi_bresp(bresp), .s_axi_bvalid(bvalid), .s_axi_bready(bready),
        .s_axi_araddr(araddr), .s_axi_arprot(arprot), .s_axi_arvalid(arvalid), .s_axi_arready(arready),
        .s_axi_rdata(rdata), .s_axi_rresp(rresp), .s_axi_rvalid(rvalid), .s_axi_rready(rready),
        .s_axis_tdata(s_axis_tdata), .s_axis_tvalid(s_axis_tvalid), .s_axis_tready(s_axis_tready), .s_axis_tlast(s_axis_tlast),
        .m_axis_tdata(m_axis_tdata), .m_axis_tvalid(m_axis_tvalid), .m_axis_tready(m_axis_tready), .m_axis_tlast(m_axis_tlast)
    );

    logic [31:0] byp_in [0:511];
    logic [31:0] byp_exp [0:127];
    logic [31:0] spec_in [0:2815];
    logic [31:0] spec_exp [0:511];
    logic [31:0] spec_bins [0:511];
    logic [31:0] out_data [0:4095];
    logic [31:0] saved_out [0:127];

    int out_count = 0;
    int tlast_err = 0;
    int stab_err = 0;
    logic mon_clr = 0;
    logic wait_flag = 0;
    logic [31:0] wait_data = 0;
    logic wait_last = 0;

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
                if (out_count < 4096) out_data[out_count] <= m_axis_tdata;
                if (m_axis_tlast !== ((out_count % 128) == 127)) tlast_err <= tlast_err + 1;
                out_count <= out_count + 1;
            end else begin
                if (wait_flag) stab_err <= stab_err + 1;
                wait_flag <= 1'b0;
            end
        end
    end

    int n_pass = 0, n_fail = 0;
    task automatic check(input string name, input bit cond, input string detail = "");
        if (cond) begin n_pass++; $display("CHECK %s PASS %s", name, detail); end
        else begin n_fail++; $display("CHECK %s FAIL %s", name, detail); end
    endtask

    task automatic axil_write(input [15:0] addr, input [31:0] data, input [3:0] strb);
        bit aw_done, w_done;
        @(negedge clk);
        awaddr = addr; awvalid = 1'b1; wdata = data; wstrb = strb; wvalid = 1'b1; bready = 1'b1;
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
        @(negedge clk); arvalid = 1'b0;
        do @(posedge clk); while (!rvalid);
        data = rdata;
        @(negedge clk); rready = 1'b0;
    endtask

    task automatic clear_mon();
        @(negedge clk); mon_clr = 1'b1;
        @(posedge clk);
        @(negedge clk); mon_clr = 1'b0;
        tlast_err = 0; stab_err = 0;
    endtask

    task automatic reset_dut();
        s_axis_tvalid = 1'b0; s_axis_tlast = 1'b0;
        awvalid = 1'b0; wvalid = 1'b0; bready = 1'b0;
        arvalid = 1'b0; rready = 1'b0; m_axis_tready = 1'b0; mon_clr = 1'b0;
        @(negedge clk); rst_n = 1'b0;
        repeat (6) @(posedge clk);
        @(negedge clk); rst_n = 1'b1;
        repeat (4) @(posedge clk);
        @(negedge clk);
    endtask

    task automatic send_bypass(input int n);
        int sent = 0;
        @(negedge clk);
        while (sent < n) begin
            s_axis_tvalid = 1'b1;
            s_axis_tdata = byp_in[sent];
            s_axis_tlast = ((sent % 128) == 127) ? 1'b1 : 1'b0;
            @(posedge clk);
            if (s_axis_tready) sent = sent + 1;
            @(negedge clk);
        end
        s_axis_tvalid = 1'b0; s_axis_tlast = 1'b0;
    endtask

    task automatic send_spec(input int n);
        int sent = 0;
        @(negedge clk);
        while (sent < n) begin
            s_axis_tvalid = 1'b1;
            s_axis_tdata = spec_in[sent];
            s_axis_tlast = ((sent % 128) == 127) ? 1'b1 : 1'b0;
            @(posedge clk);
            if (s_axis_tready) sent = sent + 1;
            @(negedge clk);
        end
        s_axis_tvalid = 1'b0; s_axis_tlast = 1'b0;
    endtask

    task automatic send_zeros(input int n);
        int sent = 0;
        @(negedge clk);
        while (sent < n) begin
            s_axis_tvalid = 1'b1;
            s_axis_tdata = 32'h0;
            s_axis_tlast = ((sent % 128) == 127) ? 1'b1 : 1'b0;
            @(posedge clk);
            if (s_axis_tready) sent = sent + 1;
            @(negedge clk);
        end
        s_axis_tvalid = 1'b0; s_axis_tlast = 1'b0;
    endtask

    task automatic wait_out(input int target, input int max_cycles, output bit ok);
        int c = 0;
        while (out_count < target && c < max_cycles) begin
            @(posedge clk);
            c = c + 1;
        end
        ok = (out_count >= target);
    endtask

    task automatic poll_reg(input [15:0] addr, input [31:0] exp_val,
                            input int max_tries, output bit ok);
        logic [31:0] d;
        ok = 1'b0;
        for (int i = 0; i < max_tries; i++) begin
            axil_read(addr, d);
            if (d === exp_val) begin ok = 1'b1; break; end
        end
    endtask

    task automatic poll_status(input [31:0] mask, input [31:0] exp_val,
                               input int max_tries, output bit ok);
        logic [31:0] d;
        ok = 1'b0;
        for (int i = 0; i < max_tries; i++) begin
            axil_read(16'h000C, d);
            if ((d & mask) === exp_val) begin ok = 1'b1; break; end
        end
    endtask

    task automatic wait_soft_reset(output bit ok);
        int c;
        ok = 1'b0;
        @(posedge clk);
        for (c = 0; c < 5000; c++) begin
            if (!dut.soft_reset_req) begin ok = 1'b1; break; end
            @(posedge clk);
        end
    endtask

    initial begin
        logic [31:0] d;
        bit ok;
        longint t0;
        int mism;
        $readmemh("bypass_in.mem", byp_in);
        $readmemh("bypass_out.mem", byp_exp);
        $readmemh("spectrum_in.mem", spec_in);
        $readmemh("spectrum_out.mem", spec_exp);
        $readmemh("spectrum_bins.mem", spec_bins);

        // ================= Part A: bypass 4-hop + backpressure =================
        reset_dut();
        axil_read(16'h0000, d); check("full.id", d === 32'h48574453, $sformatf("got=%08x", d));
        axil_read(16'h0004, d); check("full.version", d === 32'h00010000, $sformatf("got=%08x", d));
        axil_read(16'h0098, d); check("full.caps0", d === 32'h0, $sformatf("got=%08x", d));
        axil_write(16'h0010, 32'd12345, 4'hF);   // strength (preserved config check)
        axil_write(16'h0014, 32'd123, 4'hF);     // block (preserved config check)
        axil_write(16'h0020, 32'h00400000, 4'hF); // coef0 (preserved config check)
        axil_write(16'h0008, 32'h00000001, 4'hF); // enable only (bypass vector)
        m_axis_tready = 1'b0;
        clear_mon();
        t0 = cyc;
        send_bypass(512);
        begin : wait_valid
            int c = 0;
            while (!m_axis_tvalid && c < 200000) begin @(posedge clk); c++; end
            check("full.bypass_m_valid_asserted", m_axis_tvalid === 1'b1);
        end
        repeat (500) @(posedge clk);
        check("full.bypass_backpressure_no_loss", out_count == 0 && m_axis_tvalid === 1'b1);
        for (int i = 0; i < 600 && out_count < 128; i++) begin
            @(negedge clk); m_axis_tready = ((i % 3) != 0) ? 1'b1 : 1'b0;
            @(posedge clk);
        end
        @(negedge clk); m_axis_tready = 1'b1;
        wait_out(128, 200000, ok);
        $display("INFO partA_cycles=%0d out_count=%0d", cyc - t0, out_count);
        check("full.bypass_hop0_emitted_128", ok && out_count >= 128, $sformatf("ok=%0d out=%0d", ok, out_count));
        check("full.bypass_tlast", tlast_err == 0, $sformatf("err=%0d", tlast_err));
        check("full.bypass_tvalid_stable", stab_err == 0, $sformatf("err=%0d", stab_err));
        mism = 0;
        for (int i = 0; i < 128; i++) begin
            saved_out[i] = out_data[i];
            if (out_data[i] !== byp_exp[i]) begin
                mism++;
                if (mism <= 3) $display("INFO bypass mismatch@%0d exp=%08x got=%08x", i, byp_exp[i], out_data[i]);
            end
        end
        check("full.bypass_hop0_bit_exact", mism == 0, $sformatf("mismatches=%0d", mism));

        // ================= Part B: double soft reset + config keep ============
        axil_write(16'h0008, 32'h00000081, 4'hF); // CTRL[7] W1P + enable
        wait_soft_reset(ok); check("full.srst1_done", ok);
        axil_write(16'h0008, 32'h00000081, 4'hF);
        wait_soft_reset(ok); check("full.srst2_done", ok);
        axil_read(16'h0008, d); check("full.srst_ctrl_preserved", d === 32'h1, $sformatf("got=%08x", d));
        axil_read(16'h0010, d); check("full.srst_strength_preserved", d === 32'd12345, $sformatf("got=%0d", d));
        axil_read(16'h0014, d); check("full.srst_block_preserved", d === 32'd123, $sformatf("got=%0d", d));
        axil_read(16'h0020, d); check("full.srst_coef_preserved", d === 32'h00400000, $sformatf("got=%08x", d));
        axil_read(16'h001C, d); check("full.srst_seq_cleared", d === 32'h0, $sformatf("got=%0d", d));
        axil_read(16'h0018, d); check("full.srst_progress_cleared", d === 32'h0, $sformatf("got=%0d", d));
        axil_read(16'h000C, d); check("full.srst_noise_status_cleared", (d & 32'hE) === 0, $sformatf("status=%08x", d));
        clear_mon();
        m_axis_tready = 1'b1;
        send_bypass(512);
        wait_out(128, 200000, ok);
        mism = 0;
        for (int i = 0; i < 128; i++) if (out_data[i] !== saved_out[i]) mism++;
        check("full.srst_rerun_bit_identical", ok && mism == 0, $sformatf("ok=%0d mismatches=%0d", ok, mism));

        // ================= Part C: CTRL[5] learning semantics ==================
        reset_dut();
        m_axis_tready = 1'b1;
        axil_write(16'h0008, 32'h00000021, 4'hF); // enable | noise_learn
        poll_status(32'h06, 32'h04, 100, ok);
        check("full.learn_started", ok);
        send_zeros(128);
        poll_reg(16'h0018, 32'd1, 30000, ok);
        check("full.learn_progress_1", ok);
        send_zeros(128);
        poll_reg(16'h0018, 32'd2, 30000, ok);
        check("full.learn_progress_2", ok);
        axil_read(16'h000C, d); check("full.learn_status_learning", (d & 32'h06) === 32'h04, $sformatf("status=%08x", d));
        axil_write(16'h0008, 32'h00000021, 4'hF); // 1->1 rewrite
        repeat (500) @(posedge clk);
        axil_read(16'h0018, d); check("full.learn_1to1_progress_2", d === 32'd2, $sformatf("got=%0d", d));
        axil_read(16'h000C, d); check("full.learn_1to1_still_learning", (d & 32'h06) === 32'h04, $sformatf("status=%08x", d));
        axil_write(16'h0008, 32'h00000001, 4'hF); // 1->0 abort
        repeat (500) @(posedge clk);
        axil_read(16'h0018, d); check("full.learn_abort_progress_2", d === 32'd2, $sformatf("got=%0d", d));
        axil_read(16'h000C, d); check("full.learn_abort_ready0", (d & 32'h06) === 32'h0, $sformatf("status=%08x", d));
        axil_write(16'h0008, 32'h00000081, 4'hF); // soft reset clears progress
        wait_soft_reset(ok);
        axil_read(16'h0018, d); check("full.learn_srst_clears_progress", ok && d === 32'd0, $sformatf("got=%0d", d));

        // ================= Part D: spectrum vector (22 hops) ==================
        reset_dut();
        axil_write(16'h0008, 32'h00000009, 4'hF); // enable | spectrum
        m_axis_tready = 1'b1;
        clear_mon();
        t0 = cyc;
        send_spec(2816);
        wait_out(2432, 600000, ok);
        $display("INFO partD_cycles=%0d out_count=%0d", cyc - t0, out_count);
        check("full.spec_2432_outputs", ok && out_count >= 2432, $sformatf("ok=%0d out=%0d", ok, out_count));
        // Snapshot FFT (~32.9k cycles) runs after the last output hop, so
        // poll long enough for compute + 512 m_spec beats.
        poll_reg(16'h001C, 32'd1, 20000, ok);
        check("full.spec_seq_1", ok);
        axil_read(16'h001C, d); check("full.spec_seq_read_1", d === 32'd1, $sformatf("got=%0d", d));
        check("full.spec_tlast", tlast_err == 0, $sformatf("err=%0d", tlast_err));
        check("full.spec_tvalid_stable", stab_err == 0, $sformatf("err=%0d", stab_err));
        mism = 0;
        for (int i = 0; i < 512; i++)
            if (out_data[1920 + i] !== spec_exp[i]) begin
                mism++;
                if (mism <= 3) $display("INFO spec out mismatch@%0d exp=%08x got=%08x", 1920+i, spec_exp[i], out_data[1920+i]);
            end
        check("full.spec_output_window_bit_exact", mism == 0, $sformatf("mismatches=%0d", mism));
        mism = 0;
        for (int i = 0; i < 512; i++) begin
            axil_read(16'h3000 + i * 4, d);
            if (d[15:0] !== spec_bins[i][15:0]) begin
                mism++;
                if (mism <= 20) $display("INFO spec bin mismatch@%0d exp=%04x got=%04x", i, spec_bins[i][15:0], d[15:0]);
            end
        end
        check("full.spec_bins_bit_exact", mism == 0, $sformatf("mismatches=%0d", mism));

        $display("SUMMARY checks=%0d pass=%0d fail=%0d", n_pass + n_fail, n_pass, n_fail);
        $finish;
    end

    initial begin
        #50_000_000; // 5,000,000 cycles watchdog
        $display("SUMMARY checks=%0d pass=%0d fail=%0d watchdog=1", n_pass + n_fail + 1, n_pass, n_fail + 1);
        $finish;
    end

endmodule
