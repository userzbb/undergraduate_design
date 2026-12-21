/* One interrupt source per standalone application. */
#ifndef AX7Z020_SINGLE_IRQ_H
#define AX7Z020_SINGLE_IRQ_H
#include "xparameters.h"
#include "xil_exception.h"
#include "xscugic.h"

static int install_irq(u32 irq, Xil_InterruptHandler handler, void *arg)
{
    static XScuGic gic;
    XScuGic_Config *cfg = XScuGic_LookupConfig(XPAR_SCUGIC_SINGLE_DEVICE_ID);
    if (!cfg || XScuGic_CfgInitialize(&gic, cfg, cfg->CpuBaseAddress) != XST_SUCCESS ||
        XScuGic_Connect(&gic, irq, handler, arg) != XST_SUCCESS)
        return XST_FAILURE;
    Xil_ExceptionInit();
    Xil_ExceptionRegisterHandler(XIL_EXCEPTION_ID_INT,
        (Xil_ExceptionHandler)XScuGic_InterruptHandler, &gic);
    XScuGic_Enable(&gic, irq);
    Xil_ExceptionEnable();
    return XST_SUCCESS;
}
#endif
