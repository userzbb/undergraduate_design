#include <assert.h>
#include <stdio.h>

#include "zcap_window.h"

static void cross_boundary(uint64_t trigger)
{
    struct zcap_window window;

    assert(zcap_window_init(&window, 1024, 1024) == 0);
    for (uint64_t i = 0; i <= trigger + 1024; i++) {
        struct zcap_sample sample = {.value = i == trigger ? 1024 : -1024, .flags = i == trigger};
        enum zcap_window_state state = zcap_window_feed(&window, i, sample);

        assert(state == (i < trigger ? ZCAP_WAITING : i < trigger + 1024 ? ZCAP_COLLECTING : ZCAP_COMPLETE));
    }
    assert(window.trigger_index == trigger);
    assert(window.written == 2049);
    for (size_t i = 0; i < window.written; i++) {
        assert(window.record[i].flags == (i == 1024));
        assert(window.record[i].value == (i == 1024 ? 1024 : -1024));
    }
}

int main(void)
{
    struct zcap_window window;
    struct zcap_sample normal = {.value = -1024};
    struct zcap_sample trigger = {.value = 1024, .flags = 1};

    cross_boundary(2047);
    cross_boundary(2048);
    assert(zcap_window_init(&window, 0, 0) == 0);
    assert(zcap_window_feed(&window, 0, trigger) == ZCAP_COMPLETE);
    assert(window.record[0].value == 1024 && window.written == 1);
    assert(zcap_window_init(&window, 2, 1) == 0);
    assert(zcap_window_feed(&window, 0, trigger) == ZCAP_WAITING);
    assert(zcap_window_feed(&window, 1, normal) == ZCAP_WAITING);
    assert(zcap_window_feed(&window, 2, trigger) == ZCAP_COLLECTING);
    assert(zcap_window_feed(&window, 4, normal) == ZCAP_GAP);
    assert(zcap_window_init(&window, 4097, 0) == -1);
    puts("PASS: trigger at both DMA block edges, zero window, insufficient history and gap");
    return 0;
}
