// One tick per invocation at II=1. High means LED off.
void led_register(bool &led, unsigned total_cnt, unsigned high_cnt) {
#pragma HLS INTERFACE ap_none port=led
#pragma HLS INTERFACE s_axilite port=total_cnt bundle=control
#pragma HLS INTERFACE s_axilite port=high_cnt bundle=control
#pragma HLS INTERFACE ap_ctrl_none port=return
#pragma HLS PIPELINE II=1
    static unsigned tick = 0;
    led = total_cnt == 0 || tick < high_cnt;
    tick = tick + 1 >= total_cnt ? 0 : tick + 1;
}
