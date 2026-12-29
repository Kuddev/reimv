//! Run as a reims-vgpu-vulkan binary on Windows, in a fresh process per mode.
use metal2vulkan::metal::PixelFormat;
use metal2vulkan_runtime::{
    CommandBufferStatus, Device, HostMemory, Region, ResourceOptions, TextureDescriptor,
};
use reims_vgpu_core::platform::device::GpuDevice;
use reims_vgpu_core::platform::os::surface::{IoSurfaces, Surface, SurfaceSpec};
use reims_vgpu_vulkan::gpu::desc::{TextureDescriptorObject, TextureFields};
use reims_vgpu_vulkan::os::{OsSurfaces, lend_surface_bytes};
use reims_vgpu_vulkan::{Obj, VulkanPlatform};
use std::ptr::NonNull;
use std::sync::Arc;
use std::time::Duration;

// Exercise the same runtime calls as replaceBackingWithRanges:readOnly:.
// Keep both allocations alive until after the device has been released.
struct Pages(NonNull<u8>);

impl Pages {
    fn layout() -> std::alloc::Layout {
        std::alloc::Layout::from_size_align(65536, 65536).unwrap()
    }

    fn new(pattern: u8) -> Self {
        // Allocate directly on the heap; a 64 KiB-aligned stack temporary can
        // step over the Windows stack guard before the first Vulkan call.
        let ptr = NonNull::new(unsafe { std::alloc::alloc(Self::layout()) }).expect("test pages");
        unsafe { ptr.as_ptr().write_bytes(pattern, Self::layout().size()) };
        Self(ptr)
    }
}

impl Drop for Pages {
    fn drop(&mut self) {
        // SAFETY: one owner; the device has already been released.
        unsafe { std::alloc::dealloc(self.0.as_ptr(), Self::layout()) };
    }
}

fn check_rebind(device: &Device, first: NonNull<u8>, second: NonNull<u8>, copy: bool) {
    const LENGTH: u64 = 65536;
    let memory = |pointer| {
        // SAFETY: both page-aligned ranges are owned by main, readable and
        // writable for the entire device lifetime. No pending work on rebind.
        unsafe { HostMemory::new(pointer) }.with_import_gate(Arc::new(move |_| !copy))
    };
    let queue = device.new_command_queue().unwrap();
    let before = device.work_counts();
    for read_only in [false, true] {
        // Private option bit 24 is Metal's drop-GPU-writes contract.
        let options = ResourceOptions::from_raw(if read_only { 1 << 24 } else { 0 }).unwrap();
        // SAFETY: the only accesses between submits are after completion.
        let buffer =
            unsafe { device.new_buffer_with_bytes_no_copy(memory(first), LENGTH, options, None) }
                .expect("create host buffer");
        let mut current = first;
        for round in 0..8u8 {
            let next = if round % 2 == 0 { second } else { first };
            // SAFETY: no pending commands. Neither page range is released.
            unsafe { buffer.rebind_bytes_no_copy(memory(next), None, None) }.expect("rebind");
            let pattern = if read_only {
                0x40 + round
            } else {
                0xa0 + round
            };
            let old = unsafe { current.as_ptr().read() };
            let initial = unsafe { next.as_ptr().read() };
            let cb = queue.command_buffer().unwrap();
            let mut encoder = cb.blit_command_encoder().unwrap();
            encoder.fill_buffer(&buffer, 0..LENGTH, pattern).unwrap();
            encoder.end_encoding().unwrap();
            cb.commit().unwrap();
            cb.wait_until_completed_for(Duration::from_secs(15))
                .unwrap();
            assert_eq!(cb.status(), CommandBufferStatus::Completed);
            // SAFETY: the command completed; check every byte, including the old backing.
            let bytes = |ptr: NonNull<u8>| unsafe {
                std::slice::from_raw_parts(ptr.as_ptr(), LENGTH as usize)
            };
            assert!(
                bytes(current).iter().all(|&b| b == old),
                "stale backing written"
            );
            let expected = if read_only { initial } else { pattern };
            assert!(
                bytes(next).iter().all(|&b| b == expected),
                "rebound bytes differ: read_only={read_only} round={round}"
            );
            current = next;
        }
        println!("PASS rebind read_only={read_only}");
    }
    let after = device.work_counts();
    let copied = after.copied_rebind_pages_made - before.copied_rebind_pages_made;
    println!("copied rebinds={copied}");
    if copy {
        assert_eq!(copied, 16, "expected writable and read-only copies");
    }
}

fn main() {
    let first = Pages::new(0x17);
    let second = Pages::new(0x53);
    let copy = std::env::var("SINAPIS_VULKAN_COPY_GUEST_MEMORY").as_deref() == Ok("1");
    let device = VulkanPlatform::system_default_device().expect("Windows Vulkan device");
    println!(
        "device={} copy={copy}",
        device.raw.properties().description.device_name
    );
    check_rebind(&device.raw, first.0, second.0, copy);
    // Use the actual scanout creator, including its Windows import gate.
    let surfaces = OsSurfaces::new();
    let spec = SurfaceSpec {
        pixel_format: u32::from_be_bytes(*b"BGRA"),
        width: 16,
        height: 4,
        bytes_per_element: 4,
        bytes_per_row: 64,
        alloc_size: 256,
        element_width: 1,
        element_height: 1,
        ..SurfaceSpec::default()
    };
    assert!(
        surfaces
            .create(&SurfaceSpec {
                alloc_size: 255,
                ..spec.clone()
            })
            .is_none()
    );
    assert!(
        surfaces
            .create(&SurfaceSpec {
                offset: u64::MAX,
                ..spec.clone()
            })
            .is_none()
    );
    let protected = surfaces
        .create(&SurfaceSpec {
            protection_options: 1,
            ..spec
        })
        .unwrap();
    assert!(
        reims_vgpu_vulkan::os::lend_surface_bytes_for_reading(&protected, &mut |_| panic!(
            "read protected surface"
        ))
        .is_err()
    );
    let before = device.raw.work_counts();
    let mut frames = 0;
    let mut uploads = 0;
    for (code, format, unit) in [
        (*b"BGRA", PixelFormat::BGRA8Unorm, 4u64),
        (*b"RGBA", PixelFormat::RGBA8Unorm, 4),
        (*b"RGhA", PixelFormat::RGBA16Float, 8),
    ] {
        for (width, height, offset) in [(17u64, 7u64, 64u64), (393, 852, 0), (786, 1704, 0)] {
            let row = width * unit;
            let pitch = row.next_multiple_of(256);
            let size = (height - 1) * pitch + row;
            let surface = OsSurfaces::new()
                .create(&SurfaceSpec {
                    pixel_format: u32::from_be_bytes(code),
                    width,
                    height,
                    offset,
                    alloc_size: offset + size,
                    bytes_per_element: unit,
                    bytes_per_row: pitch,
                    element_width: 1,
                    element_height: 1,
                    ..SurfaceSpec::default()
                })
                .expect("surface");
            let descriptor = Obj::new(TextureDescriptorObject::new(TextureFields {
                desc: TextureDescriptor::texture_2d(format, width, height, false),
                ..TextureFields::default()
            }));
            let mut expected = vec![0u8; (row * height) as usize];
            for seed in [17u8, 93] {
                for (i, b) in expected.iter_mut().enumerate() {
                    *b = (i as u8).wrapping_mul(37).wrapping_add(seed);
                }
                lend_surface_bytes(&surface, &mut |bytes| {
                    bytes.fill(0xce);
                    for (src, dst) in expected
                        .chunks_exact(row as usize)
                        .zip(bytes.chunks_mut(pitch as usize))
                    {
                        dst[..src.len()].copy_from_slice(src);
                    }
                })
                .unwrap();
                // Ordinary guest texture creation must still retain its alias.
                // The display-only creator can instead own a snapshot, even
                // when the guest reuses the surface as soon as we return.
                let alias = device
                    .new_texture_on_surface(&descriptor, Some(&surface), 0)
                    .unwrap()
                    .expect("ordinary texture");
                assert!(alias.surface.is_some());
                drop(alias);
                let texture = device
                    .new_display_texture(&descriptor, &surface)
                    .unwrap()
                    .expect("mapped scanout");
                assert!(surface.retain_count() > 1);
                if texture.surface.is_none() {
                    uploads += 1;
                    lend_surface_bytes(&surface, &mut |bytes| bytes.fill(0)).unwrap();
                }
                frames += 1;
                let mut output = vec![0u8; expected.len()];
                texture
                    .raw
                    .get_bytes(
                        &mut output,
                        row,
                        0,
                        Region::new_2d(0, 0, width, height),
                        0,
                        0,
                    )
                    .unwrap();
                if let Some(i) = expected.iter().zip(&output).position(|(a, b)| a != b) {
                    panic!(
                        "{format:?} {width}x{height} byte {i}: {} != {}",
                        output[i], expected[i]
                    );
                }
            }
            println!("PASS {format:?} {width}x{height} offset={offset} pitch={pitch}");
        }
    }
    let after = device.raw.work_counts();
    let copied = after.copied_host_buffers_made - before.copied_host_buffers_made;
    println!(
        "frames={frames} copied buffers={copied} display uploads={uploads}; all frames verified"
    );
    assert_eq!(uploads, if copy { frames } else { 0 });
    if copy || std::env::var_os("REIMV_EXPECT_COPY").is_some() {
        assert!(copied > 0, "test did not exercise copied scanout");
    }
}
