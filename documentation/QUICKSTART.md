# 🚀 Quick Start Guide

> This guide takes you from zero to a working WebApp in under 10 minutes.

---

## 📥 Installation

```bash
# 1. Clone the repository
git clone https://github.com/TheKingDevs/tamk.git
cd tamk

# 2. Build the Go binary
make build
# or: go build -o bin/tamk ./cmd/tamk

# 3. (Optional) Install globally
bash setup-install.sh

# 4. Verify installation
bin/tamk version
```

> 💡 The Go binary is compiled to `bin/tamk`. The `setup-install.sh` script configures dependencies, installs the binary globally, and prepares the environment.

**Manual dependencies (if needed):**
```bash
pkg install -y golang openjdk-21 aapt2 aapt git
```

---

## Step 1: Create a WebApp

```bash
tamk create
# non-interactive equivalent:
tamk create --template webLab --name MyWebApp
```

In the wizard, in this order:
1. **Template**: `[4] webLab` (WebApp), or `[6] custom` to pick the
   engine yourself (`[1] simple`, `[2] counter`, `[3] tasker`,
   `[5] console` are the other choices)
2. **Name**: `MyWebApp` (default: the template's app name)
3. **Company**: your name/company (package `com.<company>.<project>`)
4. **Version**: `1.0.0` (default)
5. **Web content** (WebApp): internal (`assets/`) or external (URL)
6. **Keystore password**: create a password (min. 6 chars) and **save it**

---

## Step 2: Add Web Content

```bash
cd MyWebApp
nano src/main/assets/index.html
```

Replace with your HTML or edit the template. Example:

```html
<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>My WebApp</title>
    <style>
        body { font-family: Arial; background: #121212; color: white;
               display: flex; align-items: center; justify-content: center;
               height: 100vh; margin: 0; }
        h1 { font-size: 2.5em; }
        button { padding: 15px 30px; background: #6200EE; color: white;
                 border: none; border-radius: 8px; font-size: 18px; cursor: pointer; }
    </style>
</head>
<body>
    <h1>Hello, World!</h1>
    <button onclick="alert('JS working!')">Click</button>
</body>
</html>
```

---

## Step 3: Build APK

```bash
tamk build
```

The pipeline executes:
1. ✅ Validate keystore password
2. 🔍 Check build cache (SHA-256 hash)
3. 🏗️ Compile resources (aapt2)
4. ☕ Compile Kotlin
5. 📦 Generate DEX (d8)
6. ✍️ Align + sign (zipalign + apksigner, password via environment)

The signed APK lands in the project folder as
`{name}-{version}-release.apk` (its real size is printed by the
build and recorded in `.tamk/build-report.json`; there is no fixed
expected size — it depends on your content and libraries).

---

## Step 4: Install and Test

```bash
tamk install
```

By default this serves a download page with a QR code on your local
network: scan it with the phone, download the APK and confirm the
installation there — nothing installs automatically. With a device
connected (`tamk device --connect`), `tamk install --adb` installs
straight to it instead.

---

## Step 5: Development with HMR

```bash
# In the project directory
tamk dev
```

Edit files in `src/main/assets/` and see changes in real time.

Open the preview address printed in the log
(`http://127.0.0.1:8765/`, or the free port chosen) and edit
`src/main/assets/`:

| File | Behavior |
| :--- | :--- |
| `css/styles.css` | Stylesheet swapped in connected pages, no reload |
| `js/app.js` | Connected pages reload |
| `index.html` and other files | Connected pages reload; with no page connected, the dev APK is repackaged and re-signed in the project folder |

There is no ADB push/broadcast/auto-install and no keyboard
commands in the session: install the dev APK with `tamk install`
when you want it on the phone, and stop the session with Ctrl+C.
`tamk dev --no-ws` is the plain-HTTP preview (manual refresh, no
bridge injected). See [HMR_SYSTEM.md](HMR_SYSTEM.md).

---

## 🎯 Next Steps

| Action | Description |
| :--- | :--- |
| 🎨 **Use React/Vue** | Compile to static and copy to `assets/` |
| 🖼️ **Customize icon** | Replace the generated launcher icons under `res/drawable/` (external WebApps: `--icon site\|local` at creation) |
| 📄 **Remote URL** | Create project with external URL mode |
| 🔄 **Update** | `tamk update` to check for new versions |
| ❓ **Help** | Check the [FAQ](FAQ.md) |

---

## 📚 Related Documentation

| Document | Description |
| :--- | :--- |
| [🏗️ ARCHITECTURE.md](ARCHITECTURE.md) | How T.A.M.K works internally |
| [⚙️ DEV_GUIDE.md](DEV_GUIDE.md) | Complete development guide |
| [🔥 HMR_SYSTEM.md](HMR_SYSTEM.md) | Advanced Hot Module Replacement |
| [📋 API_COMPONENTS.md](API_COMPONENTS.md) | API reference |
| [❓ FAQ.md](FAQ.md) | Frequently asked questions |

---

<div align="center">
  <sub>Made with ❤️ by @mrx_dev</sub>
</div>
