//go:build linux

package host

import (
	"fmt"
	"os"
	"path/filepath"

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
		checks = append(checks, Check{Name: "物理内存", Resource: "memory", Bytes: total, Available: total >= 16<<30, Detail: fmt.Sprintf("%.1f GiB；上游 iOS VM 建议宿主至少 16 GiB", float64(total)/(1<<30))})
	}
	checks = append(checks, vulkanICDCheck(linuxICDCount()))
	return append(checks, diskCheck(directory))
}

// Match the Vulkan loader's override precedence. Count configuration files,
// not GPUs: the engine still verifies device features when it starts.
func linuxICDCount() int {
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
	return len(found)
}

func diskCheck(dir string) Check {
	free, err := freeDiskBytes(dir)
	if err != nil {
		return Check{Name: "可用磁盘", Blocking: true, Detail: err.Error()}
	}
	return preparationDisk(free)
}
