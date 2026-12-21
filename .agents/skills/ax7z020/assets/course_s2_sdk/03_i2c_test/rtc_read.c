/* DS1338 at 0x68. Set only its register pointer, never set the clock. */
#include "xparameters.h"
#include "xiicps.h"
#include "xil_printf.h"

static int idle(XIicPs *iic)
{
    for (unsigned n = 1000000; n; --n)
        if (!XIicPs_BusIsBusy(iic)) return XST_SUCCESS;
    return XST_FAILURE;
}

static int bcd(u8 value)
{
    if ((value & 15) > 9) return -1;
    return (value >> 4) * 10 + (value & 15);
}

int main(void)
{
    XIicPs bus;
    XIicPs_Config *cfg = XIicPs_LookupConfig(XPAR_XIICPS_0_DEVICE_ID);
    u8 reg = 0, data[3];
    if (!cfg || XIicPs_CfgInitialize(&bus, cfg, cfg->BaseAddress) ||
        XIicPs_SetSClk(&bus, 100000) || idle(&bus) ||
        XIicPs_MasterSendPolled(&bus, &reg, 1, 0x68) || idle(&bus) ||
        XIicPs_MasterRecvPolled(&bus, data, 3, 0x68) || idle(&bus)) {
        xil_printf("RTC read failed\r\n");
        return XST_FAILURE;
    }
    if (data[0] & 0x80) {
        xil_printf("RTC oscillator stopped\r\n");
        return XST_FAILURE;
    }
    int sec = bcd(data[0]), min = bcd(data[1]);
    int h12 = data[2] & 0x40;
    int hour = bcd(data[2] & (h12 ? 0x1f : 0x3f));
    if (sec < 0 || sec > 59 || min < 0 || min > 59 ||
        (h12 ? (hour < 1 || hour > 12) : (hour < 0 || hour > 23))) {
        xil_printf("Invalid RTC time\r\n");
        return XST_FAILURE;
    }
    if (h12) hour = hour % 12 + ((data[2] & 0x20) ? 12 : 0);
    xil_printf("RTC %02d:%02d:%02d\r\n", hour, min, sec);
    return XST_SUCCESS;
}
