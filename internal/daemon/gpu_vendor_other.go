//go:build !windows && !linux

package daemon

func detectHardwareGPUVendors() []uint32 { return nil }

func detectDefaultIntelCopyGPU() bool { return false }
