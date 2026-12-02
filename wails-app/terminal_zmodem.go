package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	zpad   = 0x2a // '*'
	zdle   = 0x18 // CAN
	zbin   = 0x41 // 'A' 16-bit CRC binary header
	zhex   = 0x42 // 'B' 16-bit CRC hex header
	zbin32 = 0x43 // 'C' 32-bit CRC binary header

	zrqinit = 0  // Request receive init (sz -> local)
	zrinit  = 1  // Receive init (rz -> local or local -> sz)
	zsinit  = 2  // Send init sequence
	zack    = 3  // ACK
	zfile   = 4  // File name from sender
	zskip   = 5  // Skip this file
	znak    = 6  // Last packet was garbled
	zabort  = 7  // Abort batch transfers
	zfin    = 8  // Finish session
	zrpos   = 9  // Resume data trans at this position
	zdata   = 10 // Data packet(s) follow
	zeof    = 11 // End of file
	zferr   = 12 // Fatal Read or Write error
	zcan    = 16 // Other end canned session with CAN*5

	zcrce = 0x68 // 'h' CRC next, frame ends, header packet follows
	zcrcg = 0x69 // 'i' CRC next, frame continues nonstop
	zcrcq = 0x6a // 'j' CRC next, frame continues, ZACK expected
	zcrcw = 0x6b // 'k' CRC next, ZACK expected, end of frame
	zrub0 = 0x6c // 'l' Translate to rubout 0x7f
	zrub1 = 0x6d // 'm' Translate to rubout 0xff

	// ZRINIT 能力位（大端 flags[0]..flags[3]，其中 flags[3] 为 ZF0）
	zf0CanFDX  = 0x01 // Full duplex
	zf0CanOVIO = 0x02 // Overlap I/O
	zf0CanFC32 = 0x20 // Can use 32-bit Frame Check

	maxZmodemFileBytes = 4 << 30 // 单文件最大 4 GiB
	zmodemSubpacketLen = 4096    // 上传单子包大小 4 KiB
)

var (
	zmodemSzPrefix   = []byte{zpad, zpad, zdle, zhex, '0', '0'} // **\x18B00 (ZRQINIT -> 远端 sz 下载)
	zmodemRzPrefix   = []byte{zpad, zpad, zdle, zhex, '0', '1'} // **\x18B01 (ZRINIT  -> 远端 rz 上传)
	zmodemCancelSeq  = []byte{zdle, zdle, zdle, zdle, zdle, zdle, zdle, zdle, 0x08, 0x08, 0x08, 0x08, 0x08, 0x08, 0x08, 0x08, 0x08, 0x08}
	errZmodemAborted = errors.New("ZMODEM transfer cancelled")
	errZmodemCRC     = errors.New("ZMODEM CRC mismatch")
)

type zmodemCallbacks struct {
	pickDownloadDir func() (string, error)
	pickUploadFiles func() ([]string, error)
	transfers       *terminalTransferManager
}

type zmodemStatusEvent struct {
	State string `json:"state"` // "starting" | "downloading" | "uploading" | "completed" | "cancelled" | "error"
	Name  string `json:"name,omitempty"`
	Error string `json:"error,omitempty"`
}

func marshalZmodemEvent(ev zmodemStatusEvent) string {
	data, _ := json.Marshal(ev)
	return string(data)
}

// zmodemCRC16 计算 ZMODEM 标准 CRC-16/XMODEM（多项式 0x1021，初值 0x0000）。
func zmodemCRC16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// zmodemCRC32 计算 ZMODEM 标准 CRC-32（与 lrzsz updc32 逐字节一致，返回小端 4 字节值）。
func zmodemCRC32(data []byte) uint32 {
	return crc32.ChecksumIEEE(data)
}

// zmodemZdleEncode 按 ZMODEM 规范对控制字符与敏感序列执行 ZDLE 转义。
func zmodemZdleEncode(data []byte) []byte {
	out := make([]byte, 0, len(data)+len(data)/16+8)
	var last byte
	for _, b := range data {
		needEscape := false
		switch b {
		case zdle, 0x10, 0x11, 0x13, 0x90, 0x91, 0x93:
			needEscape = true
		case 0x40, 0xc0:
			// 避免 "\r@" 触发某些调制解调器/串口转义
			if last == 0x0d || last == 0x8d {
				needEscape = true
			}
		}
		if needEscape {
			out = append(out, zdle, b^0x40)
		} else {
			out = append(out, b)
		}
		last = b
	}
	return out
}

type zmodemHeader struct {
	frameType byte
	flags     [4]byte
	useCRC32  bool
}

func (h zmodemHeader) position() int64 {
	return int64(binary.LittleEndian.Uint32(h.flags[:]))
}

func zmodemPositionFlags(pos int64) [4]byte {
	var f [4]byte
	binary.LittleEndian.PutUint32(f[:], uint32(pos))
	return f
}

func buildHexHeader(frameType byte, flags [4]byte) []byte {
	raw := [5]byte{frameType, flags[0], flags[1], flags[2], flags[3]}
	crc := zmodemCRC16(raw[:])
	var crcBytes [2]byte
	binary.BigEndian.PutUint16(crcBytes[:], crc)
	var buf bytes.Buffer
	buf.Write([]byte{zpad, zpad, zdle, zhex})
	var hexBuf [14]byte
	hex.Encode(hexBuf[:10], raw[:])
	hex.Encode(hexBuf[10:], crcBytes[:])
	buf.Write(hexBuf[:])
	buf.Write([]byte{'\r', '\n'})
	if frameType != zfin && frameType != zack {
		buf.WriteByte(0x11) // XON
	}
	return buf.Bytes()
}

func buildBinHeader(frameType byte, flags [4]byte, useCRC32 bool) []byte {
	raw := [5]byte{frameType, flags[0], flags[1], flags[2], flags[3]}
	var buf bytes.Buffer
	if useCRC32 {
		buf.Write([]byte{zpad, zdle, zbin32})
		crc := zmodemCRC32(raw[:])
		var payload [9]byte
		copy(payload[:5], raw[:])
		binary.LittleEndian.PutUint32(payload[5:], crc)
		buf.Write(zmodemZdleEncode(payload[:]))
	} else {
		buf.Write([]byte{zpad, zdle, zbin})
		crc := zmodemCRC16(raw[:])
		var payload [7]byte
		copy(payload[:5], raw[:])
		binary.BigEndian.PutUint16(payload[5:], crc)
		buf.Write(zmodemZdleEncode(payload[:]))
	}
	return buf.Bytes()
}

func buildDataSubpacket(data []byte, frameEnd byte, useCRC32 bool) []byte {
	var buf bytes.Buffer
	buf.Write(zmodemZdleEncode(data))
	buf.Write([]byte{zdle, frameEnd})
	if useCRC32 {
		h := crc32.NewIEEE()
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{frameEnd})
		var crcBytes [4]byte
		binary.LittleEndian.PutUint32(crcBytes[:], h.Sum32())
		buf.Write(zmodemZdleEncode(crcBytes[:]))
	} else {
		crcBuf := make([]byte, len(data)+1)
		copy(crcBuf, data)
		crcBuf[len(data)] = frameEnd
		crc := zmodemCRC16(crcBuf)
		var crcBytes [2]byte
		binary.BigEndian.PutUint16(crcBytes[:], crc)
		buf.Write(zmodemZdleEncode(crcBytes[:]))
	}
	return buf.Bytes()
}

type zmodemProto struct {
	r *bufio.Reader
	w io.Writer
}

func newZmodemProto(r io.Reader, w io.Writer) *zmodemProto {
	return &zmodemProto{r: bufio.NewReaderSize(r, 32*1024), w: w}
}

func (p *zmodemProto) readNonXonByte() (byte, error) {
	for {
		b, err := p.r.ReadByte()
		if err != nil {
			return 0, err
		}
		if b == 0x11 || b == 0x13 || b == 0x91 || b == 0x93 {
			continue
		}
		return b, nil
	}
}

// readZdleByte 读取单个 ZDLE 编码字节；若遇到子包结束符返回 isEnd=true。
func (p *zmodemProto) readZdleByte() (val byte, isEnd bool, err error) {
	b, err := p.readNonXonByte()
	if err != nil {
		return 0, false, err
	}
	if b != zdle {
		return b, false, nil
	}
	canCount := 1
	for {
		b, err = p.readNonXonByte()
		if err != nil {
			return 0, false, err
		}
		if b == zdle {
			canCount++
			if canCount >= 5 {
				return 0, false, errZmodemAborted
			}
			continue
		}
		switch b {
		case zcrce, zcrcg, zcrcq, zcrcw:
			return b, true, nil
		case zrub0:
			return 0x7f, false, nil
		case zrub1:
			return 0xff, false, nil
		default:
			return b ^ 0x40, false, nil
		}
	}
}

func (p *zmodemProto) readHexByte() (byte, error) {
	hi, err := p.readNonXonByte()
	if err != nil {
		return 0, err
	}
	lo, err := p.readNonXonByte()
	if err != nil {
		return 0, err
	}
	var out [1]byte
	if _, err := hex.Decode(out[:], []byte{hi, lo}); err != nil {
		return 0, fmt.Errorf("invalid ZMODEM hex byte: %w", err)
	}
	return out[0], nil
}

func (p *zmodemProto) readHeader() (zmodemHeader, error) {
	canCount := 0
	for {
		b, err := p.r.ReadByte()
		if err != nil {
			return zmodemHeader{}, err
		}
		if b == zdle {
			canCount++
			if canCount >= 5 {
				return zmodemHeader{}, errZmodemAborted
			}
			// 检查是否紧跟 ZBIN / ZHEX / ZBIN32
			next, err := p.r.Peek(1)
			if err != nil {
				return zmodemHeader{}, err
			}
			if next[0] == zhex || next[0] == zbin || next[0] == zbin32 {
				format, _ := p.r.ReadByte()
				return p.parseHeaderBody(format)
			}
			continue
		}
		canCount = 0
	}
}

func (p *zmodemProto) parseHeaderBody(format byte) (zmodemHeader, error) {
	switch format {
	case zhex:
		var raw [5]byte
		for i := range raw {
			b, err := p.readHexByte()
			if err != nil {
				return zmodemHeader{}, err
			}
			raw[i] = b
		}
		c0, err := p.readHexByte()
		if err != nil {
			return zmodemHeader{}, err
		}
		c1, err := p.readHexByte()
		if err != nil {
			return zmodemHeader{}, err
		}
		got := binary.BigEndian.Uint16([]byte{c0, c1})
		if got != zmodemCRC16(raw[:]) {
			return zmodemHeader{}, errZmodemCRC
		}
		// 仅消费已缓冲的尾随 CR/LF/XON，避免在 ZFIN/ZACK 末尾无后续字节时阻塞等待。
		for i := 0; i < 3 && p.r.Buffered() > 0; i++ {
			peek, err := p.r.Peek(1)
			if err != nil || (peek[0] != '\r' && peek[0] != '\n' && peek[0] != 0x11) {
				break
			}
			_, _ = p.r.ReadByte()
		}
		return zmodemHeader{frameType: raw[0], flags: [4]byte{raw[1], raw[2], raw[3], raw[4]}, useCRC32: false}, nil

	case zbin:
		var raw [7]byte
		for i := range raw {
			b, isEnd, err := p.readZdleByte()
			if err != nil {
				return zmodemHeader{}, err
			}
			if isEnd {
				return zmodemHeader{}, errors.New("unexpected frame end in ZBIN header")
			}
			raw[i] = b
		}
		got := binary.BigEndian.Uint16(raw[5:7])
		if got != zmodemCRC16(raw[:5]) {
			return zmodemHeader{}, errZmodemCRC
		}
		return zmodemHeader{frameType: raw[0], flags: [4]byte{raw[1], raw[2], raw[3], raw[4]}, useCRC32: false}, nil

	case zbin32:
		var raw [9]byte
		for i := range raw {
			b, isEnd, err := p.readZdleByte()
			if err != nil {
				return zmodemHeader{}, err
			}
			if isEnd {
				return zmodemHeader{}, errors.New("unexpected frame end in ZBIN32 header")
			}
			raw[i] = b
		}
		got := binary.LittleEndian.Uint32(raw[5:9])
		if got != zmodemCRC32(raw[:5]) {
			return zmodemHeader{}, errZmodemCRC
		}
		return zmodemHeader{frameType: raw[0], flags: [4]byte{raw[1], raw[2], raw[3], raw[4]}, useCRC32: true}, nil

	default:
		return zmodemHeader{}, fmt.Errorf("unsupported ZMODEM header format: 0x%02x", format)
	}
}

func (p *zmodemProto) readDataSubpacket(useCRC32 bool) ([]byte, byte, error) {
	data := make([]byte, 0, zmodemSubpacketLen)
	const maxSubpacket = 64 * 1024
	for {
		b, isEnd, err := p.readZdleByte()
		if err != nil {
			return nil, 0, err
		}
		if isEnd {
			frameEnd := b
			if useCRC32 {
				var crcBytes [4]byte
				for i := range crcBytes {
					cb, ce, cerr := p.readZdleByte()
					if cerr != nil {
						return nil, 0, cerr
					}
					if ce {
						return nil, 0, errors.New("unexpected frame end in CRC32")
					}
					crcBytes[i] = cb
				}
				h := crc32.NewIEEE()
				_, _ = h.Write(data)
				_, _ = h.Write([]byte{frameEnd})
				if binary.LittleEndian.Uint32(crcBytes[:]) != h.Sum32() {
					return nil, 0, errZmodemCRC
				}
			} else {
				var crcBytes [2]byte
				for i := range crcBytes {
					cb, ce, cerr := p.readZdleByte()
					if cerr != nil {
						return nil, 0, cerr
					}
					if ce {
						return nil, 0, errors.New("unexpected frame end in CRC16")
					}
					crcBytes[i] = cb
				}
				check := make([]byte, len(data)+1)
				copy(check, data)
				check[len(data)] = frameEnd
				if binary.BigEndian.Uint16(crcBytes[:]) != zmodemCRC16(check) {
					return nil, 0, errZmodemCRC
				}
			}
			return data, frameEnd, nil
		}
		if len(data) >= maxSubpacket {
			return nil, 0, errors.New("ZMODEM subpacket exceeds limit")
		}
		data = append(data, b)
	}
}

// sanitizeZmodemFilename 严格净化远端传来的文件名，防止目录穿越或控制字符写入。
func sanitizeZmodemFilename(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("empty ZMODEM filename")
	}
	normalized := strings.ReplaceAll(trimmed, "\\", "/")
	base := filepath.Base(normalized)
	if !validRemoteName(base) || !filepath.IsLocal(base) || filepath.Base(base) != base {
		return "", fmt.Errorf("unsafe ZMODEM filename %q", raw)
	}
	for _, r := range base {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("invalid control character in ZMODEM filename %q", raw)
		}
	}
	return base, nil
}

// parseZfilePayload 解析 ZFILE 子包（"filename\x00size mtime mode ..."）。
func parseZfilePayload(payload []byte) (name string, size int64, err error) {
	zero := bytes.IndexByte(payload, 0)
	var rawName string
	var rest string
	if zero >= 0 {
		rawName = string(payload[:zero])
		rest = string(payload[zero+1:])
	} else {
		rawName = string(payload)
	}
	name, err = sanitizeZmodemFilename(rawName)
	if err != nil {
		return "", 0, err
	}
	fields := strings.Fields(strings.TrimRight(rest, "\x00"))
	if len(fields) > 0 {
		if parsed, perr := strconv.ParseInt(fields[0], 10, 64); perr == nil && parsed >= 0 {
			size = parsed
		}
	}
	if size > maxZmodemFileBytes {
		return "", 0, fmt.Errorf("ZMODEM file %q exceeds 4 GiB limit", name)
	}
	return name, size, nil
}

// runZmodemReceive 执行远端 `sz` -> 本地下载协议。
func runZmodemReceive(
	ctx context.Context,
	r io.Reader,
	w io.Writer,
	destDir string,
	onProgress func(name string, doneBytes, totalBytes int64, filesDone int),
) ([]string, error) {
	return runZmodemReceiveMode(ctx, r, w, destDir, true, onProgress)
}

func runZmodemReceiveMode(
	ctx context.Context,
	r io.Reader,
	w io.Writer,
	destDir string,
	sendInitialZRINIT bool,
	onProgress func(name string, doneBytes, totalBytes int64, filesDone int),
) ([]string, error) {
	proto := newZmodemProto(r, w)
	zrinitFlags := [4]byte{0, 0, 0, zf0CanFDX | zf0CanOVIO | zf0CanFC32}
	sendZRINIT := func() error {
		_, err := w.Write(buildHexHeader(zrinit, zrinitFlags))
		return err
	}

	if sendInitialZRINIT {
		if err := sendZRINIT(); err != nil {
			return nil, err
		}
	}

	var savedPaths []string
	filesDone := 0

	for {
		if err := ctx.Err(); err != nil {
			_, _ = w.Write(zmodemCancelSeq)
			return savedPaths, errZmodemAborted
		}
		hdr, err := proto.readHeader()
		if err != nil {
			if errors.Is(err, errZmodemCRC) {
				_, _ = w.Write(buildHexHeader(znak, [4]byte{}))
				continue
			}
			return savedPaths, err
		}

		switch hdr.frameType {
		case zrqinit:
			if err := sendZRINIT(); err != nil {
				return savedPaths, err
			}
		case zsinit:
			_, _, err := proto.readDataSubpacket(hdr.useCRC32)
			if err != nil {
				_, _ = w.Write(buildHexHeader(znak, [4]byte{}))
				continue
			}
			if _, err := w.Write(buildHexHeader(zack, [4]byte{})); err != nil {
				return savedPaths, err
			}
		case zfile:
			payload, _, err := proto.readDataSubpacket(hdr.useCRC32)
			if err != nil {
				_, _ = w.Write(buildHexHeader(znak, [4]byte{}))
				continue
			}
			name, expectedSize, err := parseZfilePayload(payload)
			if err != nil {
				_, _ = w.Write(buildHexHeader(zskip, [4]byte{}))
				return savedPaths, err
			}
			savedPath, err := receiveSingleZmodemFile(ctx, proto, w, destDir, name, expectedSize, filesDone, onProgress)
			if err != nil {
				return savedPaths, err
			}
			savedPaths = append(savedPaths, savedPath)
			filesDone++
			if err := sendZRINIT(); err != nil {
				return savedPaths, err
			}
		case zfin:
			_, _ = w.Write(buildHexHeader(zfin, [4]byte{}))
			// 消费远端发送端（sz）在收到 ZFIN 后回送的 "OO" 结束标记，避免透传污染终端屏幕。
			consumeOverAndOut(proto.r)
			return savedPaths, nil
		case zabort, zcan:
			return savedPaths, errZmodemAborted
		default:
			if err := sendZRINIT(); err != nil {
				return savedPaths, err
			}
		}
	}
}

func consumeOverAndOut(r *bufio.Reader) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 2; i++ {
			b, err := r.ReadByte()
			if err != nil || b != 'O' {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(150 * time.Millisecond):
	}
}

func receiveSingleZmodemFile(
	ctx context.Context,
	proto *zmodemProto,
	w io.Writer,
	destDir, name string,
	expectedSize int64,
	filesDone int,
	onProgress func(name string, doneBytes, totalBytes int64, filesDone int),
) (string, error) {
	finalPath := filepath.Join(destDir, name)
	tmpPath := filepath.Join(destDir, ".fleetkite-zm-"+rand.Text())
	file, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	cleanupTmp := true
	defer func() {
		_ = file.Close()
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	var offset int64
	if _, err := w.Write(buildHexHeader(zrpos, zmodemPositionFlags(0))); err != nil {
		return "", err
	}
	if onProgress != nil {
		onProgress(name, 0, expectedSize, filesDone)
	}

	for {
		if err := ctx.Err(); err != nil {
			_, _ = w.Write(zmodemCancelSeq)
			return "", errZmodemAborted
		}
		hdr, err := proto.readHeader()
		if err != nil {
			if errors.Is(err, errZmodemCRC) {
				_, _ = w.Write(buildHexHeader(zrpos, zmodemPositionFlags(offset)))
				continue
			}
			return "", err
		}

		switch hdr.frameType {
		case zdata:
			if hdr.position() != offset {
				_, _ = w.Write(buildHexHeader(zrpos, zmodemPositionFlags(offset)))
				continue
			}
		dataLoop:
			for {
				if err := ctx.Err(); err != nil {
					_, _ = w.Write(zmodemCancelSeq)
					return "", errZmodemAborted
				}
				chunk, frameEnd, err := proto.readDataSubpacket(hdr.useCRC32)
				if err != nil {
					if errors.Is(err, errZmodemCRC) {
						_, _ = w.Write(buildHexHeader(zrpos, zmodemPositionFlags(offset)))
						break dataLoop
					}
					return "", err
				}
				if offset+int64(len(chunk)) > maxZmodemFileBytes {
					_, _ = w.Write(zmodemCancelSeq)
					return "", errors.New("ZMODEM download exceeded 4 GiB limit")
				}
				if len(chunk) > 0 {
					if _, werr := file.Write(chunk); werr != nil {
						_, _ = w.Write(zmodemCancelSeq)
						return "", werr
					}
					offset += int64(len(chunk))
					if onProgress != nil {
						onProgress(name, offset, expectedSize, filesDone)
					}
				}
				switch frameEnd {
				case zcrcg:
					continue
				case zcrcq:
					if _, werr := w.Write(buildHexHeader(zack, zmodemPositionFlags(offset))); werr != nil {
						return "", werr
					}
					continue
				case zcrcw:
					if _, werr := w.Write(buildHexHeader(zack, zmodemPositionFlags(offset))); werr != nil {
						return "", werr
					}
					break dataLoop
				case zcrce:
					break dataLoop
				}
			}
		case zeof:
			if hdr.position() != offset {
				_, _ = w.Write(buildHexHeader(zrpos, zmodemPositionFlags(offset)))
				continue
			}
			if err := file.Close(); err != nil {
				return "", err
			}
			if err := os.Rename(tmpPath, finalPath); err != nil {
				return "", err
			}
			cleanupTmp = false
			if onProgress != nil {
				onProgress(name, offset, expectedSize, filesDone+1)
			}
			return finalPath, nil
		case zabort, zcan:
			return "", errZmodemAborted
		case zrqinit:
			// 远端重试，继续请求当前偏移
			_, _ = w.Write(buildHexHeader(zrpos, zmodemPositionFlags(offset)))
		}
	}
}

// runZmodemSend 执行本地 -> 远端 `rz` 上传协议。
func runZmodemSend(
	ctx context.Context,
	r io.Reader,
	w io.Writer,
	localPaths []string,
	onProgress func(name string, doneBytes, totalBytes int64, filesDone, filesTotal int),
) error {
	proto := newZmodemProto(r, w)
	var totalBytes int64
	type uploadEntry struct {
		path string
		name string
		size int64
		mod  time.Time
	}
	entries := make([]uploadEntry, 0, len(localPaths))
	for _, p := range localPaths {
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("ZMODEM upload only supports regular files: %q", filepath.Base(p))
		}
		if info.Size() > maxZmodemFileBytes {
			return fmt.Errorf("file %q exceeds 4 GiB limit", filepath.Base(p))
		}
		entries = append(entries, uploadEntry{
			path: p,
			name: filepath.Base(p),
			size: info.Size(),
			mod:  info.ModTime(),
		})
		totalBytes += info.Size()
	}

	// 发送 ZRQINIT 并等待远端 ZRINIT，读取其能力位（是否支持 CRC-32）。
	if _, err := w.Write(buildHexHeader(zrqinit, [4]byte{})); err != nil {
		return err
	}
	useCRC32 := true
	for {
		if err := ctx.Err(); err != nil {
			_, _ = w.Write(zmodemCancelSeq)
			return errZmodemAborted
		}
		hdr, err := proto.readHeader()
		if err != nil {
			return err
		}
		if hdr.frameType == zrinit {
			useCRC32 = (hdr.flags[3] & zf0CanFC32) != 0
			break
		}
		if hdr.frameType == zabort || hdr.frameType == zcan {
			return errZmodemAborted
		}
	}

	var uploadedTotal int64
	for idx, entry := range entries {
		if err := ctx.Err(); err != nil {
			_, _ = w.Write(zmodemCancelSeq)
			return errZmodemAborted
		}
		file, err := os.Open(entry.path)
		if err != nil {
			return err
		}
		fileErr := func() error {
			defer file.Close()
			meta := fmt.Sprintf("%s\x00%d %o 100644 0 %d %d\x00",
				entry.name, entry.size, entry.mod.Unix(), len(entries)-idx, totalBytes-uploadedTotal)
			if _, err := w.Write(buildBinHeader(zfile, [4]byte{}, useCRC32)); err != nil {
				return err
			}
			if _, err := w.Write(buildDataSubpacket([]byte(meta), zcrcw, useCRC32)); err != nil {
				return err
			}

			var startOffset int64
			for {
				hdr, err := proto.readHeader()
				if err != nil {
					return err
				}
				switch hdr.frameType {
				case zrpos:
					startOffset = hdr.position()
					goto sendFileData
				case zskip:
					uploadedTotal += entry.size
					return nil
				case zrinit:
					continue
				case zabort, zcan:
					return errZmodemAborted
				}
			}

		sendFileData:
			if _, err := file.Seek(startOffset, io.SeekStart); err != nil {
				return err
			}
			offset := startOffset
			if _, err := w.Write(buildBinHeader(zdata, zmodemPositionFlags(offset), useCRC32)); err != nil {
				return err
			}
			buf := make([]byte, zmodemSubpacketLen)
			for {
				if err := ctx.Err(); err != nil {
					_, _ = w.Write(zmodemCancelSeq)
					return errZmodemAborted
				}
				n, rerr := file.Read(buf)
				if n > 0 {
					isLast := rerr == io.EOF || offset+int64(n) >= entry.size
					frameEnd := byte(zcrcg)
					if isLast {
						frameEnd = zcrce
					}
					if _, werr := w.Write(buildDataSubpacket(buf[:n], frameEnd, useCRC32)); werr != nil {
						return werr
					}
					offset += int64(n)
					if onProgress != nil {
						onProgress(entry.name, uploadedTotal+offset, totalBytes, idx, len(entries))
					}
				}
				if rerr == io.EOF {
					if offset == startOffset {
						// 空文件也需要发一个空 ZCRCE 子包关闭 ZDATA 帧
						if _, werr := w.Write(buildDataSubpacket(nil, zcrce, useCRC32)); werr != nil {
							return werr
						}
					}
					break
				}
				if rerr != nil {
					return rerr
				}
			}

			if _, err := w.Write(buildHexHeader(zeof, zmodemPositionFlags(offset))); err != nil {
				return err
			}
			for {
				hdr, err := proto.readHeader()
				if err != nil {
					return err
				}
				if hdr.frameType == zrinit {
					break
				}
				if hdr.frameType == zrpos {
					startOffset = hdr.position()
					goto sendFileData
				}
				if hdr.frameType == zabort || hdr.frameType == zcan {
					return errZmodemAborted
				}
			}
			uploadedTotal += entry.size
			if onProgress != nil {
				onProgress(entry.name, uploadedTotal, totalBytes, idx+1, len(entries))
			}
			return nil
		}()
		if fileErr != nil {
			return fileErr
		}
	}

	if _, err := w.Write(buildHexHeader(zfin, [4]byte{})); err != nil {
		return err
	}
	// 读取远端 ZFIN 确认（若通道关闭则忽略）
	if hdr, err := proto.readHeader(); err == nil && hdr.frameType == zfin {
		_, _ = w.Write([]byte("OO"))
	}
	return nil
}

// terminalZmodemInterceptor 拦截 SSH 输出流中的 ZMODEM 握手帧，在传输期间屏蔽乱码并驱动原生收发。
type terminalZmodemInterceptor struct {
	ctx       context.Context
	token     string
	stdin     io.Writer
	out       io.Writer
	notify    func(zmodemStatusEvent)
	callbacks zmodemCallbacks

	mu       sync.Mutex
	active   bool
	pipeW    *io.PipeWriter
	cancelTx context.CancelFunc
	tail     []byte
}

func newTerminalZmodemInterceptor(
	ctx context.Context,
	token string,
	stdin io.Writer,
	out io.Writer,
	notify func(zmodemStatusEvent),
	callbacks zmodemCallbacks,
) *terminalZmodemInterceptor {
	return &terminalZmodemInterceptor{
		ctx:       ctx,
		token:     token,
		stdin:     stdin,
		out:       out,
		notify:    notify,
		callbacks: callbacks,
	}
}

func (z *terminalZmodemInterceptor) isActive() bool {
	z.mu.Lock()
	defer z.mu.Unlock()
	return z.active
}

func (z *terminalZmodemInterceptor) cancelIfActive() bool {
	z.mu.Lock()
	active := z.active
	cancel := z.cancelTx
	z.mu.Unlock()
	if active && cancel != nil {
		cancel()
		return true
	}
	return false
}

func (z *terminalZmodemInterceptor) Write(data []byte) (int, error) {
	z.mu.Lock()
	if z.active {
		pw := z.pipeW
		z.mu.Unlock()
		if pw != nil {
			_, _ = pw.Write(data)
		}
		return len(data), nil
	}

	// 拼接跨包尾部窗口检测 **\x18B00 (sz) 或 **\x18B01 (rz)
	tailLen := len(z.tail)
	combined := data
	if tailLen > 0 {
		combined = make([]byte, tailLen+len(data))
		copy(combined, z.tail)
		copy(combined[tailLen:], data)
	}

	szIdx := bytes.Index(combined, zmodemSzPrefix)
	rzIdx := bytes.Index(combined, zmodemRzPrefix)
	mode := ""
	matchIdx := -1
	if szIdx >= 0 && (rzIdx < 0 || szIdx < rzIdx) {
		mode = "download"
		matchIdx = szIdx
	} else if rzIdx >= 0 {
		mode = "upload"
		matchIdx = rzIdx
	}

	if matchIdx < 0 {
		keep := 6
		if len(combined) < keep {
			keep = len(combined)
		}
		z.tail = append(z.tail[:0], combined[len(combined)-keep:]...)
		z.mu.Unlock()
		return z.out.Write(data)
	}

	// 将握手帧前的普通输出先送往终端，握手帧及后续字节转入 ZMODEM 管道
	var before []byte
	if matchIdx > tailLen {
		before = data[:matchIdx-tailLen]
	}
	initialFrame := append([]byte(nil), combined[matchIdx:]...)
	z.tail = z.tail[:0]
	pr, pw := io.Pipe()
	txCtx, cancelTx := context.WithCancel(z.ctx)
	z.active = true
	z.pipeW = pw
	z.cancelTx = cancelTx
	z.mu.Unlock()

	if len(before) > 0 {
		_, _ = z.out.Write(before)
	}
	go z.runTransfer(txCtx, cancelTx, mode, pr, pw, initialFrame)
	return len(data), nil
}

func (z *terminalZmodemInterceptor) finish() {
	z.mu.Lock()
	pw := z.pipeW
	z.active = false
	z.pipeW = nil
	z.cancelTx = nil
	z.tail = z.tail[:0]
	z.mu.Unlock()
	if pw != nil {
		_ = pw.Close()
	}
}

func (z *terminalZmodemInterceptor) emitStatus(ev zmodemStatusEvent) {
	if z.notify != nil {
		z.notify(ev)
	}
}

func (z *terminalZmodemInterceptor) runTransfer(
	txCtx context.Context,
	cancelTx context.CancelFunc,
	mode string,
	pr *io.PipeReader,
	pw *io.PipeWriter,
	initialFrame []byte,
) {
	defer cancelTx()
	defer z.finish()
	defer pr.Close()

	stopPipe := context.AfterFunc(txCtx, func() {
		_ = pr.CloseWithError(errZmodemAborted)
	})
	defer stopPipe()

	reader := io.MultiReader(bytes.NewReader(initialFrame), pr)
	z.emitStatus(zmodemStatusEvent{State: "starting"})

	if mode == "download" {
		if z.callbacks.pickDownloadDir == nil {
			_, _ = z.stdin.Write(zmodemCancelSeq)
			z.emitStatus(zmodemStatusEvent{State: "error", Error: "download folder picker unavailable"})
			return
		}
		destDir, err := z.callbacks.pickDownloadDir()
		if err != nil || destDir == "" {
			_, _ = z.stdin.Write(zmodemCancelSeq)
			z.emitStatus(zmodemStatusEvent{State: "cancelled"})
			return
		}
		var transferID string
		if z.callbacks.transfers != nil {
			snap := z.callbacks.transfers.create(z.token, "download", "ZMODEM (sz)", "ZMODEM", destDir, 0, cancelTx)
			transferID = snap.ID
		}
		z.emitStatus(zmodemStatusEvent{State: "downloading"})
		// initialFrame 中已包含触发本次下载的 ZRQINIT，交由状态机读取该帧后自动回复 ZRINIT，避免重复发送。
		saved, err := runZmodemReceiveMode(txCtx, reader, z.stdin, destDir, false, func(name string, doneBytes, totalBytes int64, filesDone int) {
			if transferID != "" && z.callbacks.transfers != nil {
				z.callbacks.transfers.updateProgress(transferID, terminalTransferProgress{
					Phase:            "transferring",
					TransferredBytes: doneBytes,
					TotalBytes:       totalBytes,
					FilesDone:        filesDone,
					FilesTotal:       max(1, filesDone),
				})
			}
		})
		switch {
		case err == nil:
			if transferID != "" && z.callbacks.transfers != nil {
				z.callbacks.transfers.finish(transferID, "completed", nil)
			}
			label := destDir
			if len(saved) == 1 {
				label = filepath.Base(saved[0])
			} else if len(saved) > 1 {
				label = fmt.Sprintf("%d files", len(saved))
			}
			z.emitStatus(zmodemStatusEvent{State: "completed", Name: label})
		case errors.Is(err, errZmodemAborted) || errors.Is(err, context.Canceled) || txCtx.Err() != nil:
			_, _ = z.stdin.Write(zmodemCancelSeq)
			if transferID != "" && z.callbacks.transfers != nil {
				z.callbacks.transfers.finish(transferID, "cancelled", nil)
			}
			z.emitStatus(zmodemStatusEvent{State: "cancelled"})
		default:
			_, _ = z.stdin.Write(zmodemCancelSeq)
			if transferID != "" && z.callbacks.transfers != nil {
				z.callbacks.transfers.finish(transferID, "failed", err)
			}
			z.emitStatus(zmodemStatusEvent{State: "error", Error: err.Error()})
		}
		return
	}

	// upload (rz)
	if z.callbacks.pickUploadFiles == nil {
		_, _ = z.stdin.Write(zmodemCancelSeq)
		z.emitStatus(zmodemStatusEvent{State: "error", Error: "upload file picker unavailable"})
		return
	}
	files, err := z.callbacks.pickUploadFiles()
	if err != nil || len(files) == 0 {
		_, _ = z.stdin.Write(zmodemCancelSeq)
		z.emitStatus(zmodemStatusEvent{State: "cancelled"})
		return
	}
	var transferID string
	if z.callbacks.transfers != nil {
		name := filepath.Base(files[0])
		if len(files) > 1 {
			name = fmt.Sprintf("%s (+%d)", name, len(files)-1)
		}
		snap := z.callbacks.transfers.create(z.token, "upload", name, "ZMODEM (rz)", files[0], 0, cancelTx)
		transferID = snap.ID
	}
	z.emitStatus(zmodemStatusEvent{State: "uploading", Name: filepath.Base(files[0])})
	err = runZmodemSend(txCtx, reader, z.stdin, files, func(name string, doneBytes, totalBytes int64, filesDone, filesTotal int) {
		if transferID != "" && z.callbacks.transfers != nil {
			z.callbacks.transfers.updateProgress(transferID, terminalTransferProgress{
				Phase:            "transferring",
				TransferredBytes: doneBytes,
				TotalBytes:       totalBytes,
				FilesDone:        filesDone,
				FilesTotal:       filesTotal,
			})
		}
	})
	switch {
	case err == nil:
		if transferID != "" && z.callbacks.transfers != nil {
			z.callbacks.transfers.finish(transferID, "completed", nil)
		}
		label := filepath.Base(files[0])
		if len(files) > 1 {
			label = fmt.Sprintf("%d files", len(files))
		}
		z.emitStatus(zmodemStatusEvent{State: "completed", Name: label})
	case errors.Is(err, errZmodemAborted) || errors.Is(err, context.Canceled) || txCtx.Err() != nil:
		_, _ = z.stdin.Write(zmodemCancelSeq)
		if transferID != "" && z.callbacks.transfers != nil {
			z.callbacks.transfers.finish(transferID, "cancelled", nil)
		}
		z.emitStatus(zmodemStatusEvent{State: "cancelled"})
	default:
		_, _ = z.stdin.Write(zmodemCancelSeq)
		if transferID != "" && z.callbacks.transfers != nil {
			z.callbacks.transfers.finish(transferID, "failed", err)
		}
		z.emitStatus(zmodemStatusEvent{State: "error", Error: err.Error()})
	}
}
