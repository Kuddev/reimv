//! The OS services on Windows: the clocks ([`WindowsClock`]), threads ([`WindowsThreads`]), Mach
//! VM's calls over views of pagefile-backed sections ([`WindowsVm`]), whose views of the guest's
//! pages map the sections the backing table names (`crate::os`'s `files`), the runtime's imports of
//! host memory (`import`), and what the window system's Vulkan extensions take here (`crate::os`'s
//! `wsi`: the Win32 surface and the loader). No Objective-C runs here: core pushes no autorelease
//! pool where none is installed.

mod clock;
mod display;
mod hints;
mod import;
mod lease;
mod surface;
mod threads;
mod vm;

use std::ffi::CStr;

use ash::vk;
use metal2vulkan_runtime as rt;

pub use clock::WindowsClock;
pub(crate) use display::upload_display;

const INTEL_VENDOR_ID: u32 = 0x8086;

/// Explicit per-engine compatibility mode. Never change the import policy
/// halfway through the lifetime of an alias or during a backing replacement.
pub(crate) fn copy_guest_memory() -> bool {
    static COPY: std::sync::LazyLock<bool> = std::sync::LazyLock::new(|| {
        let copy = explicit_copy_guest_memory() == Some(true);
        if copy {
            eprintln!("reims-vgpu: Windows Vulkan guest memory copy mode enabled");
        }
        copy
    });
    *COPY
}

fn explicit_copy_guest_memory() -> Option<bool> {
    if let Ok(raw) = std::env::var("SINAPIS_VULKAN_COPY_GUEST_MEMORY") {
        match raw.trim() {
            "1" => return Some(true),
            "0" => return Some(false),
            _ => {}
        }
    }
    for key in ["REIMV_VULKAN_HOST_MEMORY", "VPHONE_HOST_MEMORY"] {
        if let Ok(raw) = std::env::var(key) {
            match raw.trim().to_ascii_lowercase().as_str() {
                "copy" => return Some(true),
                "import" | "fallback" => return Some(false),
                _ => {}
            }
        }
    }
    None
}

/// Whether mapped display textures on `vendor_id` should bypass direct IOSurface
/// aliasing and upload via a private snapshot. Honors explicit overrides and
/// defaults to `true` on Intel Windows GPUs (`0x8086`).
pub(crate) fn copy_guest_memory_for(vendor_id: u32) -> bool {
    static EXPLICIT: std::sync::OnceLock<Option<bool>> = std::sync::OnceLock::new();
    static SAID: std::sync::Once = std::sync::Once::new();
    let explicit = *EXPLICIT.get_or_init(explicit_copy_guest_memory);
    let enabled = explicit.unwrap_or(vendor_id == INTEL_VENDOR_ID);
    if enabled {
        SAID.call_once(|| {
            if explicit.is_some() {
                eprintln!("reims-vgpu: Windows Vulkan guest memory copy mode enabled");
            } else {
                eprintln!(
                    "reims-vgpu: Windows Vulkan guest memory copy mode enabled (Intel GPU default)"
                );
            }
        });
    }
    enabled
}

pub use lease::{GuestMemoryLease, lease_guest_memory};
pub use threads::WindowsThreads;
pub use vm::{RegionMemory, WindowsVm};

pub(crate) use import::{
    COPIES_READ_ONLY, ImportView, TWINS_READ_ONLY, allocate_zeros, dma_buf_refusal, host_memory,
    host_memory_vouched, import_view, shown_at,
};
pub(crate) use vm::allocate_aliasable;
#[cfg(test)]
pub(crate) use vm::section;
#[cfg(test)]
pub(crate) use vm::tests::{PAGE, mapped, writable};

/// The instance's surface extensions a display's window may present over, besides
/// `VK_KHR_surface`, each asked for where the loader lists it (`crate::os`'s `wsi`): Win32's.
pub(crate) const WINDOW_SURFACE_EXTENSIONS: [&CStr; 1] = [ash::khr::win32_surface::NAME];

/// The device extensions a window's swapchain needs besides `VK_KHR_swapchain`: none.
pub(crate) const WINDOW_DEVICE_EXTENSIONS: [&CStr; 0] = [];

/// The Vulkan loader, opened by its usual name (`vulkan-1.dll`), as the runtime opens it.
pub(crate) fn open_loader() -> Result<ash::Entry, ash::LoadingError> {
    // SAFETY: opening the loader runs its initialization, and it is kept open while the entry
    // lives.
    unsafe { ash::Entry::load() }
}

/// What fetches a swapchain image's drawable ahead of its frame: nothing here, where an image's
/// memory is the driver's own once it is acquired (`crate::swapchain`).
#[derive(Clone, Copy, Debug)]
pub(crate) enum Drawables {}

impl Drawables {
    /// None on Windows.
    pub(crate) fn load(_raw: &rt::Device) -> Option<Drawables> {
        None
    }

    /// Never called: there is no value.
    ///
    /// # Safety
    ///
    /// None needed.
    pub(crate) unsafe fn fetch(&self, _image: vk::Image) -> bool {
        match *self {}
    }
}

/// The clocks.
pub type OsClock = WindowsClock;
/// The threads.
pub type OsThreads = WindowsThreads;
/// Mach VM's calls.
pub type OsVm = WindowsVm;

/// Installs what the process's platform needs before it runs, once: nothing on Windows. A view
/// holds its section's handle where Linux's holds a file open, and Windows has no soft limit on a
/// process's handles to raise, as Linux has on its open files.
pub fn install_process_services() {}

/// The registry ID the platform answers for the runtime's default device in place of its own:
/// none, as there is no Metal here to ask, so the runtime's own stands.
pub fn default_registry_id() -> Option<u64> {
    None
}

/// The GPU core count Metal answers for the device [`default_registry_id`] names: none, as there
/// is no Metal here to ask.
pub fn default_gpu_core_count() -> Option<u64> {
    None
}

/// The feature profile and FP configs Metal answers for the device [`default_registry_id`]
/// names: none, as there is no Metal here to ask.
pub fn default_driver_sizes() -> [Option<u64>; 4] {
    [None; 4]
}

pub type OsSurface = surface::WindowsSurface;
pub type OsSurfaces = surface::WindowsSurfaces;
pub(crate) use surface::{
    base_views_pages, own_alias, plane_at, plane_shape, recorded_mut, surface_memory_hold,
    ycbcr_matrix,
};
