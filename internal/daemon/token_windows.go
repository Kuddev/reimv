//go:build windows

package daemon

import (
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	createRestrictedDisableMaxPrivilege = 0x1
	createRestrictedLUAToken            = 0x4
)

var procCreateRestrictedToken = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")

func restrictEngine(cmd *exec.Cmd) (func(), error) {
	var original windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_QUERY, &original); err != nil {
		return nil, err
	}
	defer original.Close()
	administrators, err := windows.StringToSid("S-1-5-32-544")
	if err != nil {
		return nil, err
	}
	deny := windows.SIDAndAttributes{Sid: administrators}
	var restricted windows.Token
	// LUA_TOKEN rewrites TokenOwner and TokenDefaultDacl from Administrators to
	// the user SID and lowers integrity to Medium so elevated hosts do not fail
	// child DLL initialization with STATUS_DLL_INIT_FAILED (0xc0000142) once
	// Administrators is marked deny-only.
	result, _, callErr := procCreateRestrictedToken.Call(
		uintptr(original),
		createRestrictedDisableMaxPrivilege|createRestrictedLUAToken,
		1,
		uintptr(unsafe.Pointer(&deny)),
		0, 0, 0, 0,
		uintptr(unsafe.Pointer(&restricted)),
	)
	if result == 0 {
		return nil, callErr
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Token = syscall.Token(restricted)
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	return func() { restricted.Close() }, nil
}
