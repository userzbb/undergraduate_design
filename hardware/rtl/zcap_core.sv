module zcap_core #(
    parameter integer SAMPLE_DIVISOR = 100,
    parameter integer FRAME_SLOTS = 8
) (
    (* X_INTERFACE_PARAMETER = "ASSOCIATED_BUSIF S_AXI:M_AXIS, ASSOCIATED_RESET aresetn, FREQ_HZ 100000000" *)
    input  logic        aclk,
    (* X_INTERFACE_PARAMETER = "POLARITY ACTIVE_LOW" *)
    input  logic        aresetn,
    input  logic [5:0]  s_axi_awaddr,
    input  logic        s_axi_awvalid,
    output logic        s_axi_awready,
    input  logic [31:0] s_axi_wdata,
    input  logic [3:0]  s_axi_wstrb,
    input  logic        s_axi_wvalid,
    output logic        s_axi_wready,
    output logic [1:0]  s_axi_bresp,
    output logic        s_axi_bvalid,
    input  logic        s_axi_bready,
    input  logic [5:0]  s_axi_araddr,
    input  logic        s_axi_arvalid,
    output logic        s_axi_arready,
    output logic [31:0] s_axi_rdata,
    output logic [1:0]  s_axi_rresp,
    output logic        s_axi_rvalid,
    input  logic        s_axi_rready,
    output logic [31:0] m_axis_tdata,
    output logic [3:0]  m_axis_tkeep,
    output logic        m_axis_tlast,
    output logic        m_axis_tvalid,
    input  logic        m_axis_tready
);
    localparam integer DIV_BITS = SAMPLE_DIVISOR > 1 ? $clog2(SAMPLE_DIVISOR) : 1;
    localparam logic [DIV_BITS-1:0] DIV_END = DIV_BITS'(SAMPLE_DIVISOR - 1);
    localparam logic [1:0] OKAY = 2'b00, SLVERR = 2'b10;

    logic have_aw, have_w;
    logic [5:0] write_address;
    logic [31:0] write_data;
    logic [3:0] write_strobe;
    logic write_request, write_ok;
    logic start_command, stop_command, clear_command;

    logic pulse_mode;
    logic signed [15:0] threshold;
    logic [63:0] pulse_index, frame_limit;
    logic active, overflow, stop_pending, quiescent;
    logic [63:0] source_samples, source_frames;
    logic [DIV_BITS-1:0] divider;
    logic signed [15:0] previous_value, sample_value;
    logic sample_tick, trigger;

    // A slot is published to the stream only once all 256 entries are written.
    localparam integer SLOT_BITS = $clog2(FRAME_SLOTS);
    (* ram_style = "distributed" *) logic [31:0] samples [0:FRAME_SLOTS*256-1];
    logic [FRAME_SLOTS-1:0] full;
    logic [SLOT_BITS-1:0] write_slot, read_slot;
    logic [8:0] tx_word;
    logic [7:0] tx_sample;
    logic [63:0] first_sample;
    logic tx_done, last_sample;

    assign quiescent = !active && full == '0;
    assign s_axi_awready = !have_aw && !s_axi_bvalid;
    assign s_axi_wready = !have_w && !s_axi_bvalid;
    assign s_axi_arready = !s_axi_rvalid;
    assign write_request = have_aw && have_w && !s_axi_bvalid;

    always_comb begin
        write_ok = 1'b0;
        if (write_strobe == 4'hf) begin
            case (write_address)
                6'h04: case (write_data)
                    32'd1: write_ok = quiescent && !overflow;
                    32'd2: write_ok = 1'b1;
                    32'd4: write_ok = !active;
                    default: write_ok = 1'b0;
                endcase
                6'h0c: write_ok = quiescent && write_data <= 32'd1;
                6'h10: write_ok = quiescent && write_data[31:16] == 0;
                6'h14, 6'h18, 6'h1c, 6'h20: write_ok = quiescent;
                default: write_ok = 1'b0;
            endcase
        end
    end

    assign start_command = write_request && write_ok && write_address == 6'h04 && write_data == 32'd1;
    assign stop_command = write_request && write_ok && write_address == 6'h04 && write_data == 32'd2;
    assign clear_command = write_request && write_ok && write_address == 6'h04 && write_data == 32'd4;

    always_ff @(posedge aclk) begin
        if (!aresetn) begin
            have_aw <= 0;
            have_w <= 0;
            s_axi_bvalid <= 0;
            s_axi_bresp <= OKAY;
            s_axi_rvalid <= 0;
            s_axi_rdata <= 0;
            s_axi_rresp <= OKAY;
            pulse_mode <= 0;
            threshold <= 0;
            pulse_index <= 0;
            frame_limit <= 0;
        end else begin
            if (s_axi_awvalid && s_axi_awready) begin
                have_aw <= 1;
                write_address <= s_axi_awaddr;
            end
            if (s_axi_wvalid && s_axi_wready) begin
                have_w <= 1;
                write_data <= s_axi_wdata;
                write_strobe <= s_axi_wstrb;
            end
            if (s_axi_bvalid && s_axi_bready)
                s_axi_bvalid <= 0;
            if (write_request) begin
                have_aw <= 0;
                have_w <= 0;
                s_axi_bvalid <= 1;
                s_axi_bresp <= write_ok ? OKAY : SLVERR;
                if (write_ok) begin
                    case (write_address)
                        6'h0c: pulse_mode <= write_data[0];
                        6'h10: threshold <= write_data[15:0];
                        6'h14: pulse_index[31:0] <= write_data;
                        6'h18: pulse_index[63:32] <= write_data;
                        6'h1c: frame_limit[31:0] <= write_data;
                        6'h20: frame_limit[63:32] <= write_data;
                        default: begin end
                    endcase
                end
            end
            if (s_axi_rvalid && s_axi_rready)
                s_axi_rvalid <= 0;
            if (s_axi_arvalid && s_axi_arready) begin
                s_axi_rvalid <= 1;
                s_axi_rresp <= OKAY;
                case (s_axi_araddr)
                    6'h00: s_axi_rdata <= 32'd1;
                    6'h08: s_axi_rdata <= {29'd0, quiescent, overflow, active};
                    6'h0c: s_axi_rdata <= {31'd0, pulse_mode};
                    6'h10: s_axi_rdata <= {16'd0, threshold};
                    6'h14: s_axi_rdata <= pulse_index[31:0];
                    6'h18: s_axi_rdata <= pulse_index[63:32];
                    6'h1c: s_axi_rdata <= frame_limit[31:0];
                    6'h20: s_axi_rdata <= frame_limit[63:32];
                    6'h24: s_axi_rdata <= source_samples[31:0];
                    6'h28: s_axi_rdata <= source_samples[63:32];
                    6'h2c: s_axi_rdata <= source_frames[31:0];
                    6'h30: s_axi_rdata <= source_frames[63:32];
                    default: begin
                        s_axi_rdata <= 0;
                        s_axi_rresp <= SLVERR;
                    end
                endcase
            end
        end
    end

    assign sample_tick = active && divider == DIV_END;
    assign last_sample = &source_samples[7:0];
    assign sample_value = pulse_mode ? (source_samples == pulse_index ? 16'sd1024 : -16'sd1024)
                                     : $signed(source_samples[15:0]);
    assign trigger = source_samples != 0 && previous_value < threshold && sample_value >= threshold;
    assign m_axis_tvalid = full[read_slot];
    assign m_axis_tkeep = 4'hf;
    assign m_axis_tlast = tx_word == 9'd263;
    assign tx_done = m_axis_tvalid && m_axis_tready && m_axis_tlast;
    assign tx_sample = tx_word[7:0] - 8'd8;
    assign first_sample = source_frames << 8;

    always_comb begin
        case (tx_word)
            9'd0: m_axis_tdata = 32'h5041435a;
            9'd1: m_axis_tdata = 32'h00200001;
            9'd2: m_axis_tdata = source_frames[31:0];
            9'd3: m_axis_tdata = source_frames[63:32];
            9'd4: m_axis_tdata = first_sample[31:0];
            9'd5: m_axis_tdata = first_sample[63:32];
            9'd6: m_axis_tdata = 32'h00040100;
            9'd7: m_axis_tdata = 32'd0;
            default: m_axis_tdata = samples[{read_slot, tx_sample}];
        endcase
    end

    always_ff @(posedge aclk) begin
        if (!aresetn || clear_command || start_command) begin
            active <= aresetn && start_command;
            overflow <= 0;
            stop_pending <= 0;
            source_samples <= 0;
            source_frames <= 0;
            previous_value <= 0;
            divider <= 0;
            full <= 0;
            write_slot <= 0;
            read_slot <= 0;
            tx_word <= 0;
        end else begin
            if (m_axis_tvalid && m_axis_tready) begin
                if (tx_done) begin
                    full[read_slot] <= 0;
                    read_slot <= read_slot == SLOT_BITS'(FRAME_SLOTS - 1) ? '0 : read_slot + 1'b1;
                    tx_word <= 0;
                    source_frames <= source_frames + 1'b1;
                end else begin
                    tx_word <= tx_word + 1'b1;
                end
            end
            if (active) begin
                divider <= sample_tick ? '0 : divider + 1'b1;
                if (stop_command)
                    stop_pending <= 1;
                if ((stop_pending || stop_command) && source_samples[7:0] == 0) begin
                    active <= 0;
                end else if (sample_tick) begin
                    if (full[write_slot] && !(tx_done && read_slot == write_slot)) begin
                        overflow <= 1;
                        active <= 0;
                    end else begin
                        samples[{write_slot, source_samples[7:0]}] <= {15'd0, trigger, sample_value};
                        source_samples <= source_samples + 1'b1;
                        previous_value <= sample_value;
                        if (last_sample) begin
                            full[write_slot] <= 1;
                            write_slot <= write_slot == SLOT_BITS'(FRAME_SLOTS - 1) ? '0 : write_slot + 1'b1;
                            if (stop_pending || stop_command ||
                                (frame_limit != 0 && (source_samples >> 8) + 64'd1 == frame_limit))
                                active <= 0;
                        end
                    end
                end
            end
        end
    end
endmodule
