package sysproxy

import (
	"bytes"
	"encoding/binary"
	"maps"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// GVariant is not the D-Bus wire format. The proxy schema uses only these
// four types. Reject other types instead of guessing how to round-trip them.
func decodeValue(data []byte, kind string) (any, error) {
	switch kind {
	case "b":
		if len(data) == 1 && data[0] <= 1 {
			return data[0] == 1, nil
		}
	case "i":
		if len(data) == 4 && u32(data) <= 65535 {
			return float64(u32(data)), nil
		}
	case "s":
		if len(data) > 0 && data[len(data)-1] == 0 && utf8.Valid(data) && bytes.IndexByte(data, 0) == len(data)-1 {
			return string(data[:len(data)-1]), nil
		}
	case "as":
		hosts := []any{}
		if len(data) == 0 {
			return hosts, nil
		}
		width := offsetWidth(len(data))
		end := offset(data[len(data)-width:])
		if end <= 0 || end > len(data)-width || (len(data)-end)%width != 0 {
			return nil, errDatabase
		}
		pos := 0
		for i := end; i < len(data); i += width {
			next := offset(data[i : i+width])
			if next <= pos || next > end {
				return nil, errDatabase
			}
			host, err := decodeValue(data[pos:next], "s")
			if err != nil {
				return nil, err
			}
			hosts = append(hosts, host)
			pos = next
		}
		return hosts, nil
	}
	return nil, errDatabase
}

func decodeVariant(raw []byte, kind string) (any, error) {
	data, ok := bytes.CutSuffix(raw, []byte("\x00"+kind))
	if !ok {
		return nil, errDatabase
	}
	return decodeValue(data, kind)
}

// The first field of a compiled GSettings key is its default. Support the
// standard enum and port range metadata, but never ignore additional
// overrides, localisation or other unrecognised schema extensions.
func schemaDefault(raw []byte, kind string) (any, error) {
	sep := bytes.LastIndexByte(raw, 0)
	if sep < 0 {
		return nil, errSchema
	}
	data := raw[:sep]
	switch string(raw[sep+1:]) {
	case "(" + kind + ")":
	case "(s(yau))":
		if kind != "s" || len(data) < 2 {
			return nil, errSchema
		}
		n := offset(data[len(data)-offsetWidth(len(data)):])
		if n <= 0 || n >= len(data) || (n+3)&^3 >= len(data) || data[(n+3)&^3] != 'e' ||
			!bytes.Contains(data[n:], []byte("\xffnone\x00")) || !bytes.Contains(data[n:], []byte("\xffmanual\x00")) {
			return nil, errSchema
		}
		data = data[:n]
	case "(i(y(ii)))":
		if kind != "i" || len(data) != 16 || data[4] != 'r' || u32(data[8:]) != 0 || u32(data[12:]) != 65535 {
			return nil, errSchema
		}
		data = data[:4]
	default:
		return nil, errSchema
	}
	return decodeValue(data, kind)
}

// Offset width depends on the final size, including the offset table itself.
// This component never processes a value large enough for 64-bit offsets.
func offsetWidth(n int) int {
	switch {
	case n <= 255:
		return 1
	case n <= 65535:
		return 2
	default:
		return 4
	}
}

func offset(b []byte) int {
	switch len(b) {
	case 1:
		return int(b[0])
	case 2:
		return int(binary.LittleEndian.Uint16(b))
	default:
		return int(u32(b))
	}
}

func frame(buf []byte, offsets []int) []byte {
	width := 1
	for width < offsetWidth(len(buf)+width*len(offsets)) {
		width *= 2
	}
	for _, end := range offsets {
		var raw [4]byte
		binary.LittleEndian.PutUint32(raw[:], uint32(end))
		buf = append(buf, raw[:width]...)
	}
	return buf
}

func encodeValue(value any, kind string) ([]byte, error) {
	switch v := value.(type) {
	case string:
		if kind != "s" || !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return nil, errDatabase
		}
		return append([]byte(v), 0), nil
	case bool:
		if kind != "b" {
			return nil, errDatabase
		}
		if v {
			return []byte{1}, nil
		}
		return []byte{0}, nil
	case float64:
		if kind == "i" && v >= 0 && v <= 65535 && float64(int(v)) == v {
			return binary.LittleEndian.AppendUint32(nil, uint32(v)), nil
		}
	case []any:
		if kind != "as" {
			return nil, errDatabase
		}
		var data []byte
		var ends []int
		for _, item := range v {
			host, ok := item.(string)
			if !ok || !utf8.ValidString(host) || strings.ContainsRune(host, 0) {
				return nil, errDatabase
			}
			data = append(data, host...)
			data = append(data, 0)
			ends = append(ends, len(data))
		}
		return frame(data, ends), nil
	}
	return nil, errDatabase
}

func align8(data []byte) []byte {
	for len(data)%8 != 0 {
		data = append(data, 0)
	}
	return data
}

// ca.desrt.dconf.Writer.Change accepts a single a{smv} changeset. An
// omitted maybe-value resets a user override. Emit only our known keys.
func changeset(c *change) ([]byte, error) {
	var data []byte
	var ends []int
	for _, key := range slices.Sorted(maps.Keys(proxyTypes)) {
		entry, ok := c.After[key]
		if !ok {
			return nil, errDatabase
		}
		if reflect.DeepEqual(c.Before[key], entry) {
			continue
		}
		path := []byte(proxyPath(key) + "\x00")
		pair := align8(path)
		if entry.User {
			value, err := encodeValue(entry.Value, proxyTypes[key])
			if err != nil {
				return nil, err
			}
			// Include the variant separator and signature. Never publish
			// a merged value that exceeds our own readback limit.
			if len(value)+1+len(proxyTypes[key]) > maxGVDBBlock {
				return nil, errDatabase
			}
			pair = append(pair, value...)
			pair = append(pair, 0)
			pair = append(pair, proxyTypes[key]...)
			pair = append(pair, 0)
		}
		data = append(align8(data), frame(pair, []int{len(path)})...)
		ends = append(ends, len(data))
	}
	return frame(data, ends), nil
}
