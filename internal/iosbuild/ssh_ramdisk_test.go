package iosbuild

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestParseDropbearECDSAPublicKey(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	wire := pub.Marshal()
	// Append synthetic Dropbear private scalar field (mpint).
	dropbear := append([]byte(nil), wire...)
	dropbear = binary.BigEndian.AppendUint32(dropbear, 66)
	dropbear = append(dropbear, make([]byte, 66)...)

	got, err := parseDropbearECDSAPublicKey(dropbear)
	if err != nil {
		t.Fatalf("parseDropbearECDSAPublicKey: %v", err)
	}
	if !bytes.Equal(got.Marshal(), wire) {
		t.Fatalf("public key mismatch: got %s want %s", ssh.FingerprintSHA256(got), ssh.FingerprintSHA256(pub))
	}
	if got.Type() != "ecdsa-sha2-nistp521" {
		t.Fatalf("unexpected key type %q", got.Type())
	}
}

func TestRebuildTrustCacheAndLocateIM4P(t *testing.T) {
	var stockHash [20]byte
	stockHash[0] = 0xAA
	uuid := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}

	stockPayload := make([]byte, 24+22)
	binary.LittleEndian.PutUint32(stockPayload[0:4], 1)
	copy(stockPayload[4:20], uuid[:])
	binary.LittleEndian.PutUint32(stockPayload[20:24], 1)
	copy(stockPayload[24:44], stockHash[:])
	stockPayload[44], stockPayload[45] = 0x01, 0x00

	var inner bytes.Buffer
	inner.Write(encodeDER(0x16, []byte("IM4P")))
	inner.Write(encodeDER(0x16, []byte("rtsc")))
	inner.Write(encodeDER(0x16, []byte("0")))
	inner.Write(encodeDER(0x04, stockPayload))
	stockIM4P := encodeDER(0x30, inner.Bytes())

	start, length, err := locateIM4PPayload(stockIM4P, "rtsc")
	if err != nil {
		t.Fatalf("locateIM4PPayload: %v", err)
	}
	if !bytes.Equal(stockIM4P[start:start+length], stockPayload) {
		t.Fatal("located IM4P payload does not match stock payload")
	}

	var addedHash [20]byte
	addedHash[0] = 0x11
	rebuilt, added, total, err := rebuildTrustCache(stockIM4P, [][20]byte{addedHash, stockHash, addedHash})
	if err != nil {
		t.Fatalf("rebuildTrustCache: %v", err)
	}
	if added != 1 || total != 2 {
		t.Fatalf("got added=%d total=%d, want 1/2", added, total)
	}
	pStart, pLen, err := locateIM4PPayload(rebuilt, "rtsc")
	if err != nil {
		t.Fatalf("locate rebuilt rtsc: %v", err)
	}
	p := rebuilt[pStart : pStart+pLen]
	if binary.LittleEndian.Uint32(p[20:24]) != 2 {
		t.Fatalf("unexpected entry count %d", binary.LittleEndian.Uint32(p[20:24]))
	}
	// Entries must be sorted ascending by cdhash: 0x11... before 0xAA...
	if !bytes.Equal(p[24:44], addedHash[:]) || p[44] != 0x02 || p[45] != 0x00 {
		t.Fatalf("first trust cache entry unexpected: %x", p[24:46])
	}
	if !bytes.Equal(p[46:66], stockHash[:]) || p[66] != 0x01 || p[67] != 0x00 {
		t.Fatalf("second trust cache entry unexpected: %x", p[46:68])
	}
}

func TestExtractMachOCDHashes(t *testing.T) {
	// Build a minimal 64-bit Mach-O with LC_CODE_SIGNATURE -> SuperBlob -> CodeDirectory (SHA-256 and SHA-1).
	for _, tc := range []struct {
		name     string
		hashType byte
	}{
		{"sha1", 1},
		{"sha256", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cd := make([]byte, 48)
			binary.BigEndian.PutUint32(cd[0:4], 0xFADE0C02)
			binary.BigEndian.PutUint32(cd[4:8], uint32(len(cd)))
			cd[37] = tc.hashType

			sb := make([]byte, 12+8+len(cd))
			binary.BigEndian.PutUint32(sb[0:4], 0xFADE0CC0)
			binary.BigEndian.PutUint32(sb[4:8], uint32(len(sb)))
			binary.BigEndian.PutUint32(sb[8:12], 1)
			binary.BigEndian.PutUint32(sb[12:16], 0)
			binary.BigEndian.PutUint32(sb[16:20], 20)
			copy(sb[20:], cd)

			// 32B mach_header_64 + 16B LC_CODE_SIGNATURE + SuperBlob
			macho := make([]byte, 32+16+len(sb))
			binary.LittleEndian.PutUint32(macho[0:4], 0xFEEDFACF)
			binary.LittleEndian.PutUint32(macho[16:20], 1)
			binary.LittleEndian.PutUint32(macho[32:36], 0x1D)
			binary.LittleEndian.PutUint32(macho[36:40], 16)
			binary.LittleEndian.PutUint32(macho[40:44], 48)
			binary.LittleEndian.PutUint32(macho[44:48], uint32(len(sb)))
			copy(macho[48:], sb)

			got := extractMachOCDHashes(macho)
			if len(got) != 1 {
				t.Fatalf("got %d hashes, want 1", len(got))
			}
			var want [20]byte
			if tc.hashType == 1 {
				want = sha1.Sum(cd)
			} else {
				s := sha256.Sum256(cd)
				copy(want[:], s[:20])
			}
			if got[0] != want {
				t.Fatalf("cdhash mismatch: got %x want %x", got[0], want)
			}
		})
	}
}

func TestUpdateSSHManifestRetypesIM4PDigests(t *testing.T) {
	dir := t.TempDir()
	makeIM4P := func(name, tag, payload string) []byte {
		var inner bytes.Buffer
		inner.Write(encodeDER(0x16, []byte("IM4P")))
		inner.Write(encodeDER(0x16, []byte(tag)))
		inner.Write(encodeDER(0x16, []byte("0")))
		inner.Write(encodeDER(0x04, []byte(payload)))
		data := encodeDER(0x30, inner.Bytes())
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0644); err != nil {
			t.Fatal(err)
		}
		return data
	}

	kern := makeIM4P("kernelcache.research.vphone600", "krnl", "kernel-bytes")
	rd := makeIM4P("094-39914-031.dmg", "rdsk", "ramdisk-bytes")
	tc := makeIM4P("Firmware/094-39914-031.dmg.trustcache", "rtsc", "tc-bytes")
	txm := makeIM4P("Firmware/txm.iphoneos.release.im4p", "trxm", "txm-bytes")

	manifest := map[string]any{
		"BuildIdentities": []any{
			map[string]any{
				"Manifest": map[string]any{
					"KernelCache": map[string]any{
						"Info": map[string]any{"Path": "kernelcache.research.vphone600"},
					},
					"RestoreKernelCache": map[string]any{
						"Info":   map[string]any{"Path": "kernelcache.release.vphone600"},
						"Digest": []byte{0},
					},
					"RestoreRamDisk": map[string]any{
						"Info":   map[string]any{"Path": "094-39914-031.dmg"},
						"Digest": []byte{0},
					},
					"RestoreTrustCache": map[string]any{
						"Info":   map[string]any{"Path": "Firmware/094-39914-031.dmg.trustcache"},
						"Digest": []byte{0},
					},
					"Ap,RestoreTrustedExecutionMonitor": map[string]any{
						"Info":   map[string]any{"Path": "Firmware/txm.iphoneos.release.im4p"},
						"Digest": []byte{0},
					},
				},
			},
		},
	}

	if err := updateSSHManifest(manifest, dir, "kernelcache.research.vphone600"); err != nil {
		t.Fatalf("updateSSHManifest: %v", err)
	}
	man := manifest["BuildIdentities"].([]any)[0].(map[string]any)["Manifest"].(map[string]any)
	if got := man["RestoreKernelCache"].(map[string]any)["Info"].(map[string]any)["Path"]; got != "kernelcache.research.vphone600" {
		t.Fatalf("RestoreKernelCache path not updated: %v", got)
	}

	retyped := func(src []byte, oldTag, newTag string) []byte {
		b := bytes.Replace(src, []byte(oldTag), []byte(newTag), 1)
		s := sha512.Sum384(b)
		return s[:]
	}
	checks := map[string][]byte{
		"RestoreKernelCache":                retyped(kern, "krnl", "rkrn"),
		"RestoreRamDisk":                    retyped(rd, "rdsk", "rdsk"),
		"RestoreTrustCache":                 retyped(tc, "rtsc", "rtsc"),
		"Ap,RestoreTrustedExecutionMonitor": retyped(txm, "trxm", "rtrx"),
	}
	for k, want := range checks {
		got := man[k].(map[string]any)["Digest"].([]byte)
		if !bytes.Equal(got, want) {
			t.Fatalf("%s digest mismatch: got %x want %x", k, got, want)
		}
	}
}
