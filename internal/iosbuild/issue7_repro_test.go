package iosbuild

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/klauspost/compress/zstd"
)

type blockingSource struct {
	ctx   context.Context
	delay time.Duration
}

func (b blockingSource) Read(p []byte) (int, error) {
	timer := time.NewTimer(b.delay)
	defer timer.Stop()
	select {
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	case <-timer.C:
		for i := range p {
			p[i] = 'x'
		}
		return len(p), nil
	}
}

// Reproduces Issue #7 Stage D1: when source blocks after earlier packets,
// writeStream must not hang past the SFTP idle timeout waiting on source.Read.
func TestSFTPWriteStreamAbortsBlockedSourceOnPeerTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		go func() {
			var h [4]byte
			if _, err := io.ReadFull(b, h[:]); err != nil {
				return
			}
			n := binary.BigEndian.Uint32(h[:])
			buf := make([]byte, n)
			if _, err := io.ReadFull(b, buf); err != nil {
				return
			}
			reply := put32(nil, 5)
			reply = append(reply, sftpVersion)
			reply = put32(reply, 3)
			_, _ = b.Write(reply)
			// Stall without sending any write status ACKs.
			_, _ = io.Copy(io.Discard, b)
		}()
		s, err := NewSFTP(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()

		srcCtx, cancelSrc := context.WithCancel(t.Context())
		defer cancelSrc()
		start := time.Now()
		err = s.writeStream(t.Context(), []byte("h"), blockingSource{ctx: srcCtx, delay: 4 * time.Minute}, sftpWriteChunk)
		elapsed := time.Since(start)
		if err == nil {
			t.Fatal("expected blocked source writeStream to fail")
		}
		if elapsed > 90*time.Second {
			t.Fatalf("writeStream stalled for %v waiting on blocked source instead of failing on idle timeout", elapsed)
		}
	})
}

// Reproduces Issue #7 Stage D3: steady slow guest disk flushes (1.5s per 32 KiB
// ACK, 45 chunks = 67.5s > 60s sftpIdleTimeout) must not time out.
func TestSFTPWriteStreamSurvivesSlowHealthyACKs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const chunks = 45
		size := int64(chunks * sftpWriteChunk)
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		go func() {
			var h [4]byte
			if _, err := io.ReadFull(b, h[:]); err != nil {
				return
			}
			n := binary.BigEndian.Uint32(h[:])
			buf := make([]byte, n)
			if _, err := io.ReadFull(b, buf); err != nil {
				return
			}
			reply := put32(nil, 5)
			reply = append(reply, sftpVersion)
			reply = put32(reply, 3)
			if _, err := b.Write(reply); err != nil {
				return
			}
			for range chunks {
				if _, err := io.ReadFull(b, h[:]); err != nil {
					return
				}
				pktLen := binary.BigEndian.Uint32(h[:])
				pkt := make([]byte, pktLen)
				if _, err := io.ReadFull(b, pkt); err != nil {
					return
				}
				id := binary.BigEndian.Uint32(pkt[1:5])
				time.Sleep(1500 * time.Millisecond)
				st := put32(nil, 0)
				st = putString(st, nil)
				st = putString(st, nil)
				out := put32(nil, uint32(5+len(st)))
				out = append(out, sftpStatus)
				out = put32(out, id)
				out = append(out, st...)
				if _, err := b.Write(out); err != nil {
					return
				}
			}
		}()
		s, err := NewSFTP(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err := s.writeStream(t.Context(), []byte("h"), bytes.NewReader(make([]byte, size)), size); err != nil {
			t.Fatalf("slow healthy SFTP stream failed prematurely: %v", err)
		}
	})
}

type zeroWindowUSB struct {
	*simulatedMuxUSB
	zeroSent   atomic.Bool
	probeCount atomic.Int32
}

func (u *zeroWindowUSB) Bulk(ctx context.Context, ep byte, data []byte, maximum int) ([]byte, error) {
	if ep&0x80 == 0 && len(data) >= 36 && binary.BigEndian.Uint32(data) == 6 {
		tcp := data[16:]
		local, remote := binary.BigEndian.Uint16(tcp), binary.BigEndian.Uint16(tcp[2:])
		seq := binary.BigEndian.Uint32(tcp[4:])
		flags := tcp[13]
		payload := tcp[20:]
		if flags == 0x10 && len(payload) > 0 && !u.zeroSent.Swap(true) {
			u.simulatedMuxUSB.mu.Lock()
			u.received[local] = seq + uint32(len(payload))
			ack := u.received[local]
			gseq := u.sequence[local]
			u.simulatedMuxUSB.mu.Unlock()
			// Advertise a legitimate zero window and never send an unsolicited
			// window update until the host sends a zero-window probe ACK.
			pkt := muxTCP(remote, local, gseq, ack, 0x10, nil)
			binary.BigEndian.PutUint16(pkt[16+14:], 0)
			u.input <- pkt
			return nil, nil
		}
		if flags == 0x10 && len(payload) == 0 && u.zeroSent.Load() {
			u.probeCount.Add(1)
			u.simulatedMuxUSB.mu.Lock()
			ack := u.received[local]
			gseq := u.sequence[local]
			u.simulatedMuxUSB.mu.Unlock()
			// Respond to probe with reopened window.
			pkt := muxTCP(remote, local, gseq, ack, 0x10, nil)
			binary.BigEndian.PutUint16(pkt[16+14:], 1024)
			u.input <- pkt
			return nil, nil
		}
	}
	return u.simulatedMuxUSB.Bulk(ctx, ep, data, maximum)
}

// Reproduces Issue #7 Stage D2: a peer that advertises window=0 and drops its
// subsequent window-open notification deadlocks muxConn.Write without probes.
func TestUSBMuxZeroWindowProbeRecoversDroppedWindowUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		usb := &zeroWindowUSB{simulatedMuxUSB: newSimulatedMuxUSB()}
		mux, err := NewUSBMux(t.Context(), usb, 0x81, 2, 512)
		if err != nil {
			t.Fatal(err)
		}
		defer mux.Close()
		conn, err := mux.DialContext(t.Context(), 22)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		payload := bytes.Repeat([]byte("A"), 4096)
		if _, err := conn.Write(payload); err != nil {
			t.Fatalf("first write failed: %v", err)
		}
		// Wait briefly for the zero-window ACK to be received.
		time.Sleep(10 * time.Millisecond)
		if _, err := conn.Write(payload); err != nil {
			t.Fatalf("second write deadlocked on zero window (probes=%d): %v", usb.probeCount.Load(), err)
		}
		if usb.probeCount.Load() == 0 {
			t.Fatal("expected at least one zero-window probe ACK")
		}
	})
}

// Reproduces Issue #7 Stage D4: partial file uploaded up to 92.7% should be
// resumed from offset rather than deleted and re-uploaded from byte 0.
func TestInstallResumesPartialFileFromOffsetAndRecoversCorruptPrefix(t *testing.T) {
	dir := t.TempDir()
	content := bytes.Repeat([]byte("dyld-cache-segment-"), 12000) // ~228 KiB
	prefixLen := len(content) * 92 / 100
	if os.Getenv("REIMV_TEST_ISSUE7_LARGE") == "1" {
		// Exact byte counts from the Windows report, using synthetic data.
		content = bytes.Repeat([]byte("0123456789abcdef"), 113442816/16)
		prefixLen = 105218048
	}
	file := GuestFile{
		Source: "dyld.03",
		Target: "/mnt1/System/dyld.03",
		Bytes:  int64(len(content)),
		SHA256: payloadHash(content),
		Mode:   0644,
	}
	if err := osWriteFile(dir, file.Source, content); err != nil {
		t.Fatal(err)
	}
	temp := file.Target + ".sinapis-" + file.SHA256[:16] + ".partial"
	// Use a real in-memory SFTP server over net.Pipe so WriteFileAt is exercised end-to-end.
	var mu sync.Mutex
	files := map[string][]byte{
		temp: append([]byte(nil), content[:prefixLen]...),
	}
	modes := map[string]uint32{
		"/mnt1":        0040755,
		"/mnt1/System": 0040755,
		temp:           0100644,
	}
	var openFlags []uint32
	var writeBytes int64
	var removedPartial bool

	serve := func(c net.Conn) {
		handles := map[string]string{}
		nextHandle := 0
		for {
			var h [4]byte
			if _, err := io.ReadFull(c, h[:]); err != nil {
				return
			}
			n := binary.BigEndian.Uint32(h[:])
			buf := make([]byte, n)
			if _, err := io.ReadFull(c, buf); err != nil {
				return
			}
			kind, id, body := buf[0], binary.BigEndian.Uint32(buf[1:5]), buf[5:]
			p := packetReader{data: body}
			mu.Lock()
			switch kind {
			case sftpLstat:
				name := p.text()
				mode, ok := modes[name]
				if !ok {
					mu.Unlock()
					sendStatus(t, c, id, 2)
					continue
				}
				sz := uint64(len(files[name]))
				mu.Unlock()
				sendSFTP(t, c, sftpAttrs, id, put32(put64(put32(nil, 1|4), sz), mode))
			case sftpOpen:
				name := p.text()
				flags := p.u32()
				openFlags = append(openFlags, flags)
				if flags&32 != 0 { // O_EXCL
					if _, exists := modes[name]; exists {
						mu.Unlock()
						sendStatus(t, c, id, 4)
						continue
					}
					files[name] = nil
					modes[name] = 0100644
				} else if _, exists := modes[name]; !exists {
					mu.Unlock()
					sendStatus(t, c, id, 2)
					continue
				}
				nextHandle++
				hid := string(rune('a' + nextHandle))
				handles[hid] = name
				mu.Unlock()
				sendSFTP(t, c, sftpHandle, id, putString(nil, []byte(hid)))
			case sftpWrite:
				hid := string(p.bytes())
				off := int(p.u64())
				chunk := p.bytes()
				name := handles[hid]
				cur := files[name]
				if off+len(chunk) > len(cur) {
					cur = append(cur, make([]byte, off+len(chunk)-len(cur))...)
				}
				copy(cur[off:], chunk)
				files[name] = cur
				writeBytes += int64(len(chunk))
				mu.Unlock()
				sendStatus(t, c, id, sftpOK)
			case sftpRead:
				hid := string(p.bytes())
				off := int(p.u64())
				reqLen := int(p.u32())
				data := files[handles[hid]]
				if off >= len(data) {
					mu.Unlock()
					sendStatus(t, c, id, sftpEOF)
					continue
				}
				end := min(off+reqLen, len(data))
				chunk := append([]byte(nil), data[off:end]...)
				mu.Unlock()
				sendSFTP(t, c, sftpData, id, putString(nil, chunk))
			case sftpSetstat:
				name := p.text()
				attrs := p.attrs()
				if attrs.Mode != 0 {
					modes[name] = 0100000 | attrs.Mode
				}
				mu.Unlock()
				sendStatus(t, c, id, sftpOK)
			case sftpRename:
				from, to := p.text(), p.text()
				files[to], modes[to] = files[from], modes[from]
				delete(files, from)
				delete(modes, from)
				mu.Unlock()
				sendStatus(t, c, id, sftpOK)
			case sftpRemove:
				name := p.text()
				if name == temp {
					removedPartial = true
				}
				delete(files, name)
				delete(modes, name)
				mu.Unlock()
				sendStatus(t, c, id, sftpOK)
			case sftpClose:
				delete(handles, string(p.bytes()))
				mu.Unlock()
				sendStatus(t, c, id, sftpOK)
			default:
				mu.Unlock()
				sendStatus(t, c, id, 8)
			}
		}
	}

	s := sftpFixture(t, serve)
	defer s.Close()
	runner := &payloadFS{}
	if err := InstallGuestFiles(t.Context(), dir, []GuestFile{file}, s, runner, nil); err != nil {
		t.Fatalf("resumed install failed: %v", err)
	}
	mu.Lock()
	got := append([]byte(nil), files[file.Target]...)
	wBytes := writeBytes
	removed := removedPartial
	mu.Unlock()
	if !bytes.Equal(got, content) {
		t.Fatal("final installed file differs from source")
	}
	if removed {
		t.Fatal("valid partial staging file was removed instead of resumed")
	}
	wantRemaining := int64(len(content) - prefixLen)
	if wBytes != wantRemaining {
		t.Fatalf("wrote %d bytes; expected resume to write only remaining %d bytes", wBytes, wantRemaining)
	}

	// Now verify a corrupted partial prefix is detected on readback and recovered cleanly.
	corruptPrefix := append([]byte(nil), content[:prefixLen]...)
	corruptPrefix[0] ^= 0xff
	mu.Lock()
	delete(files, file.Target)
	delete(modes, file.Target)
	files[temp] = corruptPrefix
	modes[temp] = 0100644
	writeBytes = 0
	removedPartial = false
	mu.Unlock()
	if err := InstallGuestFiles(t.Context(), dir, []GuestFile{file}, s, runner, nil); err != nil {
		t.Fatalf("corrupt partial recovery failed: %v", err)
	}
	mu.Lock()
	got = append([]byte(nil), files[file.Target]...)
	removed = removedPartial
	mu.Unlock()
	if !removed || !bytes.Equal(got, content) {
		t.Fatalf("corrupt partial was not recovered cleanly: removed=%v matched=%v", removed, bytes.Equal(got, content))
	}

	// Oversized partial staging file must be deleted and re-uploaded cleanly.
	mu.Lock()
	delete(files, file.Target)
	delete(modes, file.Target)
	files[temp] = append(append([]byte(nil), content...), []byte("extra")...)
	modes[temp] = 0100644
	writeBytes = 0
	removedPartial = false
	mu.Unlock()
	if err := InstallGuestFiles(t.Context(), dir, []GuestFile{file}, s, runner, nil); err != nil {
		t.Fatalf("oversized partial recovery failed: %v", err)
	}
	mu.Lock()
	got = append([]byte(nil), files[file.Target]...)
	removed = removedPartial
	mu.Unlock()
	if !removed || !bytes.Equal(got, content) {
		t.Fatalf("oversized partial was not replaced cleanly: removed=%v matched=%v", removed, bytes.Equal(got, content))
	}
}

// Verifies mid-transfer transport drops on both APFS-streamed and zstd sources
// preserve the retryable transport error (never clobbered to context.Canceled)
// and unwind reader goroutines cleanly without data races.
func TestMidTransferDropPreservesRetryableErrorOnAPFSAndZstdSources(t *testing.T) {
	t.Run("apfs-stream", func(t *testing.T) {
		img := openAPFSTest(t, "volume")
		dir := t.TempDir()
		s, err := OpenGuestSources(dir)
		if err != nil {
			t.Fatal(err)
		}
		s.Images["vol.apfs"] = img
		defer s.Close()

		data := bytes.Repeat([]byte("cache"), 120000)
		file := GuestFile{
			Source:   "vol.apfs",
			APFSPath: "/large",
			Target:   "/mnt1/large",
			Bytes:    int64(len(data)),
			SHA256:   payloadHash(data),
			Mode:     0644,
		}
		// SFTP server drops the connection after accepting 2 write chunks.
		sftp := sftpFixture(t, func(c net.Conn) {
			var writes int
			for {
				var h [4]byte
				if _, err := io.ReadFull(c, h[:]); err != nil {
					return
				}
				n := binary.BigEndian.Uint32(h[:])
				buf := make([]byte, n)
				if _, err := io.ReadFull(c, buf); err != nil {
					return
				}
				kind, id, body := buf[0], binary.BigEndian.Uint32(buf[1:5]), buf[5:]
				p := packetReader{data: body}
				switch kind {
				case sftpLstat:
					name := p.text()
					if name == "/mnt1" {
						sendSFTP(t, c, sftpAttrs, id, put32(put64(put32(nil, 1|4), 0), 0040755))
					} else {
						sendStatus(t, c, id, 2)
					}
				case sftpOpen:
					sendSFTP(t, c, sftpHandle, id, putString(nil, []byte("h")))
				case sftpWrite:
					writes++
					if writes == 1 {
						sendStatus(t, c, id, sftpOK)
						continue
					}
					c.Close()
					return
				default:
					sendStatus(t, c, id, sftpOK)
				}
			}
		})
		defer sftp.Close()

		var confirmed int64
		err = s.InstallCheckedWithProgress(t.Context(), []GuestFile{file}, sftp, &payloadFS{}, nil, func(p InstallProgress) {
			if p.ConfirmedBytes > confirmed {
				confirmed = p.ConfirmedBytes
			}
		})
		if err == nil {
			t.Fatal("expected mid-transfer drop to fail")
		}
		if errors.Is(err, context.Canceled) {
			t.Fatalf("APFS mid-transfer error was clobbered into context.Canceled: %v", err)
		}
		if confirmed != sftpWriteChunk {
			t.Fatalf("confirmed=%d want %d from first ACK", confirmed, sftpWriteChunk)
		}
	})

	t.Run("zstd-source", func(t *testing.T) {
		dir := t.TempDir()
		raw := bytes.Repeat([]byte("zstd-cache-"), 40000)
		enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(2<<20))
		if err != nil {
			t.Fatal(err)
		}
		packed := enc.EncodeAll(raw, nil)
		enc.Close()
		if err := os.WriteFile(filepath.Join(dir, "blob.zst"), packed, 0o600); err != nil {
			t.Fatal(err)
		}
		s, err := OpenGuestSources(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		file := GuestFile{
			Source:    "blob.zst",
			Target:    "/mnt1/blob",
			Bytes:     int64(len(raw)),
			ZstdBytes: int64(len(packed)),
			SHA256:    payloadHash(raw),
			Mode:      0644,
		}
		sftp := sftpFixture(t, func(c net.Conn) {
			for {
				var h [4]byte
				if _, err := io.ReadFull(c, h[:]); err != nil {
					return
				}
				n := binary.BigEndian.Uint32(h[:])
				buf := make([]byte, n)
				if _, err := io.ReadFull(c, buf); err != nil {
					return
				}
				kind, id, body := buf[0], binary.BigEndian.Uint32(buf[1:5]), buf[5:]
				p := packetReader{data: body}
				switch kind {
				case sftpLstat:
					if p.text() == "/mnt1" {
						sendSFTP(t, c, sftpAttrs, id, put32(put64(put32(nil, 1|4), 0), 0040755))
					} else {
						sendStatus(t, c, id, 2)
					}
				case sftpOpen:
					sendSFTP(t, c, sftpHandle, id, putString(nil, []byte("h")))
				case sftpWrite:
					c.Close()
					return
				default:
					sendStatus(t, c, id, sftpOK)
				}
			}
		})
		defer sftp.Close()
		err = s.InstallCheckedWithProgress(t.Context(), []GuestFile{file}, sftp, &payloadFS{}, nil, nil)
		if err == nil {
			t.Fatal("expected zstd mid-transfer drop to fail")
		}
		if errors.Is(err, context.Canceled) {
			t.Fatalf("zstd mid-transfer error was clobbered into context.Canceled: %v", err)
		}
	})
}

func osWriteFile(dir, name string, data []byte) error {
	return os.WriteFile(filepath.Join(dir, name), data, 0600)
}
