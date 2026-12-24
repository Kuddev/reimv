//go:build windows

package daemon

import (
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	createRestrictedDisableMaxPrivilege = 0x1
	createRestrictedLUAToken            = 0x4
	uoiName                             = 2
	// Standard window station and desktop rights (excluding WRITE_DAC/WRITE_OWNER/DELETE).
	winstaUserAccess  = windows.ACCESS_MASK(0x037f)
	desktopUserAccess = windows.ACCESS_MASK(0x01ff)
)

var (
	procCreateRestrictedToken   = windows.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken")
	user32DLL                   = windows.NewLazySystemDLL("user32.dll")
	procGetProcessWindowStation = user32DLL.NewProc("GetProcessWindowStation")
	procGetThreadDesktop        = user32DLL.NewProc("GetThreadDesktop")
	procGetUserObjectInfoW      = user32DLL.NewProc("GetUserObjectInformationW")
	procOpenWindowStationW      = user32DLL.NewProc("OpenWindowStationW")
	procCloseWindowStation      = user32DLL.NewProc("CloseWindowStation")
	procOpenDesktopW            = user32DLL.NewProc("OpenDesktopW")
	procCloseDesktop            = user32DLL.NewProc("CloseDesktop")

	windowStationGrantOnce sync.Once
)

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
	windowStationGrantOnce.Do(func() {
		ensureWindowStationAccess(restricted)
	})
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Token = syscall.Token(restricted)
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	return func() { restricted.Close() }, nil
}

// ensureWindowStationAccess grants the restricted token's own user SID access
// to the inherited window station and desktop. Service and automation sessions
// (including elevated CI runners) often grant access only via Administrators,
// causing child processes with Administrators marked deny-only to exit with
// STATUS_DLL_INIT_FAILED (0xc0000142) before main().
func ensureWindowStationAccess(token windows.Token) {
	user, err := token.GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return
	}
	sids := []*windows.SID{user.User.Sid}
	if groups, err := token.GetTokenGroups(); err == nil && groups != nil {
		for _, g := range groups.AllGroups() {
			if g.Attributes&windows.SE_GROUP_LOGON_ID == windows.SE_GROUP_LOGON_ID && g.Sid != nil {
				sids = append(sids, g.Sid)
			}
		}
	}
	if hwinsta, _, _ := procGetProcessWindowStation.Call(); hwinsta != 0 {
		grantWindowObjectAccess(windows.Handle(hwinsta), true, winstaUserAccess, sids)
	}
	if hdesk, _, _ := procGetThreadDesktop.Call(uintptr(windows.GetCurrentThreadId())); hdesk != 0 {
		grantWindowObjectAccess(windows.Handle(hdesk), false, desktopUserAccess, sids)
	}
}

func grantWindowObjectAccess(handle windows.Handle, isWinsta bool, mask windows.ACCESS_MASK, sids []*windows.SID) {
	if applyWindowObjectDACL(handle, mask, sids) == nil {
		return
	}
	name := windowObjectName(handle)
	if name == nil {
		return
	}
	const access = windows.READ_CONTROL | windows.WRITE_DAC
	if isWinsta {
		reopened, _, _ := procOpenWindowStationW.Call(uintptr(unsafe.Pointer(name)), 0, access)
		if reopened == 0 {
			return
		}
		defer procCloseWindowStation.Call(reopened)
		_ = applyWindowObjectDACL(windows.Handle(reopened), mask, sids)
		return
	}
	reopened, _, _ := procOpenDesktopW.Call(uintptr(unsafe.Pointer(name)), 0, 0, access)
	if reopened == 0 {
		return
	}
	defer procCloseDesktop.Call(reopened)
	_ = applyWindowObjectDACL(windows.Handle(reopened), mask, sids)
}

func windowObjectName(handle windows.Handle) *uint16 {
	var needed uint32
	procGetUserObjectInfoW.Call(uintptr(handle), uoiName, 0, 0, uintptr(unsafe.Pointer(&needed)))
	if needed == 0 || needed > 4096 {
		return nil
	}
	buf := make([]uint16, (needed+1)/2+1)
	ok, _, _ := procGetUserObjectInfoW.Call(uintptr(handle), uoiName, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&needed)))
	if ok == 0 {
		return nil
	}
	return &buf[0]
}

func applyWindowObjectDACL(handle windows.Handle, mask windows.ACCESS_MASK, sids []*windows.SID) error {
	sd, err := windows.GetSecurityInfo(handle, windows.SE_WINDOW_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	existing, _, err := sd.DACL()
	if err != nil {
		return err
	}
	var pinner runtime.Pinner
	defer pinner.Unpin()
	entries := make([]windows.EXPLICIT_ACCESS, 0, len(sids))
	for _, sid := range sids {
		pinner.Pin(sid)
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: mask,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.NO_INHERITANCE,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_USER,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		})
	}
	updated, err := windows.ACLFromEntries(entries, existing)
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(handle, windows.SE_WINDOW_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, updated, nil)
}
