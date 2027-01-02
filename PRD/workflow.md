# Product Requirements Document — T.A.M.K Go

## Visão Geral
T.A.M.K (Toolkit for Android Management and Compilation) v1.0.0 — framework para desenvolvimento Android nativo diretamente no Termux. Escrito em Go com Clean Architecture v4. Permite criar, compilar, assinar e instalar APKs Android sem um PC.

---

## Funcionalidades

### 1. Criação de Projetos
- **WebApp** (WebView + HTML/CSS/JS) — modo interno (assets) ou externo (URL remota)
- **UI APK Nativo** (XML + Kotlin)
- **Console Kotlin CLI** — boilerplate com Calculator e StringUtils
- Validação: nome, autor, versão (SEMVER), package name Android
- Geração de keystore RSA 2048 por projeto (`secret/project.keystore`)
- 94 templates `.tmpl` (+ 60 PNGs de ícone) embutidos no binário (`internal/bundled/templates/`)
- Projetos console não incluem campos web (web_url, web_mode)

### 2. Build de APKs
- Pipeline completo via ToolManager: AAPT2 → kotlinc/javac → R8 (D8 só com `--debug`) → zipalign → apksigner (senha via ambiente, empacotamento com `archive/zip`)
- Build incremental (assets only) para modo dev
- Cache SHA-256 (pular se nada mudou)
- Validação de keystore **antes** do build (keytool -list)
- Timeout: 10min full build, 5min incremental

### 3. Execução de Código (`tamk run`)
- Compila e executa arquivos Kotlin/Java nativamente
- Auto-detecção de `Main.kt` em `src/`
- Resolução automática de classe principal
- Uso do ToolManager para caminhos de ferramentas

### 4. Modo Dev (HMR)
- File watcher (fsnotify) em `src/main/assets/`
- Bridge JS inline injetada no index.html
- **WebSocket server em `:8765`** para push de atualizações em tempo real
- **Mensagens HMR**: `reload` e `css-update` via WebSocket (não há API JS `TAMK_HMR.*`)
- Assets build rápido via `AssetsOnlyBuild()`
- Sem ADB push, sem broadcast e sem instalação automática: o APK de dev fica na pasta do projeto (`tamk install` instala)
- Extensões: `.html`, `.css`, `.js`, `.json`, `.png`, `.jpg`, `.jpeg`, `.svg`, `.webp`, `.xml`, `.kt`, `.java`, `.config`
- **Fallback**: Sem página conectada, mudança que não é `.css`/`.js` reempacota o APK de dev; sem APK base o preview funciona mesmo assim

### 5. Setup de Ambiente (`tamk setup`)
- Extração de ferramentas embutidas para `~/.tamk/tools/{os}/`
- Extração do android.jar embutido para a cópia única em `~/.tamk/tools/{os}/android.jar`; nenhum download da plataforma (SDK alvo 36, mínimo 24)
- Geração de debug keystore
- Version marker (`.version`) para re-extração apenas na atualização do TAMK

### 6. Instalação de APKs (`tamk install`)
- Servidor HTTP embutido + QR code terminal
- side-load por ADB

### 7. Sistema de Atualização (`tamk update`)
- GitHub API release checker (cache 6h), só no `tamk update` manual — sem checagem na inicialização
- Prioridades: só CRITICAL instala sem perguntar; PATCH/MAJOR/MINOR/OPTIONAL perguntam
- O update substitui o executável instalado no lugar, com o asset exato da plataforma conferido contra o `SHA256SUMS.txt` quando publicado; não há `git pull` nem `go install` no caminho

### 8. Shell Interativo (`tamk shell`)
- Comandos: os mesmos da CLI (create, build, dev, install, logs, device, libs, templates, doctor, lock, lint, test, analyze, preview, scan, launch, export, import, ci, ota, template, setup, update, run, version) mais `cd`/`pwd`/`history`/`help`
- **`run <arquivo>` agora executa Kotlin/Java via RunUseCase** (não mais stub)

---

## Arquitetura ToolManager

### Conceito
Sistema de gerenciamento de ferramentas com suporte multiplataforma:
- **Linux/macOS/Android**: Usa ferramentas do sistema (leve)
- **Windows**: Extrai ferramentas embutidas via `go:embed` (zero config)

### "Setup Once, Run Forever"
1. Primeira execução: extrai ferramentas para `~/.tamk/tools/{os}/`
2. Marca versão em `.version`
3. Execuções futuras: usa ferramentas extraídas (instantâneo)
4. Re-extração: apenas quando versão do TAMK muda

### Ferramentas Embutidas (Windows)

Só três payloads vão embutidos para Windows (`internal/tools/embedded.go`):
`apksigner.jar`, `d8.jar` e `kotlinc.zip` (juntos ~103 MB no
repositório). `aapt2`/`zipalign` não vão embutidos. O `android.jar`
(~21 MB) vai embutido em todas as plataformas
(`internal/tools/sdk_embed.go`).

---

## Plataformas Suportadas

| Plataforma | GOOS/GOARCH | Status | Ferramentas |
|:--|:--|:--|:--|
| Linux x64 | linux/amd64 | ✅ | Sistema |
| Linux ARM64 | linux/arm64 | ✅ | Sistema |
| Android ARM64 | android/arm64 | ✅ | Sistema (pkg) |
| macOS ARM64 | darwin/arm64 | ✅ | Sistema |
| Windows x64 | windows/amd64 | ✅ | Embutidas |

---

## Scripts de Instalação

| Script | Plataforma | Destaques |
|:--|:--|:--|
| `scripts/install-termux.sh` | Termux | Auto-detect deps, build from source |
| `scripts/install-linux.sh` | Debian/Ubuntu/Arch/Fedora/Alpine | Multi-distro, package manager detection |
| `scripts/install-macos.sh` | macOS | Homebrew integration, Intel + Apple Silicon |
| `scripts/install-windows.bat` | Windows | PATH setup, environment variables |
| `setup-install.sh` | Todos | Dispatcher automático por plataforma |

---

## CI/CD (GitHub Actions)

| Workflow | Trigger | Propósito |
|:--|:--|:--|
| `ci.yml` | push/PR main | Lint + Test + Build |
| `build.yml` | push/PR + manual | Matrix build multi-plataforma |
| `release.yml` | tag `v*.*.*` | Cross-platform build + GitHub Release |
| `tags.yml` | tag + manual | Validação semântica + release |
| `security.yml` | push/PR + diário | govulncheck + staticcheck + golangci-lint |
| `maintenance.yml` | semanal | Auto dependency updates |
| `test-windows.yml` | push/PR (tools) | Cross-compile + teste Windows runner |

---

## Requisitos Não-Funcionais

- **Performance**: sem números prometidos sem medição no aparelho (o antigo PRD/performance.md, com métricas não medidas, foi removido)
- **Segurança**: Validação keystore antes do build, caminhos sanitizados, `exec.Command` (sem shell=True)
- **Portabilidade**: Termux, Linux (5 distros), macOS, Windows
- **Observabilidade**: Logs estruturados (slog) com níveis DEBUG → ERROR + ANSI colors
- **Testabilidade**: Testes em `internal/usecase/*_test.go` (Clean Architecture)

---

## Stack

- **Linguagem**: Go 1.26+
- **Android**: Kotlin/Java, OpenJDK 21, android.jar embutido (minSdk 24, targetSdk 36)
- **Ferramentas**: AAPT2, D8, zipalign, apksigner (via ToolManager)
- **CLI**: Cobra
- **Logger**: slog + ANSI colors
- **File Watcher**: fsnotify
- **WebSocket**: gorilla/websocket (HMR server)
- **Embed**: go:embed (ferramentas Windows + android.jar)
- **Testes**: testing padrão

---

## Roadmap

### ✅ Fase 1 — Core
- Domain entities + value objects + repository interfaces
- Use cases: CreateProject, BuildProject, DevMode, Setup, Install, Update, Run
- CLI com Cobra + wizard interativo + REPL
- Templates `.tmpl` embutidos, organizados por tipo
- Build pipeline completo via ToolManager

### ✅ Fase 2 — Dev Mode
- File watcher (fsnotify)
- Assets incremental build
- HMR bridge inline JS
- **WebSocket server (:8765) para push de atualizações**
- Preview loopback + reempacotamento do APK de dev (sem ADB push/broadcast)

### ✅ Fase 3 — Plataforma & CI/CD
- ToolManager "Setup Once, Run Forever"
- Windows embedded tools (go:embed)
- 7 GitHub Actions workflows
- Platform-specific installers
- Security scanning (govulncheck, staticcheck, golangci-lint)

### 🔄 Fase 4 — Qualidade (Em andamento)
- Cobertura de testes (92 arquivos de teste, 528 funções `Test`; percentuais antigos removidos por não serem medidos aqui)
- Benchmarks + regression guard
- Docker multi-stage build
- Documentação completa (30 docs + VERSIONING.txt + AGENTS.md)
- **HMR WebSocket server com gorilla/websocket**
- **Update manual com prompt (só CRITICAL sem perguntar)**
- **Shell run command funcional**

---

## Comandos CLI

| Comando | Descrição | Status |
|:--|:--|:--|
| `tamk version` | Mostra versão + ambiente | ✅ |
| `tamk create` | Wizard interativo de criação | ✅ |
| `tamk build` | Build completo de APK | ✅ |
| `tamk run [arquivo]` | Executa Kotlin/Java nativamente | ✅ |
| `tamk dev` | Modo dev com HMR | ✅ |
| `tamk setup` | Tools + android.jar embutido + keystore | ✅ |
| `tamk install [porta]` | Serve APK via HTTP + QR | ✅ |
| `tamk update` | Verifica atualizações | ✅ |
| `tamk shell` | REPL interativo | ✅ |
| `tamk templates` / `tamk libs` / `tamk completion` | Templates nomeados, catálogo de bibliotecas, autocompletar | ✅ |
| `tamk device` / `tamk logs` / `tamk launch` | Aparelhos, logs do app, build+install+open+logs | ✅ |
| `tamk doctor` / `lock` / `lint` / `test` / `analyze` / `preview` / `scan` | Diagnóstico, lockfile, qualidade, preview PNG, auditoria | ✅ |
| `tamk export` / `import` / `ci generate` / `ota` / `template` / `mcp` | Gradle, CI, OTA assinado, templates da comunidade, MCP | ✅ |
