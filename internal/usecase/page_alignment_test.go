package usecase

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// elf64Library builds a minimal ELF64 shared library whose program
// headers carry the given segments: {kind, vaddr, memSize, align}.
func elf64Library(segments [][4]uint64) []byte {
	const headerSize = 64
	const entrySize = 56
	data := make([]byte, headerSize+entrySize*len(segments)+4096)
	copy(data, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1})
	binary.LittleEndian.PutUint64(data[32:40], headerSize)
	binary.LittleEndian.PutUint16(data[54:56], entrySize)
	binary.LittleEndian.PutUint16(data[56:58], uint16(len(segments)))
	for i, seg := range segments {
		off := headerSize + i*entrySize
		binary.LittleEndian.PutUint32(data[off:off+4], uint32(seg[0]))
		binary.LittleEndian.PutUint64(data[off+16:off+24], seg[1])
		binary.LittleEndian.PutUint64(data[off+40:off+48], seg[2])
		binary.LittleEndian.PutUint64(data[off+48:off+56], seg[3])
	}
	return data
}

func alignedELF() []byte {
	return elf64Library([][4]uint64{{elfProgramLoad, 0, 0x8000, 16384}})
}

func unalignedELF() []byte {
	return elf64Library([][4]uint64{{elfProgramLoad, 0, 0x8000, 4096}})
}

func TestCheckNativeLibraryELF(t *testing.T) {
	cases := []struct {
		name  string
		entry string
		data  []byte
		want  int
	}{
		{"aligned 64-bit", "lib/arm64-v8a/libx.so", alignedELF(), 0},
		{"4 KB load segment", "lib/arm64-v8a/libx.so", unalignedELF(), 1},
		{"x86_64 4 KB", "lib/x86_64/libx.so", unalignedELF(), 1},
		{"32-bit exempt from 16 KB", "lib/armeabi-v7a/libx.so", unalignedELF(), 0},
		{"not ELF", "lib/arm64-v8a/libx.so", []byte("not an elf at all"), 1},
		{"truncated", "lib/arm64-v8a/libx.so", alignedELF()[:40], 1},
		{"no load segments", "lib/arm64-v8a/libx.so", elf64Library(nil), 1},
		{"relro end aligned", "lib/arm64-v8a/libx.so", elf64Library([][4]uint64{
			{elfProgramLoad, 0, 0x10000, 16384},
			{elfProgramGNURELRO, 0x8000, 0x8000, 1},
		}), 0},
		{"relro shares trailing page with writable data", "lib/arm64-v8a/libx.so", elf64Library([][4]uint64{
			{elfProgramLoad, 0, 0x10000, 16384},
			{elfProgramGNURELRO, 0x8000, 0x1000, 1},
		}), 1},
		{"relro occupies load remainder", "lib/arm64-v8a/libx.so", elf64Library([][4]uint64{
			{elfProgramLoad, 0, 0x9000, 16384},
			{elfProgramGNURELRO, 0x8000, 0x1000, 1},
		}), 0},
	}
	for _, tc := range cases {
		problems := checkNativeLibraryELF(tc.entry, tc.data)
		if len(problems) != tc.want {
			t.Errorf("%s: problems = %v, want %d", tc.name, problems, tc.want)
		}
	}
}

// writeAPKWithNativeLib writes an APK whose single native library
// entry uses the given method and padding before it, so the data
// offset is controllable.
func writeAPKWithNativeLib(t *testing.T, method uint16, pad int, lib []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.apk")
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	if pad > 0 {
		f, err := w.CreateHeader(&zip.FileHeader{Name: "pad.bin", Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(make([]byte, pad)); err != nil {
			t.Fatal(err)
		}
	}
	f, err := w.CreateHeader(&zip.FileHeader{Name: "lib/arm64-v8a/libx.so", Method: method})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(lib); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVerifyAPKPageAlignment(t *testing.T) {
	// Stored at a small offset: ZIP half fails even with aligned ELF.
	problems, err := verifyAPKPageAlignment(writeAPKWithNativeLib(t, zip.Store, 0, alignedELF()))
	if err != nil || len(problems) == 0 {
		t.Errorf("unaligned offset: problems=%v err=%v, want problems", problems, err)
	}
	// Compressed: cannot be mapped directly, fails.
	problems, err = verifyAPKPageAlignment(writeAPKWithNativeLib(t, zip.Deflate, 0, alignedELF()))
	if err != nil || len(problems) == 0 {
		t.Errorf("compressed: problems=%v err=%v, want problems", problems, err)
	}
	// No native libraries: nothing to prove, no problems.
	path := filepath.Join(t.TempDir(), "plain.apk")
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.Create("classes.dex")
	_, _ = f.Write([]byte("dex"))
	_ = w.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	problems, err = verifyAPKPageAlignment(path)
	if err != nil || len(problems) != 0 {
		t.Errorf("no native libs: problems=%v err=%v, want none", problems, err)
	}
	if err := gateAPKPageAlignment(path, true); err != nil {
		t.Errorf("gate without native libs failed: %v", err)
	}
}

// fakeZipalign writes a script that answers the usage probe like
// the given build-tools generation and records its argv.
func fakeZipalign(t *testing.T, supports16K bool) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("script fixture is POSIX-only")
	}
	dir := t.TempDir()
	argvLog := filepath.Join(dir, "argv.log")
	usage := "Usage: zipalign [-f] [-p] [-v] [-z] <align> infile.zip outfile.zip"
	if supports16K {
		usage = "Usage: zipalign [-f] [-p] [-P <pagesize_kb>] [-v] [-z] <align> infile.zip outfile.zip\n  -P <pagesize_kb>: Align uncompressed .so files to the specified page size."
	}
	script := "#!/bin/sh\n" +
		"echo \"$@\" >> " + argvLog + "\n" +
		"if [ $# -eq 0 ]; then echo '" + usage + "' >&2; exit 1; fi\n" +
		"for last; do :; done\n" +
		"prev=''\nfor a in \"$@\"; do prev2=$prev; prev=$a; done\n" +
		"cp \"$prev2\" \"$last\"\n"
	path := filepath.Join(dir, "zipalign")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, argvLog
}

func TestAlignAPKPackageToolGenerations(t *testing.T) {
	uc := &BuildProjectUseCase{cfg: &config.Config{}}
	in := writeAPKWithNativeLib(t, zip.Store, 0, alignedELF())
	out := filepath.Join(t.TempDir(), "aligned.apk")

	// Old tool + native libraries + required target: hard failure
	// naming the floor, never a silent 4 KB alignment.
	old, _ := fakeZipalign(t, false)
	if err := uc.alignAPKPackage(context.Background(), old, in, out, true, true); err == nil ||
		!strings.Contains(err.Error(), "35") {
		t.Errorf("old tool required: err=%v, want failure naming Build-Tools 35", err)
	}
	// Old tool without native libraries: legacy path still works.
	if err := uc.alignAPKPackage(context.Background(), old, in, out, false, true); err != nil {
		t.Errorf("old tool without native libs: %v", err)
	}
	// Old tool below the required target: legacy path, warned by
	// the preflight, not blocked here.
	if err := uc.alignAPKPackage(context.Background(), old, in, out, true, false); err != nil {
		t.Errorf("old tool not required: %v", err)
	}
	// New tool with native libraries: -P 16, never -p.
	modern, argvLog := fakeZipalign(t, true)
	if err := uc.alignAPKPackage(context.Background(), modern, in, out, true, true); err != nil {
		t.Fatal(err)
	}
	logged, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(logged), "-P 16 4") {
		t.Errorf("modern tool argv = %q, want -P 16 4", logged)
	}
}

func TestPreflightPageAlignmentInput(t *testing.T) {
	dir := t.TempDir()
	libPath := filepath.Join(dir, "libx.so")
	if err := os.WriteFile(libPath, unalignedELF(), 0o644); err != nil {
		t.Fatal(err)
	}
	env := &buildEnvironment{aarLibs: []*aarLibrary{{JNIDir: dir}}}
	// jniEntries walks <abi>/*.so under JNIDir.
	abiDir := filepath.Join(dir, "arm64-v8a")
	if err := os.MkdirAll(abiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(libPath, filepath.Join(abiDir, "libx.so")); err != nil {
		t.Fatal(err)
	}
	uc := &BuildProjectUseCase{cfg: &config.Config{}}

	release35 := &entity.Project{TargetSDK: 36}
	if err := uc.preflightPageAlignmentInput(context.Background(), release35,
		BuildInput{Targets: []entity.BuildTarget{entity.BuildTargetAAB}}, env); err == nil ||
		!strings.Contains(err.Error(), "lib/arm64-v8a/libx.so") {
		t.Errorf("release target 36 unaligned ELF: err=%v, want named failure", err)
	}
	// Debug and older targets warn instead of failing.
	if err := uc.preflightPageAlignmentInput(context.Background(), release35,
		BuildInput{Debug: true, Targets: []entity.BuildTarget{entity.BuildTargetAAB}}, env); err != nil {
		t.Errorf("debug unaligned ELF should warn only: %v", err)
	}
	old := &entity.Project{TargetSDK: 34}
	if err := uc.preflightPageAlignmentInput(context.Background(), old,
		BuildInput{Targets: []entity.BuildTarget{entity.BuildTargetAAB}}, env); err != nil {
		t.Errorf("target 34 unaligned ELF should warn only: %v", err)
	}
	// No native libraries: no gate at all.
	empty := &buildEnvironment{}
	if err := uc.preflightPageAlignmentInput(context.Background(), release35,
		BuildInput{Targets: []entity.BuildTarget{entity.BuildTargetAPK}}, empty); err != nil {
		t.Errorf("no native libs preflight: %v", err)
	}
}

func TestVerifyAABNativeLibrariesAndConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.aab")
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.CreateHeader(&zip.FileHeader{Name: "base/lib/arm64-v8a/libx.so", Method: zip.Deflate})
	_, _ = f.Write(unalignedELF())
	_ = w.Close()
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	problems, err := verifyAABNativeLibraries(path)
	if err != nil || len(problems) != 1 {
		t.Errorf("aab unaligned ELF: problems=%v err=%v, want 1", problems, err)
	}
	if !strings.Contains(bundleConfig16K, "PAGE_ALIGNMENT_16K") ||
		!strings.Contains(bundleConfig16K, "uncompress_native_libraries") {
		t.Errorf("bundle config does not request 16 KB alignment: %s", bundleConfig16K)
	}

	// bundletool output without the 16 KB request fails the gate;
	// ambiguous or erroring output never passes.
	if runtime.GOOS == "windows" {
		return
	}
	uc := &BuildProjectUseCase{cfg: &config.Config{}}
	for _, tc := range []struct {
		name   string
		script string
		wantOK bool
	}{
		{"16k", "#!/bin/sh\necho 'alignment: PAGE_ALIGNMENT_16K'\n", true},
		{"4k", "#!/bin/sh\necho 'alignment: PAGE_ALIGNMENT_4K'\n", false},
		{"error", "#!/bin/sh\necho boom >&2\nexit 3\n", false},
		{"empty", "#!/bin/sh\nexit 0\n", false},
	} {
		tool := filepath.Join(t.TempDir(), "bundletool")
		if err := os.WriteFile(tool, []byte(tc.script), 0o755); err != nil {
			t.Fatal(err)
		}
		err := uc.verifyBundleConfig16K(context.Background(), tool, path)
		if (err == nil) != tc.wantOK {
			t.Errorf("%s: err=%v, wantOK=%v", tc.name, err, tc.wantOK)
		}
	}
}
