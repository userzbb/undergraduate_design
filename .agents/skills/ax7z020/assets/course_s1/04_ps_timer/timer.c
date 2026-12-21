#include "single_irq.h"
#include "xscutimer.h"
#include "xil_printf.h"

static volatile unsigned ticks;

static void tick(void *arg)
{
    XScuTimer *timer = arg;
    XScuTimer_ClearInterruptStatus(timer);
    ++ticks;
}

int main(void)
{
    static XScuTimer timer;
    XScuTimer_Config *cfg = XScuTimer_LookupConfig(XPAR_XSCUTIMER_0_DEVICE_ID);
    if (!cfg || XScuTimer_CfgInitialize(&timer, cfg, cfg->BaseAddr) != XST_SUCCESS)
        return XST_FAILURE;
    XScuTimer_Stop(&timer);
    XScuTimer_SetPrescaler(&timer, 0);
    XScuTimer_LoadTimer(&timer, XPAR_CPU_CORTEXA9_0_CPU_CLK_FREQ_HZ / 2U);
    XScuTimer_EnableAutoReload(&timer);
    XScuTimer_ClearInterruptStatus(&timer);
    if (install_irq(XPAR_SCUTIMER_INTR, tick, &timer)) return XST_FAILURE;
    XScuTimer_EnableInterrupt(&timer);
    XScuTimer_Start(&timer);
    unsigned last = 0;
    for (;;) {
        unsigned now = ticks;
        if (now != last) {
            last = now;
            xil_printf("seconds=%u\r\n", now);
        }
    }
}
