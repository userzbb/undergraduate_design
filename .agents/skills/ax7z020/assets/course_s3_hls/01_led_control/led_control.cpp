// 50 MHz ap_clk. Drive LED1 low for the first half of each second.
void led_control(bool &led) {
#pragma HLS INTERFACE ap_none port=led
#pragma HLS INTERFACE ap_ctrl_none port=return
#pragma HLS PIPELINE II=1
    static unsigned tick = 0;
    led = tick >= 25000000U;
    tick = tick == 49999999U ? 0 : tick + 1;
}
