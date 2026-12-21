/* CAN0 internal loopback. Run with the controller dedicated to this test. */
#include "xcanps.h"
#include "xparameters.h"
#include "xil_printf.h"

int main(void)
{
    XCanPs can;
    XCanPs_Config *cfg = XCanPs_LookupConfig(XPAR_PS7_CAN_0_DEVICE_ID);
    if (!cfg || XCanPs_CfgInitialize(&can, cfg, cfg->BaseAddr) != XST_SUCCESS)
        return XST_FAILURE;
    int result = XCanPs_SelfTest(&can);
    xil_printf("CAN0 loopback: %s\r\n", result == XST_SUCCESS ? "PASS" : "FAIL");
    return result;
}
