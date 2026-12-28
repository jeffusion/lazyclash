package termtext

import "testing"

func TestRateAndSizeUseDifferentLabelsAtTheSameBoundaries(t *testing.T) {
	for _, tc := range []struct {
		n          int64
		rate, size string
	}{
		{-1, "--", "--"},
		{0, "0 B/s", "0 B"},
		{1023, "1023 B/s", "1023 B"},
		{1024, "1.0 KB/s", "1.0 KiB"},
		{1536, "1.5 KB/s", "1.5 KiB"},
		{1 << 20, "1.0 MB/s", "1.0 MiB"},
		{1 << 30, "1.0 GB/s", "1.0 GiB"},
		{1 << 60, "1.0 EB/s", "1.0 EiB"},
	} {
		if rate, size := Rate(tc.n), Bytes(tc.n); rate != tc.rate || size != tc.size {
			t.Errorf("%d: got %q and %q, want %q and %q", tc.n, rate, size, tc.rate, tc.size)
		}
	}
}

func TestCompactBytesIncludesUnitWithinFourCells(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{-1, "--"}, {0, "0B"}, {999, "999B"}, {1000, "1K"},
		{1024, "1K"}, {1536, "1.5K"}, {10 << 20, "10M"},
		{999<<20 + 511<<10, "999M"}, {999<<20 + 512<<10, "1G"},
		{1 << 30, "1G"}, {1<<63 - 1, "8E"},
	} {
		if got := CompactBytes(tc.n); got != tc.want {
			t.Errorf("CompactBytes(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}
