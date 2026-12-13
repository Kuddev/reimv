//go:build windows

package daemon

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procSetProcessInformation = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetProcessInformation")

func setEnginePowerPolicy(child *os.Process, active bool) {
	if child == nil || child.Pid <= 0 || child.Pid == os.Getpid() {
		return
	}
	_ = child.WithHandle(func(handle uintptr) {
		applyWindowsPowerPolicy(windows.Handle(handle), active)
	})
}

func applyWindowsPowerPolicy(handle windows.Handle, active bool) bool {
	if handle == 0 || procSetProcessInformation.Find() != nil {
		return false
	}
	return applyPowerThrottling(active, func(state winProcessPowerThrottlingState) bool {
		r1, _, _ := procSetProcessInformation.Call(
			uintptr(handle),
			uintptr(winProcessPowerThrottlingInfoClass),
			uintptr(unsafe.Pointer(&state)),
			unsafe.Sizeof(state),
		)
		return r1 != 0
	})
}
