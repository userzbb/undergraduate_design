#ifndef ZCAP_WINDOW_H
#define ZCAP_WINDOW_H

#include <stddef.h>
#include <stdint.h>

#define ZCAP_WINDOW_MAX 4096U

struct zcap_sample {
    int16_t value;
    uint16_t flags;
};

enum zcap_window_state {
    ZCAP_WAITING,
    ZCAP_COLLECTING,
    ZCAP_COMPLETE,
    ZCAP_GAP
};

struct zcap_window {
    struct zcap_sample history[ZCAP_WINDOW_MAX];
    struct zcap_sample record[ZCAP_WINDOW_MAX * 2 + 1];
    uint64_t next_index;
    uint64_t trigger_index;
    size_t pre, post;
    size_t cursor, available, written;
    enum zcap_window_state state;
};

int zcap_window_init(struct zcap_window *window, size_t pre, size_t post);
enum zcap_window_state zcap_window_feed(struct zcap_window *window, uint64_t index,
                                        struct zcap_sample sample);

#endif
