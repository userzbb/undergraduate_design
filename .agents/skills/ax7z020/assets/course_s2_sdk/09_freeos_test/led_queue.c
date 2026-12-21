/* FreeRTOS BSP. A periodic producer drives a queue, one consumer owns GPIO. */
#include "FreeRTOS.h"
#include "task.h"
#include "queue.h"
#include "xgpio.h"
#include "xparameters.h"
#include "xil_printf.h"

static XGpio gpio;
static QueueHandle_t queue;

static void produce(void *arg)
{
    (void)arg;
    TickType_t wake = xTaskGetTickCount();
    u32 level = 0;
    for (;;) {
        xQueueSend(queue, &level, portMAX_DELAY);
        level ^= 1;
        vTaskDelayUntil(&wake, configTICK_RATE_HZ / 2);
    }
}

static void display(void *arg)
{
    (void)arg;
    u32 level;
    for (;;) {
        if (xQueueReceive(queue, &level, portMAX_DELAY) == pdTRUE)
            XGpio_DiscreteWrite(&gpio, 1, level);
    }
}

int main(void)
{
    if (XGpio_Initialize(&gpio, XPAR_AXI_GPIO_0_DEVICE_ID)) return XST_FAILURE;
    XGpio_SetDataDirection(&gpio, 1, 0);
    queue = xQueueCreate(1, sizeof(u32));
    if (!queue || xTaskCreate(display, "LED", configMINIMAL_STACK_SIZE, NULL, 2, NULL) != pdPASS ||
        xTaskCreate(produce, "tick", configMINIMAL_STACK_SIZE, NULL, 1, NULL) != pdPASS) {
        xil_printf("FreeRTOS allocation failed\r\n");
        return XST_FAILURE;
    }
    vTaskStartScheduler();
    return XST_FAILURE;
}
