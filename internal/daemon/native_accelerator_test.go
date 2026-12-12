package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kuddev/sinapis/internal/engine"
	"github.com/Kuddev/sinapis/internal/vm"
)

func TestPrepareNativeAccelerator(t *testing.T) {
	root := t.TempDir()
	for name, value := range map[string]string{
		filepath.Base(engine.NativeExecutable(root)): "placeholder",
		"OpenAVB.bin": "", "OpenSEP.bin": "", "Disk.img": "", "nvram.bin": "",
		"ecid": "0x42", "gfx-res": "390x844",
		"manifest.json": `{"schema":1,"platform":"windows-amd64","capabilities":{"board":"vresearch101","cpu":"apple-gxf","accelerator":"tcg","graphics":true}}`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, accelerator := range []string{"whpx", "whpx,foo=1", "", "tcg"} {
		t.Run("request="+accelerator, func(t *testing.T) {
			t.Setenv("SINAPIS_ACCELERATOR", accelerator)
			spec := vm.Spec{Name: "device", Engine: "sinapis-ios", Directory: root, Runtime: root, CID: 3, MemoryGiB: 1}
			cmd, channels, err := prepareNative(&spec, "", 1)
			defer channels.Close()
			if accelerator == "" || accelerator == "tcg" {
				if err != nil || !strings.HasPrefix(cmd.Args[2], "tcg,") || channels == nil || spec.Endpoint == "" {
					t.Fatalf("default translation unavailable: %v %v", cmd, err)
				}
				return
			}
			if err == nil || cmd != nil || channels != nil || spec.Endpoint != "" {
				t.Fatalf("unsupported accelerator prepared a guest channel: %v %v", cmd, err)
			}
		})
	}
}
