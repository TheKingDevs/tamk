# HMR — sistema de desenvolvimento em tempo real

**Aplica-se a:** WebApps internos (HTML/CSS/JS em `src/main/assets/`)
e, em modo de status, WebApps externos. Para `ui_apk` e `console`,
`tamk dev` explica o comando certo (`tamk build` / `tamk run`) em
vez de abrir uma sessão que não tem o que recarregar.

## Como funciona

```bash
cd MeuWebApp
tamk dev            # ou: tamk dev -p MeuWebApp, de qualquer pasta
tamk dev --no-ws    # preview HTTP puro, sem websocket
```

1. O servidor de preview sobe em loopback (`127.0.0.1:8765`, ou uma
   porta livre se essa estiver ocupada) e serve `src/main/assets/`.
   Requisições com `Host` fora de loopback são recusadas (proteção
   contra DNS rebinding) e symlink dentro de `assets/` não serve
   arquivo de fora da pasta.
2. Um bridge JS é injetado no `index.html` durante a sessão
   (backup em `index.html.tamk_backup`). Ao encerrar (Ctrl+C), se o
   arquivo não foi editado, o backup volta; se foi editado durante
   a sessão, a edição fica e só o bridge é removido. Com `--no-ws`
   nada é injetado.
3. O watcher observa `src/main/assets/`:
   - `.css` — as páginas conectadas trocam o stylesheet sem reload;
   - `.js` e demais arquivos — as páginas conectadas recarregam;
   - sem página conectada, mudanças que não são `.css`/`.js`
     reempacotam os assets no APK de desenvolvimento
     (`AssetsOnlyBuild`: extrai o APK base, troca `assets/`,
     re-assina com a keystore do projeto; a senha é pedida uma vez
     no início da sessão interativa, ou vem de `--password`).
4. O websocket tem keepalive: o servidor envia ping a cada 30s e o
   cliente responde pong, então uma página ociosa não cai por
   timeout. Origens fora de loopback/`file://` são recusadas.

WebApp externo não tem assets locais: a sessão serve uma página de
status com a `web_url` do `tamk.config`, recarrega quando o config
muda e lembra que a URL nova entra no app no próximo `tamk build`.

## `--no-ws`

Preview HTTP puro: sem bridge injetado, sem pushes de reload —
atualize a página manualmente. Útil quando o websocket não conecta
(proxy, WebView restrita) ou quando você não quer o `index.html`
tocado durante a sessão. As mudanças de arquivo continuam
disparando o reempacotamento do APK de desenvolvimento.

## O que não existe

- Não há API JavaScript `TAMK_HMR.*` (accept/saveState/dispose):
  o bridge só recarrega a página e troca CSS.
- Não há instalação automática via ADB nem broadcast de refresh:
  o APK de desenvolvimento é gerado na pasta do projeto; instale
  com `tamk install` ou pelo seu fluxo usual.
- Não há REPL interativo dentro do `tamk dev` nem flags
  `--ws-port`: a porta é 8765 ou uma livre, mostrada no log.
