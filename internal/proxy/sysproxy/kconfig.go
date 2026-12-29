package sysproxy

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const proxyGroup = "[Proxy Settings]"

// Match QByteArrayView::trimmed, not the Unicode whitespace set. A
// non-breaking space, for example, is a real byte in a KConfig key.
func trimKConfig(text string) string { return strings.Trim(text, " \t\r\n\v\f") }

// Preserve unrelated bytes instead of round-tripping an entire KConfig
// file through an INI codec. Only plain, unambiguous keys can be managed.
type kconfig struct {
	lines  []string
	group  int
	keys   map[string]int
	values map[string]string
}

func parseKConfig(data []byte) (kconfig, error) {
	doc := kconfig{group: -1, keys: make(map[string]int), values: make(map[string]string)}
	if len(data) == 0 {
		return doc, nil
	}
	if !utf8.Valid(data) || slices.Contains(data, byte(0)) {
		return kconfig{}, errKFormat
	}
	inside := false
	for line := range strings.SplitAfterSeq(string(data), "\n") {
		if line == "" {
			continue
		}
		i := len(doc.lines)
		doc.lines = append(doc.lines, line)
		text := trimKConfig(line)
		switch {
		case text == "" || strings.HasPrefix(text, "#"):
			continue
		case strings.HasPrefix(text, "["):
			if text == "[$i]" || text == "[][$i]" || text == proxyGroup+"[$i]" {
				return kconfig{}, errKiosk
			}
			if !strings.HasSuffix(text, "]") || strings.Contains(text, `\`) || strings.HasPrefix(text, "[$") || strings.HasPrefix(text, "[]") ||
				strings.HasPrefix(text, proxyGroup+"[$") {
				return kconfig{}, errKFormat
			}
			inside = text == proxyGroup
			if inside {
				if doc.group >= 0 {
					return kconfig{}, errKFormat
				}
				doc.group = i
			}
			continue
		}
		name, value, ok := strings.Cut(text, "=")
		name = trimKConfig(name)
		key, _, flags := strings.Cut(name, "[")
		key = trimKConfig(key)
		if inside && strings.Contains(name, `\`) {
			return kconfig{}, errKFormat
		}
		if !slices.Contains(plasmaKeys, key) {
			continue
		}
		if inside && strings.Contains(name, "[$i]") {
			return kconfig{}, errKiosk
		}
		// libproxy reads these names even outside the KConfig group. Do
		// not publish settings that disagree between the two consumers.
		if _, duplicate := doc.keys[key]; !inside || !ok || duplicate || flags || strings.ContainsAny(value, "\\\r") {
			return kconfig{}, errKFormat
		}
		doc.keys[key], doc.values[key] = i, trimKConfig(value)
	}
	return doc, nil
}

func (d kconfig) layout(data []byte) string {
	if data == nil {
		return "absent"
	}
	shape := "file"
	if d.group >= 0 {
		shape = "group"
	}
	if len(data) > 0 && data[len(data)-1] != '\n' && (d.group < 0 || d.group == len(d.lines)-1) {
		if d.group >= 0 {
			return fmt.Sprintf("group-unterminated:%x", sha256.Sum256(data))
		}
		return fmt.Sprintf("unterminated:%x", sha256.Sum256(data))
	}
	return shape
}

func (d kconfig) render(after snapshot) []byte {
	lines := slices.Clone(d.lines)
	var add []string
	for _, key := range plasmaKeys {
		// A one-key initialization must not reformat any existing entry.
		entry, managed := after[key]
		i, present := d.keys[key]
		if !managed || !entry.User && !present {
			continue
		}
		var line string
		if entry.User {
			line = key + "=" + entry.Value.(string)
		}
		if present {
			if line != "" {
				switch {
				case strings.HasSuffix(lines[i], "\r\n"):
					line += "\r\n"
				case strings.HasSuffix(lines[i], "\n"):
					line += "\n"
				}
			}
			lines[i] = line
		} else if line != "" {
			add = append(add, line+"\n")
		}
	}
	if len(add) > 0 {
		at := d.group + 1
		if d.group < 0 {
			at = len(lines)
			add = append([]string{proxyGroup + "\n"}, add...)
		}
		if at > 0 && !strings.HasSuffix(lines[at-1], "\n") {
			lines[at-1] += "\n"
		}
		lines = slices.Insert(lines, at, add...)
	}
	shape := after[plasmaLayout].Value.(string)
	if d.group >= 0 && !strings.HasPrefix(shape, "group") {
		// Remove the group we added only if there is nothing left in it.
		empty := true
		for _, line := range lines[d.group+1:] {
			if strings.HasPrefix(trimKConfig(line), "[") {
				break
			}
			if line != "" {
				empty = false
				break
			}
		}
		if empty {
			lines[d.group] = ""
		}
	}
	data := []byte(strings.Join(lines, ""))
	if _, hash, ok := strings.Cut(shape, "unterminated:"); ok && len(data) > 0 && data[len(data)-1] == '\n' {
		// Only undo our separator when every other byte still matches.
		if fmt.Sprintf("%x", sha256.Sum256(data[:len(data)-1])) == hash {
			data = data[:len(data)-1]
		}
	}
	return data
}
