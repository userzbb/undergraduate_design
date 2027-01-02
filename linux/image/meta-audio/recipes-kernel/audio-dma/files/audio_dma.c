// SPDX-License-Identifier: GPL-2.0
/*
 * audio_dma - coherent AXI DMA buffer for audio_dsp_top (AX7Z020 / Zynq-7000)
 *
 * Allocates one physically contiguous, cache-coherent 64 KB DMA buffer
 * (16 slots of 4 KB), exposes it as /dev/audio_dma and lets the daemon
 *   - mmap() the coherent (non-cached) CPU mapping, and
 *   - ioctl(AUDIO_DMA_IOC_GET_INFO) the physical address, size and slot
 *     geometry for the AXI DMA (simple mode MM2S/S2MM) transfers.
 *
 * The device is registered from a simple platform device so probe/remove
 * allocate and free the coherent buffer and the char device together.
 */

#include <linux/module.h>
#include <linux/kernel.h>
#include <linux/version.h>
#include <linux/init.h>
#include <linux/platform_device.h>
#include <linux/cdev.h>
#include <linux/fs.h>
#include <linux/device.h>
#include <linux/dma-mapping.h>
#include <linux/mm.h>
#include <linux/slab.h>
#include <linux/string.h>
#include <linux/uaccess.h>
#include <linux/ioctl.h>

#define AUDIO_DMA_NAME      "audio_dma"
#define AUDIO_DMA_BUF_SIZE  (64 * 1024)
#define AUDIO_DMA_SLOT_SIZE 4096
#define AUDIO_DMA_SLOTS     (AUDIO_DMA_BUF_SIZE / AUDIO_DMA_SLOT_SIZE)

struct audio_dma_info {
	__u64 phys;
	__u32 size;
	__u32 slot_size;
	__u32 slots;
	__u32 reserved;
};

#define AUDIO_DMA_IOC_MAGIC 'a'
#define AUDIO_DMA_IOC_GET_INFO \
	_IOR(AUDIO_DMA_IOC_MAGIC, 1, struct audio_dma_info)

struct audio_dma_dev {
	struct device *dev;
	void *cpu_addr;
	dma_addr_t dma_handle;
	struct cdev cdev;
	dev_t devt;
	struct device *chardev;
};

static struct class *audio_dma_class;
static struct platform_device *audio_dma_pdev;
static struct audio_dma_dev *audio_dma_instance;

static int audio_dma_open(struct inode *inode, struct file *filp)
{
	struct audio_dma_dev *d = container_of(inode->i_cdev,
					       struct audio_dma_dev, cdev);
	if (!d || !d->cpu_addr)
		return -ENODEV;
	filp->private_data = d;
	return 0;
}

static int audio_dma_release(struct inode *inode, struct file *filp)
{
	filp->private_data = NULL;
	return 0;
}

static int audio_dma_mmap(struct file *filp, struct vm_area_struct *vma)
{
	struct audio_dma_dev *d = filp->private_data;
	unsigned long size = vma->vm_end - vma->vm_start;

	if (!d || !d->cpu_addr)
		return -ENODEV;
	/* Single contiguous buffer mapped at offset 0. */
	if (vma->vm_pgoff != 0)
		return -EINVAL;
	if (size == 0 || size > AUDIO_DMA_BUF_SIZE)
		return -EINVAL;
	/* dma_mmap_coherent sets the non-cached attributes on ARM. */
	return dma_mmap_coherent(d->dev, vma, d->cpu_addr, d->dma_handle,
				 size);
}

static long audio_dma_ioctl(struct file *filp, unsigned int cmd,
			    unsigned long arg)
{
	struct audio_dma_dev *d = filp->private_data;
	struct audio_dma_info info;

	if (cmd != AUDIO_DMA_IOC_GET_INFO)
		return -ENOTTY;
	if (!d || !d->cpu_addr)
		return -ENODEV;
	if (!arg)
		return -EINVAL;

	memset(&info, 0, sizeof(info));
	info.phys = (__u64)d->dma_handle;
	info.size = AUDIO_DMA_BUF_SIZE;
	info.slot_size = AUDIO_DMA_SLOT_SIZE;
	info.slots = AUDIO_DMA_SLOTS;

	if (copy_to_user((void __user *)arg, &info, sizeof(info)))
		return -EFAULT;
	return 0;
}

static const struct file_operations audio_dma_fops = {
	.owner = THIS_MODULE,
	.open = audio_dma_open,
	.release = audio_dma_release,
	.mmap = audio_dma_mmap,
	.unlocked_ioctl = audio_dma_ioctl,
#ifdef CONFIG_COMPAT
	.compat_ioctl = audio_dma_ioctl,
#endif
};

static int audio_dma_probe(struct platform_device *pdev)
{
	struct device *dev = &pdev->dev;
	struct audio_dma_dev *d;
	int ret;

	if (audio_dma_instance)
		return -EBUSY;

	d = devm_kzalloc(dev, sizeof(*d), GFP_KERNEL);
	if (!d)
		return -ENOMEM;
	d->dev = dev;

	ret = dma_set_mask_and_coherent(dev, DMA_BIT_MASK(32));
	if (ret) {
		dev_err(dev, "failed to set 32-bit DMA mask: %d\n", ret);
		return ret;
	}

	d->cpu_addr = dma_alloc_coherent(dev, AUDIO_DMA_BUF_SIZE,
					 &d->dma_handle, GFP_KERNEL);
	if (!d->cpu_addr) {
		dev_err(dev, "dma_alloc_coherent(%d) failed\n",
			AUDIO_DMA_BUF_SIZE);
		return -ENOMEM;
	}

	ret = alloc_chrdev_region(&d->devt, 0, 1, AUDIO_DMA_NAME);
	if (ret) {
		dev_err(dev, "alloc_chrdev_region failed: %d\n", ret);
		goto err_free;
	}

	cdev_init(&d->cdev, &audio_dma_fops);
	d->cdev.owner = THIS_MODULE;
	ret = cdev_add(&d->cdev, d->devt, 1);
	if (ret) {
		dev_err(dev, "cdev_add failed: %d\n", ret);
		goto err_region;
	}

	d->chardev = device_create(audio_dma_class, NULL, d->devt, NULL,
				   AUDIO_DMA_NAME);
	if (IS_ERR(d->chardev)) {
		ret = PTR_ERR(d->chardev);
		dev_err(dev, "device_create failed: %d\n", ret);
		goto err_cdev;
	}

	platform_set_drvdata(pdev, d);
	audio_dma_instance = d;
	dev_info(dev, "%s ready: phys=0x%llx size=%u slots=%u slot_size=%u\n",
		 AUDIO_DMA_NAME, (unsigned long long)d->dma_handle,
		 AUDIO_DMA_BUF_SIZE, AUDIO_DMA_SLOTS, AUDIO_DMA_SLOT_SIZE);
	return 0;

err_cdev:
	cdev_del(&d->cdev);
err_region:
	unregister_chrdev_region(d->devt, 1);
err_free:
	dma_free_coherent(dev, AUDIO_DMA_BUF_SIZE, d->cpu_addr, d->dma_handle);
	return ret;
}

static void audio_dma_teardown(struct audio_dma_dev *d)
{
	if (audio_dma_instance == d)
		audio_dma_instance = NULL;
	if (d->chardev) {
		device_destroy(audio_dma_class, d->devt);
		d->chardev = NULL;
	}
	cdev_del(&d->cdev);
	unregister_chrdev_region(d->devt, 1);
	dma_free_coherent(d->dev, AUDIO_DMA_BUF_SIZE, d->cpu_addr,
			  d->dma_handle);
	dev_info(d->dev, "%s removed\n", AUDIO_DMA_NAME);
}

/* Linux 6.11 changed platform_driver.remove to return void. */
#if LINUX_VERSION_CODE >= KERNEL_VERSION(6, 11, 0)
static void audio_dma_remove(struct platform_device *pdev)
{
	struct audio_dma_dev *d = platform_get_drvdata(pdev);

	if (d)
		audio_dma_teardown(d);
}
#else
static int audio_dma_remove(struct platform_device *pdev)
{
	struct audio_dma_dev *d = platform_get_drvdata(pdev);

	if (d)
		audio_dma_teardown(d);
	return 0;
}
#endif

static struct platform_driver audio_dma_driver = {
	.probe = audio_dma_probe,
	.remove = audio_dma_remove,
	.driver = {
		.name = AUDIO_DMA_NAME,
		.owner = THIS_MODULE,
	},
};

static int __init audio_dma_init(void)
{
	int ret;

#if LINUX_VERSION_CODE >= KERNEL_VERSION(6, 4, 0)
	audio_dma_class = class_create(AUDIO_DMA_NAME);
#else
	audio_dma_class = class_create(THIS_MODULE, AUDIO_DMA_NAME);
#endif
	if (IS_ERR(audio_dma_class)) {
		pr_err("%s: class_create failed\n", AUDIO_DMA_NAME);
		return PTR_ERR(audio_dma_class);
	}

	ret = platform_driver_register(&audio_dma_driver);
	if (ret) {
		pr_err("%s: platform_driver_register failed: %d\n",
		       AUDIO_DMA_NAME, ret);
		class_destroy(audio_dma_class);
		audio_dma_class = NULL;
		return ret;
	}

	audio_dma_pdev = platform_device_register_simple(AUDIO_DMA_NAME, -1,
							 NULL, 0);
	if (IS_ERR(audio_dma_pdev)) {
		ret = PTR_ERR(audio_dma_pdev);
		audio_dma_pdev = NULL;
		pr_err("%s: platform_device_register_simple failed: %d\n",
		       AUDIO_DMA_NAME, ret);
		platform_driver_unregister(&audio_dma_driver);
		class_destroy(audio_dma_class);
		audio_dma_class = NULL;
		return ret;
	}
	return 0;
}

static void __exit audio_dma_exit(void)
{
	if (audio_dma_pdev) {
		platform_device_unregister(audio_dma_pdev);
		audio_dma_pdev = NULL;
	}
	platform_driver_unregister(&audio_dma_driver);
	if (audio_dma_class) {
		class_destroy(audio_dma_class);
		audio_dma_class = NULL;
	}
}

module_init(audio_dma_init);
module_exit(audio_dma_exit);

MODULE_LICENSE("GPL");
MODULE_DESCRIPTION("Coherent AXI DMA buffer char device for audio_dsp");
MODULE_ALIAS("platform:" AUDIO_DMA_NAME);
