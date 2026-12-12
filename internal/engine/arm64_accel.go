package engine

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// ARM64AccelProfile describes CPU and MMU assumptions, not a board or OS.
type ARM64AccelProfile string

const (
	ARM64AppleGXF ARM64AccelProfile = "apple-gxf"
	ARM64Generic  ARM64AccelProfile = "generic-arm64"

	DefaultTCG_TBSize = 2048
)

type ARM64TCGOptions struct {
	CPUs, TranslationThreads, TBSizeMB int
}

type ARM64TCGConfig struct {
	CPUs  int
	Accel string   // Value of -accel, without any machine-specific topology.
	Env   []string // Defaults to append to the inherited environment.
}

func (profile ARM64AccelProfile) TCG(opts ARM64TCGOptions) (ARM64TCGConfig, error) {
	var cfg ARM64TCGConfig
	switch profile {
	case ARM64AppleGXF:
		for _, setting := range []string{
			"VPHONE_TARGET_PAGE_BITS=14",
			"VPHONE_TLB_RANGE_PAGES=1",
			"VPHONE_XPAGE_LINKS=1",
			"VPHONE_RET_PREFETCH=2",
			"QEMU_TLB_UNSYNCED=2",
		} {
			name, _, _ := strings.Cut(setting, "=")
			if os.Getenv(name) == "" {
				cfg.Env = append(cfg.Env, setting)
			}
		}
	case ARM64Generic:
		// Use QEMU's native page size and TLB synchronization defaults.
	default:
		return cfg, fmt.Errorf("未知 ARM64 转译配置 %q", profile)
	}
	cfg.CPUs = opts.CPUs
	if opts.TranslationThreads > 0 {
		cfg.CPUs = opts.TranslationThreads
	}
	if cfg.CPUs <= 0 {
		cfg.CPUs = RecommendedTranslationThreads(runtime.NumCPU())
	}
	cfg.Accel = fmt.Sprintf("tcg,thread=multi,tb-size=%d", resolveTBSizeMB(opts.TBSizeMB, os.Getenv))
	return cfg, nil
}

// RecommendedTranslationThreads reserves one logical CPU for host I/O and rendering.
func RecommendedTranslationThreads(hostCPUs int) int {
	if hostCPUs <= 1 {
		return 1
	}
	return min(4, hostCPUs-1)
}

func RecommendedTBSizeMB(hostMemoryGiB int) int {
	switch {
	case hostMemoryGiB <= 0:
		return DefaultTCG_TBSize
	case hostMemoryGiB < 12:
		return 512
	case hostMemoryGiB < 16:
		return 1024
	default:
		return DefaultTCG_TBSize
	}
}

func resolveTBSizeMB(option int, getenv func(string) string) int {
	if option <= 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(getenv("SINAPIS_TCG_TB_SIZE"))); err == nil {
			option = n
		}
	}
	if option <= 0 {
		return DefaultTCG_TBSize
	}
	return max(256, min(option, 4096))
}
