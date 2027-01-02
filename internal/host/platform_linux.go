//go:build linux

package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func physicalMemory() uint64 {
	var memory unix.Sysinfo_t
	if unix.Sysinfo(&memory) != nil {
		return 0
	}
	return uint64(memory.Totalram) * uint64(memory.Unit)
}

func platformChecks(directory string) []Check {
	var checks []Check
	if total := physicalMemory(); total > 0 {
		checks = append(checks, Check{
			Name:      "物理内存",
			Resource:  "memory",
			Bytes:     total,
			Available: total >= 16<<30,
			Detail:    fmt.Sprintf("%.1f GiB；建议宿主至少 16 GiB", float64(total)/(1<<30)),
		})
	}
	checks = append(checks, linuxVulkanCheck())
	checks = append(checks, linuxDesktopCheck())
	if noexec := linuxNoExecCheck(directory); noexec != nil {
		checks = append(checks, *noexec)
	}
	return append(checks, diskCheck(directory))
}

func linuxVulkanCheck() Check {
	loader := linuxLibraryExists("libvulkan.so.1")
	total, hardware := linuxICDCounts()
	if !loader {
		return Check{
			Name:      "Vulkan 加载器",
			State:     "missing",
			Available: false,
			Blocking:  true,
			Detail:    "未找到 libvulkan.so.1；请安装 libvulkan1 与显卡 Vulkan 驱动（如 mesa-vulkan-drivers）后重新检测",
		}
	}
	if total == 0 {
		return vulkanICDCheck(0)
	}
	if hardware == 0 {
		return Check{
			Name:      "Vulkan ICD",
			State:     "warning",
			Available: true,
			Detail:    fmt.Sprintf("仅检测到 %d 项软件 Vulkan 驱动（如 llvmpipe）；可检查界面，但虚拟机图形性能会明显下降", total),
		}
	}
	return Check{
		Name:      "Vulkan ICD",
		State:     "available",
		Available: true,
		Detail:    fmt.Sprintf("libvulkan.so.1 就绪，检测到 %d 项 Vulkan 驱动配置（含 %d 项硬件驱动）", total, hardware),
	}
}

func linuxDesktopCheck() Check {
	hasDisplay := strings.TrimSpace(os.Getenv("DISPLAY")) != "" || strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
	var missing []string
	for _, lib := range []string{"libpangocairo-1.0.so.0", "libxcb-cursor.so.0"} {
		if !linuxLibraryExists(lib) {
			missing = append(missing, lib)
		}
	}
	if len(missing) > 0 {
		return Check{
			Name:      "Linux 图形依赖",
			State:     "warning",
			Available: false,
			Detail:    fmt.Sprintf("缺少图形界面运行库（%s）；命令行仍可用，启动桌面请安装 libpangocairo-1.0-0 与 libxcb-cursor0", strings.Join(missing, ", ")),
		}
	}
	if !hasDisplay {
		return Check{
			Name:      "Linux 图形依赖",
			State:     "available",
			Available: true,
			Detail:    "桌面运行库就绪，当前会话未设置 DISPLAY/WAYLAND_DISPLAY（仅命令行模式）",
		}
	}
	return Check{
		Name:      "Linux 图形依赖",
		State:     "available",
		Available: true,
		Detail:    "X11/Wayland 会话与 Pango/Cairo/XCB 运行库就绪",
	}
}

func linuxNoExecCheck(directory string) *Check {
	target := directory
	for target != "" && target != "/" {
		if _, err := os.Stat(target); err == nil {
			break
		}
		parent := filepath.Dir(target)
		if parent == target {
			break
		}
		target = parent
	}
	if target == "" {
		return nil
	}
	var st unix.Statfs_t
	if err := unix.Statfs(target, &st); err != nil {
		return nil
	}
	if st.Flags&unix.ST_NOEXEC != 0 {
		return &Check{
			Name:      "数据目录权限",
			State:     "missing",
			Available: false,
			Blocking:  true,
			Detail:    fmt.Sprintf("目录 %s 位于 noexec 挂载点，无法执行受管引擎与固件助手；请改用支持执行的本地 Linux 文件系统", target),
		}
	}
	return nil
}

func linuxLibraryExists(soname string) bool {
	dirs := []string{
		"/lib/x86_64-linux-gnu",
		"/usr/lib/x86_64-linux-gnu",
		"/usr/lib64",
		"/lib64",
		"/usr/lib",
		"/lib",
		"/usr/local/lib",
	}
	if extra := os.Getenv("LD_LIBRARY_PATH"); extra != "" {
		dirs = append(filepath.SplitList(extra), dirs...)
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, soname)); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func linuxICDCount() int {
	total, _ := linuxICDCounts()
	return total
}

// Match the Vulkan loader's override precedence. Distinguish software-only
// ICDs (llvmpipe / lavapipe / SwiftShader) from hardware GPU ICDs.
func linuxICDCounts() (total, hardware int) {
	paths := os.Getenv("VK_DRIVER_FILES")
	if paths == "" {
		paths = os.Getenv("VK_ICD_FILENAMES")
	}
	if paths == "" {
		paths = os.Getenv("VK_ADD_DRIVER_FILES") + ":/etc/vulkan/icd.d:/usr/local/share/vulkan/icd.d:/usr/share/vulkan/icd.d"
		if config, err := os.UserConfigDir(); err == nil {
			paths += ":" + filepath.Join(config, "vulkan/icd.d")
		}
		data := os.Getenv("XDG_DATA_HOME")
		if home, err := os.UserHomeDir(); err == nil && data == "" {
			data = filepath.Join(home, ".local/share")
		}
		if data != "" {
			paths += ":" + filepath.Join(data, "vulkan/icd.d")
		}
	}
	found := make(map[string]bool)
	for _, path := range filepath.SplitList(paths) {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if info.IsDir() {
			entries, _ := os.ReadDir(path)
			for _, entry := range entries {
				if !entry.IsDir() && filepath.Ext(entry.Name()) == ".json" {
					found[filepath.Join(path, entry.Name())] = true
				}
			}
		} else if info.Mode().IsRegular() && filepath.Ext(path) == ".json" {
			found[filepath.Clean(path)] = true
		}
	}
	for file := range found {
		total++
		base := strings.ToLower(filepath.Base(file))
		if !strings.Contains(base, "lvp_") && !strings.Contains(base, "lavapipe") && !strings.Contains(base, "swiftshader") {
			hardware++
		}
	}
	return total, hardware
}

func diskCheck(dir string) Check {
	free, err := freeDiskBytes(dir)
	if err != nil {
		return Check{Name: "可用磁盘", Blocking: true, Detail: err.Error()}
	}
	return preparationDisk(free)
}
