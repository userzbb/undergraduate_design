`timescale 1ns / 1ps
// audio_ctrl_top - minimal AXI4-Lite slave for the AX7Z020 architecture B PL.
//
// Base address 0x4000_0000, 64 KB window, 32-bit data, 16-bit byte address,
// clock s_axi_aclk = PS FCLK0 (100 MHz), active-low reset s_axi_aresetn.
//
// Register map:
//   0x0000 ID      (RO) 32'h4155_4449 ("AUDI")
//   0x0004 STATUS  (RO) 32'h0000_0000
//   0x0008 VERSION (RO) 32'h0001_0000
//   0x000C LEDS    (RW) [3:0] logical LED state (1 = lit), reset 0
//
// led_n = ~LEDS[3:0] (board LEDs are active low). Unmapped reads return 0,
// unmapped writes are ignored, responses are always OKAY. No interrupts/DMA.
module audio_ctrl_top (
    input  logic        s_axi_aclk,
    input  logic        s_axi_aresetn,
    // AXI4-Lite write address
    input  logic [15:0] s_axi_awaddr,
    input  logic [2:0]  s_axi_awprot,
    input  logic        s_axi_awvalid,
    output logic        s_axi_awready,
    // AXI4-Lite write data
    input  logic [31:0] s_axi_wdata,
    input  logic [3:0]  s_axi_wstrb,
    input  logic        s_axi_wvalid,
    output logic        s_axi_wready,
    // AXI4-Lite write response
    output logic [1:0]  s_axi_bresp,
    output logic        s_axi_bvalid,
    input  logic        s_axi_bready,
    // AXI4-Lite read address
    input  logic [15:0] s_axi_araddr,
    input  logic [2:0]  s_axi_arprot,
    input  logic        s_axi_arvalid,
    output logic        s_axi_arready,
    // AXI4-Lite read data
    output logic [31:0] s_axi_rdata,
    output logic [1:0]  s_axi_rresp,
    output logic        s_axi_rvalid,
    input  logic        s_axi_rready,
    // Board LEDs, active low (bit 0 = LED1 .. bit 3 = LED4)
    output logic [3:0]  led_n
);

    localparam logic [31:0] AUDIO_CTRL_ID      = 32'h4155_4449;
    localparam logic [31:0] AUDIO_CTRL_STATUS  = 32'h0000_0000;
    localparam logic [31:0] AUDIO_CTRL_VERSION = 32'h0001_0000;

    localparam logic [13:0] IDX_ID      = 14'h0000; // 0x0000
    localparam logic [13:0] IDX_STATUS  = 14'h0001; // 0x0004
    localparam logic [13:0] IDX_VERSION = 14'h0002; // 0x0008
    localparam logic [13:0] IDX_LEDS    = 14'h0003; // 0x000C

    logic [3:0]  led_reg;

    // Write channel: capture AW and W independently, commit once both are held.
    logic [15:0] awaddr_q;
    logic        aw_hold_q;
    logic [31:0] wdata_q;
    logic [3:0]  wstrb_q;
    logic        w_hold_q;

    assign s_axi_awready = s_axi_aresetn && !aw_hold_q && !s_axi_bvalid;
    assign s_axi_wready  = s_axi_aresetn && !w_hold_q  && !s_axi_bvalid;
    assign s_axi_bresp   = 2'b00;

    wire aw_fire = s_axi_awvalid && s_axi_awready;
    wire w_fire  = s_axi_wvalid  && s_axi_wready;

    wire wr_commit = (aw_hold_q || aw_fire) && (w_hold_q || w_fire) && !s_axi_bvalid;

    wire [15:0] wr_addr = aw_hold_q ? awaddr_q : s_axi_awaddr;
    wire [31:0] wr_data = w_hold_q  ? wdata_q  : s_axi_wdata;
    wire [3:0]  wr_strb = w_hold_q  ? wstrb_q  : s_axi_wstrb;

    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn) begin
            led_reg      <= 4'h0;
            awaddr_q     <= 16'h0000;
            aw_hold_q    <= 1'b0;
            wdata_q      <= 32'h0000_0000;
            wstrb_q      <= 4'h0;
            w_hold_q     <= 1'b0;
            s_axi_bvalid <= 1'b0;
        end else begin
            if (s_axi_bvalid && s_axi_bready)
                s_axi_bvalid <= 1'b0;

            if (aw_fire) begin
                awaddr_q  <= s_axi_awaddr;
                aw_hold_q <= 1'b1;
            end

            if (w_fire) begin
                wdata_q  <= s_axi_wdata;
                wstrb_q  <= s_axi_wstrb;
                w_hold_q <= 1'b1;
            end

            if (wr_commit) begin
                if (wr_addr[15:2] == IDX_LEDS && wr_strb[0])
                    led_reg <= wr_data[3:0];
                aw_hold_q    <= 1'b0;
                w_hold_q     <= 1'b0;
                s_axi_bvalid <= 1'b1;
            end
        end
    end

    // Read channel: single outstanding read, zero wait state when idle.
    assign s_axi_arready = s_axi_aresetn && !s_axi_rvalid;

    wire ar_fire = s_axi_arvalid && s_axi_arready;

    always_ff @(posedge s_axi_aclk or negedge s_axi_aresetn) begin
        if (!s_axi_aresetn) begin
            s_axi_rdata  <= 32'h0000_0000;
            s_axi_rresp  <= 2'b00;
            s_axi_rvalid <= 1'b0;
        end else begin
            if (s_axi_rvalid && s_axi_rready)
                s_axi_rvalid <= 1'b0;

            if (ar_fire) begin
                s_axi_rvalid <= 1'b1;
                s_axi_rresp  <= 2'b00;
                case (s_axi_araddr[15:2])
                    IDX_ID:      s_axi_rdata <= AUDIO_CTRL_ID;
                    IDX_STATUS:  s_axi_rdata <= AUDIO_CTRL_STATUS;
                    IDX_VERSION: s_axi_rdata <= AUDIO_CTRL_VERSION;
                    IDX_LEDS:    s_axi_rdata <= {28'h000_0000, led_reg};
                    default:     s_axi_rdata <= 32'h0000_0000;
                endcase
            end
        end
    end

    // Board LEDs are active low: logical 1 in LEDS lights the LED (pin low).
    assign led_n = ~led_reg;

endmodule
