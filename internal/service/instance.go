package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"github.com/nelvko/lazyclash/internal/mihomo"
	"github.com/nelvko/lazyclash/internal/store"
)

const (
	SystemdBackend = "systemd"
	BuiltinBackend = "builtin"
	InstanceFile   = "instance.json"
)

// InstanceRecord identifies the installation even while a configuration or core
// update has made the current generation temporarily unavailable.
type InstanceRecord struct {
	ID      string `json:"id"`
	Network bool   `json:"network_admin,omitempty"`
	Backend string `json:"backend"`
}

var instanceID = regexp.MustCompile(`^[a-f0-9]{24}$`)

func ValidInstanceID(id string) bool { return instanceID.MatchString(id) }

func ReadInstance(installation string) (InstanceRecord, error) {
	var record InstanceRecord
	raw, err := store.Read(filepath.Join(installation, InstanceFile))
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal(raw, &record); err != nil || !ValidInstanceID(record.ID) ||
		(record.Backend != SystemdBackend && record.Backend != BuiltinBackend) {
		return InstanceRecord{}, errors.New("invalid installation identity or core manager")
	}
	return record, nil
}

// CorePath is shared by both managers. Registration and every launch still
// check the instance identity and the actual executable independently.
func CorePath(installation string) string {
	record, _ := ReadInstance(installation)
	return BinaryPath(installation, record.Network)
}

func BinaryPath(installation string, network bool) string {
	if network && os.Geteuid() != 0 {
		return mihomo.ProtectedCore(os.Geteuid())
	}
	return filepath.Join(installation, "mihomo")
}

func BootPath(installation string) string { return filepath.Join(installation, "boot.yaml") }
