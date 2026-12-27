//go:build windows

package iosbuild

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32DLL             = windows.NewLazySystemDLL("kernel32.dll")
	procGetACP              = kernel32DLL.NewProc("GetACP")
	procWideCharToMultiByte = kernel32DLL.NewProc("WideCharToMultiByte")
)

const (
	winCPACP            = 0
	winCPGB18030        = 54936
	winCPUTF8           = 65001
	winWCNoBestFitChars = 0x00000400
)

func containsNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

func windowsShortPath(path string) (string, bool) {
	u16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", false
	}
	n, err := windows.GetShortPathName(u16, nil, 0)
	if err != nil || n == 0 {
		return "", false
	}
	buf := make([]uint16, n)
	n2, err := windows.GetShortPathName(u16, &buf[0], n)
	if err != nil || n2 == 0 || n2 >= n {
		return "", false
	}
	short := windows.UTF16ToString(buf[:n2])
	if short == "" || containsNonASCII(short) {
		return "", false
	}
	return short, true
}

// windowsShortPathOrAncestor resolves an ASCII 8.3 short path for path. When
// path does not exist yet (e.g. --records-out or --ticket), it walks up to the
// nearest existing ancestor directory and rejoins the ASCII relative suffix.
func windowsShortPathOrAncestor(path string) (string, bool) {
	if short, ok := windowsShortPath(path); ok {
		return short, true
	}
	cur := filepath.Clean(path)
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		base := filepath.Base(cur)
		if containsNonASCII(base) {
			return "", false
		}
		tail = append([]string{base}, tail...)
		cur = parent
		if short, ok := windowsShortPath(cur); ok {
			parts := append([]string{short}, tail...)
			return filepath.Join(parts...), true
		}
	}
}

func canEncodeACP(s string) bool {
	if !containsNonASCII(s) {
		return true
	}
	acp, _, _ := procGetACP.Call()
	// Windows forbids WC_NO_BEST_FIT_CHARS and non-null lpUsedDefaultChar for
	// UTF-8 (65001) and GB18030 (54936), both of which encode full Unicode.
	if acp == winCPUTF8 || acp == winCPGB18030 {
		return true
	}
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return false
	}
	if len(u16) <= 1 {
		return true
	}
	var usedDefault int32
	n, _, _ := procWideCharToMultiByte.Call(
		uintptr(winCPACP),
		uintptr(winWCNoBestFitChars),
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)-1),
		0,
		0,
		0,
		uintptr(unsafe.Pointer(&usedDefault)),
	)
	return n != 0 && usedDefault == 0
}

func commonPathAncestor(dirs []string) string {
	if len(dirs) == 0 {
		return ""
	}
	cur := filepath.Clean(dirs[0])
	vol := filepath.VolumeName(cur)
	for _, d := range dirs[1:] {
		d = filepath.Clean(d)
		if !strings.EqualFold(filepath.VolumeName(d), vol) {
			return ""
		}
		for {
			rel, err := filepath.Rel(cur, d)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				break
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				return ""
			}
			cur = parent
		}
	}
	return cur
}

// prepareANSIHelperAbsolutePaths keeps every path absolute (required by helpers
// like sinapis-restore-core whose C CLI enforces absolute_path()), using 8.3
// short paths when available and validating lossless CP_ACP encoding otherwise.
func prepareANSIHelperAbsolutePaths(paths ...string) ([]string, error) {
	out := append([]string(nil), paths...)
	for i, p := range out {
		if p == "" || !containsNonASCII(p) {
			continue
		}
		if short, ok := windowsShortPathOrAncestor(p); ok {
			out[i] = short
			continue
		}
		if !canEncodeACP(p) {
			return nil, fmt.Errorf("路径包含当前 Windows 代码页无法传递的非 ASCII 字符且未启用 8.3 短路径：%s（请改用纯 ASCII 数据目录）", p)
		}
	}
	return out, nil
}

// prepareANSIHelperPaths adapts Windows command-line file arguments for helpers
// that accept relative paths (cmd.Dir is set to the common ancestor via UTF-16
// CreateProcessW). Falls back to 8.3 short paths and lossless CP_ACP checks.
func prepareANSIHelperPaths(paths ...string) (string, []string, error) {
	needAdapt := false
	for _, p := range paths {
		if p != "" && containsNonASCII(p) {
			needAdapt = true
			break
		}
	}
	out := append([]string(nil), paths...)
	if !needAdapt {
		return "", out, nil
	}

	var dirs []string
	for _, p := range paths {
		if p == "" {
			continue
		}
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			dirs = append(dirs, p)
		} else {
			dirs = append(dirs, filepath.Dir(p))
		}
	}
	if base := commonPathAncestor(dirs); base != "" {
		rels := make([]string, len(paths))
		allASCII := true
		for i, p := range paths {
			if p == "" {
				continue
			}
			rel, err := filepath.Rel(base, p)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || containsNonASCII(rel) {
				allASCII = false
				break
			}
			rels[i] = rel
		}
		if allASCII {
			return base, rels, nil
		}
	}

	adapted, err := prepareANSIHelperAbsolutePaths(out...)
	if err != nil {
		return "", nil, err
	}
	return "", adapted, nil
}
