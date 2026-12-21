/* xilffs standalone BSP. Read a small prefix of BOOT.BIN without modifying it. */
#include <stddef.h>
#include "ff.h"
#include "xil_printf.h"
#include "xstatus.h"

int main(void)
{
    static FATFS fs;
    static FIL file;
    BYTE data[16];
    UINT count = 0;
    FRESULT result = f_mount(&fs, "0:", 1);
    if (result == FR_OK) result = f_open(&file, "0:/BOOT.BIN", FA_READ);
    if (result == FR_OK) {
        result = f_read(&file, data, sizeof data, &count);
        FRESULT close_status = f_close(&file);
        if (result == FR_OK) result = close_status;
    }
    f_mount(NULL, "0:", 0);
    if (result != FR_OK || count != sizeof data) {
        xil_printf("SD result=%d bytes=%u\r\n", (int)result, count);
        return XST_FAILURE;
    }
    xil_printf("BOOT.BIN prefix:");
    for (unsigned i = 0; i < count; ++i) xil_printf(" %02x", data[i]);
    xil_printf("\r\n");
    return XST_SUCCESS;
}
