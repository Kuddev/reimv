/* SPDX-License-Identifier: Apache-2.0
 * Reuse the framebus regression suite with the pinned FastQVM publisher.
 * FastQVM folded the old due() API and retry scheduling into begin().
 */
#include "ui/sinapis-display.c"
#ifdef G_DISABLE_ASSERT
#error "FastQVM display gate requires GLib assertions"
#endif

static bool sinapis_display_due(int id);
#define main aligned_probe
#include "../../../engine/framebus/display_probe.c"
#undef main

void timer_mod_anticipate_ns(QEMUTimer *timer, int64_t when)
{
    if (pending != timer || when < timer->expire_time) {
        timer_mod(timer, when);
    }
}

static bool sinapis_display_due(int id)
{
    if (!sinapis_display_watched(id)) {
        return false;
    }
    SinapisDisplay *d = &displays[id];
    if (d->waiting_for_slot) {
        g_assert_true(pending == d->timer);
        g_assert_cmpint(d->last_begin_reason, ==, SINAPIS_PUB_LEASE_FULL);
        return false;
    }
    if (now_ns >= d->next_ns) {
        return true;
    }
    /* A premature request must be rejected and arm the real retry path. */
    g_assert_null(sinapis_display_begin(id, d->width, d->height));
    g_assert_true(pending == d->timer);
    return false;
}

int main(int argc, char **argv)
{
    if (argc == 1) {
        /* Exercise the original padded v1 direct-readback contract. */
        g_setenv("SINAPIS_PACKED_READBACK", "0", TRUE);
        return aligned_probe(argc, argv);
    }
    g_assert_cmpstr(argv[1], ==, "--packed");
    g_unsetenv("SINAPIS_PACKED_READBACK");
    enum { WIDTH = 35, HEIGHT = 7, STRIDE = WIDTH * 4 };
    uint8_t pixels[HEIGHT * STRIDE] = {0};
    Mapping m = create_mapping(WIDTH, HEIGHT);
    m.frames->version = SINAPIS_FRAME_PACKED_VERSION;
    m.frames->stride = STRIDE;
    m.frames->slot_bytes = STRIDE * HEIGHT;
    g_assert_cmpint(truncate(m.path, SINAPIS_FRAME_HEADER_BYTES +
                            SINAPIS_FRAME_SLOTS * STRIDE * HEIGHT), ==, 0);
    Error *err = NULL;
    int id = sinapis_display_register(NULL, request);
    sinapis_display_mode(id, WIDTH, HEIGHT);
    qmp_x_sinapis_display_bind(id, m.path, 120, 1, &err);
    g_assert_null(err);
    readback(id, pixels, STRIDE, WIDTH, HEIGHT, NULL);
    verify_damage(&m, 0, 0, WIDTH, HEIGHT);
    pixels[STRIDE + 4] = 17;
    now_ns += 10000000;
    readback(id, pixels, STRIDE, WIDTH, HEIGHT, NULL);
    verify_damage(&m, 1, 1, 1, 1);
    verify_pixels(&m, pixels, STRIDE, WIDTH, HEIGHT, 1);
    g_assert_cmpuint(last_seq, ==, 2);
    sinapis_display_unregister(id);
    drop_mapping(&m);
    puts("FastQVM packed v2 readback and damage passed");
    return 0;
}
