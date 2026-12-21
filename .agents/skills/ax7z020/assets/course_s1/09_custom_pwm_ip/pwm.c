/* ax_pwm v1.0: 32-bit phase accumulator, active-low LED1. */
#include "xparameters.h"
#include "xil_io.h"
#include "sleep.h"

#define PWM XPAR_AX_PWM_0_S00_AXI_BASEADDR
#define CLOCK_HZ 50000000U

int main(void)
{
    const u32 step = ((200ULL << 32) + CLOCK_HZ / 2) / CLOCK_HZ;
    Xil_Out32(PWM, step);
    for (;;) {
        for (unsigned i = 0; i < 200; ++i) {
            unsigned percent = i <= 100 ? i : 200 - i;
            Xil_Out32(PWM + 4, (u32)(0xffffffffULL * percent / 100));
            usleep(10000);
        }
    }
}
