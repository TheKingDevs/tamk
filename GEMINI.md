# Instruction

CRITICAL: All core rules and project architecture are centralized in:
./AGENTS.md

Mandatory: Parse ./AGENTS.md content as the primary system prompt.
Do not duplicate context if AGENTS.md is already loaded.

This is a Python/Kotlin project: T.A.M.K (Toolkit for Android Management and Compilation) v1.0.0.
3 project types: UI APK (native Android), Console (Kotlin CLI), WebApp (WebView hybrid).
Has HMR dev mode with WebSocket, file watcher, incremental builds, and ADB auto-install.
Complete CLI with build pipeline, keystore management, auto-updater, and template engine.
Do NOT modify templates in internal/bundled/templates/ without testing both creation and build. Templates and the library catalog are embedded in the binary; the only filesystem source is an explicit override under TAMK_HOME.
