package proto

import (
	"bytes"
	"crypto/rand"
	"io"
	"testing"
)

func TestBlocks(t *testing.T) {
	for _, n := range []int{0, 1, BlockSize, BlockSize + 123} {
		data := make([]byte, n)
		_, _ = rand.Read(data[:n/2])
		var wire, dst bytes.Buffer
		digest, e := SendFile(&wire, bytes.NewReader(data), n)
		if e != nil || digest != FileSHA256(data) {
			t.Fatal(e)
		}
		if n > 0 {
			if _, e := ReceiveFile(io.Discard, bytes.NewReader(wire.Bytes()[:wire.Len()-1]), n); e == nil {
				t.Fatal("short block accepted")
			}
		}
		sum, e := ReceiveFile(&dst, &wire, n)
		if e != nil || sum != digest || !bytes.Equal(dst.Bytes(), data) {
			t.Fatal(e)
		}
	}
	var w bytes.Buffer
	_, _ = SendFile(&w, bytes.NewReader(make([]byte, 1000)), 1000)
	if _, e := ReceiveFile(io.Discard, &w, 500); e == nil {
		t.Fatal("inflated past limit")
	}
	if !ValidSize(100000000) || ValidSize(100000001) || PartLength(MaxFileTransferBytes, 12) != 4000000 || PartLength(1, 1) != 0 {
		t.Fatal("bounds")
	}
}
