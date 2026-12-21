// Connect period and duty to the first two registers of an AXI4-Lite slave.
module ax_pwm (
    input wire clk, rst,
    input wire [31:0] period, duty,
    output reg pwm_out
);
    reg [31:0] phase;
    always @(posedge clk) begin
        if (rst) begin
            phase <= 0;
            pwm_out <= 1;
        end else begin
            phase <= phase + period;
            pwm_out <= phase >= duty;
        end
    end
endmodule
