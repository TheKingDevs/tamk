# Conexão de dispositivos

`tamk device` conecta o aparelho (ou emulador) onde o tamk instala
e de onde ele mostra logs, pelo método que faz sentido no sistema
onde o tamk está rodando. Não existe um método único: cabo USB não
existe dentro do Termux (o aparelho não faz depuração USB de si
mesmo), emulador não existe no celular, e a página de instalação
na rede local instala sem conexão nenhuma, mas não mostra logs.

Uma forma canônica por ação. As ações do dia a dia são flags do
próprio `tamk device`; os subcomandos que restam são os que não
têm forma em flag:

```bash
tamk device                    # status: sistema, adb, aparelhos, recomendado
tamk device --list             # aparelhos conhecidos: id, estado real
tamk device --connect          # fluxo guiado Wi-Fi (parear, depois conectar)
tamk device --connect 192.168.0.10:37123
tamk device --connect 1        # reconectar o aparelho conhecido 1
tamk device --connect --method usb
tamk device --connect --method emulator
tamk device --connect 192.168.0.10:37123 --pair 192.168.0.10:40231
tamk device --remove 1         # esquecer o aparelho 1
tamk device pair 192.168.0.10:40231                    # parear (código no prompt)
tamk device pair --from-connected 1                    # pedir o código ao aparelho já conectado
tamk device disconnect 192.168.0.10:37123
tamk device use emulator-5554  # lembrar como padrão
tamk device use --clear        # esquecer o padrão
tamk device methods            # matriz método x sistema
```

As grafias antigas em subcomando das ações com flag (`list`,
`status`, `connect`, `remove`) não existem mais: digitá-las
responde com a forma canônica equivalente, já com o alvo que foi
digitado, em vez de executar ou falhar com erro cru. A ajuda de
cada subcomando aceita hífen ou espaço: `tamk help device-use` é
o mesmo que `tamk help device use` (vale para todos os
subcomandos, ex. `tamk help libs-install`). Dentro do
`tamk shell`, os mesmos comandos e flags valem, com a mesma
ajuda (`help device-use`) e o mesmo formato de erro.

Todo aparelho que conecta (ou que o adb vê) vira **conhecido** e
ganha um **id curto e estável** (`1`, `2`, ...), gravado em
`~/.tamk/devices.json` (permissão `0600`, escrita atômica; nunca
código de pareamento). O id não muda quando a porta Wi-Fi muda —
a depuração sem fio entrega porta nova a cada reinício, e o
registro reconhece o mesmo aparelho pelo host — e id de aparelho
removido não é reusado para outro. `--list` mostra cada conhecido
com o estado real consultado na hora: `ready` (pronto),
`unauthorized` (não autorizado), `offline`, ou `disconnected`
(conhecido, mas não conectado agora). `--remove <id>` tira do
registro e desconecta antes se estiver conectado via Wi-Fi; id
desconhecido falha listando os conhecidos. Remover não desfaz o
pareamento no aparelho: reconectar depois pede só o endereço de
conexão. Aparelho USB/emulador removido mas ainda conectado
reaparece no `--list` (com id novo), porque ele continua
conectado — desplugue ou pare antes se quer esquecer de vez.

Um `--connect` que dá certo também vira o padrão lembrado — e o
mesmo vale para um `--device`/`--method` explícito em `tamk logs`
ou `tamk install`, que também é uma escolha de conexão. A partir
daí, `tamk logs` sem `--device` e `tamk install --adb` usam esse
aparelho, e `--device <id>` alcança qualquer conhecido sem
redigitar endereço. Se o aparelho lembrado sumir, o comando diz
isso e nomeia os que estão prontos — ele nunca troca de aparelho
em silêncio. (O arquivo antigo `~/.tamk/device.json` é migrado
para o registro e removido.)

## Matriz método x sistema

| Método | Linux | macOS | Windows | Termux (Android) |
| :--- | :--- | :--- | :--- | :--- |
| `usb` — adb por cabo | sim (**recomendado**) | sim (**recomendado**) | sim (**recomendado**) | não: o aparelho não faz depuração USB de si mesmo |
| `wifi` — adb por Wi-Fi / depuração sem fio | sim | sim | sim | sim (**recomendado** para conectar e logs) |
| `emulator` — emulador que o adb já vê | sim | sim | sim | não: não há emulador dentro do Termux |
| `lan` — página de instalação + QR code | instala | instala | instala | instala |
| `local` — Termux no mesmo aparelho | não | não | não | sim (**recomendado** para instalar) |

Recomendado por sistema:

- **Linux, macOS, Windows**: `usb` para conectar, instalar via adb
  e logs — é o caminho mais confiável. Emulador quando o alvo é o
  emulador; `wifi` quando não há cabo; `lan` (o `tamk install` sem
  flags) quando não há adb ou não se quer conectar nada.
- **Termux (Android)**: `wifi` para o próprio aparelho quando o
  assunto é logs ou instalar via adb; `local`/`lan` para só
  instalar, abrindo a página do `tamk install` no navegador do
  mesmo aparelho, sem parear nada.

Método que não existe no seu sistema não falha com erro cru nem
finge suporte: o comando diz que não é suportado ali, qual método
usar no lugar, quais são suportados e qual é o recomendado. Por
exemplo, `tamk device --connect --method usb` no Termux aponta para
`wifi`; `tamk logs --method lan` em qualquer sistema explica que a
página de instalação é um download, não uma conexão de logs, e
nomeia o recomendado.

## Wi-Fi e depuração sem fio (Android 11+)

São **dois endereços diferentes**, e misturar os dois é a falha
clássica: a porta de pareamento só aceita o código e **recusa
conexão** — parear não conecta, e `adb devices` continua vazio até
conectar no endereço certo. O fluxo guiado separa os passos na
ordem em que o aparelho os mostra:

```bash
tamk device --connect
```

1. No aparelho: **Configurações > Opções do desenvolvedor >
   Depuração sem fio**, ative.
2. **Passo 1 — pareamento (só na primeira vez):** toque em
   **Parear dispositivo com código de pareamento**. A tela mostra
   um endereço (`IP:porta` de pareamento) e um código de 6
   dígitos. O tamk pede esse endereço e o código no prompt
   mascarado.
3. **Passo 2 — conexão:** volte à tela principal **Depuração sem
   fio**: ela mostra outro endereço (`IP:porta` de conexão — a
   porta é diferente da de pareamento). O tamk pede esse endereço
   e conecta.

Se o endereço de pareamento for digitado no passo de conexão, o
tamk avisa na hora que aquela é a porta de pareamento e pede o
endereço de conexão de novo — inclusive depois, num
`tamk device --connect <endereço-de-pareamento>` avulso, porque o
último endereço de pareamento fica lembrado por um tempo (só
`host:porta`, nunca o código). Endereço digitado errado também é
recusado antes de chegar ao adb, com o problema nomeado: IP com
número fora de 0–255 (um dígito a mais, por exemplo), endereço sem
a porta, ou `usuário@host` (adb não aceita nome de usuário) nunca
viram o erro cru de protocolo do adb.

Os passos também existem separados:
`tamk device pair <IP:porta-de-pareamento>` (num terminal, depois
de parear ele já pede o endereço de conexão e conecta;
`--no-connect` pula) e `tamk device --connect <IP:porta-de-conexão>`.
Um comando só faz os dois:
`tamk device --connect <conexão> --pair <pareamento>`, pedindo o
código no prompt.

O código de pareamento só existe no prompt mascarado: não há flag
para ele (flag cairia no histórico do shell e na lista de
processos), ele vai para o adb pelo stdin, nunca é logado nem
gravado em arquivo. O código muda toda vez que a tela de
pareamento abre; se o pareamento falhar, confira se o endereço é o
da tela de pareamento (não o de conexão) e tente com o código novo.

### Atalho opcional: pedir o código ao aparelho já conectado

Quando o aparelho **já está conectado e é confiável** (cabo USB,
ou Wi-Fi com o qual ele já pareou antes), um adb novo consegue
pedir a ele que ative o código de pareamento sem fio
(`adb mdns enable-code`), sem abrir a tela de pareamento na mão
antes:

```bash
tamk device pair --from-connected        # o único aparelho pronto
tamk device pair --from-connected 1      # id ou serial, se houver vários
```

O fluxo guiado (`tamk device --connect`, respondendo que ainda
não pareou) oferece o mesmo atalho quando há exatamente um
aparelho pronto conectado. Serve para encurtar o retorno: parear
via Wi-Fi com o cabo ainda plugado, deixar um segundo computador
parear usando o código gerado, ou reativar o pareamento depois
que a depuração sem fio reiniciou.

Limites, sem promessa falsa:

- **Pré-requisito**: platform-tools **37.0.4 ou mais novo**. Em
  dezembro de 2026 essa versão ainda é canary (canal de
  desenvolvimento; a estável é a 37.0.3), então a maioria dos adb
  instalados — inclusive o `android-tools` do Termux, compilado
  sem mDNS — ainda não tem o recurso. O tamk detecta isso antes
  (sonda rápida de capacidade) e cai no fluxo manual com mensagem
  limpa, sem erro cru do adb e sem travar: num terminal, o
  `pair --from-connected` continua direto no pareamento manual; no
  fluxo guiado, ele segue para o passo 1.
- **Não faz o primeiro pareamento**: um computador em que o
  aparelho ainda não confia não tem conexão por onde pedir. A
  primeira vez continua começando na tela **Parear dispositivo
  com código de pareamento** do aparelho.
- **Não pareia sozinho**: o atalho só pede ao aparelho que mostre
  o código. O código aparece no aparelho (tela ou notificação),
  o tamk não consegue lê-lo, e o pareamento continua pedindo o
  endereço de pareamento e o código de 6 dígitos digitados aqui
  (`tamk device pair <IP:porta>` ou o fluxo guiado). Nada de
  código é gravado ou logado.
- Sem aparelho pronto conectado, o comando recusa na hora — ele
  nunca roda o pedido "no escuro" esperando um aparelho aparecer
  — e um aparelho que não responde estoura um prazo curto e cai
  no fluxo manual do mesmo jeito.

Android anterior ao 11 não tem pareamento: um aparelho que já
escuta adb por TCP (ativado antes por USB) conecta direto com
`tamk device --connect <IP:porta>`.

A conexão Wi-Fi tenta algumas vezes com espera entre tentativas
(`--attempts 1..5`, padrão 3): a explicação completa do motivo
aparece uma vez, na primeira falha, e as tentativas seguintes são
linhas curtas; detalhe cru do adb só com `-V/--verbose`. Se
não conectar, o erro lista o que conferir: mesma rede Wi-Fi,
depuração sem fio ligada, endereço de conexão (não o de
pareamento) e pareamento feito uma vez.

## USB e emulador

- **USB**: cabo conectado, depuração USB ligada (Opções do
  desenvolvedor), aparelho desbloqueado e prompt "Permitir
  depuração USB?" aceito. `tamk device --connect --method usb`
  seleciona e lembra o aparelho; se ele estiver `unauthorized`,
  `offline` ou `no permissions`, o comando mostra o estado real e
  o que fazer (aceitar o prompt, trocar cabo/porta, grupo
  `plugdev`/regras udev no Linux).
- **Emulador**: inicie o emulador e espere o Android subir;
  `tamk device --connect --method emulator` seleciona o
  `emulator-XXXX` pronto. O tamk não cria nem inicia emuladores.

Desconectar: `tamk device disconnect <host:porta>` derruba a
conexão Wi-Fi (`--all` para todas). USB e emulador não desconectam
pelo adb: o comando diz para desplugar o cabo ou parar o emulador,
ou esquecer o padrão com `tamk device use --clear`.

## Instalar e logs usando o aparelho conectado

```bash
tamk install                    # página QR na rede local (padrão, sem adb)
tamk install --adb              # aparelho lembrado, ou o único pronto
tamk install --device 1         # aparelho conhecido 1 (ids: tamk device --list)
tamk install --device emulator-5554
tamk install --device 192.168.0.10:37123   # conecta antes, se preciso
tamk install --method usb       # o aparelho USB
tamk install --method local     # Termux: abrir a página neste aparelho

tamk logs                       # aparelho lembrado, ou o único pronto
tamk logs --device 1            # aparelho conhecido 1
tamk logs --device 192.168.0.10:37123
tamk logs --all                 # processo + sistema, não só linhas do app
tamk logs --method emulator
tamk logs --method local --source file   # mesmo aparelho, arquivo do app
```

`--device` aceita id de conhecido, serial ou `host:porta`, com o
mesmo significado nos dois comandos, e as flags antigas continuam
valendo (`tamk install [porta]`, `tamk logs --device host:porta`).
O estado real do aparelho é verificado antes de instalar: id
desconhecido lista os conhecidos, aparelho não autorizado ou
offline é recusado com o estado e o próximo passo, e conhecido
Wi-Fi desconectado é reconectado no endereço lembrado (se a porta
mudou, o erro diz isso e aponta o fluxo guiado). Sem `--device`,
`tamk install` continua servindo a página local com QR. Falha de instalação
(versão mais nova já instalada, assinatura diferente, sem espaço,
Android antigo demais) é explicada em linguagem limpa; o código
cru do adb só aparece com `-V/--verbose`.

## Quando o adb não existe

Nada é baixado em silêncio. O comando nomeia o passo exato do seu
sistema e lembra que instalar continua funcionando sem adb, pela
página QR:

- **Termux**: `pkg install android-tools`
- **Linux**: Debian/Ubuntu `sudo apt install adb`; Arch
  `sudo pacman -S android-tools`; Fedora
  `sudo dnf install android-tools` — ou um SDK com
  platform-tools apontado por `ANDROID_HOME`
- **macOS**: `brew install android-platform-tools`, ou
  `ANDROID_HOME` de um SDK com platform-tools
- **Windows**: platform-tools (SDK Manager do Android Studio ou o
  download avulso), com `adb` no `PATH` ou `ANDROID_HOME` definido

O adb é procurado nesta ordem: `$TAMK_ADB` (caminho explícito seu),
`PATH`, `$PREFIX/bin` no Termux, SDKs usuais (`ANDROID_HOME`,
`ANDROID_SDK_ROOT`, pastas padrão de cada sistema) e a pasta de
ferramentas do tamk.
