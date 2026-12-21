// Match the SDK XAverage_float interface. Host submits 1..1024 samples.
float average_float(float *src, int num) {
#pragma HLS INTERFACE m_axi port=src offset=slave depth=1024
#pragma HLS INTERFACE s_axilite port=src bundle=control
#pragma HLS INTERFACE s_axilite port=num bundle=control
#pragma HLS INTERFACE s_axilite port=return bundle=control
    if (num < 1 || num > 1024) return 0.0f;
    double total = 0;
    for (int i = 0; i < num; ++i) {
#pragma HLS LOOP_TRIPCOUNT min=1 max=1024
        total += src[i];
    }
    return static_cast<float>(total / num);
}
