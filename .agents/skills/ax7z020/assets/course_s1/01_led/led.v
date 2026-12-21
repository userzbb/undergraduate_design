module led #(parameter integer PERIOD = 50000000) (
    input wire sys_clk,
    input wire rst_n,
    output reg [3:0] led
);
    reg [31:0] ticks;
    always @(posedge sys_clk or negedge rst_n) begin
        if (!rst_n) begin
            ticks <= 0;
            led <= 4'b0000;
        end else if (ticks == PERIOD - 1) begin
            ticks <= 0;
            led <= ~led;
        end else begin
            ticks <= ticks + 1'b1;
        end
    end
endmodule
