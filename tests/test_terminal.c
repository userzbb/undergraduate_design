// SPDX-License-Identifier: GPL-2.0
// On an idle board: cc -std=c11 -Wall -Wextra tests/test_terminal.c -o /tmp/test_terminal
// Run /tmp/test_terminal with permission to open /dev/zcap0.
#define _POSIX_C_SOURCE 200809L
#include <fcntl.h>
#include <poll.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/ioctl.h>
#include <time.h>
#include <unistd.h>

#include "../linux/driver/zcap_uapi.h"

#define CHECK(expr) do { if (!(expr)) { fprintf(stderr, "failed: %s\n", #expr); exit(1); } } while (0)

static void start(int fd, unsigned int frames)
{
    struct zcap_start cfg = {
        .version = ZCAP_ABI_VERSION, .size = sizeof(cfg),
        .mode = ZCAP_MODE_RAMP, .frame_limit = frames,
    };

    CHECK(ioctl(fd, ZCAP_IOC_START, &cfg) == 0);
}

static struct zcap_status status(int fd)
{
    struct zcap_status s;

    CHECK(ioctl(fd, ZCAP_IOC_STATUS, &s) == 0);
    return s;
}

static struct zcap_status terminal(int fd, unsigned int fault)
{
    struct zcap_status s = status(fd);
    struct zcap_status again;

    CHECK(s.state == ZCAP_STATE_TERMINAL && s.fault == fault);
    CHECK(s.dma_frames > 0 && s.source_frames >= s.dma_frames);
    CHECK(s.source_samples >= s.source_frames * ZCAP_SAMPLES_PER_FRAME);
    CHECK(ioctl(fd, ZCAP_IOC_ABORT) == 0);
    again = status(fd);
    CHECK(again.source_samples == s.source_samples);
    CHECK(again.source_frames == s.source_frames);
    return s;
}

int main(void)
{
    const struct timespec delay = { .tv_nsec = 10000000 };
    unsigned char frame[ZCAP_FRAME_BYTES];
    struct zcap_status s;
    int fd = open("/dev/zcap0", O_RDONLY | O_NONBLOCK);
    struct pollfd waiter = { .fd = fd, .events = POLLIN };

    CHECK(fd >= 0);
    /* Withhold reads until all slots fill and the monitor handles overflow. */
    start(fd, 0);
    for (int i = 0; i < 500 && status(fd).state != ZCAP_STATE_TERMINAL; i++)
        nanosleep(&delay, NULL);
    terminal(fd, ZCAP_FAULT_OVERFLOW);

    start(fd, 0);
    CHECK(poll(&waiter, 1, 5000) == 1);
    CHECK(read(fd, frame, sizeof(frame)) == sizeof(frame));
    CHECK(ioctl(fd, ZCAP_IOC_ABORT) == 0);
    terminal(fd, ZCAP_FAULT_NONE);

    /* A new finite run must replace the previous session's snapshot. */
    start(fd, 1);
    for (int i = 0; i < 500 && status(fd).state != ZCAP_STATE_TERMINAL; i++)
        nanosleep(&delay, NULL);
    s = terminal(fd, ZCAP_FAULT_NONE);
    CHECK(s.source_samples == ZCAP_SAMPLES_PER_FRAME && s.source_frames == 1);
    CHECK(read(fd, frame, sizeof(frame)) == sizeof(frame));
    close(fd);
    puts("PASS: overflow, abort, repeated status and finite restart");
    return 0;
}
