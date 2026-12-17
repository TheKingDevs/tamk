package usecase

import (
	"crypto/sha1" // #nosec G505 -- DEX header signature is defined as SHA-1 by the format
	"encoding/binary"
	"fmt"
	"hash/adler32"
	"os"
)

// stripDexDebugInfo removes debug information from a DEX file in
// place: every code item's debug_info_off is zeroed (line numbers and
// local variable tables become unreachable) and every class
// definition's source_file_idx is cleared. R8 in full mode retains
// line positions for stack-trace retracing even in release mode; a
// distribution build does not need them, and mapping.txt plus the
// obfuscated names are enough to deobfuscate a crash report.
//
// The DEX header checksum (Adler-32) and signature (SHA-1) are
// recomputed, as the format requires.
func stripDexDebugInfo(path string) error {
	data, err := os.ReadFile(path) // #nosec G304 -- DEX output produced by this build
	if err != nil {
		return err
	}
	stripped, err := stripDexDebugBytes(data)
	if err != nil {
		return fmt.Errorf("strip debug info from %s: %w", path, err)
	}
	return os.WriteFile(path, stripped, 0o600) // #nosec G703 -- path is the DEX output this build just produced in its scratch dir
}

func stripDexDebugBytes(data []byte) ([]byte, error) {
	const headerSize = 112
	if len(data) < headerSize {
		return nil, fmt.Errorf("file too small for a DEX header")
	}
	if string(data[:4]) != "dex\n" {
		return nil, fmt.Errorf("not a DEX file")
	}
	le := binary.LittleEndian
	if got := le.Uint32(data[40:44]); got != 0x12345678 {
		return nil, fmt.Errorf("unsupported DEX endianness tag %#x", got)
	}
	classDefsSize := int(le.Uint32(data[96:100]))
	classDefsOff := int(le.Uint32(data[100:104]))
	if classDefsOff < 0 || classDefsSize < 0 || classDefsOff+classDefsSize*32 > len(data) {
		return nil, fmt.Errorf("class_defs section out of bounds")
	}

	out := append([]byte(nil), data...)
	for i := 0; i < classDefsSize; i++ {
		def := classDefsOff + i*32
		// source_file_idx = NO_INDEX
		le.PutUint32(out[def+16:def+20], 0xffffffff)
		classDataOff := int(le.Uint32(out[def+24 : def+28]))
		if classDataOff == 0 {
			continue
		}
		if err := stripClassData(out, classDataOff); err != nil {
			return nil, err
		}
	}

	// Header signature: SHA-1 of everything after the signature field.
	sig := sha1.Sum(out[32:]) // #nosec G401 -- DEX format mandates SHA-1 here
	copy(out[12:32], sig[:])
	// Header checksum: Adler-32 of everything after the checksum field.
	le.PutUint32(out[8:12], adler32.Checksum(out[12:]))
	return out, nil
}

// stripClassData walks one class_data_item and zeroes debug_info_off
// in every referenced code_item.
func stripClassData(data []byte, off int) error {
	pos := off
	readUleb := func() (int, error) {
		result := 0
		for shift := 0; ; shift += 7 {
			if pos >= len(data) || shift > 28 {
				return 0, fmt.Errorf("truncated class_data at %d", off)
			}
			b := data[pos]
			pos++
			result |= int(b&0x7f) << shift
			if b&0x80 == 0 {
				return result, nil
			}
		}
	}
	counts := make([]int, 4)
	for i := range counts {
		n, err := readUleb()
		if err != nil {
			return err
		}
		counts[i] = n
	}
	// Fields: (field_idx_diff, access_flags) pairs.
	for f := 0; f < counts[0]+counts[1]; f++ {
		if _, err := readUleb(); err != nil {
			return err
		}
		if _, err := readUleb(); err != nil {
			return err
		}
	}
	// Methods: (method_idx_diff, access_flags, code_off) triples.
	for m := 0; m < counts[2]+counts[3]; m++ {
		if _, err := readUleb(); err != nil {
			return err
		}
		if _, err := readUleb(); err != nil {
			return err
		}
		codeOff, err := readUleb()
		if err != nil {
			return err
		}
		if codeOff == 0 {
			continue
		}
		// code_item: registers/ins/outs/tries (u16 x4), debug_info_off.
		if codeOff+12 > len(data) {
			return fmt.Errorf("code_item at %d out of bounds", codeOff)
		}
		binary.LittleEndian.PutUint32(data[codeOff+8:codeOff+12], 0)
	}
	return nil
}
