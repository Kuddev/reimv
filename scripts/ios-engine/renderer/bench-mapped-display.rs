//! Windows-only full-resolution mapped-display microbenchmark. Run in a fresh
//! process per mode. The clock covers creation, upload and completed readback,
//! not the guest, frame pacing or the window manager's presentation.
use metal2vulkan::metal::PixelFormat;
use metal2vulkan_runtime::{Region, TextureDescriptor};
use reims_vgpu_core::platform::device::GpuDevice;
use reims_vgpu_core::platform::os::surface::{IoSurfaces, SurfaceSpec};
use reims_vgpu_vulkan::gpu::desc::{TextureDescriptorObject, TextureFields};
use reims_vgpu_vulkan::os::{OsSurfaces, lend_surface_bytes};
use reims_vgpu_vulkan::{Obj, VulkanPlatform};
use std::alloc::{GlobalAlloc, Layout, System};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::Instant;

struct Allocator;
static LARGE: AtomicUsize = AtomicUsize::new(0);

// Count Rust allocations of 1 MiB or more, excluding Vulkan driver memory.
unsafe impl GlobalAlloc for Allocator {
    unsafe fn alloc(&self, layout: Layout) -> *mut u8 {
        if layout.size() >= 1 << 20 {
            LARGE.fetch_add(layout.size(), Ordering::Relaxed);
        }
        unsafe { System.alloc(layout) }
    }
    unsafe fn dealloc(&self, ptr: *mut u8, layout: Layout) {
        unsafe { System.dealloc(ptr, layout) }
    }
}
#[global_allocator]
static ALLOC: Allocator = Allocator;

fn main() {
    let device = VulkanPlatform::system_default_device().expect("Vulkan device");
    let copy = std::env::var("SINAPIS_VULKAN_COPY_GUEST_MEMORY").as_deref() == Ok("1");
    println!(
        "device={} copy={copy}",
        device.raw.properties().description.device_name
    );
    for (width, height) in [(393u64, 852u64), (786, 1704), (1179, 2556)] {
        let row = width * 4;
        let pitch = row.next_multiple_of(256);
        let offset = 64;
        let surface = OsSurfaces::new()
            .create(&SurfaceSpec {
                pixel_format: u32::from_be_bytes(*b"BGRA"),
                width,
                height,
                offset,
                alloc_size: offset + (height - 1) * pitch + row,
                bytes_per_element: 4,
                bytes_per_row: pitch,
                element_width: 1,
                element_height: 1,
                ..SurfaceSpec::default()
            })
            .unwrap();
        let descriptor = Obj::new(TextureDescriptorObject::new(TextureFields {
            desc: TextureDescriptor::texture_2d(PixelFormat::BGRA8Unorm, width, height, false),
            ..TextureFields::default()
        }));
        let region = Region::new_2d(0, 0, width, height);
        let mut output = vec![0u8; (row * height) as usize];
        let mut wall = Vec::with_capacity(41);
        let mut upload = Vec::with_capacity(41);
        let mut alloc = 0;
        let before = device.raw.work_counts();
        for seed in 0..48u8 {
            lend_surface_bytes(&surface, &mut |buf| {
                for (y, line) in buf.chunks_mut(pitch as usize).enumerate() {
                    line[..row as usize].fill(seed.wrapping_add(y as u8));
                }
            })
            .unwrap();
            let base = LARGE.load(Ordering::Relaxed);
            let start = Instant::now();
            let tex = device
                .new_display_texture(&descriptor, &surface)
                .unwrap()
                .unwrap();
            let submitted = start.elapsed();
            tex.raw
                .get_bytes(&mut output, row, 0, region, 0, 0)
                .unwrap();
            let elapsed = start.elapsed();
            if seed >= 7 {
                wall.push(elapsed.as_micros());
                upload.push(submitted.as_micros());
                alloc += LARGE.load(Ordering::Relaxed) - base;
            }
            for (y, line) in output.chunks_exact(row as usize).enumerate() {
                let want = seed.wrapping_add(y as u8);
                assert_eq!((line[0], line[line.len() - 1]), (want, want));
            }
        }
        wall.sort_unstable();
        upload.sort_unstable();
        let after = device.raw.work_counts();
        println!(
            "{width}x{height} create_us={} roundtrip_us={} p95_us={} large_bytes={} host_copies={}",
            upload[20],
            wall[20],
            wall[38],
            alloc / wall.len(),
            after.host_texel_copies - before.host_texel_copies
        );
    }
}
