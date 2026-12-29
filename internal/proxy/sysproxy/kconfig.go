package sysproxy

import (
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
	text   string
	group  int // end of the header, or -1 when absent
	values map[string]string
	lines  []proxyLine // at most one per managed key, in file order
}

type proxyLine struct {
	key        string
	start, end int
}

func parseKConfig(data []byte) (kconfig, error) {
	if !utf8.Valid(data) || slices.Contains(data, byte(0)) {
		return kconfig{}, errKFormat
	}
	doc := kconfig{text: string(data), group: -1, values: make(map[string]string)}
	inside := false
	pos := 0
	for line := range strings.SplitAfterSeq(doc.text, "\n") {
		start := pos
		pos += len(line)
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
				doc.group = pos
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
		if _, duplicate := doc.values[key]; !inside || !ok || duplicate || flags || strings.ContainsAny(value, "\\\r") {
			return kconfig{}, errKFormat
		}
		doc.values[key] = trimKConfig(value)
		doc.lines = append(doc.lines, proxyLine{key, start, pos})
	}
	return doc, nil
}

func (d kconfig) render(after snapshot) []byte {
	out := make([]byte, 0, len(d.text))
	pos := 0
	for _, key := range plasmaKeys {
		entry := after[key]
		if _, exists := d.values[key]; exists || !entry.User {
			continue
		}
		if len(out) == 0 {
			pos = d.group
			if pos < 0 {
				pos = len(d.text)
			}
			out = append(out, d.text[:pos]...)
			if pos > 0 && d.text[pos-1] != '\n' {
				out = append(out, '\n')
			}
			if d.group < 0 {
				out = append(out, proxyGroup+"\n"...)
			}
		}
		out = append(out, key+"="+entry.Value+"\n"...)
	}
	for _, line := range d.lines {
		entry := after[line.key]
		if entry.User && entry.Value == d.values[line.key] {
			continue
		}
		out = append(out, d.text[pos:line.start]...)
		pos = line.end
		if entry.User {
			out = append(out, line.key+"="+entry.Value...)
			original := d.text[line.start:line.end]
			pos = line.start + len(strings.TrimRight(original, "\r\n"))
		}
	}
	return append(out, d.text[pos:]...)
}
