/* AX7Z020 bare metal. AXI DMA simple mode -> AXIS FIFO -> same DMA.
 * Connect S2MM interrupt to PS GIC. Use the matching standalone BSP. */
#include "xaxidma.h"
#include "xil_cache.h"
#include "xil_exception.h"
#include "xil_printf.h"
#include "xparameters.h"
#include "xscugic.h"

#define IRQ_ID XPAR_FABRIC_AXI_DMA_0_S2MM_INTROUT_INTR
#define RX XAXIDMA_DEVICE_TO_DMA
#define TX XAXIDMA_DMA_TO_DEVICE
#define LIMIT 10000000U
static XAxiDma dma;
static XScuGic gic;
static u8 source[320] __attribute__((aligned(64)));
static u8 target[320] __attribute__((aligned(64)));
static volatile u32 received;

static void s2mm_event(void *context)
{
    XAxiDma *engine = context;
    u32 irq = XAxiDma_IntrGetIrq(engine, RX);
    XAxiDma_IntrAckIrq(engine, irq, RX);
    received |= irq;
}

static int setup(void)
{
    XAxiDma_Config *dc = XAxiDma_LookupConfig(XPAR_AXIDMA_0_DEVICE_ID);
    XScuGic_Config *gc = XScuGic_LookupConfig(XPAR_SCUGIC_SINGLE_DEVICE_ID);
    if (!dc || !gc || XAxiDma_CfgInitialize(&dma, dc) != XST_SUCCESS ||
        XAxiDma_HasSg(&dma)) return XST_FAILURE;
    if (XScuGic_CfgInitialize(&gic, gc, gc->CpuBaseAddress) != XST_SUCCESS ||
        XScuGic_Connect(&gic, IRQ_ID, s2mm_event, &dma) != XST_SUCCESS)
        return XST_FAILURE;
    Xil_ExceptionInit();
    Xil_ExceptionRegisterHandler(XIL_EXCEPTION_ID_INT,
        (Xil_ExceptionHandler)XScuGic_InterruptHandler, &gic);
    XAxiDma_IntrDisable(&dma, XAXIDMA_IRQ_ALL_MASK, TX);
    XAxiDma_IntrAckIrq(&dma, XAXIDMA_IRQ_ALL_MASK, RX);
    XAxiDma_IntrEnable(&dma, XAXIDMA_IRQ_IOC_MASK | XAXIDMA_IRQ_ERROR_MASK, RX);
    XScuGic_Enable(&gic, IRQ_ID);
    Xil_ExceptionEnable();
    return XST_SUCCESS;
}

static int transfer(unsigned seed)
{
    for (unsigned i = 0; i < sizeof source; ++i) {
        source[i] = (u8)(seed + i);
        target[i] = (u8)~source[i];
    }
    Xil_DCacheFlushRange((UINTPTR)source, sizeof source);
    Xil_DCacheFlushRange((UINTPTR)target, sizeof target);
    received = 0;
    if (XAxiDma_SimpleTransfer(&dma, (UINTPTR)target, sizeof target, RX) != XST_SUCCESS ||
        XAxiDma_SimpleTransfer(&dma, (UINTPTR)source, sizeof source, TX) != XST_SUCCESS)
        return XST_FAILURE;
    for (unsigned spin = 0; spin < LIMIT; ++spin) {
        u32 irq = received;
        if (irq & XAXIDMA_IRQ_ERROR_MASK) break;
        if (!(irq & XAXIDMA_IRQ_IOC_MASK) || XAxiDma_Busy(&dma, TX)) continue;
        if (XAxiDma_ReadReg(dma.RegBase + XAXIDMA_RX_OFFSET,
                           XAXIDMA_BUFFLEN_OFFSET) != sizeof target) break;
        Xil_DCacheInvalidateRange((UINTPTR)target, sizeof target);
        for (unsigned i = 0; i < sizeof target; ++i) {
            if (target[i] != source[i]) {
                xil_printf("Mismatch at %u: %02x != %02x\r\n", i, target[i], source[i]);
                return XST_FAILURE;
            }
        }
        return XST_SUCCESS;
    }
    return XST_FAILURE;
}

int main(void)
{
    if (setup() != XST_SUCCESS) {
        xil_printf("Check DMA mode and GIC configuration\r\n");
        return XST_FAILURE;
    }
    if (transfer(12) || transfer(97)) {
        xil_printf("DMA failed: MM2S=%08x S2MM=%08x IRQ=%08x\r\n",
            XAxiDma_ReadReg(dma.RegBase + XAXIDMA_TX_OFFSET, XAXIDMA_SR_OFFSET),
            XAxiDma_ReadReg(dma.RegBase + XAXIDMA_RX_OFFSET, XAXIDMA_SR_OFFSET), received);
        XAxiDma_Reset(&dma);
        return XST_FAILURE;
    }
    xil_printf("PASS: 2 x 320 bytes\r\n");
    return XST_SUCCESS;
}
