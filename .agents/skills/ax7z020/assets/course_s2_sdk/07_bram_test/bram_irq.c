/* Use only with the S2 pl_bram_ctrl block and dedicated BRAM. */
#include <stddef.h>
#include "single_irq.h"
#include "xil_io.h"
#include "xil_printf.h"

#define CTRL XPAR_PL_BRAM_CTRL_0_S00_AXI_BASEADDR
#define DATA XPAR_BRAM_0_BASEADDR
static volatile int done;

static void completion(void *arg)
{
    (void)arg;
    Xil_Out32(CTRL, 2);
    done = 1;
}

int main(void)
{
    const unsigned offset = 16, bytes = 64, seed = 5;
    Xil_Out32(CTRL, 2);
    if (install_irq(XPAR_FABRIC_PL_BRAM_CTRL_0_INTR_INTR, completion, NULL))
        return XST_FAILURE;
    for (unsigned i = 0; i < bytes; i += 4) Xil_Out32(DATA + offset + i, 0);
    Xil_Out32(CTRL + 4, seed);
    Xil_Out32(CTRL + 8, bytes);
    Xil_Out32(CTRL + 12, offset);
    Xil_Out32(CTRL, 1);
    for (unsigned left = 10000000; !done && left; --left) {}
    if (!done) {
        xil_printf("BRAM IRQ timeout\r\n");
        return XST_FAILURE;
    }
    for (unsigned i = 0; i < bytes; i += 4) {
        if (Xil_In32(DATA + offset + i) != seed + i / 4) {
            xil_printf("BRAM mismatch at byte %u\r\n", offset + i);
            return XST_FAILURE;
        }
    }
    xil_printf("BRAM PASS\r\n");
    return XST_SUCCESS;
}
