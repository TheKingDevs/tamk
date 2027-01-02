# T.A.M.K — Toolkit for Android Management and Compilation

> ## Beta experimental (Gecko) — v2.0.0-beta.6 publicada; branch à frente, sem release nova
>
> **Esta branch (`beta`) é a versão experimental do tamk migrada
> para a linguagem Gecko, publicada como prerelease. Ela não é a
> versão oficial e não a substitui:** a oficial, suportada, continua
> sendo a implementação em Go na branch `main`. Toda superfície do
> binário beta se anuncia `(experimental)`. Mantenha o binário
> oficial instalado ao lado e teste a beta com outro nome
> (ex.: `tamk-beta`).
>
> **Baixar pronto (recomendado):**
> [prerelease v2.0.0-beta.6](https://github.com/TheKingDevs/tamk/releases/tag/v2.0.0-beta.6)
> — binários `tamk-linux-amd64`, `tamk-linux-arm64`,
> `tamk-android-arm64` (Termux), `tamk-darwin-arm64` e
> `tamk-windows-amd64.exe`, autossuficientes (templates e catálogo
> embutidos, sem precisar de Go nem da toolchain Gecko). Confira o
> download contra o `SHA256SUMS.txt` da prerelease antes de rodar.
> No Termux:
>
> ```bash
> chmod +x tamk-android-arm64
> ./tamk-android-arm64 version
> ```
>
> **Estado da branch:** a prerelease publicada mais recente é a
> **v2.0.0-beta.6**. A branch `beta` já está à frente dela, **sem
> release nova publicada**: o template Java virou `tasker` (app
> Tasker, com modo de edição, ícone e seletor de cor; `taker` e
> `javaLab` seguem como aliases depreciados só na criação), o
> seletor de tema do Tasker foi corrigido, o bloco `security` morto
> e campos de projeto só-de-escrita saíram, e no Linux os filhos
> que executam código ou parseiam pacote não confiável rodam sob
> confinamento Landlock de filesystem (deep scan jadx/apktool, a
> sonda do binário de update antes de instalar e a JVM do
> `tamk test`: leitura do necessário, escrita só no scratch, TCP
> clássico recusado — os direitos TCP do Landlock **não** cobrem
> MPTCP, e onde o Landlock não existe o processo roda sem
> confinamento, nomeado no log/relatório, nunca em silêncio).
> Quem baixa a beta.6 **não** recebe isso ainda; só clonando e
> buildando a branch.
>
> **Clonar e buildar do código** (exige a toolchain Gecko, `gecko`
> e `gpm`, no PATH):
>
> ```bash
> git clone -b beta https://github.com/TheKingDevs/tamk
> cd tamk/gecko
> gpm install
> gecko test
> gecko build -o tamk-beta .
> ./tamk-beta version
> ```
>
> **O que mudou e por quê:** o programa inteiro foi migrado de Go
> para Gecko, fatia a fatia (11 fatias: domínio, assets embutidos,
> configuração, logger/progresso, download, watcher/HMR,
> ferramentas, casos de uso e a linha de comando completa), para
> provar a linguagem Gecko num produto real sem apostar a versão
> oficial nela. A superfície é a mesma da oficial — create (wizard
> e flags, inclusive template da comunidade
> `author/name@version`), build (debug, release e AAB assinados e
> verificados, `--profile`/`--locked`/`--report-json`), dev,
> install, device, libs, setup, run, shell, completions, update e
> os comandos novos doctor, lock, lint, test, analyze, launch,
> export, import, ci generate, ota e template, com a senha da
> keystore também por `TAMK_KEYSTORE_PASSWORD`. A beta.3 somou o
> servidor MCP para clientes de IA (`tamk mcp`, 21 ferramentas
> confinadas ao workspace, senha só pelo ambiente), o preview em
> PNG sem instalar (`tamk preview`: WebApp fiel via Chromium
> headless, Compose fiel via Android CLI quando instalada, XML e
> console em wireframe aproximado rotulado) e o scan de segurança
> completo (`tamk scan`, com deep scan via jadx/apktool pinados
> por `tamk setup --scan-tools`). A beta.4 corrige o que a
> validação da beta.3 no Termux real (opencode dirigindo o MCP
> como usuário comum) encontrou: a listagem de previews sonda o
> motor realmente disponível e promete só a fidelidade que a
> geração entrega, WebApp interno sem Chromium gera wireframe
> aproximado rotulado em vez de erro (externo sem navegador é
> `unavailable`, sem imagem inventada), o rodapé do wireframe
> entra inteiro na imagem, a documentação MCP mostra a
> configuração do opencode provada no aparelho e o
> `tamk update` respeita o canal — quem já está em beta atualiza
> para beta mais nova, quem está no estável nunca é empurrado
> para prerelease, sem downgrade nem reinstalação. A beta.5
> soma o Java como linguagem de projeto de primeira classe
> (template Java então chamado `javaLab`/`taker` — o nome
> `tasker` é posterior à beta.6 e ainda não publicado —,
> `--language kotlin|java|mixed`, projeto
> só Java sem compilador Kotlin e sem kotlin-stdlib no APK;
> referência em `documentation/JAVA.md`) e o gate duro de
> alinhamento de 16 KB: build de distribuição mirando
> Android 15+ com biblioteca nativa alinha e verifica as duas
> metades da exigência da Play, e ferramenta antiga sem a
> flag reprova nomeando o conserto em vez de aprovar em
> silêncio. A beta.6 é buildada com a toolchain Gecko
> master `6c45553` avaliada contra a suíte completa
> (confinamento de rede do `gpm`/driver, verificação de
> transparência do banco de checksums e o fix de
> `crypto/tls` contra cross-signature em sessão cacheada)
> e corrige o `tamk update` em build de desenvolvimento
> com carimbo git-describe (ex.: `1.0.0-177-g06f745c`): o
> canal vem da tag base, e sem release estável publicada o
> comando diz isso nomeando a prerelease só como download
> manual, em vez de falhar ao ler a própria versão.
>
> **O que funciona (provado):** 646 testes da suíte Gecko (medidos no HEAD da branch em 2027-01-02; a beta.6 publicada também tinha 646), jornada MCP completa (criar, buildar assinado, analisar, preview em PNG e deep scan com as cópias pinadas, inclusive decodificação de recursos do apktool com o `aapt2` nativo no Termux/arm64); no
> Termux de um aparelho Android real, varredura exaustiva de todos
> os comandos e subcomandos, criação de projeto de cada família de
> template e builds release assinados dos templates `simple`,
> `counter` (Compose) e `webLab`, com logs limpos e a senha da
> keystore só em asteriscos.
>
> **O que ainda está pendente, sem rodeio:**
>
> - **Concorrência provada por comportamento, sem race detector:**
>   a toolchain Gecko ainda não tem equivalente ao race detector do
>   Go. O dono aceitou esse risco explicitamente em 2026-12-21 só
>   para esta prerelease experimental; a oficial em Go segue sendo
>   a linha verificada por race detector e a suportada.
> - **Windows e macOS:** binários cross-compilados, ainda não
>   executados em Windows/macOS reais. Linux e Android/Termux são
>   provados em sistemas reais.
> - **Preview fiel** exige o motor instalado (Chromium headless
>   para WebApp, Android CLI para Compose); sem ele, e para
>   XML/console, o preview é wireframe aproximado rotulado, e a
>   listagem avisa isso antes com o passo de setup.
> - **Play internal** é só workflow gerado, nunca executado contra
>   a Play; **NDK/C/C++** e **câmera/arquivos/biometria** no
>   WebApp ficaram fora; o build real do projeto Gradle exportado
>   e macOS/Docker ainda não têm prova em sistema real.
> - **`tamk update`** respeita o canal e nunca oferece downgrade
>   nem reinstalação; mas binário já publicado antes da correção
>   (beta.2/beta.3) recusa alvo prerelease, então chegar na
>   beta.6 a partir deles é um último download manual — da
>   beta.4 em diante, beta para beta é `tamk update` (a
>   beta.5 publicada atualiza para a beta.6 pelo próprio
>   comando). A beta.6 foi buildada com a toolchain Gecko
>   master `6c45553` de árvore limpa, sem strip, para panic
>   manter nomes de símbolo.
>
> Detalhes, comparativo Go × Gecko medido por fatia e limites:
> [documentation/GECKO_MIGRATION.md](documentation/GECKO_MIGRATION.md)
> e as notas da prerelease em
> [documentation/BETA_RELEASE_NOTES.md](documentation/BETA_RELEASE_NOTES.md).


T.A.M.K (Toolkit for Android Management and Compilation) v1.0.0 — framework de automacao para desenvolvimento Android nativo diretamente no Termux. Escrito em Go com Clean Architecture v4. Permite criar, compilar, assinar e instalar APKs Android sem um PC.

<p align="center">
  <img src="assets/images/logo.png" alt="T.A.M.K Logo" width="300">
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Version-1.0.0-blueviolet?style=for-the-badge" alt="Version">
  <img src="https://img.shields.io/badge/Go-1.26-blue?style=for-the-badge&logo=go" alt="Go">
  <img src="https://img.shields.io/badge/License-MIT-green?style=for-the-badge" alt="License">
  <img src="https://img.shields.io/github/actions/workflow/status/TheKingDevs/tamk/ci.yml?style=for-the-badge&label=CI" alt="CI">
  <br>
  <img src="https://img.shields.io/badge/Linux-FCC624?style=for-the-badge&logo=linux&logoColor=black" alt="Linux">
  <img src="https://img.shields.io/badge/Termux-000?style=for-the-badge&logo=terminal&logoColor=white" alt="Termux">
  <img src="https://img.shields.io/badge/macOS-000?style=for-the-badge&logo=apple" alt="macOS">
  <img src="https://img.shields.io/badge/Windows-0078D6?style=for-the-badge&logo=windows" alt="Windows">
  <img src="https://img.shields.io/badge/Docker-2496ED?style=for-the-badge&logo=docker&logoColor=white" alt="Docker">
</p>

---

## Recursos

| Funcionalidade | Descricao |
| :--- | :--- |
| **Templates Nomeados** | `tamk create --template simple\|counter\|tasker\|webLab`: app de notificacoes (XML/Kotlin), contador (Compose), lista de tarefas (XML/Java) e WebApp, com nome padrao e tipo implicito; `tamk templates` lista todos |
| **3 Tipos de Projeto** | UI APK nativo (XML ou Jetpack Compose), Console, WebApp hibrido (WebView); linguagem Kotlin, Java ou mista (`--language kotlin\|java\|mixed`, ver [documentation/JAVA.md](documentation/JAVA.md)) |
| **Jetpack Compose** | `tamk create -t ui_apk --framework compose`: Material3, dependencias AndroidX (AAR) resolvidas do Google Maven/Maven Central com cache local, APK e AAB assinados |
| **WebApp com URL Remota** | Site externo na WebView, barras do sistema no tema da página (edge-to-edge com insets), login Google em Custom Tab e `web_url` do `tamk.config` relida a cada build |
| **Assets Web Protegidos** | WebApp interno: HTML/CSS/JS cifrados (AES-GCM) no build de distribuição, descriptografados em runtime; `--debug` legível |
| **Hot Module Replacement** | Bridge JS inline + file watcher + assets rebuild |
| **Build Incremental** | Atualizacao rapida de assets sem rebuild completo |
| **Assinatura Segura** | Keystore privada por projeto + validacao de senha inline |
| **Build de Distribuicao Endurecido** | Padrao em todo `tamk build`: R8 modo completo (encolhimento, ofuscacao, sem metadados de debug), encolhimento de recursos, manifesto endurecido e verificacao de assinatura em runtime; `--debug` explicito para depurar. Detalhes e limites reais em [documentation/SECURITY_HARDENING.md](documentation/SECURITY_HARDENING.md) |
| **Cache Inteligente** | Build pulado se nada mudou (hash SHA-256) |
| **ADB Integration** | Push de assets e broadcast via ADB |
| **Template Engine** | Arquivos `.tmpl` com placeholders — customizacao sem alterar o nucleo |
| **Sistema de Updates** | Verificacao via GitHub API com niveis de prioridade |
| **Instalacao via QR Code** | Servidor HTTP + QR code no terminal (`tamk install`) |
| **Conexao de Dispositivos** | `tamk device --list` (aparelhos conhecidos com id e estado real), `--connect` (fluxo guiado Wi-Fi separando porta de pareamento e de conexao), `--remove <id>`; USB, emulador, rede local e mesmo aparelho (Termux), com o metodo recomendado por sistema; o aparelho conectado e lembrado para `tamk logs` e `tamk install --adb`, e `--device <id>` funciona nos dois (ver documentation/DEVICE_CONNECTION.md) |
| **Shell Interativo** | REPL com comandos create, build, dev, setup, install, update |

---

## Instalacao

### Pre-requisitos

```bash
pkg update && pkg upgrade
pkg install -y golang openjdk-21 aapt2 aapt git
```

### Instalacao Rapida

O binario e autossuficiente: templates e catalogo de bibliotecas vao
embutidos nele, entao copiar so o executavel para um local global e a
instalacao completa, de qualquer diretorio. O estado do usuario fica
em `~/.tamk`. Detalhes em
[documentation/SELF_CONTAINED_BINARY.md](documentation/SELF_CONTAINED_BINARY.md).

```bash
git clone https://github.com/TheKingDevs/tamk.git
cd tamk
make build-arm
cp bin/tamk-android-arm64 $PREFIX/bin/tamk
chmod +x $PREFIX/bin/tamk
```

Linux/macOS: `~/.local/bin/tamk`. Windows:
`%LocalAppData%\Programs\tamk\tamk.exe`.

### Via Script

```bash
bash setup-install.sh
```

### Verificacao

```bash
tamk version
```

---

## Comandos

| Comando | Descricao |
| :--- | :--- |
| `tamk create` | Assistente interativo de criacao de projeto (template, detalhes, senha) |
| `tamk create --template simple` | Cria pelo template nomeado (`simple`, `counter`, `tasker`, `webLab`), sem perguntas |
| `tamk templates` | Lista os templates nomeados (nome, app padrao, tipo, descricao) |
| `tamk build` | Compila e assina APK (pede a senha da keystore; `-p <projeto>` builda de fora da pasta) |
| `tamk dev [-p projeto]` | Modo desenvolvimento com HMR |
| `tamk setup` | Baixa as ferramentas de build, prepara a plataforma Android embutida e cria a chave de assinatura de debug; `tamk setup --scan-tools` baixa so as ferramentas opcionais do scan profundo (jadx e apktool pinados, cerca de 90 MB juntos; `--force` rebaixa mesmo integros) |
| `tamk install [porta] [-p projeto]` | Instala o APK: pagina QR na rede local (padrao), ou direto no aparelho conectado com `--adb`/`--device id-ou-serial-ou-host:porta`/`--method usb\|wifi\|emulator\|local` |
| `tamk logs [-p projeto]` | Logs do app instalado: so linhas do app por padrao (`--all` alarga para processo + sistema), seguir em tempo real, filtro por nivel/tag, crash com stack (`--source file`, `--device id-ou-serial-ou-host:porta`, `--method usb\|wifi\|emulator\|local`; sem `--device`, usa o aparelho lembrado; ver documentation/APP_LOGS.md) |
| `tamk doctor [--json] [-p projeto]` | Diagnostica a maquina sem alterar nada: ferramentas, versoes, caminhos, disco, memoria, aparelhos e o projeto; exit code honesto para CI |
| `tamk build --profile staging` | Perfis de build no `tamk.config` (development/staging/production): API URL, sufixo de pacote/versao e chave proprios; `--locked` exige o `tamk.lock.json`, `--report-json` imprime o relatorio do build |
| `tamk lock [--check]` | Escreve/verifica o `tamk.lock.json` com SHA-256 das dependencias e ferramentas |
| `tamk lint [--strict] [--json]` | Checa o projeto como escrito (regras do tamk, nao o Android Lint) |
| `tamk test [--json]` | Testes unitarios JVM (JUnit 5) de `src/test/kotlin` e `src/test/java` |
| `tamk analyze <app.apk\|app.aab>` | Inspeciona o pacote: permissoes, componentes, libs nativas, tamanhos, assinatura |
| `tamk preview [-p projeto] [--list] [--screen nome] [-o png]` | Preview da tela em PNG sem instalar o app: WebApp interno e screenshot real (Chromium headless, rede desligada salvo `--allow-network`), Compose `@Preview` e fiel com o motor do Android CLI instalado, XML/Compose sem motor/console viram wireframe aproximado rotulado no resultado e no PNG; `--faithful` recusa a aproximacao e nomeia o setup |
| `tamk scan <app.apk\|app.aab> [--deep] [--json] [-o relatorio.json]` | Scan de seguranca do pacote: componentes exportados, permissoes, deep links, debuggable/backup/cleartext, assinatura, indicadores DEX (bridge WebView, carga dinamica, crypto fraca, TLS, SQL/shell), segredos so por fingerprint, endpoints, ofuscacao e guard, com plano de correcao ordenado; `--deep` usa jadx/apktool instalados (precedencia: caminho explicito, `TAMK_JADX`/`TAMK_APKTOOL`, copia pinada do `tamk setup --scan-tools`, PATH) e reporta os ausentes como pulados nomeando esse comando, sem download silencioso |
| `tamk launch [--device id] [--no-logs]` | Builda, instala, abre o app e segue os logs num comando so |
| `tamk export` / `tamk import <gradle>` | Ponte com Gradle/Android Studio: exporta projeto padrao; importa projeto simples sem executar o Gradle |
| `tamk ci generate [--play-internal]` | Gera workflow do GitHub Actions do projeto (Play interno e experimental, nao executado pelo tamk) |
| `tamk ota keygen\|pack\|verify` | OTA assinado so para assets do WebApp interno |
| `tamk template keygen\|pack\|install\|list` | Templates da comunidade assinados, sem registro central; cria com `tamk create --template autor/nome@versao --name MeuApp` |
| `tamk device` | Aparelhos conhecidos e conexao, uma forma por acao: sem flag mostra o status, `--list` (ids e estados reais), `--connect` (fluxo guiado Wi-Fi com as duas portas, ou `--connect <endereco|id>`, `--connect --method usb|emulator`), `--remove <id>`, e os subcomandos `pair` (codigo so no prompt mascarado; `pair --from-connected` pede o codigo ao aparelho ja conectado, com adb novo, e cai no manual sem ele), `disconnect`, `use`, `methods` (matriz metodo x sistema); metodo nao suportado no sistema informa o recomendado (ver documentation/DEVICE_CONNECTION.md) |
| `tamk mcp [--workspace pasta]` | Servidor MCP (Model Context Protocol) em stdio para clientes de IA: 21 ferramentas tipadas create_app/build_app/analyze_app/preview_app (PNG como conteudo de imagem)/scan_app/list_previews/list_apps/list_templates/install_app/adb_connect/list_devices e outras, confinadas a um workspace, sem senha como argumento (ver documentation/MCP.md) |
| `tamk update` | Verifica atualizacoes via GitHub API |
| `tamk version` | Exibe versao e ambiente |
| `tamk shell` | Shell interativo com os mesmos comandos e flags da CLI (create, build, dev, install, logs, device, libs, templates, doctor, lock, lint, test, analyze, preview, scan, launch, export, import, ci, ota, template) mais `cd`, `pwd`, `history` e `help [topico]` (ex. `help device-use`) |

### Flags Globais

| Flag | Descricao |
| :--- | :--- |
| `-p, --project PASTA` | Pasta do projeto em `build`/`dev`/`install` (nome ou caminho) |
| `--password SENHA` | Senha da keystore (prefira o prompt, que mostra um asterisco por caractere, ou a variavel `TAMK_KEYSTORE_PASSWORD` no CI; a flag aparece no historico e na lista de processos) |
| `-V, --verbose` | Logs detalhados, com nomes e versoes das ferramentas (o log normal mostra so as etapas limpas do build) |

---

## Templates Nomeados

Um template e um ponto de partida pronto: ele implica o tipo do
projeto (e o framework, no UI/APK) e traz um nome padrao de app.
Nao e um tipo novo — build, dev e install funcionam igual ao de um
projeto criado por `--type`, e o `tamk.config` registra o template
de origem. Os tipos continuam existindo para os starters simples
(inclusive o Console, que nao tem template nomeado).

| Template | App padrao | Tipo | O que gera |
| :--- | :--- | :--- | :--- |
| `simple` | `notify` | `ui_apk` (xml) | Laboratorio de notificacoes em XML: tema claro/escuro persistido, permissao `POST_NOTIFICATIONS` (Android 13+, em runtime com explicacao), canais por importancia e todos os estilos (basica editavel, BigText, BigPicture, Inbox, progresso, acoes, resposta direta, agrupada, silenciosa, urgente, agendada) |
| `counter` | `Counter` | `ui_apk` (compose) | Contador de toques em Jetpack Compose |
| `tasker` | `Tasker` | `ui_apk` (xml) · java | Lista de tarefas em Java: XML, persistencia, tema claro/escuro, teste JUnit (ver [documentation/JAVA.md](documentation/JAVA.md)) |
| `webLab` | `WebLab` | `webapp` | WebApp interno (assets/) ou externo (URL remota) |

```bash
tamk templates                     # lista os templates
tamk create --list-templates       # a mesma lista
tamk create --template simple      # cria ./notify
tamk create --template counter --name MeuContador
tamk create --template webLab --web-mode external --url https://example.com
tamk create --template tasker           # cria ./Tasker (XML, Java)
tamk create --name MyApp --type ui_apk --language java   # starter Java por tipo
```

- O nome do template ignora maiusculas/minusculas: `weblab`,
  `WEBLAB` e `webLab` sao o mesmo template; a grafia canonica
  (`webLab`) e a registrada no `tamk.config`.
- O nome padrao so vale quando `--name` nao e informado; nome
  informado sempre vence.
- Com `--template`, `--type`/`--framework`/`--language` podem ser omitidos;
  informar um valor conflitante e erro, nao sobrescrita silenciosa.
- No wizard (`tamk create` sem flags) a primeira etapa e a escolha
  do template (ou `console`/`custom` para os starters por tipo);
  flag e wizard geram o mesmo projeto.
- Os arquivos dos templates vao embutidos no binario e aceitam
  override do usuario em `~/.tamk/templates/<tipo>/...` (o override
  vence), como os demais starters. Detalhes em
  [documentation/TEMPLATES.md](documentation/TEMPLATES.md).

## Tipos de Projeto

### Fluxo de Criacao

```
tamk create
  1. Template:
      [1] simple   → notify (XML, notificacoes)
      [2] counter  → Counter (Compose)
      [3] tasker  → Tasker (XML, Java)
      [4] webLab   → WebLab (WebApp interno/externo)
      [5] console  → CLI Kotlin/Java/mista
      [6] custom   → escolher engine, framework e linguagem
  2. Nome do projeto (padrao: o do template)
  3. Company (empresa responsavel; pacote com.<company>.<projeto>)
  4. Versao (semver)
  5. Framework (custom UI/APK) ou conteudo web (WebApp)
  6. Senha da Keystore (se aplicavel)
```

---

## Pipeline de Build

### Completo (`tamk build`, distribuicao endurecida por padrao)

1. **Validacao** — SDK existe, senha valida (min 6 chars), certificado da keystore lido para a verificacao de assinatura
2. **Hash Check** — SHA-256 dos fontes + modo + assinante vs `.build_cache`
3. **Manifesto endurecido** — merge com bibliotecas + `debuggable=false`, `allowBackup=false`, sem cleartext, regras de backup/rede e provedor de verificacao de assinatura (o manifesto do projeto nao e editado)
4. **AAPT2 Compile/Link** — recursos em formato proto, com regras keep geradas do manifesto/layouts
5. **Kotlin Compile** — `kotlinc src gen/ -cp android.jar -d obj/` sem SMAP/assertions de parametro
6. **R8 DEX (modo completo)** — encolhimento de codigo e de recursos, ofuscacao agressiva, mapping em `build/outputs/mapping/release/` (nunca dentro do pacote), debug info removido do DEX
7. **AAPT2 Optimize** — caminhos de recurso encurtados e nomes colapsados
8. **Zipalign** — `zipalign -f -P 16 4 app.apk app-unsigned.apk` com bibliotecas nativas (alinhamento de paginas de 16 KB verificado no APK assinado e no ELF de cada biblioteca 64-bit; sem bibliotecas nativas, `-f -p 4`)
9. **Assinatura** — `apksigner sign --ks keystore` + conferencia do certificado assinado contra o embutido
10. **Cleanup** — Remove temporarios, salva `.build_cache`

Com `--debug`, o pipeline troca R8 por D8 depuravel, sem ofuscacao nem
verificacao de assinatura, e gera `<app>-<versao>-debug.apk` — so para
o seu aparelho, nunca para distribuir.

### Paralelismo e varios builds ao mesmo tempo

As etapas independentes rodam em paralelo com limite derivado da CPU
e da RAM do aparelho: resolucao e download de bibliotecas, extracao
de AARs, compilacao de recursos das bibliotecas (aapt2), hash dos
fontes e das bibliotecas, copias de arquivos, criptografia dos
assets web e geracao de icones. As ferramentas pesadas (kotlinc, R8)
ja usam todos os nucleos por dentro e tem heap dimensionado pela
RAM, entao rodam uma de cada vez por build.

Entre builds simultaneos vale um governador: no celular, um build
pesado por vez e os outros esperam numa fila justa (ordem de
chegada), com mensagem clara e tempo real de espera — varios
`tamk build` ao mesmo tempo nao travam mais o aparelho disputando
CPU e RAM. Maquinas com mais RAM/nucleos admitem mais builds.
Hash, downloads e build sem mudanca nao esperam na fila. Para forcar
paralelismo mesmo assim: `tamk build --parallel` (ou
`TAMK_FORCE_PARALLEL=1`). Ajustes finos: `TAMK_BUILD_SLOTS=N` (builds
simultaneos admitidos) e `TAMK_JOBS=N` (tamanho dos pools internos,
`1` = totalmente serial).

### Incremental (Dev Mode)

```
AssetsOnlyBuild():
1. Extrai APK existente
2. Remove pasta assets/ antiga
3. Copia src/main/assets/ atual
4. Reempacota + assina → app-dev.apk
```

---

## Modo Dev & HMR

```bash
cd MeuWebApp
tamk dev
```

### Fluxo

```
File Watcher (fsnotify) → Assets Build → ADB Install → WebView
  1. Edita arquivo em assets/
  2. fsnotify detecta mudanca (500ms debounce)
  3. AssetsOnlyBuild() reconstroi APK
  4. ADB instala APK atualizado
  5. Broadcast ACTION_REFRESH para WebView recarregar
```

### Extensoes Monitoradas

`.html`, `.css`, `.js`, `.json`, `.png`, `.jpg`, `.svg`, `.webp`, `.xml`, `.kt`

### Bridge JS Inline

Um WebSocket client e injetado no `index.html` para conectar em `ws://localhost:8765`:

```javascript
(function() {
    var ws = new WebSocket('ws://localhost:8765');
    ws.onmessage = function(e) {
        var msg = JSON.parse(e.data);
        if (msg.type === 'reload') { location.reload(); }
        else if (msg.type === 'css-update') {
            document.querySelectorAll('link[rel="stylesheet"]').forEach(function(link) {
                link.href = link.href.split('?')[0] + '?t=' + Date.now();
            });
        }
    };
})();
```

---

## Sistema de Atualizacoes

| Nivel | Exemplos | Comportamento |
| :--- | :--- | :--- |
| **CRITICAL** | Seguranca, bugs graves | Instalacao automatica |
| **PATCH** | Correcoes menores | Instalacao automatica |
| **MAJOR/MINOR** | Novas funcionalidades | Pergunta ao usuario |
| **OPTIONAL** | Docs, cosmeticos | Notifica apenas |

### Metodos

O update substitui so o executavel instalado, no lugar, com o asset
exato da plataforma conferido contra o `SHA256SUMS.txt` da release
quando publicado; `~/.tamk` nunca e tocado.

---

## Estrutura do Projeto

### WebApp (Interno)

```
MeuWebApp/
├── AndroidManifest.xml
├── tamk.config
├── .gitignore
├── secret/
│   └── project.keystore
├── res/
│   ├── values/strings.xml
│   ├── values/styles.xml
│   ├── drawable/ic_launcher.xml
│   └── xml/network_security_config.xml
├── src/main/
│   ├── assets/
│   │   ├── index.html
│   │   ├── css/styles.css
│   │   ├── js/app.js
│   │   └── .gitignore
│   └── kotlin/com/company/name/
│       └── MainActivity.kt
└── app-final.apk
```

---

## Arquitetura

```
CLI (Cobra) → Use Cases → Domain Entities → Templates → Projeto Gerado
                         ↓
                    Build Pipeline → APK Assinado
```

### Camadas (Clean Architecture v4)

| Camada | Diretorio | Responsabilidade |
| :--- | :--- | :--- |
| **Delivery** | `internal/delivery/cli/` | Cobra commands, wizard, REPL |
| **Use Case** | `internal/usecase/` | Logica de negocio (create, build, dev, etc.) |
| **Domain** | `internal/domain/` | Entities, value objects, repository interfaces |
| **Repository** | `internal/repository/` | Filesystem I/O, GitHub API |
| **Config** | `internal/config/` | Configuracao central |
| **Shared** | `pkg/` | Logger, errors, watcher, qrcode |

---

## Documentacao

| Documento | Descricao |
| :--- | :--- |
| [AGENTS.md](AGENTS.md) | Instrucoes completas para agentes de IA |
| [documentation/ARCHITECTURE.md](documentation/ARCHITECTURE.md) | Arquitetura do sistema |
| [documentation/QUICKSTART.md](documentation/QUICKSTART.md) | Guia rapido |
| [documentation/DEV_GUIDE.md](documentation/DEV_GUIDE.md) | Guia de desenvolvimento |
| [documentation/HMR_SYSTEM.md](documentation/HMR_SYSTEM.md) | Documentacao HMR |
| [documentation/UPDATE_SYSTEM.md](documentation/UPDATE_SYSTEM.md) | Sistema de atualizacoes |
| [documentation/SELF_CONTAINED_BINARY.md](documentation/SELF_CONTAINED_BINARY.md) | Binario autossuficiente, overrides e instalacao global |
| [documentation/MCP.md](documentation/MCP.md) | Servidor MCP para clientes de IA: ferramentas, workspace, seguranca |
| [PRD/workflow.md](PRD/workflow.md) | Product Requirements Document |

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Feito com ❤️ por @mrx_dev</sub>
</div>
