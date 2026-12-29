package controller

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func BenchmarkDecodeConnections5000(b *testing.B) {
	rows := make([]Connection, 5000)
	for i := range rows {
		rows[i] = Connection{
			ID: fmt.Sprintf("row-%05d", i), Start: time.Unix(1000, 0),
			Metadata: ConnectionMetadata{
				Host: fmt.Sprintf("server-%d.example.test", i), Network: "tcp",
				SourceIP: "127.0.0.1", SourcePort: "12345", DestinationPort: "443",
			},
			Chains: []string{"DIRECT", "PROXY"}, Rule: "Match",
		}
	}
	raw, err := json.Marshal(ConnectionSnapshot{Connections: rows})
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		snapshot, err := decodeConnections(raw)
		if err != nil || len(snapshot.Connections) != len(rows) {
			b.Fatalf("rows=%d, error=%v", len(snapshot.Connections), err)
		}
	}
}
