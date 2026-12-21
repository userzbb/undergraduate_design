SUMMARY = "AX7Z020 DMAengine capture client"
LICENSE = "GPL-2.0-only"
LIC_FILES_CHKSUM = "file://${COMMON_LICENSE_DIR}/GPL-2.0-only;md5=801f80980d171dd6425610833a22dbe6"
FILESEXTRAPATHS:prepend := "${THISDIR}/../../../../driver:"
SRC_URI = "file://Makefile file://zcap.c file://zcap_uapi.h"
S = "${UNPACKDIR}"

inherit module

KERNEL_MODULE_AUTOLOAD += "zcap"
