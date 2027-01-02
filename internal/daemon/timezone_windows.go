//go:build windows

package daemon

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows 时区名随语言变化。使用系统 ICU 映射注册表键名，保留夏令时规则。
func hostTimeZoneID() string {
	var info struct {
		windows.Timezoneinformation
		KeyName    [128]uint16
		DisableDST byte
	}
	read := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetDynamicTimeZoneInformation")
	convert := windows.NewLazySystemDLL("icu.dll").NewProc("ucal_getTimeZoneIDForWindowsID")
	if read.Find() != nil || convert.Find() != nil {
		return ""
	}
	status, _, _ := read.Call(uintptr(unsafe.Pointer(&info)))
	if uint32(status) == 0xffffffff || info.KeyName[0] == 0 {
		return ""
	}
	var output [128]uint16
	var code int32
	n, _, _ := convert.Call(uintptr(unsafe.Pointer(&info.KeyName[0])), ^uintptr(0), 0,
		uintptr(unsafe.Pointer(&output[0])), uintptr(len(output)), uintptr(unsafe.Pointer(&code)))
	if code > 0 || n == 0 || n >= uintptr(len(output)) {
		return ""
	}
	return windows.UTF16ToString(output[:n])
}
