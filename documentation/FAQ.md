# ❓ Perguntas Frequentes (FAQ)

---

## Geral

### O que é o T.A.M.K?

Framework de automação para desenvolver, compilar e assinar APKs Android diretamente no Termux. Suporta UI nativa (XML em Kotlin ou Java, ou Jetpack Compose com Material3), Console (Kotlin, Java ou misto) e WebApps (WebView HTML/CSS/JS). Java é linguagem de primeira classe, com template próprio (`javaLab`); ver [JAVA.md](JAVA.md). Projetos Compose (`tamk create -t ui_apk --framework compose`) baixam as bibliotecas AndroidX na primeira compilacao e reutilizam o cache local depois; o minimo e Android 7 (API 24).

### Quais os requisitos?

Android com Termux, Go 1.26+, OpenJDK 21, Kotlin, aapt2, apksigner, zip, wget. O `setup-install.sh` automatiza tudo.

### Funciona no SmartIDE?

Sim. O instalador detecta SmartIDE e ajusta paths automaticamente.

### Preciso de root?

Não. O T.A.M.K funciona sem root. A instalação de APK usa um servidor HTTP local com QR code para download direto.

---

## WebApps

### O que é um WebApp no T.A.M.K?

App Android que usa WebView para renderizar HTML/CSS/JS dentro de um APK nativo.

### Qual a diferença para um site responsivo?

WebApp é instalado, tem ícone na tela inicial, pode funcionar offline (assets internos) e pode acessar recursos nativos via JavaScriptInterface.

### Posso usar React, Vue ou Angular?

Sim. Compile para estático (`npm run build`) e copie a pasta `dist/` para `src/main/assets/`.

### Acessa câmera, GPS?

Por padrão não. Adicione permissões no `AndroidManifest.xml` e implemente `@JavascriptInterface` no `MainActivity.kt`.

### Funciona offline?

Sim, se o conteúdo estiver em `src/main/assets/`. Para APIs externas, implemente Service Workers ou cache local.

### PWA?

Sim — encapsule um PWA no WebView. Mas ele não será "progressivo" no sentido de instalação via navegador.

---

## Build e Deploy

### O que é uma Keystore?

Arquivo com chave criptográfica para assinar o APK. Sem assinatura, o Android não instala. Perdeu a keystore? Não pode atualizar o app na Play Store.

### Publicar na Google Play?

Sim. Use keystore de release, crie conta no Google Play Console, siga as diretrizes.

### Como atualizar um app publicado?

Incremente `versionCode`/`versionName` no `AndroidManifest.xml`, faça o build, assine com a **mesma keystore**.

### CI/CD?

Tecnicamente possível. Requer ambiente com Java, Kotlin, aapt2, apksigner. Não oficialmente suportado.

---

## Troubleshooting

### Build falha com "Senha incorreta"?

Use a senha definida na criação: `tamk build` pede a senha no prompt. Perdeu? Não há recuperação.

### WebApp exibe tela em branco?

1. `webView.loadUrl()` aponta para `file:///android_asset/index.html`?
2. `javaScriptEnabled = true`?
3. Habilite `chrome://inspect` para ver erros no console.

### `tamk` não reconhecido?

Verifique se o binário está no local global da plataforma
(`$PREFIX/bin/tamk` no Termux, `~/.local/bin/tamk` no Linux/macOS) e
tem permissão de execução. No Linux/macOS, confira se `~/.local/bin`
está no PATH.

### "required template ... not found" ao criar projeto?

Templates vão embutidos no binário, então isso indica um override
quebrado em `~/.tamk/templates/` (por exemplo, implantado por um
instalador antigo) ou um binário muito antigo. Apague
`~/.tamk/templates/` e `~/.tamk/libs/libraries.json` se não foram
personalizados e atualize o binário. Veja
[SELF_CONTAINED_BINARY.md](SELF_CONTAINED_BINARY.md).

### Build pula ("Nada mudou")?

Remova `.build_cache` para forçar rebuild.

### Modo dev não inicia?

```bash
tamk build  # Precisa de APK base primeiro
```

### Erro "aapt2 not found"?

```bash
pkg install aapt2
```

### Erro "SDK not configured"?

```bash
tamk setup
```

### HMR não conecta?

```bash
tamk dev --no-ws  # Preview HTTP puro, sem websocket (refresh manual)
```

---

## Contribuição

### Como contribuir?

Consulte [CONTRIBUTING.md](CONTRIBUTING.md). Issues, PRs, novos templates e documentação são bem-vindos.

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — FAQ</sub>
</div>
