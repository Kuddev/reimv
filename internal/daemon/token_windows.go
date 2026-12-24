//go:build windows

package daemon

import (
	"os/exec"
	"runtime"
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
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_ASSIGN_PRIMARY|windows.TOKEN_QUERY|windows.TOKEN_ADJUST_DEFAULT, &original); err != nil {
		return nil, err
	}
	defer original.Close()
	administrators, err := windows.StringToSid("S-1-5-32-544")
	if err != nil {
		return nil, err
	}
	deny := windows.SIDAndAttributes{Sid: administrators}
	var restricted windows.Token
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
	if err := ensureRestrictedTokenDefaults(restricted); err != nil {
		restricted.Close()
		return nil, err
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Token = syscall.Token(restricted)
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	return func() { restricted.Close() }, nil
}

// ensureRestrictedTokenDefaults updates TokenOwner and TokenDefaultDacl on the
// restricted token so the user's own SID has full access to objects created by
// the child (including condrv/conhost under CREATE_NO_WINDOW). On elevated hosts
// where Admin Approval Mode is disabled (such as built-in Administrator), the
// inherited DefaultDacl grants GENERIC_ALL only to BUILTIN\Administrators and
// SYSTEM, causing DLL initialization to fail with 0xc0000142 once Administrators
// is marked deny-only.
func ensureRestrictedTokenDefaults(token windows.Token) error {
	user, err := token.GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return err
	}
	var owner struct {
		Owner *windows.SID
	}
	owner.Owner = user.User.Sid
	_ = windows.SetTokenInformation(token, windows.TokenOwner, (*byte)(unsafe.Pointer(&owner)), uint32(unsafe.Sizeof(owner)))

	var size uint32
	_ = windows.GetTokenInformation(token, windows.TokenDefaultDacl, nil, 0, &size)
	var existing *windows.ACL
	var buf []byte
	if size > 0 {
		buf = make([]byte, size)
		if err := windows.GetTokenInformation(token, windows.TokenDefaultDacl, &buf[0], size, &size); err == nil {
			td := (*struct{ DefaultDacl *windows.ACL })(unsafe.Pointer(&buf[0]))
			existing = td.DefaultDacl
		}
	}
	var pinner runtime.Pinner
	pinner.Pin(user.User.Sid)
	defer pinner.Unpin()
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.GENERIC_ALL,
		AccessMode:        windows.GRANT_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(user.User.Sid),
		},
	}}, existing)
	if err != nil {
		return err
	}
	var dacl struct {
		DefaultDacl *windows.ACL
	}
	dacl.DefaultDacl = acl
	err = windows.SetTokenInformation(token, windows.TokenDefaultDacl, (*byte)(unsafe.Pointer(&dacl)), uint32(unsafe.Sizeof(dacl)))
	runtime.KeepAlive(acl)
	runtime.KeepAlive(buf)
	return err
}
