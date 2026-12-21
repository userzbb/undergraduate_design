/* Bare-metal PS XADC, default on-chip sequencer. No external input. */
#include "xadcps.h"
#include "xil_printf.h"
#include "xparameters.h"

int main(void)
{
    XAdcPs adc;
    XAdcPs_Config *cfg = XAdcPs_LookupConfig(XPAR_PS7_XADC_0_DEVICE_ID);
    if (!cfg || XAdcPs_CfgInitialize(&adc, cfg, cfg->BaseAddress) != XST_SUCCESS)
        return XST_FAILURE;
    u16 die = XAdcPs_GetAdcData(&adc, XADCPS_CH_TEMP);
    u16 core = XAdcPs_GetAdcData(&adc, XADCPS_CH_VCCINT);
    u16 aux = XAdcPs_GetAdcData(&adc, XADCPS_CH_VCCAUX);
    xil_printf("die=%d mC VCCINT=%d mV VCCAUX=%d mV\r\n",
        (int)(1000 * XAdcPs_RawToTemperature(die)),
        (int)(1000 * XAdcPs_RawToVoltage(core)),
        (int)(1000 * XAdcPs_RawToVoltage(aux)));
    return XST_SUCCESS;
}
