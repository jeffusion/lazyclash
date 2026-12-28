package app

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/nelvko/lazyclash/internal/mihomo/geodata/geotest"
)

// Keep the synthetic search tree and record valid, padding the unused data
// section before the metadata marker to exercise full-size reads and hashing.
func paddedCountryMMDB(size int) []byte {
	seed := geotest.CountryMMDB()
	i := bytes.Index(seed, []byte("\xab\xcd\xefMaxMind.com"))
	data := make([]byte, size)
	copy(data, seed[:i])
	copy(data[len(data)-(len(seed)-i):], seed[i:])
	return data
}

func BenchmarkGeoCandidate(b *testing.B) {
	a := &App{Home: b.TempDir()}
	_, _, live := a.paths()
	if err := os.MkdirAll(live, 0700); err != nil {
		b.Fatal(err)
	}
	const name, size = "geoip.metadb", 16 << 20
	data := paddedCountryMMDB(size)
	want := digest(data)
	if err := os.WriteFile(filepath.Join(live, name), data, 0600); err != nil {
		b.Fatal(err)
	}
	b.Run("Verify16MiB", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(size)
		for b.Loop() {
			if hash, err := inspectGeoFile(b.Context(), live, name, true); err != nil || hash != want {
				b.Fatalf("verification failed: %v", err)
			}
		}
	})
	b.Run("Stage16MiB", func(b *testing.B) {
		b.ReportAllocs()
		b.SetBytes(size)
		for b.Loop() {
			candidate, err := a.stageGeoCandidate(b.Context(), []byte("{}"))
			if err != nil {
				b.Fatal(err)
			}
			candidate.Close()
			if candidate.Before[name] != want || !maps.Equal(candidate.inherited, candidate.Before) {
				b.Fatal("lost inherited database")
			}
		}
	})
}
