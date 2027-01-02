`timescale 1ns / 1ps
// XSim testbench for audio_ctrl_top (AXI4-Lite audio_ctrl register map + LEDs).
module tb_audio_ctrl;

    localparam logic [15:0] REG_ID      = 16'h0000;
    localparam logic [15:0] REG_STATUS  = 16'h0004;
    localparam logic [15:0] REG_VERSION = 16'h0008;
    localparam logic [15:0] REG_LEDS    = 16'h000C;

    localparam logic [31:0] EXPECT_ID      = 32'h4155_4449;
    localparam logic [31:0] EXPECT_STATUS  = 32'h0000_0000;
    localparam logic [31:0] EXPECT_VERSION = 32'h0001_0000;

    logic s_axi_aclk = 1'b0;
    always #5 s_axi_aclk = ~s_axi_aclk; // 100 MHz

    logic s_axi_aresetn = 1'b0;

    logic [15:0] s_axi_awaddr  = '0;
    logic [2:0]  s_axi_awprot  = '0;
    logic        s_axi_awvalid = 1'b0;
    logic        s_axi_awready;
    logic [31:0] s_axi_wdata   = '0;
    logic [3:0]  s_axi_wstrb   = '0;
    logic        s_axi_wvalid  = 1'b0;
    logic        s_axi_wready;
    logic [1:0]  s_axi_bresp;
    logic        s_axi_bvalid;
    logic        s_axi_bready  = 1'b0;
    logic [15:0] s_axi_araddr  = '0;
    logic [2:0]  s_axi_arprot  = '0;
    logic        s_axi_arvalid = 1'b0;
    logic        s_axi_arready;
    logic [31:0] s_axi_rdata;
    logic [1:0]  s_axi_rresp;
    logic        s_axi_rvalid;
    logic        s_axi_rready  = 1'b0;
    logic [3:0]  led_n;

    audio_ctrl_top dut (
        .s_axi_aclk    (s_axi_aclk),
        .s_axi_aresetn (s_axi_aresetn),
        .s_axi_awaddr  (s_axi_awaddr),
        .s_axi_awprot  (s_axi_awprot),
        .s_axi_awvalid (s_axi_awvalid),
        .s_axi_awready (s_axi_awready),
        .s_axi_wdata   (s_axi_wdata),
        .s_axi_wstrb   (s_axi_wstrb),
        .s_axi_wvalid  (s_axi_wvalid),
        .s_axi_wready  (s_axi_wready),
        .s_axi_bresp   (s_axi_bresp),
        .s_axi_bvalid  (s_axi_bvalid),
        .s_axi_bready  (s_axi_bready),
        .s_axi_araddr  (s_axi_araddr),
        .s_axi_arprot  (s_axi_arprot),
        .s_axi_arvalid (s_axi_arvalid),
        .s_axi_arready (s_axi_arready),
        .s_axi_rdata   (s_axi_rdata),
        .s_axi_rresp   (s_axi_rresp),
        .s_axi_rvalid  (s_axi_rvalid),
        .s_axi_rready  (s_axi_rready),
        .led_n         (led_n)
    );

    int errors = 0;

    task automatic check(input logic cond, input string msg);
        if (cond !== 1'b1) begin
            errors++;
            $display("ERROR @ %0t ns: %s", $time, msg);
        end
    endtask

    task automatic check_led(input logic [3:0] expected, input string msg);
        if (led_n !== expected) begin
            errors++;
            $display("ERROR @ %0t ns: %s: led_n = %b, expected %b", $time, msg, led_n, expected);
        end else begin
            $display("INFO  @ %0t ns: %s: led_n = %b", $time, msg, led_n);
        end
    endtask

    // Full AXI4-Lite write: AW and W presented together, wait for B, complete.
    task automatic axi_write(
        input logic [15:0] addr,
        input logic [31:0] data,
        input logic [3:0]  strb
    );
        @(negedge s_axi_aclk);
        s_axi_awaddr  <= addr;
        s_axi_awprot  <= 3'b000;
        s_axi_awvalid <= 1'b1;
        s_axi_wdata   <= data;
        s_axi_wstrb   <= strb;
        s_axi_wvalid  <= 1'b1;
        s_axi_bready  <= 1'b0;
        fork
            begin
                do @(posedge s_axi_aclk); while (!(s_axi_awvalid && s_axi_awready));
                @(negedge s_axi_aclk);
                s_axi_awvalid <= 1'b0;
            end
            begin
                do @(posedge s_axi_aclk); while (!(s_axi_wvalid && s_axi_wready));
                @(negedge s_axi_aclk);
                s_axi_wvalid <= 1'b0;
            end
        join
        do @(posedge s_axi_aclk); while (!s_axi_bvalid);
        if (s_axi_bresp !== 2'b00) begin
            errors++;
            $display("ERROR @ %0t ns: BRESP = %b, expected OKAY", $time, s_axi_bresp);
        end
        @(negedge s_axi_aclk);
        s_axi_bready <= 1'b1;
        @(posedge s_axi_aclk);
        @(negedge s_axi_aclk);
        s_axi_bready <= 1'b0;
    endtask

    // AXI4-Lite write with AW accepted before W (w_first = 0) or W before AW (w_first = 1).
    task automatic axi_write_split(
        input logic [15:0] addr,
        input logic [31:0] data,
        input logic        w_first
    );
        if (!w_first) begin
            @(negedge s_axi_aclk);
            s_axi_awaddr  <= addr;
            s_axi_awvalid <= 1'b1;
            do @(posedge s_axi_aclk); while (!(s_axi_awvalid && s_axi_awready));
            @(negedge s_axi_aclk);
            s_axi_awvalid <= 1'b0;
            @(negedge s_axi_aclk);
            s_axi_wdata  <= data;
            s_axi_wstrb  <= 4'hF;
            s_axi_wvalid <= 1'b1;
            do @(posedge s_axi_aclk); while (!(s_axi_wvalid && s_axi_wready));
            @(negedge s_axi_aclk);
            s_axi_wvalid <= 1'b0;
        end else begin
            @(negedge s_axi_aclk);
            s_axi_wdata  <= data;
            s_axi_wstrb  <= 4'hF;
            s_axi_wvalid <= 1'b1;
            do @(posedge s_axi_aclk); while (!(s_axi_wvalid && s_axi_wready));
            @(negedge s_axi_aclk);
            s_axi_wvalid <= 1'b0;
            @(negedge s_axi_aclk);
            s_axi_awaddr  <= addr;
            s_axi_awvalid <= 1'b1;
            do @(posedge s_axi_aclk); while (!(s_axi_awvalid && s_axi_awready));
            @(negedge s_axi_aclk);
            s_axi_awvalid <= 1'b0;
        end
        do @(posedge s_axi_aclk); while (!s_axi_bvalid);
        if (s_axi_bresp !== 2'b00) begin
            errors++;
            $display("ERROR @ %0t ns: BRESP = %b, expected OKAY", $time, s_axi_bresp);
        end
        @(negedge s_axi_aclk);
        s_axi_bready <= 1'b1;
        @(posedge s_axi_aclk);
        @(negedge s_axi_aclk);
        s_axi_bready <= 1'b0;
    endtask

    task automatic axi_read(input logic [15:0] addr, output logic [31:0] data);
        @(negedge s_axi_aclk);
        s_axi_araddr  <= addr;
        s_axi_arprot  <= 3'b000;
        s_axi_arvalid <= 1'b1;
        s_axi_rready  <= 1'b0;
        do @(posedge s_axi_aclk); while (!(s_axi_arvalid && s_axi_arready));
        @(negedge s_axi_aclk);
        s_axi_arvalid <= 1'b0;
        do @(posedge s_axi_aclk); while (!s_axi_rvalid);
        data = s_axi_rdata;
        if (s_axi_rresp !== 2'b00) begin
            errors++;
            $display("ERROR @ %0t ns: RRESP = %b, expected OKAY", $time, s_axi_rresp);
        end
        @(negedge s_axi_aclk);
        s_axi_rready <= 1'b1;
        @(posedge s_axi_aclk);
        @(negedge s_axi_aclk);
        s_axi_rready <= 1'b0;
    endtask

    task automatic expect_read(input logic [15:0] addr, input logic [31:0] expected, input string name);
        logic [31:0] value;
        axi_read(addr, value);
        if (value !== expected) begin
            errors++;
            $display("ERROR @ %0t ns: %s (0x%04x) = 0x%08x, expected 0x%08x", $time, name, addr, value, expected);
        end else begin
            $display("INFO  @ %0t ns: %s (0x%04x) = 0x%08x", $time, name, addr, value);
        end
    endtask

    // Watchdog so a hung handshake fails instead of blocking forever.
    initial begin
        #10_000_000;
        $display("TEST_FAIL: timeout");
        $finish;
    end

    initial begin
        // Reset: all LEDs off (led_n = 4'b1111), registers at reset values.
        s_axi_aresetn = 1'b0;
        repeat (5) @(posedge s_axi_aclk);
        #1;
        check_led(4'b1111, "during reset");
        @(negedge s_axi_aclk);
        s_axi_aresetn <= 1'b1;
        repeat (3) @(posedge s_axi_aclk);

        expect_read(REG_ID, EXPECT_ID, "ID");
        expect_read(REG_STATUS, EXPECT_STATUS, "STATUS");
        expect_read(REG_VERSION, EXPECT_VERSION, "VERSION");
        expect_read(REG_LEDS, 32'h0000_0000, "LEDS reset");
        check_led(4'b1111, "after reset (LEDS=0)");

        // LEDS = 0x5 -> bits 0 and 2 lit -> led_n = ~0101 = 1010.
        axi_write(REG_LEDS, 32'h0000_0005, 4'hF);
        expect_read(REG_LEDS, 32'h0000_0005, "LEDS after write 0x5");
        check_led(4'b1010, "LEDS=0x5");

        // LEDS = 0xF -> all lit -> led_n = 0000.
        axi_write(REG_LEDS, 32'h0000_000F, 4'hF);
        expect_read(REG_LEDS, 32'h0000_000F, "LEDS after write 0xF");
        check_led(4'b0000, "LEDS=0xF");

        // Upper bits ignored: write 0xFFFFFFFF -> read 0xF, led_n = 0000.
        axi_write(REG_LEDS, 32'hFFFF_FFFF, 4'hF);
        expect_read(REG_LEDS, 32'h0000_000F, "LEDS after write 0xFFFFFFFF");
        check_led(4'b0000, "LEDS=0xFFFFFFFF");

        // Write 0 -> all off.
        axi_write(REG_LEDS, 32'h0000_0000, 4'hF);
        expect_read(REG_LEDS, 32'h0000_0000, "LEDS after write 0");
        check_led(4'b1111, "LEDS=0");

        // Read-only registers ignore writes.
        axi_write(REG_ID, 32'hDEAD_BEEF, 4'hF);
        expect_read(REG_ID, EXPECT_ID, "ID after write");
        axi_write(REG_STATUS, 32'h1234_5678, 4'hF);
        expect_read(REG_STATUS, EXPECT_STATUS, "STATUS after write");
        axi_write(REG_VERSION, 32'hCAFE_BABE, 4'hF);
        expect_read(REG_VERSION, EXPECT_VERSION, "VERSION after write");

        // Unmapped reads return 0; unmapped writes ignored and return OKAY.
        expect_read(16'h0010, 32'h0000_0000, "unmapped 0x0010");
        expect_read(16'h0100, 32'h0000_0000, "unmapped 0x0100");
        expect_read(16'hFFFC, 32'h0000_0000, "unmapped 0xFFFC");
        axi_write(REG_LEDS, 32'h0000_0003, 4'hF);
        axi_write(16'h0010, 32'hFFFF_FFFF, 4'hF);
        expect_read(REG_LEDS, 32'h0000_0003, "LEDS after unmapped write");
        check_led(4'b1100, "LEDS=0x3");

        // Independent AW/W arrival order (AW first, then W first).
        axi_write_split(REG_LEDS, 32'h0000_000A, 1'b0);
        expect_read(REG_LEDS, 32'h0000_000A, "LEDS after AW-first write");
        check_led(4'b0101, "LEDS=0xA");
        axi_write_split(REG_LEDS, 32'h0000_0006, 1'b1);
        expect_read(REG_LEDS, 32'h0000_0006, "LEDS after W-first write");
        check_led(4'b1001, "LEDS=0x6");

        // Byte strobe 0 off leaves LEDS unchanged (full-strobe contract still OKAY).
        axi_write(REG_LEDS, 32'h0000_0009, 4'hE);
        expect_read(REG_LEDS, 32'h0000_0006, "LEDS after wstrb[0]=0 write");
        check_led(4'b1001, "LEDS=0x6 after strobe-off write");

        // Asynchronous reset clears LEDS = 0 -> led_n = 1111.
        @(negedge s_axi_aclk);
        s_axi_aresetn <= 1'b0;
        #1;
        check_led(4'b1111, "LEDS cleared by reset");
        @(negedge s_axi_aclk);
        s_axi_aresetn <= 1'b1;
        repeat (2) @(posedge s_axi_aclk);
        expect_read(REG_LEDS, 32'h0000_0000, "LEDS after reset");
        expect_read(REG_VERSION, EXPECT_VERSION, "VERSION after reset");

        if (errors == 0) begin
            $display("TEST_PASS");
        end else begin
            $display("TEST_FAIL: %0d error(s)", errors);
        end
        $finish;
    end

endmodule
