#include "xparameters.h"
#include "xled_register.h"

int main(void)
{
    XLed_register ip;
    if (XLed_register_Initialize(&ip, XPAR_LED_REGISTER_0_DEVICE_ID))
        return XST_FAILURE;
    XLed_register_Set_high_cnt(&ip, 50000000U);
    XLed_register_Set_total_cnt(&ip, 100000000U);
    return XST_SUCCESS;
}
