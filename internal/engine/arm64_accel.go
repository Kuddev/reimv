package engine

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/Kuddev/sinapis/internal/scheduler"
)

// ARM64AccelProfile describes CPU and MMU assumptions, not a board or OS.
type ARM64AccelProfile string

const (
	ARM64AppleGXF ARM64AccelProfile = "apple-gxf"
	ARM64Generic  ARM64AccelProfile = "generic-arm64"

	DefaultTCG_TBSize = 2048
)

type ARM64TCGOptions struct {
	CPUs, TranslationThreads int
	MemoryGiB                int // Configured guest RAM, independent of board topology.
	TBSizeMB                 int // Explicit override; zero selects the automatic budget.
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
	cfg.Accel = fmt.Sprintf("tcg,thread=multi,tb-size=%d", resolveTBSizeMB(opts, scheduler.AvailableMemory))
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

func resolveTBSizeMB(opts ARM64TCGOptions, available func() (uint64, error)) int {
	option := opts.TBSizeMB
	if option <= 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("SINAPIS_TCG_TB_SIZE"))); err == nil {
			option = n
		}
	}
	if option > 0 {
		return max(256, min(option, 4096))
	}

	// Low-memory guests spend at most one eighth of RAM on translated code.
	limit := DefaultTCG_TBSize
	if opts.MemoryGiB > 0 && opts.MemoryGiB <= 4 {
		limit = max(256, opts.MemoryGiB*128)
	}
	free, err := available()
	if err != nil {
		return limit
	}
	// Budget from current availability so subsequent VMs see host pressure.
	// Leave room for guest RAM and the scheduler's host reserve before
	// rounding down to 128 MiB increments, with a 256 MiB working minimum.
	reserved := uint64(opts.MemoryGiB)<<30 + scheduler.HeadroomBytes
	if free <= reserved {
		return 256
	}
	spareMB := (free - reserved) >> 20
	return min(limit, RecommendedTBSizeMB(int(free>>30)), max(256, int(spareMB/128)*128))
}
