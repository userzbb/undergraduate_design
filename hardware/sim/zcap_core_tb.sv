`timescale 1ns/1ps

module zcap_core_tb;
    localparam int FRAME_SLOTS = 8;
    logic aclk = 0, aresetn = 0;
    always #5 aclk = !aclk;

    logic [5:0] s_axi_awaddr = 0, s_axi_araddr = 0;
    logic s_axi_awvalid = 0, s_axi_wvalid = 0, s_axi_arvalid = 0;
    logic s_axi_awready, s_axi_wready, s_axi_arready;
    logic [31:0] s_axi_wdata = 0, s_axi_rdata;
    logic [3:0] s_axi_wstrb = 4'hf;
    logic [1:0] s_axi_bresp, s_axi_rresp;
    logic s_axi_bvalid, s_axi_rvalid;
    logic s_axi_bready = 1, s_axi_rready = 1;
    logic [31:0] m_axis_tdata;
    logic [3:0] m_axis_tkeep;
    logic m_axis_tlast, m_axis_tvalid, m_axis_tready = 0;

    zcap_core #(.SAMPLE_DIVISOR(3), .FRAME_SLOTS(FRAME_SLOTS)) dut (.*);

    task automatic send_addr(input logic [5:0] address);
        s_axi_awaddr = address;
        s_axi_awvalid = 1;
        do @(posedge aclk); while (!s_axi_awready);
        @(negedge aclk);
        s_axi_awvalid = 0;
    endtask

    task automatic send_data(input logic [31:0] value);
        s_axi_wdata = value;
        s_axi_wvalid = 1;
        do @(posedge aclk); while (!s_axi_wready);
        @(negedge aclk);
        s_axi_wvalid = 0;
    endtask

    task automatic reg_write(input logic [5:0] address, input logic [31:0] value,
                             input logic [1:0] expected = 0);
        @(negedge aclk);
        // Exercise independent write channels, with data ahead of address.
        send_data(value);
        send_addr(address);
        do @(posedge aclk); while (!s_axi_bvalid);
        if (s_axi_bresp !== expected)
            $fatal(1, "MMIO write %h returned %b, expected %b", address, s_axi_bresp, expected);
        @(negedge aclk);
    endtask

    task automatic reg_check(input logic [5:0] address, input logic [31:0] expected);
        @(negedge aclk);
        s_axi_araddr = address;
        s_axi_arvalid = 1;
        do @(posedge aclk); while (!s_axi_arready);
        @(negedge aclk);
        s_axi_arvalid = 0;
        do @(posedge aclk); while (!s_axi_rvalid);
        if (s_axi_rresp !== 0 || s_axi_rdata !== expected)
            $fatal(1, "MMIO read %h returned %h (resp %b), expected %h", address, s_axi_rdata, s_axi_rresp, expected);
    endtask

    task automatic read_frame(input int sequence_index, input bit pulse, input int pulse_at);
        int sample_index;
        logic signed [15:0] value;
        logic [31:0] expected, held_data;
        bit held_last;
        for (int word_index = 0; word_index < 264; word_index++) begin
            @(negedge aclk);
            if (word_index % 17 == 0) begin
                m_axis_tready = 0;
                do @(negedge aclk); while (!m_axis_tvalid);
                held_data = m_axis_tdata;
                held_last = m_axis_tlast;
                repeat (3) begin
                    @(negedge aclk);
                    if (!m_axis_tvalid || m_axis_tdata !== held_data || m_axis_tlast !== held_last)
                        $fatal(1, "Data or TLAST changed during a stall at word %0d", word_index);
                end
            end
            m_axis_tready = 1;
            do @(posedge aclk); while (!m_axis_tvalid);
            case (word_index)
                0: expected = 32'h5041435a;
                1: expected = 32'h00200001;
                2: expected = sequence_index;
                3: expected = 0;
                4: expected = sequence_index * 256;
                5: expected = 0;
                6: expected = 32'h00040100;
                7: expected = 0;
                default: begin
                    sample_index = sequence_index * 256 + word_index - 8;
                    value = pulse ? (sample_index == pulse_at ? 16'sd1024 : -16'sd1024) : 16'(sample_index);
                    expected = {15'd0, (pulse && sample_index == pulse_at), value};
                end
            endcase
            if (m_axis_tdata !== expected || m_axis_tkeep !== 4'hf || m_axis_tlast !== (word_index == 263))
                $fatal(1, "Frame %0d word %0d: expected %h got %h, keep %b, last %b", sequence_index,
                       word_index, expected, m_axis_tdata, m_axis_tkeep, m_axis_tlast);
        end
        // Keep TREADY low across any gap between successive read_frame calls.
        @(negedge aclk);
        m_axis_tready = 0;
    endtask

    initial begin
        repeat (3) @(negedge aclk);
        aresetn = 1;
        reg_check(6'h00, 1);
        reg_check(6'h08, 4);
        reg_write(6'h1c, FRAME_SLOTS + 1);
        reg_write(6'h04, 1);
        reg_write(6'h0c, 1, 2);
        for (int index = 0; index <= FRAME_SLOTS; index++) read_frame(index, 0, 0);
        reg_check(6'h24, (FRAME_SLOTS + 1) * 256);
        reg_check(6'h2c, FRAME_SLOTS + 1);
        reg_check(6'h08, 4);

        reg_write(6'h0c, 1);
        reg_write(6'h14, 256);
        reg_write(6'h1c, 2);
        reg_write(6'h04, 1);
        read_frame(0, 1, 256);
        read_frame(1, 1, 256);
        reg_check(6'h2c, 2);

        reg_write(6'h0c, 0);
        reg_write(6'h1c, 0);
        reg_write(6'h04, 1);
        repeat (100) @(negedge aclk);
        reg_write(6'h04, 2);
        read_frame(0, 0, 0);
        reg_check(6'h24, 256);
        reg_check(6'h08, 4);

        reg_write(6'h04, 1);
        repeat (FRAME_SLOTS * 256 * 3 + 64) @(negedge aclk);
        reg_check(6'h08, 2);
        reg_check(6'h24, FRAME_SLOTS * 256);
        reg_write(6'h04, 1, 2);
        reg_write(6'h04, 4);
        reg_check(6'h08, 4);
        reg_check(6'h24, 0);
        reg_write(6'h1c, 1);
        reg_write(6'h04, 1);
        read_frame(0, 0, 0);
        reg_check(6'h2c, 1);
        $display("TEST_PASS: MMIO, ramp, cross-block trigger, AXI stalls, graceful stop, overflow and restart");
        $finish;
    end

    initial begin
        #1000000;
        $fatal(1, "Testbench timeout");
    end
endmodule
