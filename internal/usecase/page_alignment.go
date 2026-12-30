package usecase

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// 16 KB page-size support has two independent halves, and approving
// only one is the false green this file exists to prevent:
//
//   - Packaging: an uncompressed native library in an APK must start
//     on a 16 KB boundary inside the ZIP so the dynamic linker can
//     map it directly. zipalign only learned to do (and check) that
//     with "-P 16" in Android SDK Build-Tools 35.0.0; the older "-p"
//     flag is explicitly 4 KB alignment. An AAB instead asks Play for
//     the same layout through PAGE_ALIGNMENT_16K in its bundle
//     configuration, which bundletool writes from the config JSON
//     this pipeline now passes explicitly.
//   - ELF layout: every PT_LOAD segment of a 64-bit shared library
//     must declare p_align >= 16384, and a PT_GNU_RELRO segment must
//     not leave writable data in the trailing 16 KB page it makes
//     read-only. No packaging tool can repair that; the library has
//     to be rebuilt (NDK r28+ links 16 KB-aligned by default) or
//     updated to a release that was.
//
// Google Play requires both for apps targeting Android 15 (API 35)
// or higher on 64-bit devices. The gate therefore fails a
// distribution build at targetSdk 35+ when either half cannot be
// proven, warns in debug builds and below that target (where the
// requirement does not apply yet), and costs an app without native
// libraries nothing: no probe, no extra verification, and the old
// 4 KB alignment path keeps working with an old packaging tool.

const (
	pageAlignment16K    = 16384
	pageAlignmentTarget = 35
)

// nativeLibraryProblem is one proven 16 KB defect, named by package
// entry so the user can find the library that owns it.
type nativeLibraryProblem struct {
	entry  string
	detail string
}

func (p nativeLibraryProblem) String() string {
	return p.entry + ": " + p.detail
}

// nativeEntryABI returns the ABI of a packaged native library entry
// ("lib/<abi>/<name>.so" in an APK, "base/lib/<abi>/<name>.so" in an
// AAB), or "" when the entry is not a native library.
func nativeEntryABI(entry string) string {
	name := strings.TrimPrefix(entry, "base/")
	if !strings.HasPrefix(name, "lib/") || !strings.HasSuffix(name, ".so") {
		return ""
	}
	rest := strings.TrimPrefix(name, "lib/")
	abi, file, ok := strings.Cut(rest, "/")
	if !ok || abi == "" || file == "" || strings.Contains(file, "/") {
		return ""
	}
	return abi
}

func is64BitABI(abi string) bool {
	switch abi {
	case "arm64-v8a", "x86_64", "riscv64":
		return true
	}
	return false
}

// sortedNativeEntries lists the native library entries of a
// jniEntries map in deterministic order.
func sortedNativeEntries(entries map[string]string) []string {
	var names []string
	for name := range entries {
		if nativeEntryABI(name) != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// pageAlignmentRequired reports whether the Play 16 KB requirement
// applies to this build: a distribution build targeting API 35+.
func pageAlignmentRequired(project *entity.Project, debug bool) bool {
	return !debug && project.TargetSDK >= pageAlignmentTarget
}

// checkNativeLibraryELF proves the ELF half for one library. Only
// 64-bit ABIs carry the 16 KB requirement; a 32-bit library is
// checked for being a readable ELF at all, because packaging a
// corrupt native library is never a success either.
func checkNativeLibraryELF(entry string, data []byte) []nativeLibraryProblem {
	abi := nativeEntryABI(entry)
	segments, err := parseELFProgramHeaders(data)
	if err != nil {
		return []nativeLibraryProblem{{entry, "not a readable ELF shared library (" + err.Error() + ")"}}
	}
	if !is64BitABI(abi) {
		return nil
	}
	var problems []nativeLibraryProblem
	loads := 0
	for _, seg := range segments {
		if seg.kind != elfProgramLoad {
			continue
		}
		loads++
		if seg.align < pageAlignment16K {
			problems = append(problems, nativeLibraryProblem{entry,
				fmt.Sprintf("ELF load segment alignment is %d bytes, below the 16384 bytes a 16 KB page device needs; update the library that ships it to a 16 KB-aligned release", seg.align)})
		}
	}
	if loads == 0 {
		problems = append(problems, nativeLibraryProblem{entry, "ELF has no loadable segments"})
	}
	for _, seg := range segments {
		if seg.kind != elfProgramGNURELRO {
			continue
		}
		if relroPageProblem(segments, seg) {
			problems = append(problems, nativeLibraryProblem{entry,
				"ELF RELRO segment ends inside a 16 KB page that still holds writable data; update the library that ships it to a 16 KB-aligned release"})
		}
	}
	return problems
}

// relroPageProblem applies the platform rule: RELRO is compliant
// when its end is 16 KB aligned, or when it occupies the whole
// remainder of its containing load segment so no writable data
// shares the trailing page the linker makes read-only.
func relroPageProblem(segments []elfProgramSegment, relro elfProgramSegment) bool {
	end := relro.vaddr + relro.memSize
	if end%pageAlignment16K == 0 {
		return false
	}
	for _, load := range segments {
		if load.kind != elfProgramLoad {
			continue
		}
		if relro.vaddr >= load.vaddr && end <= load.vaddr+load.memSize {
			return end != load.vaddr+load.memSize
		}
	}
	return true
}

const (
	elfProgramLoad     = 1
	elfProgramGNURELRO = 0x6474e552
)

type elfProgramSegment struct {
	kind    uint32
	vaddr   uint64
	memSize uint64
	align   uint64
}

// parseELFProgramHeaders reads the program headers of a 32- or
// 64-bit ELF in either byte order, with every offset bounds-checked:
// a truncated or hostile library is a named problem, never a panic
// or a silent pass.
func parseELFProgramHeaders(data []byte) ([]elfProgramSegment, error) {
	if len(data) < 16 || data[0] != 0x7f || data[1] != 'E' || data[2] != 'L' || data[3] != 'F' {
		return nil, fmt.Errorf("missing ELF magic")
	}
	class, encoding := data[4], data[5]
	var order binary.ByteOrder
	switch encoding {
	case 1:
		order = binary.LittleEndian
	case 2:
		order = binary.BigEndian
	default:
		return nil, fmt.Errorf("unknown ELF data encoding %d", encoding)
	}
	var phoff uint64
	var phentsize, phnum uint64
	switch class {
	case 1: // 32-bit
		if len(data) < 52 {
			return nil, fmt.Errorf("truncated ELF header")
		}
		phoff = uint64(order.Uint32(data[28:32]))
		phentsize = uint64(order.Uint16(data[42:44]))
		phnum = uint64(order.Uint16(data[44:46]))
	case 2: // 64-bit
		if len(data) < 64 {
			return nil, fmt.Errorf("truncated ELF header")
		}
		phoff = order.Uint64(data[32:40])
		phentsize = uint64(order.Uint16(data[54:56]))
		phnum = uint64(order.Uint16(data[56:58]))
	default:
		return nil, fmt.Errorf("unknown ELF class %d", class)
	}
	if phnum == 0xffff {
		return nil, fmt.Errorf("extended ELF program header count is not supported")
	}
	minEntry := uint64(32)
	if class == 2 {
		minEntry = 56
	}
	if phentsize < minEntry {
		return nil, fmt.Errorf("ELF program header entry size %d is too small", phentsize)
	}
	if phoff > uint64(len(data)) || phnum*phentsize > uint64(len(data))-phoff {
		return nil, fmt.Errorf("ELF program headers run past the end of the file")
	}
	segments := make([]elfProgramSegment, 0, phnum)
	for i := uint64(0); i < phnum; i++ {
		off := phoff + i*phentsize
		entry := data[off : off+phentsize]
		var seg elfProgramSegment
		seg.kind = order.Uint32(entry[0:4])
		if class == 2 {
			seg.vaddr = order.Uint64(entry[16:24])
			seg.memSize = order.Uint64(entry[40:48])
			seg.align = order.Uint64(entry[48:56])
		} else {
			seg.vaddr = uint64(order.Uint32(entry[8:12]))
			seg.memSize = uint64(order.Uint32(entry[20:24]))
			seg.align = uint64(order.Uint32(entry[28:32]))
		}
		segments = append(segments, seg)
	}
	return segments, nil
}

// readNativeZipEntry reads one entry with a hard size cap: a native
// library larger than the cap cannot be verified and is reported,
// never waved through.
func readNativeZipEntry(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 512<<20+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 512<<20 {
		return nil, fmt.Errorf("entry is larger than 512 MB and cannot be verified")
	}
	return data, nil
}

// verifyAPKPageAlignment proves both halves on the artifact itself:
// every native library stored uncompressed starting on a 16 KB ZIP
// boundary, and every 64-bit library ELF-aligned. It returns the
// problems found; an empty result is the only approval.
func verifyAPKPageAlignment(apkPath string) ([]nativeLibraryProblem, error) {
	reader, err := zip.OpenReader(apkPath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	var problems []nativeLibraryProblem
	seen := map[string]bool{}
	for _, f := range reader.File {
		if nativeEntryABI(f.Name) == "" {
			continue
		}
		if seen[f.Name] {
			problems = append(problems, nativeLibraryProblem{f.Name, "duplicate native library entry in the package"})
			continue
		}
		seen[f.Name] = true
		if f.Method != zip.Store {
			problems = append(problems, nativeLibraryProblem{f.Name,
				"native library is compressed in the package, so it cannot be mapped directly from a 16 KB page"})
		} else if offset, err := f.DataOffset(); err != nil {
			problems = append(problems, nativeLibraryProblem{f.Name, "package offset could not be read (" + err.Error() + ")"})
		} else if offset%pageAlignment16K != 0 {
			problems = append(problems, nativeLibraryProblem{f.Name,
				fmt.Sprintf("native library starts at package offset %d, not on a 16384-byte boundary", offset)})
		}
		data, err := readNativeZipEntry(f)
		if err != nil {
			problems = append(problems, nativeLibraryProblem{f.Name, "native library could not be read (" + err.Error() + ")"})
			continue
		}
		problems = append(problems, checkNativeLibraryELF(f.Name, data)...)
	}
	return problems, nil
}

// verifyAABNativeLibraries proves the ELF half inside a bundle. The
// packaging half of an AAB is the PAGE_ALIGNMENT_16K request in its
// bundle configuration, verified separately through bundletool:
// Play generates the APKs, so entry offsets inside the bundle
// itself prove nothing.
func verifyAABNativeLibraries(aabPath string) ([]nativeLibraryProblem, error) {
	reader, err := zip.OpenReader(aabPath)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	var problems []nativeLibraryProblem
	seen := map[string]bool{}
	for _, f := range reader.File {
		if nativeEntryABI(f.Name) == "" {
			continue
		}
		if seen[f.Name] {
			problems = append(problems, nativeLibraryProblem{f.Name, "duplicate native library entry in the bundle"})
			continue
		}
		seen[f.Name] = true
		data, err := readNativeZipEntry(f)
		if err != nil {
			problems = append(problems, nativeLibraryProblem{f.Name, "native library could not be read (" + err.Error() + ")"})
			continue
		}
		problems = append(problems, checkNativeLibraryELF(f.Name, data)...)
	}
	return problems, nil
}

// bundleConfig16K is the bundle configuration tamk passes to
// bundletool: native libraries stay uncompressed (the release
// manifest already declares extractNativeLibs=false) and Play is
// asked to align them on 16 KB boundaries in the APKs it generates.
// Without this file bundletool defaults to the legacy request, and
// a bundle whose libraries are perfectly ELF-aligned still produces
// 4 KB-aligned APKs.
const bundleConfig16K = `{
  "optimizations": {
    "uncompress_native_libraries": {
      "enabled": true,
      "alignment": "PAGE_ALIGNMENT_16K"
    }
  }
}
`

// verifyBundleConfig16K asks bundletool itself what alignment the
// bundle requests. A tool that errors, or output that does not name
// PAGE_ALIGNMENT_16K, is a failed verification, never a pass.
func (uc *BuildProjectUseCase) verifyBundleConfig16K(ctx context.Context, bundletoolPath, aabPath string) error {
	args := toolArgv(bundletoolPath)
	args = append(args, "dump", "config", "--bundle", aabPath)
	out, err := uc.executeOutput(exec.CommandContext(ctx, args[0], args[1:]...))
	if err != nil {
		return fmt.Errorf("the app bundle alignment could not be verified: %s", stageCause(out, err))
	}
	if !strings.Contains(string(out), "PAGE_ALIGNMENT_16K") {
		return fmt.Errorf("the app bundle does not request 16 KB native library alignment, so the APKs generated from it would not be approved for 16 KB page devices")
	}
	logger.Debug("Bundle alignment: PAGE_ALIGNMENT_16K")
	return nil
}

// alignmentToolGuidance is the actionable fix for a packaging tool
// without "-P": update it where it came from. The version that
// matters is named, because "update your tools" without the floor
// is how this failure stays invisible.
func alignmentToolGuidance() string {
	if config.IsTermuxEnv() {
		return "update it with 'pkg update && pkg install -y aapt' (Android SDK Build-Tools 35 or newer is required), then build again"
	}
	return "run 'tamk setup' to provision the pinned build tools (Android SDK Build-Tools 35 or newer is required), then build again"
}

// preflightPageAlignmentInput runs before the build cache can
// approve a previous artifact and before the heavy stages: it
// proves the ELF half on the libraries about to be packaged and,
// for an APK target, that the resolved packaging tool can align
// and check 16 KB at all. A distribution build at targetSdk 35+
// fails here; debug and older targets warn and continue.
func (uc *BuildProjectUseCase) preflightPageAlignmentInput(ctx context.Context, project *entity.Project, input BuildInput, env *buildEnvironment) error {
	entries := env.jniEntries()
	names := sortedNativeEntries(entries)
	if len(names) == 0 {
		return nil
	}
	required := pageAlignmentRequired(project, input.Debug)
	var problems []nativeLibraryProblem
	for _, name := range names {
		data, err := os.ReadFile(entries[name]) // #nosec G304 -- extracted library file from the resolved dependency graph
		if err != nil {
			problems = append(problems, nativeLibraryProblem{name, "native library could not be read (" + err.Error() + ")"})
			continue
		}
		problems = append(problems, checkNativeLibraryELF(name, data)...)
	}
	if len(problems) > 0 {
		detail := joinProblems(problems)
		if required {
			return fmt.Errorf("this app cannot be approved for 16 KB page devices: %s", detail)
		}
		logger.Warn("Native libraries are not 16 KB aligned, so this build would not be approved for 16 KB page devices at targetSdk 35 or higher: " + detail)
	}
	wantAPK := len(input.Targets) == 0
	for _, target := range input.Targets {
		if target == entity.BuildTargetAPK {
			wantAPK = true
		}
	}
	if !wantAPK {
		return nil
	}
	zipalignPath, err := uc.tools.Zipalign(ctx)
	if err != nil {
		return err
	}
	if tools.ZipalignSupports16K(ctx, zipalignPath) {
		return nil
	}
	if required {
		return fmt.Errorf("the packaging tool on this device cannot align or verify 16 KB native libraries, so this APK cannot be approved: %s", alignmentToolGuidance())
	}
	logger.Warn("The packaging tool on this device cannot align 16 KB native libraries; this build keeps 4 KB alignment and would not be approved for 16 KB page devices at targetSdk 35 or higher. " + alignmentToolGuidance())
	return nil
}

func joinProblems(problems []nativeLibraryProblem) string {
	parts := make([]string, len(problems))
	for i, p := range problems {
		parts[i] = p.String()
	}
	return strings.Join(parts, "; ")
}

// alignAPKPackage aligns inPath into outPath. With native libraries
// and a capable tool it aligns to 16 KB pages ("-P 16"); without
// native libraries, or below the target where the requirement does
// not apply and the tool is too old, it keeps the legacy 4 KB page
// alignment. The caller verifies the result on the artifact; this
// step alone is never the approval.
func (uc *BuildProjectUseCase) alignAPKPackage(ctx context.Context, zipalignPath, inPath, outPath string, hasNative, required bool) error {
	args := []string{"-f", "-p", "4"}
	if hasNative && tools.ZipalignSupports16K(ctx, zipalignPath) {
		args = []string{"-f", "-P", "16", "4"}
	} else if hasNative && required {
		return fmt.Errorf("the packaging tool on this device cannot align or verify 16 KB native libraries, so this APK cannot be approved: %s", alignmentToolGuidance())
	}
	args = append(args, inPath, outPath)
	if out, err := uc.executeOutput(exec.CommandContext(ctx, zipalignPath, args...)); err != nil {
		return fmt.Errorf("%s", stageCause(out, err))
	}
	return nil
}

// gateAPKPageAlignment verifies the packaged APK and turns problems
// into the build verdict: failure where the requirement applies,
// a plain warning where it does not yet.
func gateAPKPageAlignment(apkPath string, required bool) error {
	problems, err := verifyAPKPageAlignment(apkPath)
	if err != nil {
		return fmt.Errorf("the packaged app could not be verified for 16 KB page alignment: %w", err)
	}
	if len(problems) == 0 {
		return nil
	}
	detail := joinProblems(problems)
	if required {
		return fmt.Errorf("this app cannot be approved for 16 KB page devices: %s", detail)
	}
	logger.Warn("Native libraries are not 16 KB aligned, so this build would not be approved for 16 KB page devices at targetSdk 35 or higher: " + detail)
	return nil
}

// gateAABPageAlignment is gateAPKPageAlignment for a bundle: ELF
// proof inside the bundle plus the bundletool configuration proof.
func (uc *BuildProjectUseCase) gateAABPageAlignment(ctx context.Context, bundletoolPath, aabPath string, required bool) error {
	problems, err := verifyAABNativeLibraries(aabPath)
	if err != nil {
		return fmt.Errorf("the app bundle could not be verified for 16 KB page alignment: %w", err)
	}
	if len(problems) > 0 {
		detail := joinProblems(problems)
		if required {
			return fmt.Errorf("this app cannot be approved for 16 KB page devices: %s", detail)
		}
		logger.Warn("Native libraries are not 16 KB aligned, so this build would not be approved for 16 KB page devices at targetSdk 35 or higher: " + detail)
	}
	if err := uc.verifyBundleConfig16K(ctx, bundletoolPath, aabPath); err != nil {
		if required {
			return err
		}
		logger.Warn(err.Error())
	}
	return nil
}

// WarnIncapableAlignmentTool names an old packaging tool before the
// keystore password is asked. It only warns here: whether the build
// must stop depends on the native libraries the project actually
// packages, which preflightPageAlignmentInput decides once the
// dependency graph is resolved. An app without native libraries
// builds fine with the old tool and is not blocked by this warning.
func (uc *BuildProjectUseCase) WarnIncapableAlignmentTool(ctx context.Context, targets []entity.BuildTarget) {
	wantAPK := len(targets) == 0
	for _, target := range targets {
		if target == entity.BuildTargetAPK {
			wantAPK = true
		}
	}
	if !wantAPK {
		return
	}
	zipalignPath, err := uc.tools.Zipalign(ctx)
	if err != nil {
		return // Missing tools are reported by the preflight itself.
	}
	if !tools.ZipalignSupports16K(ctx, zipalignPath) {
		logger.Warn("The packaging tool on this device is too old to align or verify 16 KB native libraries (version 35 or newer is required). Apps with native libraries targeting Android 15 or higher will stop instead of producing an unapproved APK. " + alignmentToolGuidance())
	}
}

// apkHasNativeLibraries reports whether a packaged APK carries
// native libraries, for pipelines that repackage an existing APK
// instead of building from the dependency graph.
func apkHasNativeLibraries(apkPath string) bool {
	reader, err := zip.OpenReader(apkPath)
	if err != nil {
		return false
	}
	defer reader.Close()
	for _, f := range reader.File {
		if nativeEntryABI(f.Name) != "" {
			return true
		}
	}
	return false
}
