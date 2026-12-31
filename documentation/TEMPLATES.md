# Templates nomeados

Um template nomeado é um ponto de partida pronto para o
`tamk create`: ele implica o tipo do projeto (o framework, no
`ui_apk`, e a linguagem) e traz um nome padrão de app. Template não é um tipo novo
de projeto — depois de criado, o projeto é um `ui_apk` ou `webapp`
comum, e `build`, `dev` e `install` funcionam igual. O
`tamk.config` registra a origem no campo `template`.

Os tipos continuam existindo para os starters simples, inclusive o
Console, que não tem template nomeado:

```bash
tamk create --name MyApp --type ui_apk            # XML simples
tamk create --name MyApp --type ui_apk --framework compose
tamk create --name MySite --type webapp --web-mode external --url https://example.com
tamk create --name MyApp --type ui_apk --language java
tamk create --name MyApp --type ui_apk --language mixed
tamk create --name MinhaCLI --type console
tamk create --name MinhaCLI --type console --language java
```

## Catálogo

| Template | App padrão | Tipo | O que gera |
| :--- | :--- | :--- | :--- |
| `simple` | `notify` | `ui_apk` (xml) | Laboratório de notificações em XML: todos os estilos, canais e tema claro/escuro (abaixo) |
| `counter` | `Counter` | `ui_apk` (compose) | Contador de toques em Jetpack Compose |
| `tasker` | `Tasker` | `ui_apk` (xml) · java | Lista de tarefas em Java: XML, persistência, tema claro/escuro, teste JUnit — referência completa em [JAVA.md](JAVA.md) |
| `webLab` | `WebLab` | `webapp` | WebApp interno (assets/) ou externo (URL remota) |

```bash
tamk templates                  # lista nome, app padrão, tipo e descrição
tamk create --list-templates    # a mesma lista
```

## Regras

- **Grafia**: o nome do template ignora maiúsculas/minúsculas.
  `weblab`, `WEBLAB` e `webLab` selecionam o mesmo template; a
  grafia canônica da tabela é a registrada no `tamk.config`.
- **Nome padrão**: só vale quando o nome não é informado
  (`--name` ausente nas flags, Enter no wizard). Nome informado
  sempre vence: `tamk create --template simple --name MeuApp`
  cria `./MeuApp`.
- **Tipo/framework/linguagem implícitos**: com `--template`,
  `--type`, `--framework` e `--language` podem ser omitidos.
  Informar um valor conflitante
  (`--template counter --type webapp`,
  `--template simple --framework compose`,
  `--template tasker --language kotlin`) é erro, nunca
  sobrescrita silenciosa. Flags de WebApp (`--url`, `--web-mode`,
  `--icon`, `--auth-return-url`) só valem para o `webLab`.
- **webLab externo**: `--template webLab --web-mode external
  --url https://example.com` (a URL é obrigatória no modo externo;
  sem `--web-mode`, o padrão é interno, com assets editáveis em
  `src/main/assets/`).
- **Template inválido** falha listando os válidos.
- **Wizard**: `tamk create` sem flags abre na escolha do template
  (`simple`, `counter`, `tasker`, `webLab`, `console` ou
  `custom` para os starters por tipo), depois detalhes (nome
  com o padrão do template, company, versão), a etapa do
  framework/conteúdo web e da linguagem quando aplicável e a
  senha da keystore — uma tela limpa por
  etapa. Flag e wizard geram o mesmo projeto para a mesma escolha.
- **Embutido e override**: os arquivos dos templates vão embutidos
  no binário (binário autossuficiente) e aceitam override do
  usuário em `~/.tamk/templates/<tipo>/...`, com o override
  vencendo, como nos demais starters. Os arquivos do `simple`
  ficam sob `templates/ui_apk/`:
  `kotlin/MainActivityNotify.kt.tmpl` e
  `kotlin/NotificationActionReceiver.kt.tmpl`,
  `xml/AndroidManifestNotify.xml.tmpl`,
  `xml/activity_main_notify.xml.tmpl`,
  `xml/strings_notify.xml.tmpl`,
  `xml/styles_notify.xml.tmpl`, `xml/colors_notify.xml.tmpl`,
  `xml/colors_notify_night.xml.tmpl`, `xml/attrs_notify.xml.tmpl`,
  os drawables de superfície/botão/campo `*_notify.xml.tmpl` e
  `xml/ic_notification.xml.tmpl` (o sino branco usado como ícone
  pequeno da notificação); ícones do launcher e regras de
  backup/rede são os mesmos do starter XML.

## O template `simple` (notify)

O `simple` é um laboratório de notificações em XML, com tema
claro/escuro próprio (superfícies neutras e acento verde-azulado;
o roxo do protótipo inicial saiu):

- **Aparência**: Sistema (padrão, acompanha o Android), Claro ou
  Escuro. A escolha manual fica salva no aparelho e vence o
  sistema; sobrevive a fechar e reabrir o app.
- **Notificação básica** com título e texto editáveis; toque na
  notificação abre o app (`PendingIntent`, `singleTop`).
- **Catálogo de estilos**, um botão por tipo, todos reais:
  texto longo (`BigText`), imagem grande (`BigPicture`, gerada no
  aparelho), lista (`Inbox`), progresso determinado que avança e
  conclui, ações (marcar como lida / abrir o app), resposta
  direta (`RemoteInput`, tratada por receiver), agrupada com
  resumo, silenciosa e urgente (canais de importância baixa e
  alta) e agendada para 10 segundos.
- **Permissão e canais**: manifesto com
  `android.permission.POST_NOTIFICATIONS`; no Android 13+ a
  permissão é pedida em runtime no primeiro envio, com a
  explicação na tela antes do diálogo do sistema e orientação se
  for negada. Três canais criados na abertura: Avisos (padrão),
  Urgentes (alta, heads-up) e Silenciosas (baixa, sem som).
- **Agendamento sem permissão extra**: o lembrete usa
  `AlarmManager.setAndAllowWhileIdle` (inexato), então não pede
  permissão de alarme exato — precisão de segundos não é
  necessária num laboratório, e o aviso chega mesmo com o app
  fechado.
- **PendingIntents**: imutáveis, exceto o da resposta direta, que
  precisa ser mutável para o Android preencher o texto digitado;
  ele aponta para um receiver não exportado do próprio app, que
  também trata as ações e o lembrete agendado.
- Ícone do sino no launcher e como ícone pequeno da notificação;
  créditos "Desenvolvido pela TheKingDevs" na tela.

Projetos XML criados antes (ou pelo starter `--type ui_apk`)
continuam iguais: a mudança é só no template de criação, e o build
de um projeto existente não muda.

## O template `tasker` (Tasker)

O `tasker` é o template em Java (antes `taker`/`javaLab`, nomes ainda
aceito como alias depreciado na criação, nunca listado): o
Tasker, uma caixa de entrada de tarefas em XML escrita só em
Java (sem runtime Kotlin no APK/AAB), com o mesmo pipeline dos
demais templates — build assinado APK/AAB, release endurecido,
`tamk test`, lint, preview, analyze/scan e ponte Gradle:

- **Tarefas**: busca, adicionar/editar com categoria
  (Personal/Work/Wellbeing), duração, ícone e cor do card por
  tarefa (o lápis alterna o modo editar, o + sempre cria),
  selo circular de duração,
  chip de categoria, tocar no selo para concluir/reabrir e
  excluir pelo × visível ou pressionando a linha, com desfazer;
  a lista persiste no aparelho (`SharedPreferences` + JSON) e
  sobrevive a fechar o app.
- **Tema**: Escuro preto de verdade (padrão, acento laranja),
  Claro ou Auto, um toque por tema no seletor segmentado com
  indicador deslizante animado, com a
  escolha salva no aparelho; insets edge-to-edge e recursos de
  string com plurais.
- **Código**: `MainActivity`, `Task`, `TaskStore` e
  `TaskAdapter` em `src/main/java/<pacote>/`, log via `TamkLog`
  e teste JUnit em `src/test/java/<pacote>/TaskStoreTest.java`.
- **Permissões**: nenhuma além do padrão — o template não pede
  o que não usa.

Java também existe fora do template: `--language java|mixed`
nos starters por tipo (XML, console; Compose/WebApp registram
`mixed`, porque o runtime deles é Kotlin). A referência
completa — compilação, interoperabilidade Kotlin/Java,
exemplos, limites e links oficiais — está em
[JAVA.md](JAVA.md).
