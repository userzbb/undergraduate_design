#include "xil_io.h"
#include "xil_mmu.h"
#include "mailbox.h"

int main(void)
{
    Xil_SetTlbAttributes(MAILBOX, NORM_NONCACHE);
    Xil_Out32(MAILBOX, CPU1_READY);
    __asm__ volatile("dsb sy" ::: "memory");
    for (;;) __asm__ volatile("wfe");
}
