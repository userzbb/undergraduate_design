SUMMARY = "Coherent AXI DMA buffer char device (/dev/audio_dma) for audio_dsp"
DESCRIPTION = "Allocates a 64 KB coherent contiguous DMA buffer (16 x 4 KB slots), exposes mmap + ioctl physical address/size through /dev/audio_dma and autoloads as audio_dma."
LICENSE = "GPL-2.0-only"
LIC_FILES_CHKSUM = "file://${COMMON_LICENSE_DIR}/GPL-2.0-only;md5=4fbd65380cdd255951079008b364516c"

SRC_URI = " \
    file://Makefile \
    file://audio_dma.c \
"
S = "${UNPACKDIR}"

inherit module

# Load /dev/audio_dma at boot before audio-noded starts.
KERNEL_MODULE_AUTOLOAD += "audio_dma"

RPROVIDES:${PN} += "kernel-module-audio-dma"
