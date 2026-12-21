#ifndef ZCAP_UAPI_H
#define ZCAP_UAPI_H

#include <linux/ioctl.h>
#include <linux/types.h>

#define ZCAP_ABI_VERSION 1U
#define ZCAP_SAMPLES_PER_FRAME 256U
#define ZCAP_FRAME_BYTES 1056U
#define ZCAP_RATE_HZ 1000000U
#define ZCAP_MODE_RAMP 0U
#define ZCAP_MODE_PULSE 1U

#define ZCAP_STATE_IDLE 0U
#define ZCAP_STATE_RUNNING 1U
#define ZCAP_STATE_STOPPING 2U
#define ZCAP_STATE_TERMINAL 3U

#define ZCAP_FAULT_NONE 0U
#define ZCAP_FAULT_OVERFLOW 1U
#define ZCAP_FAULT_DMA 2U
#define ZCAP_FAULT_TIMEOUT 3U

struct zcap_start {
    __u32 version;
    __u32 size;
    __u32 mode;
    __s32 threshold;
    __u64 pulse_index;
    __u64 frame_limit;
};

struct zcap_status {
    __u32 version;
    __u32 size;
    __u32 state;
    __u32 fault;
    __u64 source_samples;
    __u64 source_frames;
    __u64 dma_frames;
};

#define ZCAP_IOC_GET_ABI _IOR('Z', 0, __u32)
#define ZCAP_IOC_START _IOW('Z', 1, struct zcap_start)
#define ZCAP_IOC_STATUS _IOR('Z', 2, struct zcap_status)
#define ZCAP_IOC_STOP _IO('Z', 3)
#define ZCAP_IOC_ABORT _IO('Z', 4)

#endif
