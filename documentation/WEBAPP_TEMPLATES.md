# WebApp: barras do sistema, login Google e assets locais

Um WebApp do tamk é um app Android com uma WebView. Este documento
explica o comportamento que o build gera para ele — inclusive em
projetos criados antes, que ganham o comportamento novo no próximo
`tamk build`, sem recriar o projeto e sem o build editar os seus
arquivos.

## O `tamk.config` manda em todo build

A URL inicial, o modo (`web_mode`), nome, versão, empresa, pacote,
framework e níveis de SDK são lidos do `tamk.config` **a cada
build**. Editar `web_url` no config e rebuildar troca o site que o
app abre; o cache de build inclui esses campos, então o rebuild
nunca responde "nada mudou" com o site antigo dentro do APK. Versão
e SDK do manifesto e o nome do app (`app_name`) também seguem o
config. Se o `package` do config divergir do `AndroidManifest.xml`,
o build para com a explicação: renomeie o pacote no manifesto e nas
pastas de fontes Kotlin juntos, ou reverta o config.

A empresa responsável é o campo `company` (o wizard pergunta
"Company" e o pacote nasce `com.<company>.<projeto>`). Configs
antigos com `author` continuam carregando; o próximo salvamento
grava `company`. A flag é `--company` (`-c`); `--author` continua
aceita como alias depreciado.

## Barras de status e navegação (edge-to-edge)

Apps com `targetSdk` 35+ são desenhados **edge-to-edge** no Android
15+: a janela ocupa a tela inteira, as barras ficam transparentes e
`statusBarColor`/`navigationBarColor` não pintam mais as barras (no
`targetSdk` 36 não há como optar por sair disso). Conteúdo embaixo
da barra sem inset era bug do template, não escolha da plataforma.

O runtime gerado no build (`TamkWebRuntime`) resolve assim:

- a WebView fica num contêiner com padding igual aos insets reais
  das barras, do recorte da câmera e do teclado — o conteúdo nunca
  desliza para baixo do relógio nem da barra de gestos;
- o fundo do contêiner é a cor das barras, e ela segue a página: a
  página informa o `theme-color` e o fundo real visível no topo
  (background computado amostrado e composto através de
  `body`/`html`). `theme-color` próximo em luminância do fundo
  vence, como o site quis; `theme-color` de destaque muito mais
  claro ou escuro que o fundo (verde vivo sobre página quase preta,
  cor de marca escura sobre página branca) é destaque, não a
  superfície sob as barras — aí o fundo real vence, sem faixa clara
  cortando o design. Site escuro ganha barras escuras com ícones
  claros; site claro, barras claras com ícones escuros. Sem página
  carregada, a cor inicial segue o tema claro/escuro do aparelho;
- o mesmo tratamento vale para os templates XML (contêiner com
  insets e cor do tema) e Compose (`enableEdgeToEdge()` +
  `safeDrawingPadding()`).

Para o seu site controlar as barras, declare no HTML:

```html
<meta name="theme-color" content="#0b0f14" />
```

## Login com Google: Custom Tab, nunca WebView

O Google bloqueia o login/OAuth dele dentro de WebView embutida
(erro `disallowed_useragent`, política de navegador seguro em vigor
desde 2021): o app que hospeda a WebView poderia inspecionar as
credenciais. Fingir outro user-agent para escapar do bloqueio não é
feito — quebra a política e o bloqueio volta sem aviso.

Em vez disso, navegação para o login do Google
(`accounts.google.com` e hosts regionais equivalentes, endpoints
`/o/oauth2/`) abre numa **Custom Tab** (`androidx.browser`,
resolvida pelo pipeline Maven do tamk só para projetos WebApp): é o
navegador do próprio usuário, com a sessão dele e a lista nativa de
contas. Sem provedor de Custom Tab, abre no navegador externo.
Links `tel:`, `mailto:` e afins também vão para o sistema.

Limite honesto: o cookie da Custom Tab **não volta sozinho** para a
WebView. O usuário escolhe a conta no navegador, mas estar logado
dentro do app depois depende do fluxo do seu site — por exemplo,
redirecionar de volta para uma página que a WebView carrega já com
sessão, ou um deep link para o app. Se o seu site só sabe logar
dentro da própria página, ofereça também login por e-mail/senha ou
código, que funciona na WebView.

O primeiro build de um WebApp baixa o `androidx.browser` uma vez
(como o primeiro build Compose baixa o grafo dele); os seguintes
usam o cache e funcionam offline. Projetos XML/Compose/console não
baixam nada por causa disso.

## Assets web locais protegidos no build de distribuição

WebApp interno: no build padrão (endurecido), HTML/CSS/JS/imagens/
fontes de `src/main/assets/` **não saem legíveis** no APK. Cada
arquivo é comprimido e cifrado com AES-256-GCM, gravado com nome
opaco em `assets/tamk-web/`, e o manifesto que mapeia caminho →
arquivo também vai cifrado. Em tempo de execução a página carrega de
uma origem virtual (`https://appassets.tamk.local/`) e o runtime
descriptografa sob demanda via `shouldInterceptRequest`: navegação
entre páginas locais, âncoras, CSS/JS/imagens/fontes e
`fetch`/XHR para arquivos locais continuam funcionando, com origem
https de verdade (a WebView não recebe acesso a `file://`).

- `--debug` mantém os assets legíveis, para depurar.
- A chave fica em `secret/web-assets.key` (0600), ao lado da
  keystore: guarde a pasta `secret/` fora do versionamento. Apagar
  a chave e rebuildar gera uma nova.
- Limite honesto, igual ao da verificação de assinatura: quem roda
  o app pode extrair o conteúdo descriptografado em execução, e
  quem reverter o DEX ofuscado pode recuperar a chave. O objetivo é
  impedir a leitura direta na descompilação — abrir o APK e ler o
  seu HTML/CSS/JS — não é DRM.

## MainActivity customizada

Se você reescreveu o `MainActivity.kt`, o build não o altera: ele
avisa que o runtime não foi ligado. Para ligar manualmente, use as
chamadas do template atual:

- `setContentView(TamkWebRuntime.wrapWithInsets(this, webView))`
- `shouldOverrideUrlLoading` → `TamkWebRuntime.handleNavigation(this, view, url)`
- `shouldInterceptRequest` → `TamkWebRuntime.intercept(this, request)`
- `onPageFinished` → `TamkWebRuntime.applyPageTheme(webView)`
- URL inicial → `TamkWebRuntime.WEB_URL` (vem do `tamk.config`)
- `onDestroy` → `TamkWebRuntime.release()`

Com assets locais e build de distribuição, uma MainActivity sem o
runtime faz o build parar com essa explicação: empacotar os assets
cifrados sem quem os sirva geraria um app que não abre a própria
página, e empacotar legível quebraria a proteção prometida.
