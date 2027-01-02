package nativeios

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"github.com/Kuddev/reimv/internal/catalog"
	"github.com/Kuddev/reimv/internal/engine"
	"github.com/Kuddev/reimv/internal/host"
	"github.com/Kuddev/reimv/internal/iosbuild"
	"github.com/Kuddev/reimv/internal/provision"
)

// catalogInputs bridges the public wizard selection to the native task. Only
// the shipped, pinned pairing can supply automatic firmware download addresses.
func (d Driver) catalogInputs(r provision.Record) (Inputs, error) {
	v, err := catalog.ResolveInstall(r.Request.System, runtime.GOOS, runtime.GOARCH, r.Request.Model, r.Request.Version)
	if err != nil {
		return Inputs{}, err
	}
	directory := d.catalogRuntime()
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	scale := r.Request.Resources.DisplayScale
	if minScale := catalog.MinDisplayScale(v.Version); scale < minScale {
		scale = minScale
	}
	return Inputs{Schema: 1, CatalogID: v.ID, Version: v.Version, Model: v.Model, Runtime: directory,
		FirmwareHelper: findFirmwareHelper(d.Root, directory, suffix),
		OpenAVB:        filepath.Join(directory, "OpenAVB.bin"), OpenSEP: filepath.Join(directory, "OpenSEP.bin"),
		IPhone: Image{URL: v.URL}, CloudOS: Image{URL: v.PCC.URL}, Scale: scale, DisplayHz: engine.DefaultDisplayHz}, nil
}

func (d Driver) catalogRuntime() string {
	directory := filepath.Join(d.Root, "engines", "sinapis-ios")
	if _, err := os.Stat(engine.NativeExecutable(directory)); errors.Is(err, os.ErrNotExist) {
		if exe, err := os.Executable(); err == nil {
			beside := filepath.Join(filepath.Dir(exe), "engine")
			if _, err := os.Stat(engine.NativeExecutable(beside)); err == nil {
				return beside
			}
		}
	}
	return directory
}

// A portable FastQVM installation and the Swift firmware helper may come
// from separate packages. Prefer isolated sibling directories so extracting the
// firmware helper never overwrites the engine's manifest.json, and never search PATH.
func findFirmwareHelper(root, engineDir, suffix string) string {
	// On Linux the native firmware package ships both upstream `sinapis-firmware`
	// and the portable component helper `sinapis-firmware-components`. Prefer the
	// component helper so manual extraction matches the managed installation.
	names := []string{"sinapis-firmware" + suffix}
	if suffix == "" {
		names = []string{"sinapis-firmware-components", "sinapis-firmware"}
	}
	preferred := filepath.Join(engineDir, "firmware-tools", names[0])
	var candidates []string
	for _, name := range names {
		candidates = append(candidates, filepath.Join(engineDir, "firmware-tools", name))
		if filepath.IsAbs(root) {
			candidates = append(candidates,
				filepath.Join(root, "engines", "sinapis-firmware", name),
				filepath.Join(root, "engines", "firmware-tools", name),
			)
		}
		candidates = append(candidates, filepath.Join(engineDir, name))
		if filepath.IsAbs(root) {
			candidates = append(candidates, filepath.Join(root, "engines", "sinapis-ios", name))
		}
	}
	for _, p := range candidates {
		info, err := os.Lstat(p)
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return p
		}
		if !errors.Is(err, os.ErrNotExist) {
			return preferred
		}
	}
	return preferred
}

func findLocalRestoreHelper(root, engineDir, suffix string) string {
	name := "sinapis-restore-core" + suffix
	var candidates []string
	if filepath.IsAbs(root) {
		candidates = append(candidates, filepath.Join(root, "engines", "ios-restore", name))
	}
	if filepath.IsAbs(engineDir) {
		candidates = append(candidates, filepath.Join(engineDir, "restore-tools", name))
	}
	for _, p := range candidates {
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		manifest, err := os.Lstat(filepath.Join(filepath.Dir(p), "manifest.json"))
		if err == nil && manifest.Mode().IsRegular() && manifest.Size() > 0 {
			return p
		}
	}
	return ""
}

func matchesSelection(p Inputs, r provision.Record) bool {
	if p.Model != r.Request.Model {
		return false
	}
	if p.Version == r.Request.Version {
		return true
	}
	v, err := catalog.Resolve(r.Request.System, runtime.GOOS, runtime.GOARCH, r.Request.Model, r.Request.Version)
	return err == nil && p.Version == v.Version && (p.CatalogID == "" || p.CatalogID == v.ID)
}

// The 23G90 restore takes 9.53 GiB on disk and its prepared guest payload
// another 5.97 GiB. Reserve 20 GiB for the VM including APFS and first boot.
// Other builds retain the original thresholds until measured.
func restoreSpace(p Inputs) (dataGiB, vmGiB uint64, measured bool, err error) {
	wantBuild, ok := buildForNativeVersion(p.Model, p.Version)
	if !ok {
		return 60, 25, false, nil
	}
	baseData, baseVM := uint64(27), uint64(20)
	if p.Version == ios27Version {
		baseData, baseVM = 31, 22
	}
	if p.PreparedRestore != "" {
		// Adopted by rename. No second tree, archive, or firmware patch stage.
		phone, err := inspectTreeManifest(p.PreparedRestore, "iPhone-BuildManifest.plist", p.Model, "d47ap")
		if err != nil {
			return 0, 0, false, err
		}
		cloud, err := inspectTree(p.PreparedRestore, "iPhone99,11", "vresearch101ap")
		if err != nil {
			return 0, 0, false, err
		}
		if phone.Build != wantBuild || cloud.Build != "23E5207q" {
			return 60, 25, false, nil
		}
		return 4, baseVM, true, nil
	}
	if p.IPhone.URL != "" || p.CloudOS.URL != "" || p.IPhone.Object != nil || p.CloudOS.Object != nil {
		// The Windows and Linux catalogs share this pinned download pair.
		v, err := catalog.Resolve("ios", "linux", "amd64", p.Model, p.Version)
		if err != nil || v.Build != wantBuild || v.PCCBuild != "23E5207q" || p.IPhone.URL != v.URL || p.CloudOS.URL != v.PCC.URL {
			return 60, 25, false, nil
		}
		return baseData, baseVM, true, nil
	}
	var phone, cloud iosbuild.FirmwareInfo
	if p.IPhone.Path != "" {
		phone, err = iosbuild.InspectIPSW(p.IPhone.Path, p.Model, "")
	} else {
		phone, err = inspectTree(p.IPhone.Directory, p.Model, "")
	}
	if err != nil {
		return 0, 0, false, err
	}
	if p.CloudOS.Path != "" {
		cloud, err = iosbuild.InspectCloudOSForMerge(p.CloudOS.Path)
	} else {
		cloud, err = inspectTree(p.CloudOS.Directory, "", "vphone600ap")
	}
	if err != nil {
		return 0, 0, false, err
	}
	if phone.Build != wantBuild || cloud.Build != "23E5207q" {
		return 60, 25, false, nil
	}
	additional := phone.ExpandedBytes
	if p.CloudOS.Path != "" {
		additional += 2 * cloud.ExpandedBytes
	} else {
		// The extracted directory moves in place, only its merge is new.
		additional += 1 << 30
	}
	// Round up once. Keep scratch space for helper, restore cache and logs.
	expandedGiB := (uint64(additional) + (1 << 30) - 1) >> 30
	return 4 + expandedGiB, baseVM, true, nil
}

func (d Driver) checkSpace(r provision.Record, p Inputs) error {
	check := d.CheckSpace
	if check == nil {
		check = host.RequireDiskSpace
	}
	data, device, measured, err := restoreSpace(p)
	if err != nil {
		return err
	}
	if measured {
		same, err := host.SameVolume(d.Root, r.Request.Directory)
		if err != nil {
			return err
		}
		if same {
			data += device
		}
	}
	if err := check(d.Root, data); err != nil {
		return err
	}
	return check(r.Request.Directory, device)
}

func checkEngine(directory string) error {
	if _, err := engine.ReadManifest(directory); err != nil {
		return waiting("原生引擎尚未安装完整：%s；请保留安装包中的 engine 目录（%v）", directory, err)
	}
	info, err := os.Stat(engine.NativeExecutable(directory))
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return waiting("原生引擎程序缺失：%s", engine.NativeExecutable(directory))
	}
	return nil
}

// Firmware uses the same proxy as runtime downloads, with a stricter Apple
// origin policy on every redirect. Credentials and arbitrary mirror URLs stay out.
func appleRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("Apple 固件下载重定向过多")
	}
	return catalog.ValidateImageURL(req.URL.String())
}
