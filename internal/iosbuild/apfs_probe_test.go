package iosbuild

import (
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildSyntheticAPFSContainer(t *testing.T, incompat, roCompat uint64) []byte {
	t.Helper()
	const bs = 4096
	const totalBlocks = 16
	img := make([]byte, totalBlocks*bs)

	writeObj := func(paddr uint64, oid, xid uint64, objType, subtype uint32, body func(blk []byte)) {
		blk := img[paddr*bs : (paddr+1)*bs]
		binary.LittleEndian.PutUint64(blk[8:16], oid)
		binary.LittleEndian.PutUint64(blk[16:24], xid)
		binary.LittleEndian.PutUint32(blk[24:28], objType)
		binary.LittleEndian.PutUint32(blk[28:32], subtype)
		body(blk)
		binary.LittleEndian.PutUint64(blk[0:8], apfsBlockChecksum(blk))
	}

	const (
		xid       = 42
		omapPAddr = 2
		treePAddr = 3
		volOID    = 1026
		volPAddr  = 4
	)

	// Block 0: NXSB container superblock
	writeObj(0, 1, xid, 0x80000001, 0, func(blk []byte) {
		binary.LittleEndian.PutUint32(blk[32:36], apfsNXMagic)
		binary.LittleEndian.PutUint32(blk[36:40], bs)
		binary.LittleEndian.PutUint64(blk[40:48], totalBlocks)
		binary.LittleEndian.PutUint32(blk[0x68:0x6C], 1) // nx_xp_desc_blocks
		binary.LittleEndian.PutUint64(blk[0x70:0x78], 0) // nx_xp_desc_base
		binary.LittleEndian.PutUint64(blk[0xA0:0xA8], omapPAddr)
		binary.LittleEndian.PutUint32(blk[0xB4:0xB8], apfsNXMaxFileSystems)
		binary.LittleEndian.PutUint64(blk[0xB8:0xC0], volOID) // vol 0
	})

	// Block 2: OMAP physical object
	writeObj(omapPAddr, omapPAddr, xid, 0x4000000B, 0, func(blk []byte) {
		binary.LittleEndian.PutUint64(blk[0x30:0x38], treePAddr)
	})

	// Block 3: OMAP B-tree leaf+root node (fixed KV size)
	writeObj(treePAddr, treePAddr, xid, 0x40000002, apfsObjTypeOMap, func(blk []byte) {
		binary.LittleEndian.PutUint16(blk[0x20:0x22], apfsBTreeNodeRoot|apfsBTreeNodeLeaf|apfsBTreeNodeFixedKVSize)
		binary.LittleEndian.PutUint16(blk[0x22:0x24], 0) // level
		binary.LittleEndian.PutUint32(blk[0x24:0x28], 1) // nkeys
		binary.LittleEndian.PutUint16(blk[0x28:0x2A], 0) // toc off
		binary.LittleEndian.PutUint16(blk[0x2A:0x2C], 4) // toc len (1 fixed kvoff_t)
		binary.LittleEndian.PutUint16(blk[56:58], 0)
		binary.LittleEndian.PutUint16(blk[58:60], 16)
		binary.LittleEndian.PutUint64(blk[60:68], volOID)
		binary.LittleEndian.PutUint64(blk[68:76], xid)
		vPos := bs - apfsBTreeInfoSize - 16
		binary.LittleEndian.PutUint32(blk[vPos:vPos+4], 0)
		binary.LittleEndian.PutUint32(blk[vPos+4:vPos+8], bs)
		binary.LittleEndian.PutUint64(blk[vPos+8:vPos+16], volPAddr)
	})

	// Block 4: APSB volume superblock
	writeObj(volPAddr, volOID, xid, 0x0000000D, 0, func(blk []byte) {
		binary.LittleEndian.PutUint32(blk[32:36], apfsVolMagic)
		binary.LittleEndian.PutUint64(blk[0x30:0x38], roCompat)
		binary.LittleEndian.PutUint64(blk[0x38:0x40], incompat)
	})

	return img
}

func TestInspectAPFSVolumeFeatures(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		name       string
		incompat   uint64
		roCompat   uint64
		wantSealed bool
		wantRO     bool
	}{
		{"writable case-insensitive", 0x01, 0, false, false},
		{"sealed system volume", 0x01 | apfsIncompatSealedVolume, 0, true, true},
		{"dataless snapshots", 0x01 | apfsIncompatDatalessSnaps, 0, false, true},
		{"unknown rocompat", 0x01, 0x04, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(dir, strings.ReplaceAll(tc.name, " ", "_")+".apfs")
			if err := os.WriteFile(p, buildSyntheticAPFSContainer(t, tc.incompat, tc.roCompat), 0o600); err != nil {
				t.Fatal(err)
			}
			info, err := InspectAPFSVolume(p, 0)
			if err != nil {
				t.Fatalf("InspectAPFSVolume failed: %v", err)
			}
			if info.Sealed != tc.wantSealed {
				t.Fatalf("Sealed=%v want %v (info=%+v)", info.Sealed, tc.wantSealed, info)
			}
			if (info.ReadOnlyReason != "") != tc.wantRO {
				t.Fatalf("ReadOnlyReason=%q wantRO=%v", info.ReadOnlyReason, tc.wantRO)
			}
		})
	}
}

func TestInspectAPFSMultiLevelOMapBacktrackAndDeletedAndMalformed(t *testing.T) {
	const bs = 4096
	const totalBlocks = 16
	img := make([]byte, totalBlocks*bs)
	writeObj := func(paddr uint64, oid, xid uint64, objType, subtype uint32, body func(blk []byte)) {
		blk := img[paddr*bs : (paddr+1)*bs]
		clear(blk)
		binary.LittleEndian.PutUint64(blk[8:16], oid)
		binary.LittleEndian.PutUint64(blk[16:24], xid)
		binary.LittleEndian.PutUint32(blk[24:28], objType)
		binary.LittleEndian.PutUint32(blk[28:32], subtype)
		body(blk)
		binary.LittleEndian.PutUint64(blk[0:8], apfsBlockChecksum(blk))
	}

	const (
		xid        = 50
		omapPAddr  = 2
		rootPAddr  = 3
		leftLeaf   = 4
		rightLeaf  = 5
		volOID     = 1026
		volPAddr   = 6
	)
	writeObj(0, 1, xid, 0x80000001, 0, func(blk []byte) {
		binary.LittleEndian.PutUint32(blk[32:36], apfsNXMagic)
		binary.LittleEndian.PutUint32(blk[36:40], bs)
		binary.LittleEndian.PutUint64(blk[40:48], totalBlocks)
		binary.LittleEndian.PutUint32(blk[0x68:0x6C], 1)
		binary.LittleEndian.PutUint64(blk[0x70:0x78], 0)
		binary.LittleEndian.PutUint64(blk[0xA0:0xA8], omapPAddr)
		binary.LittleEndian.PutUint32(blk[0xB4:0xB8], apfsNXMaxFileSystems)
		binary.LittleEndian.PutUint64(blk[0xB8:0xC0], volOID)
	})
	writeObj(omapPAddr, omapPAddr, xid, 0x4000000B, 0, func(blk []byte) {
		binary.LittleEndian.PutUint64(blk[0x30:0x38], rootPAddr)
	})
	// Internal root (level=1, non-fixed kvloc_t) with stale separator key:
	// entry 0 -> (1000, 1) => leftLeaf
	// entry 1 -> (1026, 10) => rightLeaf, whose smallest key is now (1027, 12),
	// forcing lookup of (1026, 50) to backtrack to leftLeaf where (1026, 5) lives.
	writeObj(rootPAddr, rootPAddr, xid, 0x40000002, apfsObjTypeOMap, func(blk []byte) {
		binary.LittleEndian.PutUint16(blk[0x20:0x22], apfsBTreeNodeRoot) // non-leaf, non-fixed
		binary.LittleEndian.PutUint16(blk[0x22:0x24], 1)                 // level 1
		binary.LittleEndian.PutUint32(blk[0x24:0x28], 2)                 // 2 keys
		binary.LittleEndian.PutUint16(blk[0x28:0x2A], 0)
		binary.LittleEndian.PutUint16(blk[0x2A:0x2C], 16) // 2 * 8-byte kvloc_t
		// kvloc_t[0]: k_off=0, k_len=16, v_off=8, v_len=8
		binary.LittleEndian.PutUint16(blk[56:58], 0)
		binary.LittleEndian.PutUint16(blk[58:60], 16)
		binary.LittleEndian.PutUint16(blk[60:62], 8)
		binary.LittleEndian.PutUint16(blk[62:64], 8)
		// kvloc_t[1]: k_off=16, k_len=16, v_off=16, v_len=8
		binary.LittleEndian.PutUint16(blk[64:66], 16)
		binary.LittleEndian.PutUint16(blk[66:68], 16)
		binary.LittleEndian.PutUint16(blk[68:70], 16)
		binary.LittleEndian.PutUint16(blk[70:72], 8)
		keyBase := 56 + 16
		binary.LittleEndian.PutUint64(blk[keyBase:keyBase+8], 1000)
		binary.LittleEndian.PutUint64(blk[keyBase+8:keyBase+16], 1)
		binary.LittleEndian.PutUint64(blk[keyBase+16:keyBase+24], volOID)
		binary.LittleEndian.PutUint64(blk[keyBase+24:keyBase+32], 10)
		valEnd := bs - apfsBTreeInfoSize
		binary.LittleEndian.PutUint64(blk[valEnd-8:valEnd], leftLeaf)
		binary.LittleEndian.PutUint64(blk[valEnd-16:valEnd-8], rightLeaf)
	})
	// Right leaf has only (1027, 12) > (1026, 50).
	writeObj(rightLeaf, rightLeaf, xid, 0x40000003, apfsObjTypeOMap, func(blk []byte) {
		binary.LittleEndian.PutUint16(blk[0x20:0x22], apfsBTreeNodeLeaf|apfsBTreeNodeFixedKVSize)
		binary.LittleEndian.PutUint16(blk[0x22:0x24], 0)
		binary.LittleEndian.PutUint32(blk[0x24:0x28], 1)
		binary.LittleEndian.PutUint16(blk[0x2A:0x2C], 4)
		binary.LittleEndian.PutUint16(blk[56:58], 0)
		binary.LittleEndian.PutUint16(blk[58:60], 16)
		binary.LittleEndian.PutUint64(blk[60:68], 1027)
		binary.LittleEndian.PutUint64(blk[68:76], 12)
		vPos := bs - 16
		binary.LittleEndian.PutUint32(blk[vPos+4:vPos+8], bs)
		binary.LittleEndian.PutUint64(blk[vPos+8:vPos+16], 7)
	})
	// Left leaf has (1026, 5) -> volPAddr.
	writeObj(leftLeaf, leftLeaf, xid, 0x40000003, apfsObjTypeOMap, func(blk []byte) {
		binary.LittleEndian.PutUint16(blk[0x20:0x22], apfsBTreeNodeLeaf|apfsBTreeNodeFixedKVSize)
		binary.LittleEndian.PutUint16(blk[0x22:0x24], 0)
		binary.LittleEndian.PutUint32(blk[0x24:0x28], 1)
		binary.LittleEndian.PutUint16(blk[0x2A:0x2C], 4)
		binary.LittleEndian.PutUint16(blk[56:58], 0)
		binary.LittleEndian.PutUint16(blk[58:60], 16)
		binary.LittleEndian.PutUint64(blk[60:68], volOID)
		binary.LittleEndian.PutUint64(blk[68:76], 5)
		vPos := bs - 16
		binary.LittleEndian.PutUint32(blk[vPos+4:vPos+8], bs)
		binary.LittleEndian.PutUint64(blk[vPos+8:vPos+16], volPAddr)
	})
	writeObj(volPAddr, volOID, xid, 0x0000000D, 0, func(blk []byte) {
		binary.LittleEndian.PutUint32(blk[32:36], apfsVolMagic)
		binary.LittleEndian.PutUint64(blk[0x38:0x40], apfsIncompatSealedVolume)
	})

	p := filepath.Join(t.TempDir(), "multilevel.apfs")
	if err := os.WriteFile(p, img, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := InspectAPFSVolume(p, 0)
	if err != nil || !info.Sealed {
		t.Fatalf("multi-level backtrack failed: info=%+v err=%v", info, err)
	}

	// Mark OMAP leaf value as OMAP_VAL_DELETED and expect os.ErrNotExist.
	writeObj(leftLeaf, leftLeaf, xid, 0x40000003, apfsObjTypeOMap, func(blk []byte) {
		binary.LittleEndian.PutUint16(blk[0x20:0x22], apfsBTreeNodeLeaf|apfsBTreeNodeFixedKVSize)
		binary.LittleEndian.PutUint16(blk[0x22:0x24], 0)
		binary.LittleEndian.PutUint32(blk[0x24:0x28], 1)
		binary.LittleEndian.PutUint16(blk[0x2A:0x2C], 4)
		binary.LittleEndian.PutUint16(blk[56:58], 0)
		binary.LittleEndian.PutUint16(blk[58:60], 16)
		binary.LittleEndian.PutUint64(blk[60:68], volOID)
		binary.LittleEndian.PutUint64(blk[68:76], 5)
		vPos := bs - 16
		binary.LittleEndian.PutUint32(blk[vPos:vPos+4], apfsOMapValDeleted)
		binary.LittleEndian.PutUint32(blk[vPos+4:vPos+8], bs)
		binary.LittleEndian.PutUint64(blk[vPos+8:vPos+16], volPAddr)
	})
	if err := os.WriteFile(p, img, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectAPFSVolume(p, 0); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist for deleted OMAP entry, got %v", err)
	}

	// Malformed bounds and xpDesc overflow must fail cleanly without panic.
	if _, err := inspectAPFSVolumeAt(nil, math.MaxInt64, 8192, 0); err == nil {
		t.Fatal("accepted int64-overflowing slice bounds")
	}
	bad := buildSyntheticAPFSContainer(t, 0, 0)
	binary.LittleEndian.PutUint32(bad[0x68:0x6C], 0x80000001)
	binary.LittleEndian.PutUint64(bad[0:8], apfsBlockChecksum(bad[:bs]))
	bp := filepath.Join(t.TempDir(), "bad_xp.apfs")
	if err := os.WriteFile(bp, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InspectAPFSVolume(bp, 0); err == nil {
		t.Fatal("accepted unsupported B-tree checkpoint descriptor silently")
	}
}

func TestInspectRealMKAPFSImageAndSealedVariant(t *testing.T) {
	fixture := os.Getenv("SINAPIS_TEST_APFS_IMAGE")
	if fixture == "" {
		t.Skip("requires SINAPIS_TEST_APFS_IMAGE")
	}
	info, err := InspectAPFSVolume(fixture, 0)
	if err != nil {
		t.Fatalf("InspectAPFSVolume(empty.apfs) failed: %v", err)
	}
	if info.Sealed || info.ReadOnlyReason != "" {
		t.Fatalf("unexpected read-only flag on empty.apfs: %+v", info)
	}
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	bs := int(info.BlockSize)
	flipped := 0
	for off := 0; off+bs <= len(raw); off += bs {
		blk := raw[off : off+bs]
		if binary.LittleEndian.Uint32(blk[32:36]) == apfsVolMagic && binary.LittleEndian.Uint64(blk[0:8]) == apfsBlockChecksum(blk) {
			cur := binary.LittleEndian.Uint64(blk[0x38:0x40])
			binary.LittleEndian.PutUint64(blk[0x38:0x40], cur|apfsIncompatSealedVolume)
			binary.LittleEndian.PutUint64(blk[0:8], apfsBlockChecksum(blk))
			flipped++
		}
	}
	if flipped == 0 {
		t.Fatal("no valid APSB block found in fixture")
	}
	sealedPath := filepath.Join(t.TempDir(), "sealed.apfs")
	if err := os.WriteFile(sealedPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	sealedInfo, err := InspectAPFSVolume(sealedPath, 0)
	if err != nil {
		t.Fatalf("InspectAPFSVolume(sealed.apfs) failed: %v", err)
	}
	if !sealedInfo.Sealed || sealedInfo.ReadOnlyReason == "" {
		t.Fatalf("failed to detect sealed real APFS volume: %+v", sealedInfo)
	}
}

func TestRestoreAndFirmwareCommandsAdaptNonASCIIPathsOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only ANSI helper path adaptation")
	}
	work := filepath.Join(t.TempDir(), "360安全浏览器下载", "虚拟机", "work")
	restoreDir := filepath.Join(work, "firmware", "iPhone_Restore")
	cacheDir := filepath.Join(work, "ramdisk-cache")
	helper := filepath.Join(t.TempDir(), "helper.exe")
	if err := os.MkdirAll(restoreDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restoreDir, "BuildManifest.plist"), []byte("plist"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helper, []byte("exe"), 0o600); err != nil {
		t.Fatal(err)
	}

	// RestoreCommand must preserve absolute paths for sinapis-restore-core's
	// C absolute_path() check (never rewrite them to relative paths).
	rcmd, err := RestoreCommand(t.Context(), RestoreOptions{
		Helper:     helper,
		RestoreDir: restoreDir,
		CacheDir:   cacheDir,
		Ticket:     filepath.Join(work, "shsh2.plist"),
		ECID:       0x1234,
		VUSB:       "127.0.0.1:10001",
		USBMux:     "127.0.0.1:10002",
	})
	if err != nil {
		t.Fatalf("RestoreCommand failed: %v", err)
	}
	for i := 1; i+1 < len(rcmd.Args); i++ {
		switch rcmd.Args[i] {
		case "--restore-dir", "--cache-dir", "--ticket":
			val := rcmd.Args[i+1]
			if !filepath.IsAbs(val) {
				t.Fatalf("RestoreCommand %s=%q must remain an absolute path for sinapis-restore-core", rcmd.Args[i], val)
			}
		}
	}

	// FirmwareCommand adapts both sibling and child RecordsPath cleanly.
	vmDir := filepath.Join(work, "firmware")
	for _, records := range []string{
		filepath.Join(vmDir, "patch-records.json"),
		filepath.Join(work, "sibling-records.json"),
	} {
		fcmd, err := FirmwareCommand(t.Context(), FirmwareOptions{
			Helper:      helper,
			VMDirectory: vmDir,
			RecordsPath: records,
		})
		if err != nil {
			t.Fatalf("FirmwareCommand(%s) failed: %v", records, err)
		}
		for _, arg := range fcmd.Args[1:] {
			if containsNonASCII(arg) {
				t.Fatalf("FirmwareCommand arg contains non-ASCII: %q", arg)
			}
		}
	}
}
