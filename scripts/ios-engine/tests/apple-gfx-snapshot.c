/* SPDX-License-Identifier: GPL-2.0-or-later
 * Run with apple-gfx-snapshot.py. Model the root and IRQ registers touched by
 * reims-vgpu 3b74486 device/{lifecycle,root}.rs, including in_place_loses_root_fifo.
 */
#include <assert.h>
#include <errno.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef enum {
    RUN_STATE_RUNNING, RUN_STATE_SAVE_VM, RUN_STATE_PAUSED, RUN_STATE_FINISH_MIGRATE
} RunState;
typedef struct { uint8_t *data; size_t length; } RvgBytes;
typedef struct {
    bool root, fifo;
    uint8_t enabled, stamp;
} Device;
typedef struct { uint32_t width, height; } DisplaySurface;
typedef struct {
    DisplaySurface *surface;
    void *target, *con;
    int sinapis_display;
    bool rendering;
    uint32_t saved_width, saved_height;
} AppleGFXDisplay;
typedef struct {
    Device *pgdev;
    bool quiescing;
    RvgBytes suspended;
    uint32_t blob_size, num_displays;
    uint8_t blob[64];
    AppleGFXDisplay displays[1];
} AppleGFXState;

#define RVG_OK 0
#define AIO_WAIT_WHILE(ctx, busy) assert(!(busy))
#define surface_width(s) ((s)->width)
#define surface_height(s) ((s)->height)
#define set_mode(...) assert(false)
#define rvg_frame_target_release(...) assert(false)
#define dpy_gfx_replace_surface(...) assert(false)
#define sinapis_display_mode(...) ((void)0)
#define sinapis_display_invalidate(...) ((void)0)
#define new_frame_handler_bh(d) ((void)0)
#define rvg_device_will_suspend(d) ((void)0)
#define rvg_bytes_free(bytes) free((bytes).data)

static int rvg_device_finish_suspend(Device *d, RvgBytes *state)
{
    state->length = 2;
    state->data = malloc(state->length);
    state->data[0] = d->enabled;
    state->data[1] = d->stamp;
    d->fifo = false; /* finish_suspend retains the root mapping. */
    return RVG_OK;
}

void rvg_device_stop(Device *d)
{
    if (d->root) {
        d->root = d->fifo = false;
        d->enabled = d->stamp = 0;
    }
}

static int rvg_device_will_resume(Device *d, const uint8_t *data, size_t len, void *err)
{
    if (len != 2) {
        return -1;
    }
    d->enabled = data[0];
    d->stamp = data[1];
    return RVG_OK;
}

static void rvg_device_did_resume(Device *d)
{
    /* set_root_page tears down a surviving root before resume_root_fifo. */
    rvg_device_stop(d);
    d->root = true;
    d->fifo = d->enabled;
}

#include "callbacks.inc"

int main(void)
{
    Device gpu = { .root = true, .fifo = true, .enabled = 1, .stamp = 7 };
    AppleGFXState s = { .pgdev = &gpu, .num_displays = 1 };

    assert(!apple_gfx_vm_changed(&s, false, RUN_STATE_SAVE_VM));
    assert(!apple_gfx_pre_save(&s));
    assert(!apple_gfx_vm_changed(&s, true, RUN_STATE_RUNNING));
    assert(gpu.fifo && gpu.stamp == 7);

    /* Replace a paused device with the incoming snapshot, without bus reset. */
    gpu.stamp = 9;
    assert(!apple_gfx_vm_changed(&s, false, RUN_STATE_PAUSED));
    assert(!apple_gfx_pre_load(&s));
    assert(!apple_gfx_post_load(&s, 1));
    assert(!apple_gfx_vm_changed(&s, true, RUN_STATE_RUNNING));
    assert(gpu.fifo && gpu.stamp == 7);
    assert(!s.quiescing && !s.suspended.data);
    return 0;
}
