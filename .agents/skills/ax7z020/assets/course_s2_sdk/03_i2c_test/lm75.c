/* LM75: 7-bit address 0x48, register 0, signed 9-bit temperature. */
#include "xiicps.h"
#include "xparameters.h"
#include "xil_printf.h"

static int wait_idle(XIicPs *bus)
{
    for (unsigned left = 1000000; left; --left)
        if (!XIicPs_BusIsBusy(bus)) return XST_SUCCESS;
    return XST_FAILURE;
}

int main(void)
{
    XIicPs bus;
    XIicPs_Config *cfg = XIicPs_LookupConfig(XPAR_XIICPS_0_DEVICE_ID);
    u8 reg = 0, data[2];
    if (!cfg || XIicPs_CfgInitialize(&bus, cfg, cfg->BaseAddress) != XST_SUCCESS ||
        XIicPs_SetSClk(&bus, 100000) != XST_SUCCESS || wait_idle(&bus) ||
        XIicPs_MasterSendPolled(&bus, &reg, 1, 0x48) != XST_SUCCESS || wait_idle(&bus) ||
        XIicPs_MasterRecvPolled(&bus, data, 2, 0x48) != XST_SUCCESS || wait_idle(&bus)) {
        xil_printf("LM75 read failed\r\n");
        return XST_FAILURE;
    }
    int half_degrees = (int)data[0] * 2 + (data[1] >> 7);
    if (half_degrees >= 256) half_degrees -= 512;
    xil_printf("LM75=%d mC\r\n", half_degrees * 500);
    return XST_SUCCESS;
}
