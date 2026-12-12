package resp

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestEncodeVectorBin(t *testing.T) {
	vec := []float32{1.5, -0.25, 0.0, 3.25}
	encoded := encodeVectorBin(vec)
	wantLen := 4 + len(vec)*4
	if len(encoded) != wantLen {
		t.Fatalf("unexpected encoded length: got=%d want=%d", len(encoded), wantLen)
	}
	if encoded[0] != 'F' || encoded[1] != '3' || encoded[2] != '2' || encoded[3] != 0 {
		t.Fatalf("unexpected magic header: %q", encoded[:4])
	}
	for i, want := range vec {
		bits := binary.LittleEndian.Uint32([]byte(encoded[4+i*4 : 8+i*4]))
		got := math.Float32frombits(bits)
		if got != want {
			t.Fatalf("element %d mismatch: got=%v want=%v", i, got, want)
		}
	}
}
