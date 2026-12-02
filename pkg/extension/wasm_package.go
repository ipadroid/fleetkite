package extension

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
)

func (m Manifest) validRuntime() bool {
	spec := m.Runtime
	switch m.APIVersion {
	case APIVersion, APIVersion15:
		return spec.Type == "goja" && entryName.MatchString(spec.Entry)
	case APIVersion2:
		return spec.Type == WasmRuntimeType && spec.Entry == "plugin.wasm"
	}
	return false
}

func (m Manifest) memberLimit(name string) int {
	if name == SignatureName {
		return maxSignature
	}
	if m.Runtime.Type == WasmRuntimeType && name == m.Runtime.Entry {
		return maxWasmExecutable
	}
	return maxMember
}

func (m Manifest) bundleLimit() int {
	if m.Runtime.Type == WasmRuntimeType {
		return maxBundle + maxWasmExecutable
	}
	return maxBundle
}

func validateWasmBinary(data []byte) error {
	if !bytes.HasPrefix(data, []byte{0, 'a', 's', 'm', 1, 0, 0, 0}) {
		return errors.New("plugin.wasm must be a WebAssembly core module")
	}
	return nil
}

// WASI toolchains may emit a table without a declared maximum. Bound the
// table in the runtime copy, leaving the verified package bytes untouched.
func prepareWasmBinary(data []byte) ([]byte, error) {
	if err := validateWasmBinary(data); err != nil {
		return nil, err
	}
	const maxVector = 1 << 17
	var rewritten []byte
	for offset := 8; offset < len(data); {
		if offset+1 >= len(data) {
			return nil, errors.New("truncated Wasm section")
		}
		id := data[offset]
		length, n, ok := wasmU32(data[offset+1:])
		if !ok || uint64(length) > uint64(len(data)-offset-1-n) {
			return nil, errors.New("invalid Wasm section size")
		}
		start := offset + 1 + n
		end := start + int(length)
		body := data[start:end]
		// Bound structural counts before engine decoding can allocate from them.
		switch id {
		case 1, 2, 3, 4, 5, 6, 7, 9, 10, 11, 13:
			count, n, ok := wasmU32(body)
			if !ok || count > maxVector || uint64(count) > uint64(len(body)-n) {
				return nil, errors.New("invalid or oversized Wasm section vector")
			}
		}
		if id == 4 {
			if rewritten != nil {
				return nil, errors.New("duplicate Wasm table section")
			}
			bounded, err := boundWasmTables(body)
			if err != nil {
				return nil, err
			}
			rewritten = make([]byte, 0, len(data)+len(bounded)-len(body)+5)
			rewritten = append(rewritten, data[:offset+1]...)
			rewritten = binary.AppendUvarint(rewritten, uint64(len(bounded)))
			rewritten = append(rewritten, bounded...)
		} else if rewritten != nil {
			rewritten = append(rewritten, data[offset:end]...)
		}
		offset = end
	}
	if rewritten != nil {
		return rewritten, nil
	}
	return data, nil
}

func wasmU32(raw []byte) (uint32, int, bool) {
	v, n := binary.Uvarint(raw)
	return uint32(v), n, n > 0 && n <= 5 && v <= math.MaxUint32
}

func boundWasmTables(section []byte) ([]byte, error) {
	const maxTable = 1 << 16
	count, n, ok := wasmU32(section)
	if !ok || count > 2 {
		return nil, errors.New("Wasm package exceeds the table count budget")
	}
	body := section[n:]
	out := binary.AppendUvarint(nil, uint64(count))
	for range count {
		if len(body) < 2 || (body[0] != 0x70 && body[0] != 0x6f) || body[1] > 1 {
			return nil, errors.New("unsupported Wasm table type")
		}
		reference, flags := body[0], body[1]
		initial, n, ok := wasmU32(body[2:])
		if !ok || initial > maxTable {
			return nil, errors.New("Wasm initial table exceeds the table budget")
		}
		body = body[2+n:]
		maximum := uint32(maxTable)
		if flags == 1 {
			max, n, ok := wasmU32(body)
			if !ok || max < initial {
				return nil, errors.New("invalid Wasm table bounds")
			}
			maximum = min(max, maximum)
			body = body[n:]
		}
		out = append(out, reference, 1)
		out = binary.AppendUvarint(out, uint64(initial))
		out = binary.AppendUvarint(out, uint64(maximum))
	}
	if len(body) != 0 {
		return nil, errors.New("invalid Wasm table section")
	}
	return out, nil
}
