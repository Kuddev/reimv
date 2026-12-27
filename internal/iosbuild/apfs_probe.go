package iosbuild

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

// Constants matching pinned linux-apfs-rw (e9bd164b346c1cfae8bf4cb199ee41eef3438e30)
// super.c apfs_check_vol_features() and apfs_raw.h.
const (
	apfsNXMagic  = 0x4253584E // "NXSB"
	apfsVolMagic = 0x42535041 // "APSB"

	apfsObjTypeMask       = 0x0000FFFF
	apfsObjTypeNXSB       = 0x0001
	apfsObjTypeBTreeRoot  = 0x0002
	apfsObjTypeBTreeNode  = 0x0003
	apfsObjTypeOMap       = 0x000B
	apfsObjTypeFS         = 0x000D

	apfsIncompatDatalessSnaps = 0x00000002
	apfsIncompatSealedVolume  = 0x00000020

	apfsOMapValDeleted = 0x00000001

	apfsBTreeNodeRoot        = 0x0001
	apfsBTreeNodeLeaf        = 0x0002
	apfsBTreeNodeFixedKVSize = 0x0004
	apfsBTreeInfoSize        = 40
	apfsBTreeHeaderSize      = 56
	apfsNXMaxFileSystems     = 100
	apfsMaxOMapDepth         = 16
	apfsMaxOMapNodeReads     = 64
)

var errOMapSubtreeTooLarge = errors.New("APFS omap subtree keys exceed target")

// APFSVolumeInfo describes on-disk feature flags read directly from an APFS
// volume superblock (APSB) without spawning LKL.
type APFSVolumeInfo struct {
	BlockSize            uint32
	VolumeOID            uint64
	IncompatibleFeatures uint64
	ReadOnlyFeatures     uint64
	Sealed               bool
	DatalessSnapshots    bool
	ReadOnlyReason       string
}

// InspectAPFSVolume reads on-disk APFS volume superblock features for vol from
// a standalone APFS image file.
func InspectAPFSVolume(imagePath string, vol uint32) (APFSVolumeInfo, error) {
	info, err := os.Stat(imagePath)
	if err != nil {
		return APFSVolumeInfo{}, err
	}
	if !info.Mode().IsRegular() || info.Size() < 4096 {
		return APFSVolumeInfo{}, errors.New("image too small to contain an APFS container")
	}
	return InspectAPFSVolumeSlice(imagePath, 0, uint64(info.Size()), vol)
}

// InspectAPFSVolumeSlice reads on-disk APFS volume superblock features for vol
// inside a GPT APFS partition slice [offset, offset+size).
func InspectAPFSVolumeSlice(imagePath string, offset, size uint64, vol uint32) (APFSVolumeInfo, error) {
	if vol >= apfsNXMaxFileSystems {
		return APFSVolumeInfo{}, fmt.Errorf("APFS volume index %d out of range", vol)
	}
	f, err := os.Open(imagePath)
	if err != nil {
		return APFSVolumeInfo{}, err
	}
	defer f.Close()
	return inspectAPFSVolumeAt(f, offset, size, vol)
}

func inspectAPFSVolumeAt(r io.ReaderAt, offset, size uint64, vol uint32) (APFSVolumeInfo, error) {
	if vol >= apfsNXMaxFileSystems {
		return APFSVolumeInfo{}, fmt.Errorf("APFS volume index %d out of range", vol)
	}
	if size < 4096 || offset > math.MaxInt64 || size > math.MaxInt64-offset {
		return APFSVolumeInfo{}, errors.New("invalid APFS slice bounds")
	}
	var head [4096]byte
	if _, err := r.ReadAt(head[:], int64(offset)); err != nil {
		return APFSVolumeInfo{}, err
	}
	if binary.LittleEndian.Uint32(head[32:36]) != apfsNXMagic {
		return APFSVolumeInfo{}, errors.New("missing NXSB container superblock")
	}
	bs := binary.LittleEndian.Uint32(head[36:40])
	if bs < 4096 || bs > 65536 || bs%4096 != 0 || uint64(bs) > size {
		return APFSVolumeInfo{}, fmt.Errorf("unsupported APFS block size %d", bs)
	}
	maxBlocks := size / uint64(bs)
	readBlock := func(paddr uint64) ([]byte, error) {
		if paddr >= maxBlocks {
			return nil, fmt.Errorf("APFS block %d out of slice bounds", paddr)
		}
		buf := make([]byte, bs)
		if _, err := r.ReadAt(buf, int64(offset+paddr*uint64(bs))); err != nil {
			return nil, err
		}
		if binary.LittleEndian.Uint64(buf[0:8]) != apfsBlockChecksum(buf) {
			return nil, fmt.Errorf("APFS checksum mismatch at block %d", paddr)
		}
		return buf, nil
	}

	nxsb, err := readBlock(0)
	if err != nil {
		return APFSVolumeInfo{}, err
	}
	// Scan checkpoint descriptor blocks for the latest valid NXSB (highest nx_xid).
	bestNX := nxsb
	bestXID := binary.LittleEndian.Uint64(nxsb[16:24])
	xpDescBlocks := binary.LittleEndian.Uint32(nxsb[0x68:0x6C])
	xpDescBase := binary.LittleEndian.Uint64(nxsb[0x70:0x78])
	if xpDescBlocks&0x80000000 != 0 || xpDescBlocks > 4096 {
		return APFSVolumeInfo{}, fmt.Errorf("unsupported APFS checkpoint descriptor layout (blocks=0x%x)", xpDescBlocks)
	}
	for i := uint64(0); i < uint64(xpDescBlocks); i++ {
		if xpDescBase > ^uint64(0)-i {
			return APFSVolumeInfo{}, errors.New("APFS checkpoint descriptor address overflow")
		}
		blk, blkErr := readBlock(xpDescBase + i)
		if blkErr != nil {
			continue
		}
		oOID := binary.LittleEndian.Uint64(blk[8:16])
		oType := binary.LittleEndian.Uint32(blk[24:28])
		if oOID != 1 || oType&apfsObjTypeMask != apfsObjTypeNXSB || binary.LittleEndian.Uint32(blk[32:36]) != apfsNXMagic {
			continue
		}
		xid := binary.LittleEndian.Uint64(blk[16:24])
		if xid >= bestXID {
			bestXID = xid
			bestNX = blk
		}
	}

	nxMaxFS := binary.LittleEndian.Uint32(bestNX[0xB4:0xB8])
	if nxMaxFS > 0 && vol >= nxMaxFS {
		return APFSVolumeInfo{}, os.ErrNotExist
	}
	omapOID := binary.LittleEndian.Uint64(bestNX[0xA0:0xA8])
	fsOIDOffset := 0xB8 + int(vol)*8
	if fsOIDOffset+8 > len(bestNX) {
		return APFSVolumeInfo{}, errors.New("APFS NXSB truncated before nx_fs_oid")
	}
	volOID := binary.LittleEndian.Uint64(bestNX[fsOIDOffset : fsOIDOffset+8])
	if volOID == 0 {
		return APFSVolumeInfo{}, os.ErrNotExist
	}

	omapPhys, err := readBlock(omapOID)
	if err != nil {
		return APFSVolumeInfo{}, fmt.Errorf("read APFS container omap: %w", err)
	}
	if binary.LittleEndian.Uint32(omapPhys[24:28])&apfsObjTypeMask != apfsObjTypeOMap {
		return APFSVolumeInfo{}, errors.New("invalid APFS container omap object type")
	}
	treeRoot := binary.LittleEndian.Uint64(omapPhys[0x30:0x38])
	budget := apfsMaxOMapNodeReads
	volPAddr, err := lookupAPFSOMapNode(readBlock, treeRoot, volOID, bestXID, 0, math.MaxUint16, &budget)
	if err != nil {
		if errors.Is(err, errOMapSubtreeTooLarge) {
			return APFSVolumeInfo{}, os.ErrNotExist
		}
		return APFSVolumeInfo{}, err
	}

	apsb, err := readBlock(volPAddr)
	if err != nil {
		return APFSVolumeInfo{}, fmt.Errorf("read APFS volume superblock: %w", err)
	}
	if binary.LittleEndian.Uint32(apsb[24:28])&apfsObjTypeMask != apfsObjTypeFS || binary.LittleEndian.Uint32(apsb[32:36]) != apfsVolMagic {
		return APFSVolumeInfo{}, errors.New("missing APSB volume superblock magic")
	}
	roCompat := binary.LittleEndian.Uint64(apsb[0x30:0x38])
	incompat := binary.LittleEndian.Uint64(apsb[0x38:0x40])

	res := APFSVolumeInfo{
		BlockSize:            bs,
		VolumeOID:            volOID,
		IncompatibleFeatures: incompat,
		ReadOnlyFeatures:     roCompat,
		Sealed:               incompat&apfsIncompatSealedVolume != 0,
		DatalessSnapshots:    incompat&apfsIncompatDatalessSnaps != 0,
	}
	var reasons []string
	if res.Sealed {
		reasons = append(reasons, "APFS Sealed 密封卷")
	}
	if res.DatalessSnapshots {
		reasons = append(reasons, "含 dataless 快照")
	}
	if roCompat != 0 {
		reasons = append(reasons, fmt.Sprintf("只读兼容特性 0x%x", roCompat))
	}
	if len(reasons) > 0 {
		res.ReadOnlyReason = strings.Join(reasons, "、")
	}
	return res, nil
}

// lookupAPFSOMapNode searches an APFS container OMAP B-tree with bounded depth
// and node-read budget. When a child subtree's keys all exceed (targetOID, maxXID)
// due to stale separator keys after deletion, it backtracks to bestIdx-1.
func lookupAPFSOMapNode(
	readBlock func(uint64) ([]byte, error),
	nodePAddr, targetOID, maxXID uint64,
	depth int,
	parentLevel uint16,
	budget *int,
) (uint64, error) {
	if depth >= apfsMaxOMapDepth {
		return 0, errors.New("APFS omap btree exceeded maximum depth")
	}
	if *budget <= 0 {
		return 0, errors.New("APFS omap btree exceeded read budget")
	}
	*budget--

	blk, err := readBlock(nodePAddr)
	if err != nil {
		return 0, err
	}
	oType := binary.LittleEndian.Uint32(blk[24:28]) & apfsObjTypeMask
	oSubtype := binary.LittleEndian.Uint32(blk[28:32]) & apfsObjTypeMask
	flags := binary.LittleEndian.Uint16(blk[0x20:0x22])
	level := binary.LittleEndian.Uint16(blk[0x22:0x24])
	nkeysU32 := binary.LittleEndian.Uint32(blk[0x24:0x28])
	tocOff := int(binary.LittleEndian.Uint16(blk[0x28:0x2A]))
	tocLen := int(binary.LittleEndian.Uint16(blk[0x2A:0x2C]))
	isRoot := flags&apfsBTreeNodeRoot != 0
	isLeaf := flags&apfsBTreeNodeLeaf != 0
	isFixed := flags&apfsBTreeNodeFixedKVSize != 0

	if oSubtype != apfsObjTypeOMap {
		return 0, errors.New("unexpected APFS omap btree subtype")
	}
	if depth == 0 {
		if oType != apfsObjTypeBTreeRoot || !isRoot {
			return 0, errors.New("APFS omap root node missing root type or flag")
		}
	} else {
		if oType != apfsObjTypeBTreeNode || isRoot {
			return 0, errors.New("APFS omap non-root node has invalid type or flag")
		}
		if level >= parentLevel {
			return 0, errors.New("APFS omap btree level did not decrease")
		}
	}
	if isLeaf != (level == 0) {
		return 0, errors.New("APFS omap btree leaf flag disagrees with level")
	}

	keyBase := apfsBTreeHeaderSize + tocOff + tocLen
	valEnd := len(blk)
	if isRoot {
		valEnd -= apfsBTreeInfoSize
	}
	tocStart := apfsBTreeHeaderSize + tocOff
	entrySize := 8
	if isFixed {
		entrySize = 4
	}
	if nkeysU32 == 0 || tocStart < apfsBTreeHeaderSize || keyBase > valEnd || uint64(nkeysU32) > uint64((keyBase-tocStart)/entrySize) {
		return 0, errors.New("malformed APFS omap btree node")
	}
	nkeys := int(nkeysU32)

	readEntry := func(i int) (kPos, vPos, vLen int, err error) {
		e := tocStart + i*entrySize
		kOff := int(binary.LittleEndian.Uint16(blk[e : e+2]))
		var vOff int
		if isFixed {
			vOff = int(binary.LittleEndian.Uint16(blk[e+2 : e+4]))
			if isLeaf {
				vLen = 16
			} else {
				vLen = 8
			}
		} else {
			kLen := int(binary.LittleEndian.Uint16(blk[e+2 : e+4]))
			if kLen != 16 {
				return 0, 0, 0, errors.New("unexpected APFS omap key length")
			}
			vOff = int(binary.LittleEndian.Uint16(blk[e+4 : e+6]))
			vLen = int(binary.LittleEndian.Uint16(blk[e+6 : e+8]))
		}
		kPos = keyBase + kOff
		vPos = valEnd - vOff
		if kPos < keyBase || kPos+16 > valEnd {
			return 0, 0, 0, errors.New("APFS omap key out of bounds")
		}
		minVLen := 8
		if isLeaf {
			minVLen = 16
		}
		if vLen < minVLen || vPos < keyBase || vPos+vLen > valEnd {
			return 0, 0, 0, errors.New("APFS omap value out of bounds")
		}
		return kPos, vPos, vLen, nil
	}

	// Find the greatest key <= (targetOID, maxXID).
	bestIdx := -1
	for i := 0; i < nkeys; i++ {
		kPos, _, _, err := readEntry(i)
		if err != nil {
			return 0, err
		}
		kOID := binary.LittleEndian.Uint64(blk[kPos : kPos+8])
		kXID := binary.LittleEndian.Uint64(blk[kPos+8 : kPos+16])
		if kOID < targetOID || (kOID == targetOID && kXID <= maxXID) {
			bestIdx = i
		} else {
			break
		}
	}
	if bestIdx < 0 {
		return 0, errOMapSubtreeTooLarge
	}

	kPos, vPos, _, err := readEntry(bestIdx)
	if err != nil {
		return 0, err
	}
	if isLeaf {
		kOID := binary.LittleEndian.Uint64(blk[kPos : kPos+8])
		if kOID != targetOID {
			return 0, os.ErrNotExist
		}
		ovFlags := binary.LittleEndian.Uint32(blk[vPos : vPos+4])
		if ovFlags&apfsOMapValDeleted != 0 {
			return 0, os.ErrNotExist
		}
		return binary.LittleEndian.Uint64(blk[vPos+8 : vPos+16]), nil
	}

	childPAddr := binary.LittleEndian.Uint64(blk[vPos : vPos+8])
	paddr, err := lookupAPFSOMapNode(readBlock, childPAddr, targetOID, maxXID, depth+1, level, budget)
	if errors.Is(err, errOMapSubtreeTooLarge) && bestIdx > 0 {
		_, prevVPos, _, prevErr := readEntry(bestIdx - 1)
		if prevErr != nil {
			return 0, prevErr
		}
		prevChild := binary.LittleEndian.Uint64(blk[prevVPos : prevVPos+8])
		return lookupAPFSOMapNode(readBlock, prevChild, targetOID, maxXID, depth+1, level, budget)
	}
	return paddr, err
}

func apfsBlockChecksum(block []byte) uint64 {
	const modulus uint64 = 0xffffffff
	var a, b uint64
	for offset := 8; offset+4 <= len(block); offset += 4 {
		a = (a + uint64(binary.LittleEndian.Uint32(block[offset:]))) % modulus
		b = (b + a) % modulus
	}
	c := modulus - (a+b)%modulus
	d := modulus - (a+c)%modulus
	return c | d<<32
}

// isAPFSEINVAL reports whether an APFS helper stderr indicates kernel -EINVAL (-22),
// which linux-apfs-rw returns when mounting a sealed or snapshot-bearing volume read-write.
func isAPFSEINVAL(stderr string) bool {
	return bytes.Contains([]byte(stderr), []byte("APFS operation failed: -22"))
}
