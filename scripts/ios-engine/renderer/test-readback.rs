// Check the patched renderer against a real Vulkan driver without guest firmware.
// Use the same release rlibs as the Apple-PV library (see README.md).
use metal2vulkan::metal::PixelFormat;
use metal2vulkan_runtime::{Device, Region, TextureDescriptor};

fn check(device: &Device, w: usize, h: usize, seed: u8) {
    let desc = TextureDescriptor::texture_2d(PixelFormat::BGRA8Unorm, w as u64, h as u64, false);
    let image = device.new_texture(&desc).unwrap();
    let row = w * 4;
    let region = Region::new_2d(0, 0, w as u64, h as u64);
    let pixels: Vec<u8> = (0..row * h)
        .map(|i| ((i ^ (i >> 9)) as u8).wrapping_add(seed))
        .collect();
    image.replace_region(region, 0, 0, &pixels, row as u64, 0).unwrap();
    for pitch in [row, row + 28] {
        let mut out = vec![0x5a; pitch * h + 16];
        image.get_bytes(&mut out, pitch as u64, 0, region, 0, 0).unwrap();
        for y in 0..h {
            let start = y * pitch;
            assert_eq!(&out[start..start + row], &pixels[y * row..(y + 1) * row]);
            assert!(out[start + row..start + pitch].iter().all(|b| *b == 0x5a));
        }
        assert!(out[pitch * h..].iter().all(|b| *b == 0x5a));
    }
}

fn main() {
    let device = Device::system_default().unwrap();
    println!("Vulkan: {}", device.name());
    check(&device, 513, 1025, 1);
    check(&device, 3, 2, 2);
    check(&device, 1179, 2556, 3);
    std::thread::scope(|scope| {
        scope.spawn(|| check(&device, 719, 1277, 4));
        check(&device, 721, 1281, 5);
    });
    drop(device);
    println!("BGRA readback: tight, padded, grow, shrink and concurrent passed");
}
