// Integration test bench: audio_dsp_top wrapper + real Vitis HLS exported
// `audio_dsp_core` RTL. Streams the first 4 hops (512 frames) of the committed
// `bypass.vec` golden vector and compares the first 128 emitted output frames
// bit-exactly against the golden output window. Also checks ID/VERSION/CAPS,
// AXI-Stream tlast on the 128th frame, and reset gating.
//
// The input/expected words are staged as bypass_in.mem / bypass_out.mem
// ($readmemh) by scripts/hw-dsp-verify/run_integration_xsim.py.
`timescale 1ns/1ps
module tb_integration;

    logic clk = 1'b0;
    always #5 clk = ~clk;
    logic rst_n = 1'b0;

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

    logic [31:0] s_axis_tdata = 0;
    logic        s_axis_tvalid = 0;
    logic        s_axis_tready;
    logic        s_axis_tlast = 0;
    logic [31:0] m_axis_tdata;
    logic        m_axis_tvalid;
    logic        m_axis_tready = 1'b0;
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

    logic [31:0] in_words  [0:511];
    logic [31:0] exp_words [0:127];
    logic [31:0] got_words [0:127];
    int out_count = 0;
    int tlast_err = 0;

    always @(posedge clk) begin
        if (rst_n && m_axis_tvalid && m_axis_tready) begin
            if (out_count < 128) got_words[out_count] <= m_axis_tdata;
            if (m_axis_tlast !== ((out_count % 128) == 127)) tlast_err <= tlast_err + 1;
            out_count <= out_count + 1;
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
        @(negedge clk);
        arvalid = 1'b0;
        do @(posedge clk); while (!rvalid);
        data = rdata;
        @(negedge clk);
        rready = 1'b0;
    endtask


    initial begin
        if ($test$plusargs("INTEG_PROBE")) begin
            repeat (20) begin
                repeat (1000) @(posedge clk);
                $display("PROBE t=%0t cs=%0d cnt=%0d rp=%0d wp=%0d pop=%0b lhop=%0b apst=%0b apdn=%0b csvld=%0b csrdy=%0b fsm=%0d mav=%0b out=%0d",
                         $time, dut.core_state, dut.in_count, dut.in_rptr, dut.in_wptr,
                         dut.in_pop, dut.launch_hop, dut.core_ap_start, dut.core_ap_done,
                         dut.core_s_axis_tvalid, dut.core_s_axis_tready,
                         dut.u_core.ap_CS_fsm, m_axis_tvalid, out_count);
            end
            $finish;
        end
    end

    initial begin
        logic [31:0] d;
        int sent;
        $readmemh("bypass_in.mem", in_words);
        $readmemh("bypass_out.mem", exp_words);
        s_axis_tvalid = 1'b0; s_axis_tlast = 1'b0;
        awvalid = 1'b0; wvalid = 1'b0; bready = 1'b0;
        arvalid = 1'b0; rready = 1'b0;
        m_axis_tready = 1'b0;
        @(negedge clk); rst_n = 1'b0;
        repeat (6) @(posedge clk);
        @(negedge clk); rst_n = 1'b1;
        repeat (4) @(posedge clk);

        axil_read(16'h0000, d); check("integ.id", d === 32'h48574453, $sformatf("got=%08x", d));
        axil_read(16'h0004, d); check("integ.version", d === 32'h00010000, $sformatf("got=%08x", d));
        axil_read(16'h0098, d); check("integ.caps0", d === 32'h0, $sformatf("got=%08x", d));
        check("integ.reset_stream_gated", s_axis_tready === 1'b0 && m_axis_tvalid === 1'b0);

        axil_write(16'h0008, 32'h00000001, 4'hF); // enable only (bypass vector)
        m_axis_tready = 1'b1;

        // Stream 4 hops = 512 input frames (bypass.vec [INPUT][0..511]).
        @(negedge clk);
        sent = 0;
        while (sent < 512) begin
            s_axis_tvalid = 1'b1;
            s_axis_tdata = in_words[sent];
            s_axis_tlast = ((sent % 128) == 127) ? 1'b1 : 1'b0;
            @(posedge clk);
            if (s_axis_tready) sent = sent + 1;
            @(negedge clk);
        end
        s_axis_tvalid = 1'b0;
        s_axis_tlast = 1'b0;

        // Wait for the first 128-frame output hop (4-hop = 512-frame latency).
        begin : wait_out
            int c;
            c = 0;
            while (out_count < 128 && c < 4000000) begin
                @(posedge clk); c = c + 1;
            end
            $display("INFO integration waited %0d cycles, out_count=%0d", c, out_count);
        end
        check("integ.first_hop_emitted_128", out_count >= 128, $sformatf("out=%0d", out_count));
        check("integ.tlast_hop128", tlast_err == 0, $sformatf("err=%0d", tlast_err));

        begin : cmp
            int mis;
            int maxd;
            mis = 0; maxd = 0;
            for (int i = 0; i < 128; i++) begin
                if (got_words[i] !== exp_words[i]) begin
                    mis++;
                    if (mis <= 3)
                        $display("INFO mismatch@%0d exp=%08x got=%08x", i, exp_words[i], got_words[i]);
                end
            end
            check("integ.bypass_hop0_bit_exact", mis == 0, $sformatf("mismatches=%0d", mis));
        end

        $display("SUMMARY checks=%0d pass=%0d fail=%0d", n_pass + n_fail, n_pass, n_fail);
        $finish;
    end

    initial begin
        #30_000_000; // 3,000,000 cycles @ 100 MHz (30 ms) watchdog
        $display("SUMMARY checks=%0d pass=%0d fail=%0d watchdog=1", n_pass + n_fail + 1, n_pass, n_fail + 1);
        $finish;
    end

endmodule
