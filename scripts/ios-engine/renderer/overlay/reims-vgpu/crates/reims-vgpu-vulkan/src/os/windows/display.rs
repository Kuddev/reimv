//! A private upload for read-only mapped display presents. Never substitute
//! this for a guest texture: writes to our snapshot cannot alias the surface.

use std::sync::Arc;

use metal2vulkan::metal::PixelFormat;
use metal2vulkan_runtime as rt;
use reims_vgpu_core::platform::Handle as _;
use reims_vgpu_core::platform::os::surface::Surface as _;
use reims_vgpu_core::raise::RaiseResult;

use super::OsSurface;
use crate::answer::{Nil, Policy, create, send};
use crate::gpu::desc::VulkanTextureDescriptor;
use crate::gpu::device::VulkanDevice;
use crate::gpu::metal_space::Hold;
use crate::gpu::resource::VulkanTexture;

// Only the packed, unprotected layouts accepted by present_mapped_retained.
// The loan starts at the surface offset. Its last row can lack trailing padding.
fn layout(surface: &OsSurface, desc: &rt::TextureDescriptor) -> Option<(usize, usize, usize)> {
    let (format, unit) = match desc.pixel_format {
        PixelFormat::BGRA8Unorm => (*b"BGRA", 4),
        PixelFormat::RGBA8Unorm => (*b"RGBA", 4),
        PixelFormat::RGBA16Float => (*b"RGhA", 8),
        _ => return None,
    };
    let (width, height) = (surface.width(), surface.height());
    if surface.protection_options() != 0
        || surface.plane_count() != 0
        || surface.pixel_format() != u32::from_be_bytes(format)
        || surface.bytes_per_element() != unit
        || width == 0
        || height == 0
        || *desc != rt::TextureDescriptor::texture_2d(desc.pixel_format, width, height, false)
    {
        return None;
    }
    let pitch = surface.bytes_per_row();
    let row = width.checked_mul(unit)?;
    let span = (height - 1).checked_mul(pitch)?.checked_add(row)?;
    let available = surface
        .alloc_size()
        .checked_sub(crate::os::surface_offset(surface))?;
    // Bound both the CPU snapshot and any temporary loan of fragmented pages.
    if pitch < row || span > available || available > 128 << 20 {
        return None;
    }
    Some((
        row.try_into().ok()?,
        pitch.try_into().ok()?,
        span.try_into().ok()?,
    ))
}

pub(crate) fn upload_display(
    device: &VulkanDevice,
    descriptor: &VulkanTextureDescriptor,
    surface: &OsSurface,
) -> RaiseResult<Option<VulkanTexture>> {
    let fields = descriptor.fields();
    let mut desc = fields.desc;
    let Some((row, pitch, span)) = layout(surface, &desc) else {
        return Ok(None);
    };
    if fields.rotation != 0 || fields.protection_options != 0 || fields.private_usage != 0 {
        return Ok(None);
    }
    // The runtime may give us its staging allocation directly. Only borrow
    // the surface during the CPU copy, never during allocation or GPU waits.
    let len = row * desc.height as usize; // <= span by the checked layout
    let fill = |dst: &mut [u8]| {
        if dst.len() != len {
            return false;
        }
        let mut complete = false;
        let lent = crate::os::lend_surface_bytes_for_reading(surface, &mut |bytes| {
            if let Some(frame) = bytes.get(..span) {
                if pitch == row {
                    dst.copy_from_slice(frame);
                } else {
                    for (src, out) in frame.chunks(pitch).zip(dst.chunks_exact_mut(row)) {
                        out.copy_from_slice(&src[..row]);
                    }
                }
                complete = true;
            }
        });
        lent.is_ok() && complete
    };
    // No guest resource ID or GPU address. Keep the mapper's reference busy
    // until all GPU users of the submitted image have released it.
    desc.placement = rt::IdPlacement::Outside;
    let token: rt::RangeToken = Box::new(surface.clone_ref());
    let Some(raw) = create("mapped display upload", Policy::Dies, Nil::Memory, || {
        device.raw.new_texture_with_range_token(&desc, token)
    })?
    else {
        return Ok(None);
    };
    let staged = send("mapped display upload", Policy::Dies, || {
        raw.try_stage_display(row as u64, fill)
    })?;
    if !staged {
        // Drivers without a transfer queue still need an owned snapshot.
        let mut pixels = Vec::new();
        if pixels.try_reserve_exact(len).is_err() {
            return Ok(None);
        }
        pixels.resize(len, 0);
        if !fill(&mut pixels) {
            return Ok(None);
        }
        let region = rt::Region::new_2d(0, 0, desc.width, desc.height);
        send("mapped display upload", Policy::Dies, || {
            raw.replace_region(region, 0, 0, &pixels, row as u64, 0)
        })?;
    }
    Ok(Some(device.texture_of(raw, None, 0, Arc::new(Hold::NONE))))
}
