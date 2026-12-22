// Stand-ins for the subset of the device and Vulkan API read by create.rs.
// test-driver-policy.py supplies both includes from the patched source.
use std::collections::BTreeSet;
use std::ffi::CString;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
struct DriverId(i32);
impl DriverId {
    const AMD_PROPRIETARY: Self = Self(1);
    const AMD_OPEN_SOURCE: Self = Self(2);
    const MESA_RADV: Self = Self(3);
    const NVIDIA_PROPRIETARY: Self = Self(4);
}

#[derive(Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
enum VkFeature {
    BufferDeviceAddress,
    Maintenance5,
}
#[derive(Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
enum VkExtension {
    KhrMaintenance5,
}
#[derive(Default)]
struct DeviceDescription {
    driver_id: Option<DriverId>,
    generated_commands: Option<()>,
    features: BTreeSet<VkFeature>,
    extensions: BTreeSet<VkExtension>,
}
struct DeviceOptions {
    withhold_generated_commands: bool,
    withheld_features: BTreeSet<VkFeature>,
    withheld_extensions: BTreeSet<VkExtension>,
}
struct EnableSet {
    features: BTreeSet<VkFeature>,
    extensions: BTreeSet<VkExtension>,
}
mod enables {
    use std::ffi::CStr;
    pub const GRAPHICS_PIPELINE_LIBRARY: [&CStr; 2] = [
        c"VK_EXT_graphics_pipeline_library",
        c"VK_KHR_pipeline_library",
    ];
}
struct Instance {
    raw: bool,
}
unsafe fn graphics_pipeline_library_supported(supported: &bool, physical: bool) -> bool {
    assert!(physical, "unexpected pipeline library query");
    *supported
}
include!("decisions.rs");

fn when<T: Ord>(present: bool, item: T) -> BTreeSet<T> {
    present.then_some(item).into_iter().collect()
}

#[test]
fn driver_and_capability_matrix() {
    for (driver_id, allow_generated, allow_libraries) in [
        (Some(DriverId::AMD_PROPRIETARY), false, false),
        (Some(DriverId::AMD_OPEN_SOURCE), true, false),
        (Some(DriverId::MESA_RADV), true, true),
        (Some(DriverId::NVIDIA_PROPRIETARY), true, true),
        (Some(DriverId(999)), true, true),
        (None, true, true),
    ] {
        // Vary each prerequisite independently, including caller opt-outs.
        for mask in 0..128 {
            let [commands, address, feature, extension, opt_out, no_feature, no_extension] =
                std::array::from_fn(|bit| mask & (1 << bit) != 0);
            let description = DeviceDescription {
                driver_id,
                generated_commands: commands.then_some(()),
                features: when(feature, VkFeature::Maintenance5),
                extensions: when(extension, VkExtension::KhrMaintenance5),
            };
            let options = DeviceOptions {
                withhold_generated_commands: opt_out,
                withheld_features: when(no_feature, VkFeature::Maintenance5),
                withheld_extensions: when(no_extension, VkExtension::KhrMaintenance5),
            };
            let mut set = EnableSet {
                features: when(address, VkFeature::BufferDeviceAddress),
                extensions: BTreeSet::new(),
            };
            let expected = allow_generated && mask == 0b000_1111;
            let actual = generated_commands(&description, &options, &mut set);
            assert_eq!(actual, expected, "{driver_id:?} mask {mask:07b}");
            let has_address = set.features.contains(&VkFeature::BufferDeviceAddress);
            assert_eq!(has_address, address);
            assert_eq!(set.features.contains(&VkFeature::Maintenance5), expected);
            let added = set.extensions.contains(&VkExtension::KhrMaintenance5);
            assert_eq!(added, expected);
        }
        let enabled = DeviceDescription {
            driver_id,
            ..Default::default()
        };
        for mask in 0..4 {
            for supported in [false, true] {
                let listed = enables::GRAPHICS_PIPELINE_LIBRARY
                    .iter()
                    .enumerate()
                    .filter(|(bit, _)| mask & (1 << bit) != 0)
                    .map(|(_, name)| CString::from(*name))
                    .collect();
                let instance = Instance { raw: supported };
                let physical = allow_libraries && mask == 0b11;
                let use_libraries = include!("selection.rs");
                assert_eq!(use_libraries, physical && supported, "{driver_id:?}");
            }
        }
    }
}
