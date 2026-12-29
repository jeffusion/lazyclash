package shellproxy

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
)

func bit(value bool) int {
	if value {
		return 1
	}
	return 0
}

func parseBit(value string) (bool, error) {
	switch value {
	case "0":
		return false, nil
	case "1":
		return true, nil
	}
	return false, fmt.Errorf("invalid state flag")
}

// Request numbers fit in 19 decimal digits. Both hook implementations can
// check the full range as text, without relying on shell integer precision.
const maxRequestRevision uint64 = 9_999_999_999_999_999_999

func validRevision(revision uint64) bool {
	return revision > 0 && revision <= maxRequestRevision
}

func nextRevision(current uint64) uint64 {
	if current == maxRequestRevision {
		return 1
	}
	return current + 1
}

func parseRequest(data []byte) (Request, error) {
	f := strings.Fields(string(data))
	if len(f) != 5 || f[0] != "2" || f[3] != "127.0.0.1" {
		return Request{}, fmt.Errorf("invalid terminal proxy request")
	}
	revision, err := strconv.ParseUint(f[1], 10, 64)
	if err != nil || !validRevision(revision) {
		return Request{}, fmt.Errorf("invalid request revision")
	}
	port, err := strconv.Atoi(f[4])
	if err != nil || port < 0 || port > 65535 {
		return Request{}, fmt.Errorf("invalid proxy port")
	}
	r := Request{Revision: revision, Action: requestAction(f[2]), Host: f[3], Port: port}
	switch r.Action {
	case requestSync: // Port zero waits for the first usable endpoint.
	case requestOn:
		if port == 0 {
			return Request{}, fmt.Errorf("missing terminal proxy port")
		}
	case requestOff, requestRelease, requestDetach:
		if port != 0 {
			return Request{}, fmt.Errorf("unexpected terminal proxy port")
		}
	default:
		return Request{}, fmt.Errorf("invalid terminal proxy action")
	}
	if string(data) != string(requestBytes(r)) {
		return Request{}, fmt.Errorf("invalid terminal proxy request encoding")
	}
	return r, nil
}

func requestBytes(r Request) []byte {
	return fmt.Appendf(nil, "2 %d %s %s %d\n", r.Revision, r.Action, r.Host, r.Port)
}

func parseACK(data []byte) (Acknowledgment, error) {
	var result Acknowledgment
	f := strings.Fields(string(data))
	if len(f) != 8 || f[0] != "2" {
		return result, fmt.Errorf("invalid terminal proxy acknowledgment")
	}
	if f[6] != "-" {
		if !validAuthHash(f[6]) {
			return result, fmt.Errorf("invalid acknowledgment credential fingerprint")
		}
		result.AuthHash = f[6]
	}
	var err error
	result.EndpointRevision, err = strconv.ParseUint(f[7], 10, 64)
	if err != nil {
		return result, fmt.Errorf("invalid acknowledgment endpoint revision")
	}
	result.Revision, err = strconv.ParseUint(f[1], 10, 64)
	if err != nil || !validRevision(result.Revision) {
		return result, fmt.Errorf("invalid acknowledgment revision")
	}
	result.Enabled, err = parseBit(f[2])
	if err != nil {
		return result, err
	}
	result.Port, err = strconv.Atoi(f[3])
	if err != nil || result.Port < 0 || result.Port > 65535 {
		return result, fmt.Errorf("invalid acknowledgment port")
	}
	result.Detached, err = parseBit(f[4])
	if err != nil {
		return result, err
	}
	result.Error, err = strconv.Atoi(f[5])
	if err != nil || result.Error < 0 || result.Error > 2 || result.Error == 2 && result.AuthHash == "" {
		return result, fmt.Errorf("invalid acknowledgment error")
	}
	// Only a complete, single receipt can establish management of a shell.
	if string(data) != fmt.Sprintf("2 %d %d %d %d %d %s %d\n", result.Revision, bit(result.Enabled),
		result.Port, bit(result.Detached), result.Error, f[6], result.EndpointRevision) {
		return result, fmt.Errorf("invalid acknowledgment encoding")
	}
	// Enabled and Port describe actual ownership, including on failure.
	// A failed off may retain the old port with no new endpoint revision.
	if result.Enabled != (result.Port > 0) || result.AuthHash != "" && result.EndpointRevision == 0 {
		return result, fmt.Errorf("inconsistent acknowledgment endpoint")
	}
	if result.Detached && result.EndpointRevision != 0 || result.Error == 0 && result.Enabled != (result.EndpointRevision > 0) {
		return result, fmt.Errorf("inconsistent acknowledgment state")
	}
	return result, nil
}

func parseEndpoint(data []byte) (Endpoint, uint64, error) {
	record, bypass, _ := strings.Cut(strings.TrimSuffix(string(data), "\n"), "\nbypass ")
	header, source, _ := strings.Cut(record, "\n")
	f := strings.Fields(header)
	if (len(f) != 4 && len(f) != 5) || f[0] != "1" {
		return Endpoint{}, 0, fmt.Errorf("invalid terminal proxy endpoint")
	}
	revision, err := strconv.ParseUint(f[1], 10, 64)
	if err != nil || revision == 0 {
		return Endpoint{}, 0, fmt.Errorf("invalid endpoint revision")
	}
	port, err := strconv.Atoi(f[3])
	if err != nil {
		return Endpoint{}, 0, fmt.Errorf("invalid endpoint port")
	}
	endpoint := Endpoint{Host: f[2], Port: port, Bypass: bypass}
	if len(f) == 5 {
		endpoint.AuthHash = f[4]
	}
	if source != "" {
		endpoint.AuthConfig, err = strconv.Unquote(source)
		if err != nil {
			return Endpoint{}, 0, fmt.Errorf("invalid terminal proxy credential source")
		}
	}
	return endpoint, revision, validEndpoint(endpoint, false)
}

func validAuthHash(hash string) bool {
	if len(hash) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}

// A child can reject an inherited marker by PID before consulting session files.
func parseSessionMarker(marker string) (int, string, error) {
	process, id, _ := strings.Cut(marker, ":")
	pid, err := strconv.Atoi(process)
	if err != nil || pid <= 0 || strconv.Itoa(pid) != process || !validID(id) {
		return 0, "", fmt.Errorf("invalid loaded Shell Integration marker; preserving the current environment")
	}
	return pid, id, nil
}
