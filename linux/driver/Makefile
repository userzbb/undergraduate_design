ifneq ($(KERNELRELEASE),)
obj-m += zcap.o
else
# Point at the Yocto (zynq-ax7z020-zcap) linux-xlnx build tree by default;
# override KERNEL_SRC / CROSS_COMPILE on the command line for other kernels.
KERNEL_SRC ?= /home/miku/Projects/ax7z020-edf-2026.2/sources/build/tmp/work/zynq_ax7z020_zcap-amd-linux-gnueabi/linux-xlnx/6.18.40+git+v2026.2/linux-zynq_ax7z020_zcap-standard-build
CROSS_COMPILE ?= /home/miku/Projects/ax7z020-edf-2026.2/sources/build/tmp/work/zynq_ax7z020_zcap-amd-linux-gnueabi/linux-xlnx/6.18.40+git+v2026.2/recipe-sysroot-native/usr/bin/arm-amd-linux-gnueabi/arm-amd-linux-gnueabi-
ARCH ?= arm

.PHONY: all modules_install clean
all:
	$(MAKE) -C $(KERNEL_SRC) M=$(CURDIR) ARCH=$(ARCH) CROSS_COMPILE=$(CROSS_COMPILE) modules
modules_install:
	$(MAKE) -C $(KERNEL_SRC) M=$(CURDIR) ARCH=$(ARCH) CROSS_COMPILE=$(CROSS_COMPILE) modules_install
# Do not delegate to the kernel's clean: it removes compile_commands.json too.
clean:
	$(RM) *.o *.ko *.mod *.mod.c .*.o .*.cmd .*.d Module.symvers modules.order
	$(RM) -r .tmp_versions
endif
