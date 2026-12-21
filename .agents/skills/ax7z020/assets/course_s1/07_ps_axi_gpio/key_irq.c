#include "single_irq.h"
#include "xgpio.h"
#include "sleep.h"
#include "xil_printf.h"

static volatile int changed;

static void key_event(void *arg)
{
    XGpio *key = arg;
    XGpio_InterruptClear(key, XGPIO_IR_CH1_MASK);
    changed = 1;
}

int main(void)
{
    static XGpio key, leds;
    if (XGpio_Initialize(&key, XPAR_AXI_GPIO_1_DEVICE_ID) ||
        XGpio_Initialize(&leds, XPAR_AXI_GPIO_0_DEVICE_ID)) return XST_FAILURE;
    XGpio_SetDataDirection(&key, 1, 1);
    XGpio_SetDataDirection(&leds, 1, 0);
    XGpio_InterruptClear(&key, XGPIO_IR_CH1_MASK);
    if (install_irq(XPAR_FABRIC_AXI_GPIO_1_IP2INTC_IRPT_INTR, key_event, &key))
        return XST_FAILURE;
    XGpio_InterruptEnable(&key, XGPIO_IR_CH1_MASK);
    XGpio_InterruptGlobalEnable(&key);
    changed = 1;
    unsigned previous = 2;
    for (;;) {
        if (!changed) continue;
        changed = 0;
        usleep(20000);
        if (changed) continue;
        unsigned level = XGpio_DiscreteRead(&key, 1) & 1U;
        if (level != previous) {
            XGpio_DiscreteWrite(&leds, 1, 0xEU | level);
            xil_printf("KEY1=%u\r\n", level);
            previous = level;
        }
    }
}
