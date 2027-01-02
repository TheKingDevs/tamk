# ❓ Perguntas Frequentes (FAQ)

---

## Geral

### O que é o T.A.M.K?

Framework de automação para desenvolver, compilar e assinar APKs Android diretamente no Termux. Suporta UI nativa (XML em Kotlin ou Java, ou Jetpack Compose com Material3), Console (Kotlin, Java ou misto) e WebApps (WebView HTML/CSS/JS). Java é linguagem de primeira classe, com template próprio (`tasker`); ver [JAVA.md](JAVA.md). Projetos Compose (`tamk create -t ui_apk --framework compose`) baixam as bibliotecas AndroidX na primeira compilacao e reutilizam o cache local depois; o minimo e Android 7 (API 24).

### Quais os requisitos?

Android com Termux (ou Linux/macOS/Windows), Go 1.26+ só para compilar o tamk do código-fonte, OpenJDK 21 e as ferramentas de build — que o `tamk setup` baixa nas versões fixadas para `~/.tamk/tools` (o `android.jar` da plataforma vai embutido no binário, sem download). Não é preciso `zip` nem `wget`: o empacotamento é feito pelo próprio binário. O `setup-install.sh` automatiza a instalação.

### Funciona em outro ambiente Android além do Termux?

O caminho suportado no Android é o Termux: o instalador e a detecção
de ambiente conhecem Termux, Debian, Ubuntu, Arch/Manjaro, Fedora e
Windows/macOS. Não há detecção nem ajuste de paths para IDEs Android
de terceiros.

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

Sim, suportado: `tamk ci generate` escreve o workflow do GitHub
Actions do projeto (`.github/workflows/tamk.yml` + `docs/CI.md`) —
instala o tamk da release oficial com verificação de checksum,
restaura a chave de assinatura de um secret e roda doctor, setup,
lint, testes, build assinado APK+AAB e analyze. Secrets necessários:
`TAMK_KEYSTORE_BASE64` e `TAMK_KEYSTORE_PASSWORD`.
`--play-internal` adiciona um job manual de upload para a trilha
interna do Play, experimental e ainda não executado pelo tamk.

---

## Troubleshooting

### Build falha com "Senha incorreta"?

Use a senha definida na criação: `tamk build` pede a senha no prompt. Perdeu? Não há recuperação.

### WebApp exibe tela em branco?

1. O conteúdo interno é servido pelo runtime do WebApp na origem virtual `https://appassets.invalid/` (o WebView tem `allowFileAccess = false`); confira se `src/main/assets/index.html` existe e se o `web_url` do `tamk.config` está certo?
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

`tamk dev` é só para WebApp (interno com live reload, externo em
modo status); para `ui_apk`/`console` ele indica `tamk build` /
`tamk run`. Não precisa de APK base para iniciar: sem ele o preview
funciona e só o reempacotamento do APK de dev fica indisponível até
o primeiro `tamk build`.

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
