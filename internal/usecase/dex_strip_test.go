package usecase

import (
	"crypto/sha1" // #nosec G505 -- DEX header signature is defined as SHA-1
	"encoding/binary"
	"hash/adler32"
	"testing"
)

// minimalDex builds a one-class DEX with a source file index and one
// method whose code item points at debug info.
func minimalDex() []byte {
	le := binary.LittleEndian
	data := make([]byte, 256)
	copy(data, "dex\n035\x00")
	le.PutUint32(data[32:36], uint32(len(data))) // file_size
	le.PutUint32(data[36:40], 112)               // header_size
	le.PutUint32(data[40:44], 0x12345678)        // endian_tag
	le.PutUint32(data[96:100], 1)                // class_defs_size
	le.PutUint32(data[100:104], 112)             // class_defs_off
	// class_def at 112: source_file_idx=7, class_data_off=144
	le.PutUint32(data[112+16:112+20], 7)
	le.PutUint32(data[112+24:112+28], 144)
	// class_data at 144: 0 static, 0 instance, 1 direct, 0 virtual;
	// method: idx_diff=0, access=0x1, code_off=160
	copy(data[144:], []byte{0, 0, 1, 0, 0, 1, 160, 1})
	// code_item at 160: debug_info_off=200
	le.PutUint32(data[160+8:160+12], 200)
	sig := sha1.Sum(data[32:])
	copy(data[12:32], sig[:])
	le.PutUint32(data[8:12], adler32.Checksum(data[12:]))
	return data
}

func TestStripDexDebugBytes(t *testing.T) {
	le := binary.LittleEndian
	out, err := stripDexDebugBytes(minimalDex())
	if err != nil {
		t.Fatal(err)
	}
	if got := le.Uint32(out[112+16 : 112+20]); got != 0xffffffff {
		t.Errorf("source_file_idx = %#x, want NO_INDEX", got)
	}
	if got := le.Uint32(out[160+8 : 160+12]); got != 0 {
		t.Errorf("debug_info_off = %d, want 0", got)
	}
	// Header signature and checksum must be valid again.
	sig := sha1.Sum(out[32:])
	for i := range sig {
		if out[12+i] != sig[i] {
			t.Fatal("header signature not recomputed")
		}
	}
	if got, want := le.Uint32(out[8:12]), adler32.Checksum(out[12:]); got != want {
		t.Errorf("header checksum = %#x, want %#x", got, want)
	}
}

func TestStripDexDebugBytesRejectsGarbage(t *testing.T) {
	for _, data := range [][]byte{
		[]byte("short"),
		make([]byte, 256),
	} {
		if _, err := stripDexDebugBytes(data); err == nil {
			t.Error("garbage DEX must be rejected")
		}
	}
}
