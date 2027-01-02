// SPDX-License-Identifier: GPL-2.0
#include <linux/dmaengine.h>
#include <linux/dma-mapping.h>
#include <linux/fs.h>
#include <linux/io.h>
#include <linux/iopoll.h>
#include <linux/kref.h>
#include <linux/miscdevice.h>
#include <linux/module.h>
#include <linux/of.h>
#include <linux/platform_device.h>
#include <linux/poll.h>
#include <linux/slab.h>
#include <linux/uaccess.h>
#include <linux/unaligned.h>
#include <linux/workqueue.h>

#include "zcap_uapi.h"

#define ZCAP_SLOTS 64
#define REG_VERSION 0x00
#define REG_COMMAND 0x04
#define REG_STATUS 0x08
#define REG_MODE 0x0c
#define REG_THRESHOLD 0x10
#define REG_PULSE 0x14
#define REG_LIMIT 0x1c
#define REG_SAMPLES 0x24
#define REG_FRAMES 0x2c
#define CMD_START BIT(0)
#define CMD_STOP BIT(1)
#define CMD_CLEAR BIT(2)
#define HW_ACTIVE BIT(0)
#define HW_OVERFLOW BIT(1)
#define HW_QUIESCENT BIT(2)

struct zcap_device;

struct zcap_slot {
    struct zcap_device *capture;
    struct list_head ready;
    void *data;
    dma_addr_t dma_addr;
};

struct zcap_device {
    struct kref refs;
    struct miscdevice misc;
    struct mutex lock;
    spinlock_t completion_lock;
    struct list_head ready;
    struct list_head free_slots;
    struct delayed_work monitor;
    wait_queue_head_t wait;
    struct dma_chan *rx;
    void __iomem *regs;
    struct zcap_slot slots[ZCAP_SLOTS];
    bool rx_enabled;
    bool rx_in_flight;
    u64 dma_frames;
    /* Protected by lock, used only in ZCAP_STATE_TERMINAL. */
    u64 terminal_samples;
    u64 terminal_frames;
    unsigned int ready_count;
    u32 state;
    u32 fault;
    unsigned long stop_deadline;
    bool open;
    bool removed;
};

static u64 zcap_read_counter(struct zcap_device *zcap, unsigned int offset)
{
    u32 hi, lo;

    do {
        hi = readl(zcap->regs + offset + 4);
        lo = readl(zcap->regs + offset);
    } while (hi != readl(zcap->regs + offset + 4));
    return ((u64)hi << 32) | lo;
}

static void zcap_write_counter(struct zcap_device *zcap, unsigned int offset, u64 value)
{
    writel(lower_32_bits(value), zcap->regs + offset);
    writel(upper_32_bits(value), zcap->regs + offset + 4);
}

static bool zcap_active(struct zcap_device *zcap)
{
    return zcap->state == ZCAP_STATE_RUNNING || zcap->state == ZCAP_STATE_STOPPING;
}

static void zcap_fault(struct zcap_device *zcap, u32 fault)
{
    unsigned long flags;

    spin_lock_irqsave(&zcap->completion_lock, flags);
    if (!zcap->fault)
        WRITE_ONCE(zcap->fault, fault);
    spin_unlock_irqrestore(&zcap->completion_lock, flags);
    wake_up_interruptible(&zcap->wait);
}

static int zcap_kick_locked(struct zcap_device *zcap);

static void zcap_completed(void *param, const struct dmaengine_result *result)
{
    struct zcap_slot *slot = param;
    struct zcap_device *zcap = slot->capture;
    const u8 *data = slot->data;
    unsigned long flags;
    u64 seq;

    spin_lock_irqsave(&zcap->completion_lock, flags);
    zcap->rx_in_flight = false;
    if (zcap->rx_enabled && !zcap->fault) {
        seq = zcap->dma_frames;
        if ((result && (result->result != DMA_TRANS_NOERROR || result->residue)) ||
            get_unaligned_le32(data) != 0x5041435aU ||
            get_unaligned_le32(data + 4) != 0x00200001U ||
            get_unaligned_le64(data + 8) != seq ||
            get_unaligned_le64(data + 16) != seq * ZCAP_SAMPLES_PER_FRAME ||
            get_unaligned_le32(data + 24) != 0x00040100U || get_unaligned_le32(data + 28)) {
            WRITE_ONCE(zcap->fault, ZCAP_FAULT_DMA);
        } else {
            zcap->dma_frames++;
            list_add_tail(&slot->ready, &zcap->ready);
            WRITE_ONCE(zcap->ready_count, zcap->ready_count + 1);
            if (zcap_kick_locked(zcap))
                WRITE_ONCE(zcap->fault, ZCAP_FAULT_DMA);
        }
    }
    spin_unlock_irqrestore(&zcap->completion_lock, flags);
    wake_up_interruptible(&zcap->wait);
}

static int zcap_submit(struct zcap_slot *slot)
{
    struct dma_chan *rx = slot->capture->rx;
    struct dma_async_tx_descriptor *desc;

    memset(slot->data, 0, 4); /* A zero header distinguishes a short or untouched buffer. */
    desc = dmaengine_prep_slave_single(rx, slot->dma_addr, ZCAP_FRAME_BYTES,
                                       DMA_DEV_TO_MEM, DMA_PREP_INTERRUPT | DMA_CTRL_ACK);
    if (!desc)
        return -EIO;
    desc->callback_result = zcap_completed;
    desc->callback_param = slot;
    return dma_submit_error(dmaengine_submit(desc));
}

/* Linux AXI DMA coalesces the descriptors on each issue_pending call.
 * One active descriptor ensures that a stop on any frame still signals IOC.
 * Other buffers stay CPU-owned until the previous completion callback.
 */
static int zcap_kick_locked(struct zcap_device *zcap)
{
    struct zcap_slot *slot;
    int err;

    if (!zcap->rx_enabled || zcap->rx_in_flight || zcap->fault)
        return 0;
    if (zcap_active(zcap) && (readl(zcap->regs + REG_STATUS) & HW_QUIESCENT))
        return 0;
    slot = list_first_entry_or_null(&zcap->free_slots, struct zcap_slot, ready);
    if (!slot)
        return 0;
    err = zcap_submit(slot);
    if (err)
        return err;
    list_del_init(&slot->ready);
    zcap->rx_in_flight = true;
    dma_async_issue_pending(zcap->rx);
    return 0;
}

static void zcap_finish(struct zcap_device *zcap, bool abort)
{
    unsigned long flags;
    u32 status;

    spin_lock_irqsave(&zcap->completion_lock, flags);
    zcap->rx_enabled = false;
    spin_unlock_irqrestore(&zcap->completion_lock, flags);

    if (abort) {
        writel(CMD_STOP, zcap->regs + REG_COMMAND);
        if (readl_poll_timeout(zcap->regs + REG_STATUS, status,
                               !(status & HW_ACTIVE), 50, 10000))
            zcap_fault(zcap, ZCAP_FAULT_TIMEOUT);
    }

    /* CLEAR resets both counters. Preserve the last observed values even
     * on a stop timeout. Normal completion is already quiescent.
     */
    zcap->terminal_samples = zcap_read_counter(zcap, REG_SAMPLES);
    zcap->terminal_frames = zcap_read_counter(zcap, REG_FRAMES);
    if (abort) {
        /* Drop the PL stream before resetting DMA; otherwise full frame
         * slots keep m_axis_tvalid asserted while the channel is aborted
         * and the next session cannot restart cleanly.
         */
        writel(CMD_CLEAR, zcap->regs + REG_COMMAND);
    }
    if (dmaengine_terminate_sync(zcap->rx)) {
        dmaengine_synchronize(zcap->rx);
        zcap_fault(zcap, ZCAP_FAULT_DMA);
    }
    WRITE_ONCE(zcap->state, ZCAP_STATE_TERMINAL);
    wake_up_interruptible(&zcap->wait);
}

static void zcap_monitor(struct work_struct *work)
{
    struct zcap_device *zcap = container_of(to_delayed_work(work), struct zcap_device, monitor);
    u32 hw;
    u64 completed;
    unsigned long flags;

    mutex_lock(&zcap->lock);
    if (zcap->removed || !zcap_active(zcap))
        goto out;
    hw = readl(zcap->regs + REG_STATUS);
    if (hw & HW_OVERFLOW)
        zcap_fault(zcap, ZCAP_FAULT_OVERFLOW);
    if (READ_ONCE(zcap->fault)) {
        zcap_finish(zcap, true);
        goto out;
    }
    spin_lock_irqsave(&zcap->completion_lock, flags);
    completed = zcap->dma_frames;
    spin_unlock_irqrestore(&zcap->completion_lock, flags);
    if ((hw & HW_QUIESCENT) && completed == zcap_read_counter(zcap, REG_FRAMES)) {
        zcap_finish(zcap, false);
    } else if (zcap->state == ZCAP_STATE_STOPPING && time_after_eq(jiffies, zcap->stop_deadline)) {
        zcap_fault(zcap, ZCAP_FAULT_TIMEOUT);
        zcap_finish(zcap, true);
    } else {
        schedule_delayed_work(&zcap->monitor, msecs_to_jiffies(4));
    }
out:
    mutex_unlock(&zcap->lock);
}

static int zcap_start(struct zcap_device *zcap, const struct zcap_start *config)
{
    unsigned long flags;
    unsigned int i;
    int err;

    if (zcap_active(zcap))
        return -EBUSY;
    if (config->version != ZCAP_ABI_VERSION || config->size != sizeof(*config) ||
        config->mode > ZCAP_MODE_PULSE || config->threshold < -32768 ||
        config->threshold > 32767 || config->frame_limit > U64_MAX / ZCAP_SAMPLES_PER_FRAME)
        return -EINVAL;
    if (readl(zcap->regs + REG_STATUS) & HW_ACTIVE)
        return -EBUSY;

    writel(CMD_CLEAR, zcap->regs + REG_COMMAND);
    writel(config->mode, zcap->regs + REG_MODE);
    writel((u16)config->threshold, zcap->regs + REG_THRESHOLD);
    zcap_write_counter(zcap, REG_PULSE, config->pulse_index);
    zcap_write_counter(zcap, REG_LIMIT, config->frame_limit);
    spin_lock_irqsave(&zcap->completion_lock, flags);
    INIT_LIST_HEAD(&zcap->ready);
    INIT_LIST_HEAD(&zcap->free_slots);
    WRITE_ONCE(zcap->ready_count, 0);
    WRITE_ONCE(zcap->fault, ZCAP_FAULT_NONE);
    zcap->dma_frames = 0;
    zcap->rx_enabled = true;
    zcap->rx_in_flight = false;
    for (i = 0; i < ZCAP_SLOTS; i++)
        list_add_tail(&zcap->slots[i].ready, &zcap->free_slots);
    err = zcap_kick_locked(zcap);
    spin_unlock_irqrestore(&zcap->completion_lock, flags);
    if (err) {
        zcap_fault(zcap, ZCAP_FAULT_DMA);
        zcap_finish(zcap, true);
        return err;
    }
    WRITE_ONCE(zcap->state, ZCAP_STATE_RUNNING);
    writel(CMD_START, zcap->regs + REG_COMMAND);
    mod_delayed_work(system_wq, &zcap->monitor, 0);
    return 0;
}

static int zcap_open(struct inode *inode, struct file *file)
{
    struct zcap_device *zcap = container_of(file->private_data, struct zcap_device, misc);
    int err = 0;

    mutex_lock(&zcap->lock);
    if (zcap->removed)
        err = -ENODEV;
    else if (zcap->open)
        err = -EBUSY;
    else {
        zcap->open = true;
        kref_get(&zcap->refs);
        file->private_data = zcap;
        stream_open(inode, file);
    }
    mutex_unlock(&zcap->lock);
    return err;
}

static void zcap_free(struct kref *refs)
{
    kfree(container_of(refs, struct zcap_device, refs));
}

static int zcap_release(struct inode *inode, struct file *file)
{
    struct zcap_device *zcap = file->private_data;

    mutex_lock(&zcap->lock);
    if (!zcap->removed && zcap_active(zcap))
        zcap_finish(zcap, true);
    zcap->open = false;
    mutex_unlock(&zcap->lock);
    kref_put(&zcap->refs, zcap_free);
    return 0;
}

static long zcap_ioctl(struct file *file, unsigned int cmd, unsigned long arg)
{
    struct zcap_device *zcap = file->private_data;
    void __user *user_arg = (void __user *)arg;
    struct zcap_start config;
    struct zcap_status status = { .version = ZCAP_ABI_VERSION, .size = sizeof(status) };
    u32 version = ZCAP_ABI_VERSION;
    unsigned long flags;
    int err = 0;

    if (cmd == ZCAP_IOC_START && copy_from_user(&config, user_arg, sizeof(config)))
        return -EFAULT;
    mutex_lock(&zcap->lock);
    if (zcap->removed) {
        err = -ENODEV;
        goto out;
    }
    switch (cmd) {
    case ZCAP_IOC_GET_ABI:
        err = put_user(version, (u32 __user *)user_arg);
        break;
    case ZCAP_IOC_START:
        err = zcap_start(zcap, &config);
        break;
    case ZCAP_IOC_STATUS:
        status.state = zcap->state;
        if (status.state == ZCAP_STATE_TERMINAL) {
            status.source_samples = zcap->terminal_samples;
            status.source_frames = zcap->terminal_frames;
        } else {
            status.source_samples = zcap_read_counter(zcap, REG_SAMPLES);
            status.source_frames = zcap_read_counter(zcap, REG_FRAMES);
        }
        spin_lock_irqsave(&zcap->completion_lock, flags);
        status.fault = zcap->fault;
        status.dma_frames = zcap->dma_frames;
        spin_unlock_irqrestore(&zcap->completion_lock, flags);
        if (copy_to_user(user_arg, &status, sizeof(status)))
            err = -EFAULT;
        break;
    case ZCAP_IOC_STOP:
        if (zcap->state == ZCAP_STATE_RUNNING) {
            writel(CMD_STOP, zcap->regs + REG_COMMAND);
            WRITE_ONCE(zcap->state, ZCAP_STATE_STOPPING);
            zcap->stop_deadline = jiffies + msecs_to_jiffies(2000);
            mod_delayed_work(system_wq, &zcap->monitor, 0);
        }
        break;
    case ZCAP_IOC_ABORT:
        if (zcap_active(zcap))
            zcap_finish(zcap, true);
        break;
    default:
        err = -ENOTTY;
    }
out:
    mutex_unlock(&zcap->lock);
    return err;
}

static ssize_t zcap_read(struct file *file, char __user *buf, size_t length, loff_t *offset)
{
    struct zcap_device *zcap = file->private_data;
    struct zcap_slot *slot;
    unsigned long flags;
    size_t copied = 0;
    int err;

    if (!length)
        return 0;
    if (length < ZCAP_FRAME_BYTES)
        return -EINVAL;

    for (;;) {
        if (mutex_lock_interruptible(&zcap->lock))
            return -ERESTARTSYS;
        if (zcap->removed || READ_ONCE(zcap->fault) || READ_ONCE(zcap->ready_count) || !zcap_active(zcap))
            break;
        mutex_unlock(&zcap->lock);
        if (file->f_flags & O_NONBLOCK)
            return -EAGAIN;
        err = wait_event_interruptible(zcap->wait, READ_ONCE(zcap->removed) ||
              READ_ONCE(zcap->fault) || READ_ONCE(zcap->ready_count) ||
              READ_ONCE(zcap->state) == ZCAP_STATE_TERMINAL);
        if (err)
            return err;
    }
    err = zcap->removed ? -ENODEV : READ_ONCE(zcap->fault) ? -EIO : 0;
    while (!err && length - copied >= ZCAP_FRAME_BYTES) {
        spin_lock_irqsave(&zcap->completion_lock, flags);
        slot = list_first_entry_or_null(&zcap->ready, struct zcap_slot, ready);
        spin_unlock_irqrestore(&zcap->completion_lock, flags);
        if (!slot)
            break;
        if (copy_to_user(buf + copied, slot->data, ZCAP_FRAME_BYTES)) {
            err = -EFAULT;
            break;
        }
        copied += ZCAP_FRAME_BYTES;
        spin_lock_irqsave(&zcap->completion_lock, flags);
        list_move_tail(&slot->ready, &zcap->free_slots);
        WRITE_ONCE(zcap->ready_count, zcap->ready_count - 1);
        err = zcap_kick_locked(zcap);
        if (err)
            WRITE_ONCE(zcap->fault, ZCAP_FAULT_DMA);
        spin_unlock_irqrestore(&zcap->completion_lock, flags);
        if (READ_ONCE(zcap->fault))
            err = -EIO;
    }
    mutex_unlock(&zcap->lock);
    return copied ? (ssize_t)copied : err;
}

static __poll_t zcap_poll(struct file *file, poll_table *poll)
{
    struct zcap_device *zcap = file->private_data;
    __poll_t events = 0;

    poll_wait(file, &zcap->wait, poll);
    if (READ_ONCE(zcap->fault))
        events |= EPOLLERR;
    if (READ_ONCE(zcap->ready_count))
        events |= EPOLLIN | EPOLLRDNORM;
    if (READ_ONCE(zcap->removed) || READ_ONCE(zcap->state) == ZCAP_STATE_TERMINAL)
        events |= EPOLLHUP;
    return events;
}

static const struct file_operations zcap_fops = {
    .owner = THIS_MODULE,
    .open = zcap_open,
    .release = zcap_release,
    .unlocked_ioctl = zcap_ioctl,
    .compat_ioctl = compat_ptr_ioctl,
    .read = zcap_read,
    .poll = zcap_poll,
};

static void zcap_free_dma(struct zcap_device *zcap, unsigned int count)
{
    struct device *dev = dmaengine_get_dma_device(zcap->rx);

    while (count--) {
        struct zcap_slot *slot = &zcap->slots[count];

        dma_free_coherent(dev, ZCAP_FRAME_BYTES, slot->data, slot->dma_addr);
    }
    dma_release_channel(zcap->rx);
}

static int zcap_probe(struct platform_device *pdev)
{
    struct zcap_device *zcap;
    struct device *dma_dev;
    unsigned int i;
    int err;

    zcap = kzalloc(sizeof(*zcap), GFP_KERNEL);
    if (!zcap)
        return -ENOMEM;
    kref_init(&zcap->refs);
    mutex_init(&zcap->lock);
    spin_lock_init(&zcap->completion_lock);
    init_waitqueue_head(&zcap->wait);
    INIT_LIST_HEAD(&zcap->ready);
    INIT_LIST_HEAD(&zcap->free_slots);
    INIT_DELAYED_WORK(&zcap->monitor, zcap_monitor);
    zcap->regs = devm_platform_ioremap_resource(pdev, 0);
    if (IS_ERR(zcap->regs)) {
        err = PTR_ERR(zcap->regs);
        goto free_state;
    }
    if (readl(zcap->regs + REG_VERSION) != ZCAP_ABI_VERSION) {
        err = -ENODEV;
        goto free_state;
    }
    zcap->rx = dma_request_chan(&pdev->dev, "rx");
    if (IS_ERR(zcap->rx)) {
        err = PTR_ERR(zcap->rx);
        goto free_state;
    }
    dma_dev = dmaengine_get_dma_device(zcap->rx);
    for (i = 0; i < ZCAP_SLOTS; i++) {
        struct zcap_slot *slot = &zcap->slots[i];

        slot->capture = zcap;
        slot->data = dma_alloc_coherent(dma_dev, ZCAP_FRAME_BYTES, &slot->dma_addr, GFP_KERNEL);
        if (!slot->data) {
            err = -ENOMEM;
            goto free_dma;
        }
    }
    zcap->misc.minor = MISC_DYNAMIC_MINOR;
    zcap->misc.name = "zcap0";
    zcap->misc.fops = &zcap_fops;
    zcap->misc.parent = &pdev->dev;
    err = misc_register(&zcap->misc);
    if (err)
        goto free_dma;
    platform_set_drvdata(pdev, zcap);
    return 0;

free_dma:
    zcap_free_dma(zcap, i);
free_state:
    kref_put(&zcap->refs, zcap_free);
    return dev_err_probe(&pdev->dev, err, "cannot initialize capture device\n");
}

static void zcap_remove(struct platform_device *pdev)
{
    struct zcap_device *zcap = platform_get_drvdata(pdev);

    misc_deregister(&zcap->misc);
    mutex_lock(&zcap->lock);
    WRITE_ONCE(zcap->removed, true);
    if (zcap_active(zcap))
        zcap_finish(zcap, true);
    mutex_unlock(&zcap->lock);
    wake_up_interruptible(&zcap->wait);
    cancel_delayed_work_sync(&zcap->monitor);
    zcap_free_dma(zcap, ZCAP_SLOTS);
    kref_put(&zcap->refs, zcap_free);
}

static const struct of_device_id zcap_of_match[] = {
    { .compatible = "ax7z020,zcap-1.0" },
    { }
};
MODULE_DEVICE_TABLE(of, zcap_of_match);

static struct platform_driver zcap_driver = {
    .probe = zcap_probe,
    .remove = zcap_remove,
    .driver = {
        .name = "zcap",
        .of_match_table = zcap_of_match,
    },
};
module_platform_driver(zcap_driver);

MODULE_DESCRIPTION("AX7Z020 ZCAP non-cyclic DMA capture client");
MODULE_LICENSE("GPL");
