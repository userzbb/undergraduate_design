/* Load both ELFs first. CPU1 must be parked in the Zynq boot wait loop. */
#include "xil_io.h"
#include "xstatus.h"
#include "xil_mmu.h"
#include "xil_printf.h"
#include "xtime_l.h"
#include "mailbox.h"

int main(void)
{
    Xil_SetTlbAttributes(MAILBOX, NORM_NONCACHE);
    Xil_Out32(MAILBOX, 0);
    /* The boot vector is in the final cache line of the address space. */
    Xil_SetTlbAttributes(0xfff00000U, NORM_NONCACHE);
    Xil_Out32(0xfffffff0U, 0x20000000U);
    __asm__ volatile("dsb sy\nsev" ::: "memory");
    XTime start, now;
    XTime_GetTime(&start);
    do {
        if (Xil_In32(MAILBOX) == CPU1_READY) {
            xil_printf("CPU1 ready\r\n");
            return XST_SUCCESS;
        }
        XTime_GetTime(&now);
    } while (now - start < 5ULL * COUNTS_PER_SECOND);
    xil_printf("CPU1 timeout\r\n");
    return XST_FAILURE;
}
