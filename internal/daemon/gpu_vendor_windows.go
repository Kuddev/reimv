//go:build windows

package daemon

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	dxgiErrorNotFound       = 0x887A0002
	dxgiAdapterFlagSoftware = 0x2
)

var (
	dxgiDLL              = windows.NewLazySystemDLL("dxgi.dll")
	procCreateDXGIFactory1 = dxgiDLL.NewProc("CreateDXGIFactory1")
	iidIDXGIFactory1     = windows.GUID{
		Data1: 0x770aae78,
		Data2: 0xf26f,
		Data3: 0x4dba,
		Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87},
	}
)

type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorID              uint32
	DeviceID              uint32
	SubSysID              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	AdapterLuidLow        uint32
	AdapterLuidHigh       int32
	Flags                 uint32
	_                     uint32
}

type comObject struct {
	vtbl *[16]uintptr
}

func comRelease(obj *comObject) {
	if obj != nil && obj.vtbl != nil {
		_, _, _ = syscall.SyscallN(obj.vtbl[2], uintptr(unsafe.Pointer(obj)))
	}
}

func detectHardwareGPUVendors() []uint32 {
	if err := procCreateDXGIFactory1.Find(); err != nil {
		return nil
	}
	var factory *comObject
	hr, _, _ := procCreateDXGIFactory1.Call(
		uintptr(unsafe.Pointer(&iidIDXGIFactory1)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if int32(hr) < 0 || factory == nil || factory.vtbl == nil {
		return nil
	}
	defer comRelease(factory)

	var vendors []uint32
	for i := uintptr(0); i < 16; i++ {
		var adapter *comObject
		// IDXGIFactory1::EnumAdapters1 is vtable slot 12.
		hr, _, _ := syscall.SyscallN(
			factory.vtbl[12],
			uintptr(unsafe.Pointer(factory)),
			i,
			uintptr(unsafe.Pointer(&adapter)),
		)
		if uint32(hr) == dxgiErrorNotFound || int32(hr) < 0 || adapter == nil {
			break
		}
		var desc dxgiAdapterDesc1
		// IDXGIAdapter1::GetDesc1 is vtable slot 10.
		if adapter.vtbl != nil {
			dhr, _, _ := syscall.SyscallN(
				adapter.vtbl[10],
				uintptr(unsafe.Pointer(adapter)),
				uintptr(unsafe.Pointer(&desc)),
			)
			if int32(dhr) >= 0 && desc.Flags&dxgiAdapterFlagSoftware == 0 && desc.VendorID != 0 {
				vendors = append(vendors, desc.VendorID)
			}
		}
		comRelease(adapter)
	}
	return dedupeVendors(vendors)
}

func detectDefaultIntelCopyGPU() bool {
	return shouldDefaultCopyModeForVendors(detectHardwareGPUVendors())
}
