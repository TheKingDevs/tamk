# ⚙️ Guia de Desenvolvimento

> Guia prático de fluxo de trabalho para desenvolver WebApps com T.A.M.K — da configuração ao deployment.

---

## 📋 Índice

- [1. Ambiente de Desenvolvimento](#1-ambiente-de-desenvolvimento)
- [2. Ciclo de Vida de um WebApp](#2-ciclo-de-vida-de-um-webapp)
- [3. Modo Desenvolvimento com HMR](#3-modo-desenvolvimento-com-hmr)
- [4. Debugging](#4-debugging)
- [5. Customização Nativa](#5-customização-nativa)
- [6. Build e Deploy](#6-build-e-deploy)
- [7. CI/CD e Automação](#7-cicd-e-automação)

---

## 1. Ambiente de Desenvolvimento

### Instalação

```bash
bash setup-install.sh
tamk version
```

### Verificação do Ambiente

```bash
tamk setup  # Configura SDK e keystore de debug
```

### Estrutura de um Projeto WebApp

```
MeuWebApp/
├── src/main/assets/     ← Seu conteúdo web
│   ├── index.html
│   ├── css/
│   ├── js/
│   └── images/
├── AndroidManifest.xml  ← Permissões e configurações
├── tamk.config          ← Metadados do projeto
└── secret/              ← Keystore (NÃO versionar)
```

---

## 2. Ciclo de Vida de um WebApp

### Fase 1: Criação

```bash
tamk create
# → Escolha WebApp
# → Nome, versão, autor, keystore
```

### Fase 2: Desenvolvimento

Edite arquivos em `src/main/assets/`:

```bash
cd MeuWebApp
nano src/main/assets/index.html
nano src/main/assets/css/styles.css
nano src/main/assets/js/app.js
```

**Dica:** Frameworks modernos (React, Vue, Angular) podem ser compilados para estático:

```bash
npm run build
cp -r dist/* MeuWebApp/src/main/assets/
```

### Fase 3: Modo Dev (HMR)

```bash
tamk dev
```

### Fase 4: Build de Produção

```bash
tamk build
```

### Fase 5: Instalação

```bash
tamk install
```

---

## 3. Modo Desenvolvimento com HMR

### Iniciar

```bash
cd MeuWebApp
tamk dev
```

### Opções

```bash
tamk dev -V              # Logs detalhados
tamk dev --no-ws         # Preview HTTP puro, sem websocket (refresh manual)
tamk dev -p MeuWebApp    # De qualquer pasta, pelo nome ou caminho
```

### Comportamento por Tipo de Arquivo

| Arquivo | Com página conectada | Sem página conectada |
| :--- | :--- | :--- |
| `styles.css` | stylesheet trocado sem reload (estado preservado) | só log |
| `app.js` | reload da página | só log |
| `index.html`, imagens e demais | reload da página | reempacota o APK de dev (`AssetsOnlyBuild`, re-assinado; senha pedida uma vez no início da sessão) |

Não há push, broadcast nem instalação automática via ADB: o APK de
dev fica na pasta do projeto e você instala com `tamk install`.
Sem APK base o preview funciona; só o reempacotamento espera o
primeiro `tamk build`. Detalhes em [HMR_SYSTEM.md](HMR_SYSTEM.md).

## 4. Debugging

### Console Remoto (Chrome DevTools)

Habilite no `MainActivity.kt`:

```kotlin
WebView.setWebContentsDebuggingEnabled(true)  // Adicione no onCreate()
```

Conecte via USB → `chrome://inspect`

### JavaScript Alerts

```javascript
alert('Valor: ' + minhaVariavel);
```

O `WebChromeClient` configurado exibe alerts nativamente.

### Logs no Logcat

```kotlin
Log.d(TAG, "Mensagem de debug")
```

Visualize com:
```bash
adb logcat -s MainActivity
```

### Status do HMR

O endereço do preview e cada mudança/reempacotamento aparecem no log
do `tamk dev` (a porta pode não ser 8765 se ela estiver ocupada —
abra o endereço mostrado). Não há comandos de teclado na sessão;
encerre com Ctrl+C.

---

## 5. Customização Nativa

### Modificar o WebView

Edite `src/main/kotlin/com/.../MainActivity.kt`:

```kotlin
webView.settings.apply {
    javaScriptEnabled = true
    domStorageEnabled = true
    allowFileAccess = false           // como no template: páginas locais vêm da origem virtual https://appassets.invalid/
    allowContentAccess = false        // Segurança
    cacheMode = WebSettings.LOAD_DEFAULT
    setSupportZoom(true)
    builtInZoomControls = true
    displayZoomControls = false
}
```

### Adicionar Interface Nativa-JS

```kotlin
class WebAppInterface(private val context: Context) {
    @JavascriptInterface
    fun getDeviceInfo(): String {
        return "Android ${Build.VERSION.RELEASE}"
    }
}

webView.addJavascriptInterface(WebAppInterface(this), "Android")
```

No JavaScript:
```javascript
console.log(Android.getDeviceInfo());
```

### BroadcastReceiver de refresh (não é um caminho manual)

O template inclui um `BroadcastReceiver` para
`<pacote>.ACTION_REFRESH_ASSET` / `<pacote>.ACTION_REFRESH_ALL`,
registrado como **não exportado** no Android 13+ (API 33). Nada no
tamk envia esses broadcasts — não há push nem broadcast via ADB no
modo dev — e um `adb shell am broadcast` manual **não chega** ao
receiver. O refresh do desenvolvimento é o preview local do
`tamk dev` (ver [HMR_SYSTEM.md](HMR_SYSTEM.md)).

---

## 6. Build e Deploy

### Build Completo

```bash
tamk build
```

Flags:
| Flag | Efeito |
| :--- | :--- |
| `-p, --project PASTA` | Builda o projeto da pasta indicada, de fora dela |
| `--password SENHA` | Senha da keystore sem prompt (scripts/CI; prefira o prompt) |
| `-V` | Modo verbose com logs de cada etapa |

### Cache Inteligente

O build é pulado se nada mudou:

```
✨ Nada mudou desde o último build. APK atualizado!
```

Force rebuild limpando o cache:
```bash
rm .build_cache
```

### APK Gerado

| Arquivo | Propósito |
| :--- | :--- |
| `{name}-{version}-release.apk` | APK assinado e alinhado (produção) |
| `{name}-{version}-dev.apk` | APK de desenvolvimento (dev mode) |

### Instalação

```bash
# Via T.A.M.K
tamk install

# Via ADB (se configurado)
adb install -r {name}-{version}-release.apk

# Manual
cp {name}-{version}-release.apk /sdcard/Download/
```

---

## 7. CI/CD e Automação

### Build Automatizado

```bash
tamk build --password "$KEYSTORE_PASS"
```

### Pipeline GitHub Actions (exemplo)

```yaml
- name: Build APK
  run: |
    cd projeto
    tamk build --password "${{ secrets.KEYSTORE_PASS }}"
```

### Requisitos para CI

- Go 1.26+, OpenJDK 21, Kotlin
- Android SDK tools (aapt2, apksigner, d8, zipalign)

---

## 🛡️ Boas Práticas

1. **Keystore**: Uma por projeto, guarde em cofre seguro
2. **Versionamento**: Incremente `tamk.config` antes de cada build
3. **Cache**: Limpe `.build_cache` se houver erros estranhos
4. **Backup**: `index.html.tamk_backup` é criado no modo dev
5. **Teste**: Teste em dispositivo real antes de publicar
6. **Segurança**: Desabilite `allowFileAccess` e `allowContentAccess` em produção se não necessário

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Guia de Desenvolvimento</sub>
</div>
