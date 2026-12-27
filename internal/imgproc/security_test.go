package imgproc

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"testing"
)

func TestRejectDecompressionBombPNGHeader(t *testing.T) {
	// Craft a tiny PNG header claiming 50000 x 50000 pixels (would be ~10 GB decoded!).
	var buf bytes.Buffer
	buf.Write(pngSig)
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], 50000)
	binary.BigEndian.PutUint32(ihdr[4:8], 50000)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // RGB
	lenBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBuf, uint32(len(ihdr)))
	buf.Write(lenBuf)
	buf.WriteString("IHDR")
	buf.Write(ihdr)
	h := crc32.NewIEEE()
	_, _ = h.Write([]byte("IHDR"))
	_, _ = h.Write(ihdr)
	crcBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(crcBuf, h.Sum32())
	buf.Write(crcBuf)

	if _, _, err := Decode(buf.Bytes()); err == nil {
		t.Fatal("expected decompression bomb PNG header to be rejected")
	}
}

func TestRejectMalformedBMPOverflow(t *testing.T) {
	bmp := make([]byte, 54)
	copy(bmp[0:2], "BM")
	binary.LittleEndian.PutUint32(bmp[10:14], 54)
	binary.LittleEndian.PutUint32(bmp[18:22], 100000)
	// int32 min value (-2147483648) tests abs overflow guard.
	binary.LittleEndian.PutUint32(bmp[22:26], 0x80000000)
	binary.LittleEndian.PutUint16(bmp[28:30], 24)
	if _, _, err := Decode(bmp); err == nil {
		t.Fatal("expected overflowing BMP header to be rejected")
	}
}
