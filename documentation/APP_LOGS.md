# Logs do app instalado

`tamk logs` mostra os logs do app instalado do projeto — `ui_apk`
(XML e Compose) e WebApp (interno e externo), em build de
distribuição e em `--debug`.

```bash
tamk logs                  # projeto da pasta atual: recentes + seguir
tamk logs -p MeuApp        # outro projeto, de qualquer pasta
tamk logs --level e        # só erro e crash
tamk logs --level w        # aviso para cima (padrão: i, info)
tamk logs --tag tamk       # só uma tag (tamk, AndroidRuntime, chromium...)
tamk logs -n 200           # 200 linhas recentes antes de seguir
tamk logs --no-follow      # só as recentes, e sai
tamk logs --clear          # limpa o buffer e segue (com --no-follow, só limpa)
tamk logs --source file    # arquivo de log do próprio app
tamk logs --device 1                    # aparelho conhecido 1 (tamk device --list)
tamk logs --device 192.168.0.10:37123   # Wi-Fi / depuração sem fio
tamk logs --all                         # processo + sistema, não só o app
tamk logs --method usb                  # o aparelho USB (ou emulator/wifi/local)
tamk logs --package com.exemplo.app     # sem pasta de projeto
```

Ctrl+C para de seguir. Por padrão só aparecem as **linhas do
próprio app** (a tag estruturada `tamk` e o bloco de crash): o
processo do app também carrega ruído do framework e o sistema
loga sobre o pacote a partir de outros processos, e misturar isso
enterra as linhas do app. `tamk logs --all` alarga para todas as
linhas do processo do app mais as linhas do sistema que nomeiam o
pacote; `--tag <tag>` mostra uma tag específica do processo do
app nos dois modos. Sem `--device`, vale o aparelho lembrado
pelo `tamk device --connect` (ver
[DEVICE_CONNECTION.md](DEVICE_CONNECTION.md)), senão o único
pronto. Sem aparelho conectado, com vários conectados ou com o app
não instalado, o comando diz exatamente o que falta em vez de
abrir um fluxo vazio. Método que não mostra logs neste sistema
(ex.: `--method lan`, que é só instalação) é recusado nomeando o
recomendado.

## O que aparece

- **Logs do app**: os templates e o código gerado emitem log
  estruturado na tag fixa `tamk`, com categoria entre colchetes —
  `[app] started`, `[web] load error ...`, `[js] ...`,
  `[crash] ...`. O seu código pode usar o mesmo objeto gerado:
  `TamkLog.i("app", "mensagem")`, `TamkLog.w(...)`,
  `TamkLog.e("app", "falhou", erro)`. `Log.i/w/e` comum também
  aparece (o build de distribuição compila fora só `Log.v/d`).
- **WebApp**: `console.log/info/warn/error` da página vira log no
  nível correspondente, com origem e linha; erro de carregamento
  registra esquema, host e caminho — nunca a query string, que
  costuma carregar token de sessão.
- **Crash**: o bloco do Android (`FATAL EXCEPTION`, processo e
  stack) aparece inteiro, mesmo com o processo já morto, e o
  `TamkLog` grava a stack no arquivo antes de o crash seguir o
  caminho normal. Em build de distribuição os nomes vêm ofuscados;
  traduza com o `mapping.txt` daquela versão
  (`build/outputs/mapping/release/`, ver
  [SECURITY_HARDENING.md](SECURITY_HARDENING.md)).
- **Reinícios**: o filtro acompanha o pid do app, então fechar e
  abrir o app durante o `tamk logs` continua mostrando, sem misturar
  log de outro app (nem de outro app feito com o tamk).

Mensagens passam por saneamento antes de qualquer destino — e as
linhas exibidas pelo `tamk logs` são saneadas de novo na saída,
inclusive no modo `--all`: query
string e fragmento de URL são cortados, atribuições comuns de
segredo (`password=`, `token=`, `api-key=`, `authorization=`,
`cookie=`, `Bearer ...`) são mascaradas e linhas longas são
truncadas. Mesmo assim, **não logue dado do usuário nem credencial**:
quem tem adb ou o aparelho desbloqueado lê esses logs.

## Fontes e limites por cenário

| Cenário | Funciona? | Como |
| :--- | :--- | :--- |
| Computador + USB | Sim | `tamk logs` (adb) |
| Emulador | Sim | `tamk logs` (adb) |
| Wi-Fi / depuração sem fio | Sim | `tamk device --connect` guia pareamento e conexão (portas diferentes); depois `tamk logs` reusa a conexão, ou `tamk logs --device <id>` |
| Mesmo aparelho, Termux, sem adb | **Não direto** | ver abaixo |
| Mesmo aparelho, Termux + depuração sem fio | Sim | pareie e conecte para o próprio aparelho como acima (adb vem do pacote `android-tools` do Termux); `--method local --source file` lê só o arquivo do app, quando o Android deixa |
| Arquivo do app | Sim | `tamk logs --source file` (via adb, ou direto quando a plataforma deixa ler) |

O limite do mesmo aparelho é da plataforma, não do tamk: desde o
Android 4.1 o logcat é isolado por uid — um processo só lê os
próprios logs sem permissão especial, então o Termux lê os logs do
Termux, nunca os do app. E o armazenamento com escopo normalmente
impede ler `Android/data/<pacote>/` de outro app. Por isso, sem adb,
o comando explica o bloqueio e aponta a depuração sem fio para o
próprio aparelho, que é o caminho que funciona de verdade sem root.

## O arquivo de log do app

Além do logcat, o `TamkLog` grava as mesmas linhas em
`logs/app.log` na pasta externa do app
(`Android/data/<pacote>/files/logs/app.log`), com rotação em
512 KiB (o anterior vira `app.log.1`). O nome é neutro de
propósito: o pacote de distribuição não rotula a ferramenta. Um
app instalado de um build antigo ainda tem `logs/tamk.log`, e o
`tamk logs --source file` lê esse arquivo legado até o app ser
reconstruído. Ele sobrevive ao buffer do
logcat e ao crash, então `--source file` mostra o que aconteceu
mesmo depois de o app morrer e o buffer girar. O arquivo nasce
quando o app abre pela primeira vez com um build atual; se ele não
existe, o comando diz isso.

Outros apps não leem esse arquivo no Android moderno, mas quem tem
o aparelho desbloqueado, um gerenciador de arquivos ou acesso adb
lê. Trate como registro de depuração, não como cofre — e é por isso
que o saneamento acima existe e os templates nunca logam dado do
usuário, credencial ou URL completa.
