#include "zcap_window.h"

int zcap_window_init(struct zcap_window *window, size_t pre, size_t post)
{
    if (pre > ZCAP_WINDOW_MAX || post > ZCAP_WINDOW_MAX)
        return -1;

    window->next_index = 0;
    window->trigger_index = 0;
    window->pre = pre;
    window->post = post;
    window->cursor = 0;
    window->available = 0;
    window->written = 0;
    window->state = ZCAP_WAITING;
    return 0;
}

enum zcap_window_state zcap_window_feed(struct zcap_window *window, uint64_t index,
                                        struct zcap_sample sample)
{
    if (window->state == ZCAP_COMPLETE || window->state == ZCAP_GAP)
        return window->state;
    if (index != window->next_index)
        return window->state = ZCAP_GAP;
    window->next_index++;

    if (window->state == ZCAP_WAITING) {
        if ((sample.flags & 1U) && window->available == window->pre) {
            size_t oldest = window->cursor;

            for (size_t i = 0; i < window->pre; i++) {
                window->record[i] = window->history[oldest++];
                if (oldest == window->pre)
                    oldest = 0;
            }
            window->trigger_index = index;
            window->written = window->pre;
            window->state = ZCAP_COLLECTING;
        } else {
            if (window->pre) {
                window->history[window->cursor++] = sample;
                if (window->cursor == window->pre)
                    window->cursor = 0;
                if (window->available < window->pre)
                    window->available++;
            }
            return ZCAP_WAITING;
        }
    }

    window->record[window->written++] = sample;
    if (window->written == window->pre + 1 + window->post)
        window->state = ZCAP_COMPLETE;
    return window->state;
}
