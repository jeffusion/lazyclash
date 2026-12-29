package sysproxy

// GSettings schemas and dconf share the GVDB v0 index. Only look up named
// values and subtables. No database writes, directory dumps or mmap of files
// that another process may truncate. See GNOME/gvdb, gvdb-format.h.
import (
	"encoding/binary"
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

const maxGVDBBlock = 4 << 20

const errDatabase unavailable = "cannot safely read desktop settings. Check the dconf database and its permissions"

type gvdb struct {
	file           *os.File
	buckets, items []byte
}

func u32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// A missing user database is normal before the first write.
func openGVDB(path string, user bool) (*gvdb, error) {
	flags := os.O_RDONLY | unix.O_NONBLOCK
	if user {
		flags |= unix.O_NOFOLLOW
	}
	f, err := os.OpenFile(path, flags, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errDatabase
	}
	info, err := f.Stat()
	var header [24]byte
	if err != nil || !info.Mode().IsRegular() || user && !writableConfig(path, info) {
		f.Close()
		return nil, errDatabase
	}
	if user && hasACL(path, "access") {
		f.Close()
		return nil, errACL
	}
	if _, err = f.ReadAt(header[:], 0); err != nil || string(header[:16]) != "GVariant\x00\x00\x00\x00\x00\x00\x00\x00" {
		f.Close()
		return nil, errDatabase
	}
	db, err := (&gvdb{file: f}).table(header[16:])
	if err != nil {
		f.Close()
	}
	return db, err
}

func (db *gvdb) read(ptr []byte) ([]byte, error) {
	start, end := u32(ptr), u32(ptr[4:])
	if start < 24 || end < start || end-start > maxGVDBBlock {
		return nil, errDatabase
	}
	b := make([]byte, end-start)
	if _, err := db.file.ReadAt(b, int64(start)); err != nil {
		return nil, errDatabase
	}
	return b, nil
}

func (db *gvdb) table(ptr []byte) (*gvdb, error) {
	data, err := db.read(ptr)
	if err != nil || len(data) < 8 {
		return nil, errDatabase
	}
	// The high five bits encode the bloom filter's shift.
	start := 8 + 4*int64(u32(data)&0x07ffffff)
	end := start + 4*int64(u32(data[4:]))
	if end > int64(len(data)) || (int64(len(data))-end)%24 != 0 || end == start && end != int64(len(data)) {
		return nil, errDatabase
	}
	return &gvdb{db.file, data[start:end], data[end:]}, nil
}

// Parent identifiers reference other items in this table. Consume at least
// one byte on each non-root step, including on corrupt or cyclic input.
func (db *gvdb) matches(item []byte, name string) (bool, error) {
	buf := make([]byte, len(name))
	for {
		size := int(binary.LittleEndian.Uint16(item[12:]))
		if size > 0 && u32(item[8:]) < 24 {
			return false, errDatabase
		}
		if size > len(name) {
			return false, nil
		}
		key := buf[:size]
		if _, err := db.file.ReadAt(key, int64(u32(item[8:]))); err != nil {
			return false, errDatabase
		}
		if !strings.HasSuffix(name, string(key)) {
			return false, nil
		}
		name = name[:len(name)-size]
		parent := u32(item[4:])
		if parent == 0xffffffff {
			return name == "", nil
		}
		if size == 0 || parent >= uint32(len(db.items)/24) {
			return false, errDatabase
		}
		item = db.items[24*parent:][:24]
	}
}

// All schema names and dconf paths used here are ASCII.
func (db *gvdb) lookup(name string, kind byte) ([]byte, error) {
	if db == nil || len(db.buckets) == 0 {
		return nil, nil
	}
	hash := uint32(5381)
	for i := 0; i < len(name); i++ {
		hash = hash*33 + uint32(name[i])
	}
	bucket := db.buckets[4*(hash%uint32(len(db.buckets)/4)):]
	first, last := u32(bucket), uint32(len(db.items)/24)
	if len(bucket) >= 8 {
		last = u32(bucket[4:])
	}
	if first > last || last > uint32(len(db.items)/24) {
		return nil, errDatabase
	}
	for i := first; i < last; i++ {
		item := db.items[i*24:][:24]
		if u32(item) != hash {
			continue
		}
		ok, err := db.matches(item, name)
		if err != nil {
			return nil, err
		}
		if ok {
			if item[14] != kind {
				return nil, errDatabase
			}
			return item[16:], nil
		}
	}
	return nil, nil
}

func (db *gvdb) child(name string) (*gvdb, error) {
	ptr, err := db.lookup(name, 'H')
	if ptr == nil {
		return nil, err
	}
	return db.table(ptr)
}

func (db *gvdb) value(name string) ([]byte, error) {
	ptr, err := db.lookup(name, 'v')
	if ptr == nil {
		return nil, err
	}
	return db.read(ptr)
}
