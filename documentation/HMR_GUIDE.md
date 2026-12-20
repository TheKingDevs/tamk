# HMR — guia rápido

`tamk dev` é a sessão de desenvolvimento de WebApp: preview local
com live reload. Detalhes do sistema em
[HMR_SYSTEM.md](HMR_SYSTEM.md).

## Uso

```bash
cd MeuWebApp
tamk dev                 # preview + live reload
tamk dev -p MeuWebApp    # de qualquer pasta, pelo nome ou caminho
tamk dev --no-ws         # preview HTTP puro, refresh manual
```

Abra o endereço mostrado no log (`http://127.0.0.1:8765/` ou a
porta livre escolhida) e edite `src/main/assets/`:

| Mudança | Com página conectada | Sem página conectada |
| :--- | :--- | :--- |
| `.css` | stylesheet trocado sem reload | só log |
| `.js` | reload da página | só log |
| outros arquivos | reload da página | reempacota o APK de dev |

O reempacotamento (`AssetsOnlyBuild`) troca os assets do último
APK e re-assina com a keystore do projeto. A senha é pedida uma
vez no início da sessão interativa (ou via `--password`); sem
senha, o preview funciona e o log explica por que o APK de dev
não foi gerado.

## Problemas comuns

| Problema | Solução |
| :--- | :--- |
| WebSocket não conecta | `tamk dev --no-ws` e refresh manual |
| Página não recarrega | confira se abriu o endereço do log (a porta pode ter mudado) |
| `index.html` é symlink | o bridge não é injetado através de symlink; use arquivo real ou `--no-ws` |
| Projeto `ui_apk`/`console` | `tamk dev` é só para WebApp; use `tamk build` / `tamk run` |
