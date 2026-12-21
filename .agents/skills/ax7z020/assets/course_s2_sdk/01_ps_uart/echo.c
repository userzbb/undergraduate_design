/* PS7 initialization configures UART1 (MIO48/49) at 115200 8N1. */
#include "xparameters.h"
#include "xuartps_hw.h"

int main(void)
{
    const u32 uart = XPAR_PS7_UART_1_BASEADDR;
    for (;;) {
        u8 byte = XUartPs_RecvByte(uart);
        XUartPs_SendByte(uart, byte);
    }
}
