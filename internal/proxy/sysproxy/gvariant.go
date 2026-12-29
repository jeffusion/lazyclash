package sysproxy

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// GVariant is not the D-Bus wire format. The proxy schema uses only these
// four types. Reject other types instead of guessing how to round-trip them.
func decodeValue(data []byte, kind string) (string, error) {
	switch kind {
	case "b":
		if len(data) == 1 && data[0] <= 1 {
			return strconv.FormatBool(data[0] == 1), nil
		}
	case "i":
		if len(data) == 4 && u32(data) <= 65535 {
			return strconv.Itoa(int(u32(data))), nil
		}
	case "s":
		if len(data) > 0 && bytes.IndexByte(data, 0) == len(data)-1 && utf8.Valid(data) {
			return string(data[:len(data)-1]), nil
		}
	case "as":
		// Keep the native NUL-terminated strings without the offset table.
		// Empty entries and embedded commas must survive an on/off cycle.
		if len(data) == 0 {
			return "", nil
		}
		width := offsetWidth(len(data))
		end := offset(data[len(data)-width:])
		if end <= 0 || end > len(data)-width || (len(data)-end)%width != 0 || !utf8.Valid(data[:end]) {
			return "", errDatabase
		}
		pos := 0
		for i := end; i < len(data); i += width {
			next := offset(data[i : i+width])
			if next <= pos || next > end || bytes.IndexByte(data[pos:next], 0) != next-pos-1 {
				return "", errDatabase
			}
			pos = next
		}
		return string(data[:end]), nil
	}
	return "", errDatabase
}

func decodeVariant(raw []byte, kind string) (string, error) {
	data, ok := bytes.CutSuffix(raw, []byte("\x00"+kind))
	if !ok {
		return "", errDatabase
	}
	return decodeValue(data, kind)
}

// The first field of a compiled GSettings key is its default. Support the
// standard enum and port range metadata, but never ignore additional
// overrides, localisation or other unrecognised schema extensions.
func schemaDefault(raw []byte, kind string) (string, error) {
	sep := bytes.LastIndexByte(raw, 0)
	if sep < 0 {
		return "", errSchema
	}
	data := raw[:sep]
	switch string(raw[sep+1:]) {
	case "(" + kind + ")":
	case "(s(yau))":
		if kind != "s" || len(data) < 2 {
			return "", errSchema
		}
		n := offset(data[len(data)-offsetWidth(len(data)):])
		if n <= 0 || n >= len(data) || (n+3)&^3 >= len(data) || data[(n+3)&^3] != 'e' ||
			!bytes.Contains(data[n:], []byte("\xffnone\x00")) || !bytes.Contains(data[n:], []byte("\xffmanual\x00")) {
			return "", errSchema
		}
		data = data[:n]
	case "(i(y(ii)))":
		if kind != "i" || len(data) != 16 || data[4] != 'r' || u32(data[8:]) != 0 || u32(data[12:]) != 65535 {
			return "", errSchema
		}
		data = data[:4]
	default:
		return "", errSchema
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

func frameWidth(size, count int) int {
	width := 1
	for width < offsetWidth(size+width*count) {
		width *= 2
	}
	return width
}

func appendOffset(buf []byte, n, width int) []byte {
	var raw [4]byte
	binary.LittleEndian.PutUint32(raw[:], uint32(n))
	return append(buf, raw[:width]...)
}

// Append directly to the changeset. Strings in ignore-hosts already carry
// their terminators, so emit the offset table without an intermediate list.
func appendValue(buf []byte, value, kind string) ([]byte, error) {
	switch kind {
	case "s":
		if len(value)+3 <= maxGVDBBlock && !strings.ContainsRune(value, 0) && utf8.ValidString(value) {
			return append(append(buf, value...), 0), nil
		}
	case "b":
		switch value {
		case "true":
			return append(buf, 1), nil
		case "false":
			return append(buf, 0), nil
		}
	case "i":
		if port, err := strconv.ParseUint(value, 10, 16); err == nil {
			return binary.LittleEndian.AppendUint32(buf, uint32(port)), nil
		}
	case "as":
		count := strings.Count(value, "\x00")
		width := frameWidth(len(value), count)
		size := len(value) + width*count
		if size+3 > maxGVDBBlock || value != "" && value[len(value)-1] != 0 || !utf8.ValidString(value) {
			return nil, errDatabase
		}
		buf = append(slices.Grow(buf, size+4), value...)
		for i := 0; i < len(value); i++ {
			if value[i] == 0 {
				buf = appendOffset(buf, i+1, width)
			}
		}
		return buf, nil
	}
	return nil, errDatabase
}

func align8(data []byte) []byte {
	for len(data)%8 != 0 {
		data = append(data, 0)
	}
	return data
}

// ca.desrt.dconf.Writer.Change accepts one a{smv} changeset. An omitted
// maybe-value resets a user override. Emit only the known proxy keys.
func changeset(c *change) ([]byte, error) {
	var data []byte
	ends := make([]int, 0, len(proxyKeys))
	for _, spec := range proxyKeys {
		entry, ok := c.After[spec.name]
		if !ok {
			return nil, errDatabase
		}
		if c.Before[spec.name] == entry {
			continue
		}
		path := proxyRoot + spec.name + "\x00"
		data = align8(data)
		start := len(data)
		data = align8(append(data, path...))
		if entry.User {
			var err error
			data, err = appendValue(data, entry.Value, spec.kind)
			if err != nil {
				return nil, err
			}
			data = append(data, 0)
			data = append(data, spec.kind...)
			data = append(data, 0)
		}
		data = appendOffset(data, len(path), frameWidth(len(data)-start, 1))
		ends = append(ends, len(data))
	}
	width := frameWidth(len(data), len(ends))
	for _, end := range ends {
		data = appendOffset(data, end, width)
	}
	return data, nil
}
