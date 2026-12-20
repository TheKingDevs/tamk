# Conexão de dispositivos

`tamk device` conecta o aparelho (ou emulador) onde o tamk instala
e de onde ele mostra logs, pelo método que faz sentido no sistema
onde o tamk está rodando. Não existe um método único: cabo USB não
existe dentro do Termux (o aparelho não faz depuração USB de si
mesmo), emulador não existe no celular, e a página de instalação
na rede local instala sem conexão nenhuma, mas não mostra logs.

```bash
tamk device                    # status: sistema, adb, aparelhos, recomendado
tamk device list               # aparelhos que o adb vê, com estado real
tamk device methods            # matriz método x sistema
tamk device connect --method usb
tamk device connect --method emulator
tamk device connect 192.168.0.10:37123                 # Wi-Fi
tamk device pair 192.168.0.10:40231                    # parear (código no prompt)
tamk device connect 192.168.0.10:37123 --pair 192.168.0.10:40231
tamk device disconnect 192.168.0.10:37123
tamk device use emulator-5554  # lembrar como padrão
tamk device use --clear        # esquecer o padrão
```

Um `connect` que dá certo é lembrado em `~/.tamk/device.json` (só
o serial ou `host:porta`, nunca código de pareamento) — e o mesmo
vale para um `--device`/`--method` explícito em `tamk logs` ou
`tamk install`, que também é uma escolha de conexão. A partir
daí, `tamk logs` sem `--device` e `tamk install --adb` usam esse
aparelho. Se o aparelho lembrado sumir, o comando diz isso e nomeia
os que estão prontos — ele nunca troca de aparelho em silêncio.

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
exemplo, `tamk device connect --method usb` no Termux aponta para
`wifi`; `tamk logs --method lan` em qualquer sistema explica que a
página de instalação é um download, não uma conexão de logs, e
nomeia o recomendado.

## Wi-Fi e depuração sem fio (Android 11+)

1. No aparelho: **Configurações > Opções do desenvolvedor >
   Depuração sem fio**, ative.
2. Toque em **Parear dispositivo com código de pareamento**. A tela
   mostra um endereço (`IP:porta` de pareamento) e um código de 6
   dígitos.
3. No tamk: `tamk device pair <IP:porta-de-pareamento>` e digite o
   código no prompt mascarado.
4. Volte à tela **Depuração sem fio**: ela mostra outro endereço
   (`IP:porta` de conexão — a porta é diferente da de pareamento).
5. `tamk device connect <IP:porta-de-conexão>`.

Um comando só faz os passos 3–5:
`tamk device connect <conexão> --pair <pareamento>`, pedindo o
código no prompt. Sem argumentos num terminal, `tamk device
connect` pergunta os endereços.

O código de pareamento só existe no prompt mascarado: não há flag
para ele (flag cairia no histórico do shell e na lista de
processos), ele vai para o adb pelo stdin, nunca é logado nem
gravado em arquivo. O código muda toda vez que a tela de
pareamento abre; se o pareamento falhar, confira se o endereço é o
da tela de pareamento (não o de conexão) e tente com o código novo.

Android anterior ao 11 não tem pareamento: um aparelho que já
escuta adb por TCP (ativado antes por USB) conecta direto com
`tamk device connect <IP:porta>`.

A conexão Wi-Fi tenta algumas vezes com espera entre tentativas
(`--attempts 1..5`, padrão 3), mostrando cada tentativa e o motivo
em linguagem limpa; detalhe cru do adb só com `-V/--verbose`. Se
não conectar, o erro lista o que conferir: mesma rede Wi-Fi,
depuração sem fio ligada, endereço de conexão (não o de
pareamento) e pareamento feito uma vez.

## USB e emulador

- **USB**: cabo conectado, depuração USB ligada (Opções do
  desenvolvedor), aparelho desbloqueado e prompt "Permitir
  depuração USB?" aceito. `tamk device connect --method usb`
  seleciona e lembra o aparelho; se ele estiver `unauthorized`,
  `offline` ou `no permissions`, o comando mostra o estado real e
  o que fazer (aceitar o prompt, trocar cabo/porta, grupo
  `plugdev`/regras udev no Linux).
- **Emulador**: inicie o emulador e espere o Android subir;
  `tamk device connect --method emulator` seleciona o
  `emulator-XXXX` pronto. O tamk não cria nem inicia emuladores.

Desconectar: `tamk device disconnect <host:porta>` derruba a
conexão Wi-Fi (`--all` para todas). USB e emulador não desconectam
pelo adb: o comando diz para desplugar o cabo ou parar o emulador,
ou esquecer o padrão com `tamk device use --clear`.

## Instalar e logs usando o aparelho conectado

```bash
tamk install                    # página QR na rede local (padrão, sem adb)
tamk install --adb              # aparelho lembrado, ou o único pronto
tamk install --device emulator-5554
tamk install --device 192.168.0.10:37123   # conecta antes, se preciso
tamk install --method usb       # o aparelho USB
tamk install --method local     # Termux: abrir a página neste aparelho

tamk logs                       # aparelho lembrado, ou o único pronto
tamk logs --device 192.168.0.10:37123
tamk logs --method emulator
tamk logs --method local --source file   # mesmo aparelho, arquivo do app
```

`--device` e `--method` valem nos dois comandos com o mesmo
significado, e as flags antigas continuam valendo (`tamk install
[porta]`, `tamk logs --device host:porta`). Falha de instalação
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
