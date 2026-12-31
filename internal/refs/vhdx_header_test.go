package refs

import (
	"encoding/binary"
	"hash/crc32"
	"os"
	"testing"
)

// A sparse-sized plain temporary file with the minimum identifier/header
// structure for header validation. It is NOT a usable virtual disk.
func writeVHDXHeaderFixture(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = f.Truncate(1 << 20); err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt([]byte("vhdxfile"), 0); err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 4096)
	copy(header, []byte("head"))
	binary.LittleEndian.PutUint64(header[8:16], 1)
	binary.LittleEndian.PutUint16(header[66:68], 1)
	binary.LittleEndian.PutUint32(header[4:8], crc32.Checksum(header, crc32.MakeTable(crc32.Castagnoli)))
	if _, err = f.WriteAt(header, 64<<10); err != nil {
		t.Fatal(err)
	}
}

func TestVHDXHeaderChecks(t *testing.T) {
	p := t.TempDir() + `\fixture.vhdx`
	writeVHDXHeaderFixture(t, p)
	if err := checkVHDXHeader(p); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(p, os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteAt([]byte{0xff}, (64<<10)+4); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := checkVHDXHeader(p); err == nil {
		t.Fatal("corrupted CRC accepted")
	}
}
