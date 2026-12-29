package termtext

import (
	"fmt"
	"strings"
)

var binaryUnits = [...]string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}

// Bytes formats a size in binary units.
func Bytes[T int64 | uint64](n T) string {
	return formatBytes(n, binaryUnits[:])
}

// CompactBytes keeps a binary size within four cells, including the
// unit. A value that rounds to four digits needs the next unit.
func CompactBytes(n int64) string {
	if n < 0 {
		return "--"
	}
	v, i := float64(n), 0
	for v >= 999.5 {
		v /= 1024
		i++
	}
	unit := binaryUnits[i][:1]
	if v < 10 && i != 0 {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + unit
	}
	return fmt.Sprintf("%.0f%s", v, unit)
}

// BytesUpToGiB keeps large free-space and installation sizes in the same unit.
func BytesUpToGiB(n int64) string {
	return formatBytes(n, binaryUnits[:4])
}

func formatBytes[T int64 | uint64](n T, units []string) string {
	if n < 0 {
		return "--"
	}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d %s", n, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// RateUnits uses short labels for 1024-based rates, including chart ticks.
func RateUnits() [7]string {
	return [...]string{"B/s", "KB/s", "MB/s", "GB/s", "TB/s", "PB/s", "EB/s"}
}

func Rate(n int64) string {
	units := RateUnits()
	return formatBytes(n, units[:])
}
