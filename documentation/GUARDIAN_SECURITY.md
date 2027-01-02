# T.A.M.K Guardian Security System

> **T.A.M.K (Toolkit for Android Management and Compilation)** — Security documentation for APK protection

---

## Table of Contents

1. [Overview](#overview)
2. [Architecture](#architecture)
3. [Security Layers](#security-layers)
4. [Usage](#usage)
5. [Configuration](#configuration)
6. [Asset Encryption](#asset-encryption)
7. [Security Classes](#security-classes)
8. [Threat Detection](#threat-detection)
9. [Best Practices](#best-practices)
10. [Limitations](#limitations)

---

## Overview

`tamk build --guardian` injects the Guardian Kotlin sources into
the project sources for that build and compiles them in. Guardian
is a **library the app must initialize itself** — tamk does not
insert the initialization calls, and nothing runs automatically.
Plainly: **a `--guardian` build whose app never calls
`GuardianBridge.initialize(context)` / `RASPSecurityModule.start(...)`
has no runtime protection at all** — no automatic anti-debug,
anti-root, anti-Frida, anti-emulator or RASP. There are no
security levels (no none/basic/standard/maximum) and no per-check
toggles: the injected module always carries the full check set,
and every check runs only when your code calls it.

### What the injected library offers (when your app calls it)

- **Anti-Debug**: Detects debugger attachment via multiple methods
- **Anti-Root**: Identifies rooted devices and root management apps
- **Anti-Frida**: Detects Frida hooking framework and similar tools
- **Anti-Emulator**: Identifies virtual/emulated environments
- **RASP**: Runtime Application Self-Protection with periodic checks, after your app starts it

Asset encryption is **not** a Guardian capability (see
[Asset Encryption](#asset-encryption) below).

### Architecture Decision

T.A.M.K uses **direct kotlinc compilation** (no Gradle), which means:
- ✅ R8 full-mode obfuscation, shrinking and runtime signature check on every distribution build (see SECURITY_HARDENING.md)
- ❌ NDK/native code compilation not supported
- ✅ Pure Kotlin security checks (reversible but layered)
- ✅ WebApp asset encryption in distribution builds (not a Guardian feature; happens with or without `--guardian`)
- ✅ Template-based injection at build time (sources only — your app initializes them)

---

## Architecture

```
┌─────────────────────────────────────────────────────────────┐
│  GUARDIAN SECURITY ARCHITECTURE                              │
├─────────────────────────────────────────────────────────────┤
│                                                             │
│  ┌─────────────────┐    ┌─────────────────┐                │
│  │  tamk build     │───▶│  Go Build       │                │
│  │  --guardian     │    │  Pipeline       │                │
│  └─────────────────┘    └────────┬────────┘                │
│                                  │                          │
│                    ┌─────────────┴─────────────┐            │
│                    │                           │            │
│                    ▼                           ▼            │
│                    ┌─────────────────────────┐               │
│                    │  Template Injection     │               │
│                    │  (Kotlin sources)       │               │
│                    │                         │               │
│                    │  - GuardianBridge.kt    │               │
│                    │  - RASPSecurityModule.kt│               │
│                    │  - CertificatePinner.kt │               │
│                    │  - IntegrityVerifier.kt │               │
│                    │  - StringObfuscator.kt  │               │
│                    │  (app must initialize)  │               │
│                    └─────────────────────────┘               │
│                                                             │
│  ┌─────────────────────────────────────────────────────┐   │
│  │  Runtime Protection (Kotlin)                        │   │
│  │                                                     │   │
│  │  GuardianBridge:                                    │   │
│  │    - isDebuggerAttached()                          │   │
│  │    - isDeviceRooted()                              │   │
│  │    - detectFrida()                                 │   │
│  │    - isEmulator()                                  │   │
│  │    - verifyAppSignature()                          │   │
│  │    - verifyDexIntegrity()                          │   │
│  │                                                     │   │
│  │  RASPSecurityModule:                                │   │
│  │    - Periodic security checks                      │   │
│  │    - Threat callback system                        │   │
│  │    - Lifecycle management                          │   │
│  └─────────────────────────────────────────────────────┘   │
│                                                             │
└─────────────────────────────────────────────────────────────┘
```

---

## Security Layers

### Layer 1: Anti-Debug Detection

**Purpose**: Detect if the app is being debugged or analyzed.

| Method | Description | Difficulty to Bypass |
|--------|-------------|---------------------|
| `Debug.isDebuggerConnected()` | Android API check | Easy (hookable) |
| TracerPid check | Reads `/proc/self/status` | Medium |
| Timing anomaly detection | Multiple CPU-bound checks with std dev analysis | Hard |
| System property check | `ro.debuggable` and `ro.secure` props | Medium |
| JDWP thread detection | Checks for Java Debug Wire Protocol threads | Hard |

**Timing Anomaly Detection**:
```kotlin
// Performs 5 rounds of CPU-intensive calculations
// Calculates standard deviation of timings
// High std dev (>5ms) indicates timing manipulation
// Any single timing >50ms is suspicious
```

### Layer 2: Anti-Root Detection

**Purpose**: Identify rooted devices and root management apps.

| Layer | Check | Description |
|-------|-------|-------------|
| 1 | File paths | Checks 18+ common root file locations |
| 2 | /data/data access | Tests if app can read other apps' data |
| 3 | Root apps | Scans for Magisk, SuperSU, etc. via `pm list packages` |
| 4 | Magisk Hide | Checks Magisk module directories |

**Root Indicators Checked**:
- `/system/bin/su`, `/system/xbin/su`, `/sbin/su`
- `/data/adb/magisk`, `/sbin/.magisk`
- `/system/app/Superuser.apk`, `/system/app/Kinguser.apk`
- `/system/bin/busybox`, `/system/etc/init.d`
- And more...

### Layer 3: Anti-Frida Detection

**Purpose**: Detect Frida hooking framework and similar tools.

| Method | Description |
|--------|-------------|
| Process scan | `ps | grep frida` |
| Maps analysis | Checks `/proc/self/maps` for frida/gadget/xposed |
| Port scanning | Scans ports 27042-27050 (Frida defaults) |
| TCP table | Checks `/proc/net/tcp` for hex port patterns |
| File detection | Checks `/data/local/tmp/frida-server` |

**Frida Indicators**:
- Library names: `frida`, `gadget`, `linjector`, `xposed`, `substrate`
- Ports: 27042, 27043, 27046-27050
- Files: `frida-server`, `re.frida.server`

### Layer 4: Anti-Emulator Detection

**Purpose**: Identify virtual/emulated environments.

| Check | Description |
|-------|-------------|
| Build properties | MODEL, PRODUCT, HARDWARE, BRAND, MANUFACTURER |
| Emulator files | `/dev/socket/qemud`, `/dev/qemu_pipe`, etc. |
| QEMU property | `Build.QEMU_EMU` field |
| CPU info | `/proc/cpuinfo` for "qemu" or "virtual" |

**Emulator Indicators**:
- Properties: `goldfish`, `ranchu`, `generic`, `sdk_gphone`, `emulator`
- Files: `qemud`, `qemu_pipe`, `qemu-props`
- CPU: QEMU or virtual CPU features

---

## Usage

### Build with Guardian sources injected

Building with `--guardian` only injects and compiles the sources.
Your app must initialize them (see
[RASPSecurityModule.kt](#raspsecuritymodulekt) usage below);
without that wiring there is no protection to verify.

```bash
# Build with the Guardian sources injected (app must initialize them)
tamk build --guardian

# Verbose output to see security steps
tamk build --guardian -V
```

### Build Output

```
[STEP] Applying extra protection...
[STEP] Compiling resources (AAPT2)...
[STEP] Linking resources (AAPT2)...
[DEBUG] Security templates injected dir=...
[STEP] Compiling Kotlin sources...
[STEP] Converting to DEX (R8 full mode: shrink, optimize, obfuscate)...
[STEP] Packaging DEX into APK...
[STEP] Aligning (zipalign)...
[STEP] Signing APK...
[ OK ] Build completed
```

### Verify Security Features

```bash
# Decompile APK
jadx -d decompiled app.apk

# Check for security classes
find decompiled -name "*.java" | grep -E "(Guardian|RASP)"

# Check for API key exposure
grep -r "api_key\|secret\|password" decompiled/
```

---

## Configuration

Guardian is switched on per build, not in `tamk.config`: pass
`--guardian` to `tamk build`, or set `"guardian": true` in a build
profile. There is no `security` section in `tamk.config` — an older
config that still carries one loads unchanged and the next save
drops it, because no consumer ever read it. The injected module
always carries the full check set (anti-debug, anti-root,
anti-frida, anti-emulator, integrity and RASP); there are no
per-check toggles or levels to configure.

---

## Asset Encryption

Guardian does **not** encrypt `src/main/assets/**` for ui_apk/console
projects. An earlier version overwrote those source files in place
with AES-256-GCM ciphertext, and no runtime in the shipped app could
decrypt them back: the sources were destroyed and the packaged
assets unreadable. Encrypting only a staging copy would still ship
assets nothing can read, so the feature stays off until a runtime
decryptor exists for these project types; a `--guardian` build with
assets says so in the log instead of claiming protection it does
not provide.

The one asset encryption that does ship is WebApp local assets in a
distribution build: the release pipeline encrypts a staged copy
(AES-256-GCM, opaque names) and the WebApp runtime decrypts it.
Project sources are never modified.

---

## Security Classes

### GuardianBridge.kt

**Location**: `internal/bundled/templates/security/kotlin/GuardianBridge.kt.tmpl` (embedded; optional override in `~/.tamk/templates/security/kotlin/`)

**Package**: `{{PACKAGE}}.security`

**Methods**:

| Method | Return | Description |
|--------|--------|-------------|
| `initialize(context)` | `Unit` | Initializes security module |
| `isDebuggerAttached()` | `Boolean` | Detects debugger |
| `isDeviceRooted()` | `Boolean` | Detects root |
| `detectFrida()` | `Boolean` | Detects Frida |
| `isEmulator()` | `Boolean` | Detects emulator |
| `verifyAppSignature(context, hash)` | `Boolean` | Verifies APK signature |
| `verifyDexIntegrity(context, hash)` | `Boolean` | Verifies DEX integrity |
| `performSecurityCheck(context)` | `SecurityThreat?` | Runs all checks |
| `getObfuscatedString(parts, xorKey)` | `String` | Deobfuscates strings |

**SecurityThreat Enum**:

```kotlin
enum class SecurityThreat {
    DEBUGGER,   // Critical - immediate response
    FRIDA,      // Critical - immediate response
    ROOT,       // High - degraded functionality
    EMULATOR,   // Medium - limited features
    TAMPERED    // Critical - integrity violation
}
```

### RASPSecurityModule.kt

**Location**: `internal/bundled/templates/security/kotlin/RASPSecurityModule.kt.tmpl` (embedded)

**Package**: `{{PACKAGE}}.security`

**Methods**:

| Method | Description |
|--------|-------------|
| `start(context, intervalMs, onThreat)` | Starts RASP protection |
| `stop()` | Stops RASP protection |
| `onResume()` | Resumes checks (call in Activity) |
| `onPause()` | Pauses checks (call in Activity) |

**Usage in Activity**:

```kotlin
class MainActivity : Activity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        
        RASPSecurityModule.start(this, 5000L) { threat ->
            when (threat) {
                GuardianBridge.SecurityThreat.DEBUGGER -> finish()
                GuardianBridge.SecurityThreat.FRIDA -> finish()
                GuardianBridge.SecurityThreat.ROOT -> {
                    // Disable sensitive features
                }
                GuardianBridge.SecurityThreat.EMULATOR -> {
                    // Show warning
                }
                GuardianBridge.SecurityThreat.TAMPERED -> finish()
            }
        }
    }
    
    override fun onResume() {
        super.onResume()
        RASPSecurityModule.onResume()
    }
    
    override fun onPause() {
        super.onPause()
        RASPSecurityModule.onPause()
    }
}
```

---

## Threat Detection

### Detection Matrix

| Threat | Detection Methods | Response |
|--------|-------------------|----------|
| Debugger | API, TracerPid, Timing, Props, JDWP | Critical: Exit |
| Frida | Process, Maps, Ports, TCP, Files | Critical: Exit |
| Root | Files, /data/data, Apps, Magisk | High: Degrade |
| Emulator | Props, Files, QEMU, CPU | Medium: Warn |
| Tampered | Signature, DEX hash | Critical: Exit |

### Response Strategies

```kotlin
// Option 1: Immediate exit
android.os.Process.killProcess(android.os.Process.myPid())

// Option 2: Delayed exit (harder to debug)
Thread {
    Thread.sleep((1000..5000).random().toLong())
    android.os.Process.killProcess(android.os.Process.myPid())
}.start()

// Option 3: Degraded functionality
fun onSecurityThreat(threat: SecurityThreat) {
    when (threat) {
        SecurityThreat.ROOT -> {
            // Disable payment features
            // Disable sensitive data access
        }
        SecurityThreat.EMULATOR -> {
            // Show warning message
            // Limit functionality
        }
        else -> finish()
    }
}
```

---

## Best Practices

### 1. Always Use --guardian for Production

```bash
# Development
tamk build

# Production: inject Guardian AND initialize it in the app
tamk build --guardian
```

### 2. Protect Sensitive Data

- Never hardcode API keys in source code
- Guardian does not encrypt ui_apk/console assets (see Asset
  Encryption above): do not put secrets in assets expecting
  encryption — keep secrets server-side or in the Android Keystore

### 3. Implement Proper Response

```kotlin
// Don't show clear error messages
// ❌ "Security violation detected: debugger"
// ✅ Silent exit or degraded functionality

// Don't reveal security implementation
// ❌ Log: "GuardianBridge.isDebuggerAttached() returned true"
// ✅ Silent response
```

### 4. Test Security Features

```bash
# Test with Frida attached
frida-server &
tamk build --guardian
# Should detect Frida

# Test on rooted device
tamk build --guardian
# Should detect root

# Test with debugger
tamk build --guardian
# Should detect debugger
```

### 5. Layer Your Security

- Use `--guardian` flag for build-time protection
- Implement RASP for runtime protection
- Add certificate pinning for network security
- Use server-side validation for critical operations

---

## Limitations

### What Guardian CAN Do

- ✅ Detect common debugging tools
- ✅ Detect rooted devices
- ✅ Detect Frida and similar frameworks
- ✅ Detect emulators
- ✅ Verify app integrity
- ✅ Provide runtime checks — only in an app that initializes it

Guardian does **not** encrypt ui_apk/console assets, and provides
no protection at all in an app that never initializes it.

### What Guardian CANNOT Do

- ❌ Prevent all reverse engineering (determined attackers)
- ❌ Protect against custom ROMs
- ❌ Prevent memory dumps on rooted devices
- ❌ Replace server-side security validation
- ❌ Guarantee 100% tamper resistance

### Security Philosophy

> **"Security is about making attacks expensive, not impossible."**

The Guardian system adds multiple layers of protection that:
1. Increase the time and skill required for attacks
2. Deter casual tampering attempts
3. Provide detection and response capabilities
4. Protect sensitive data at rest and in transit

For maximum security, always combine:
- Client-side protection (Guardian)
- Server-side validation
- Secure communication (TLS)
- Regular security audits

---

## File Structure

```
internal/bundled/templates/security/
└── kotlin/
    ├── GuardianBridge.kt.tmpl      # Main security class
    ├── RASPSecurityModule.kt.tmpl  # Runtime protection
    ├── CertificatePinner.kt.tmpl
    ├── IntegrityVerifier.kt.tmpl
    └── StringObfuscator.kt.tmpl

internal/usecase/project_build.go   # Guardian build integration
```

---

## Changelog

### v1.0.0 (2026-06-21)

- Initial Guardian security system implementation
- Kotlin-based security checks (no NDK required)
- AES-256-GCM asset encryption was claimed here; it never shipped for ui_apk/console (see Asset Encryption)
- `--guardian` CLI flag
- (Historical note: early docs described none/basic/standard/maximum levels; they never existed in code and were removed from this page.)
- RASP module with periodic checks
- Anti-debug, anti-root, anti-frida, anti-emulator detection
- Timing anomaly detection
- Signature and DEX integrity verification

---

<div align="center">
  <sub><strong>T.A.M.K Guardian Security v1.0</strong></sub><br>
  <sub>Toolkit for Android Management and Compilation — Security Documentation</sub>
</div>
