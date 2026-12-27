package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Kuddev/reimv/internal/vm"
)

func TestNativeCommandUsesRelativeFileArgsForNonASCIIWindowsDir(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only ANSI engine path adaptation")
	}
	base := t.TempDir()
	vmDir := filepath.Join(base, "360安全浏览器下载", "虚拟机", "テスト_🚀")
	runtimeDir := filepath.Join(base, "runtime")
	if err := os.MkdirAll(vmDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		NativeExecutable(runtimeDir),
		filepath.Join(vmDir, "OpenAVB.bin"),
		filepath.Join(vmDir, "OpenSEP.bin"),
		filepath.Join(vmDir, "Disk.img"),
		filepath.Join(vmDir, "nvram.bin"),
		filepath.Join(vmDir, "SEPStorage"),
	} {
		if err := os.WriteFile(p, []byte{0}, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(vmDir, "ecid"), []byte("0x1234"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vmDir, "gfx-res"), []byte("1290x2796"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, "manifest.json"), []byte(`{"schema":1,"capabilities":{"graphics":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	spec := vm.Spec{
		Name:      "iPhone 16",
		Engine:    "sinapis-ios",
		System:    "ios",
		Directory: vmDir,
		Runtime:   runtimeDir,
		CID:       3,
		CPUs:      4,
		MemoryGiB: 4,
		DiskGiB:   32,
	}
	cmd, err := NativeCommand(spec, NativeOptions{Headless: true})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != vmDir {
		t.Fatalf("cmd.Dir=%q want %q", cmd.Dir, vmDir)
	}
	for _, arg := range cmd.Args[1:] {
		if containsNonASCII(arg) {
			t.Fatalf("engine CLI argument still contains non-ASCII path: %q", arg)
		}
	}
	joined := strings.Join(cmd.Args[1:], "\n")
	for _, want := range []string{
		"-bios\nOpenAVB.bin",
		"sep-rom=OpenSEP.bin",
		"file=nvram.bin,if=pflash,format=raw,offset=16384,file.locking=off",
		"file=nvram.bin,if=none,id=aux-pci,format=raw,offset=16384,file.locking=off",
		"file=Disk.img,if=pflash,format=raw,file.locking=off",
		"file=Disk.img,if=none,id=root-pci,format=raw,file.locking=off",
		"file=SEPStorage,if=none,id=sep-storage,format=raw,file.locking=off",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing expected relative engine arg %q in:\n%s", want, joined)
		}
	}

	// Shader cache env vars must also stay ASCII-safe on non-ASCII Windows dirs.
	env := shaderCacheEnv(vmDir, "windows", func(string) string { return "" })
	for _, entry := range env {
		if containsNonASCII(entry) {
			t.Fatalf("shaderCacheEnv contains non-ASCII value on Windows: %q", entry)
		}
	}
}
