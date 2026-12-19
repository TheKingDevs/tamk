# Proteção do APK de distribuição

Todo `tamk build` gera, por padrão, um **build de distribuição
endurecido**. Não é preciso nenhuma flag: o padrão é o seguro, e o
build depurável é a exceção explícita.

```bash
tamk build            # distribuição: ofuscado e assinado
tamk build --debug    # depurável, sem ofuscação (só p/ você)
tamk build --target apk,aab
```

O `--optimize` antigo continua aceito, mas virou um alias sem efeito:
otimizar e ofuscar deixou de ser opcional no build de distribuição.

## O que o build de distribuição faz

**Código (R8 em modo completo, sem modo de compatibilidade):**

- encolhimento de código: classes e métodos não usados são removidos
  (inclusive a maior parte da biblioteca padrão do Kotlin e das
  bibliotecas que o app não alcança);
- otimização e renomeação agressiva: classes, métodos e campos viram
  nomes curtos e ilegíveis tirados de um dicionário de caracteres
  parecidos (`l`, `I`, `1`, `O`, `0`), tudo num pacote só;
- nenhum nome legível nosso sai no pacote: os componentes que o
  manifesto nomeia no pacote do app (Activity, Application própria,
  Service, Receiver, Provider, backup agent, alvo de alias) são
  declarados no manifesto já com nome ilegível derivado do pacote, e
  o R8 é forçado aos mesmos nomes (`-applymapping`), porque o R8
  sozinho não renomeia classe nomeada no manifesto. Intents
  explícitas e referências em código são reescritas pelo R8 para o
  nome novo. As classes geradas da verificação de assinatura
  (factory, Application, provider e o verificador) nascem com nomes
  ilegíveis no mesmo pacote ofuscado, derivados do pacote do app —
  cada app tem nomes diferentes e nenhum deles entrega a função. O
  logger e o runtime WebApp gerados são renomeados pelo R8 como o
  resto do código, e o build **falha** se algum nome legível gerado
  sobreviver no DEX ou no manifesto. Só mantém o nome dos métodos
  `@JavascriptInterface` da ponte WebView, de `CREATOR` de Parcelable
  e de `values()`/`valueOf()` de enums. Regras geradas pelo aapt2
  cobrem `android:onClick` e views customizadas dos layouts, e as
  regras que cada biblioteca AAR publica (`proguard.txt`) são
  aplicadas automaticamente. Resíduos honestos: componente de
  biblioteca mantém o nome que as regras dela mandam (ex.:
  `androidx.startup.InitializationProvider`), o nome da classe de
  uma view customizada escrita no layout e o nome do método
  `android:onClick` continuam legíveis (o inflater e o clique os
  buscam pelo nome escrito no layout), e a tag de log fixa `tamk`
  continua, porque é o contrato do `tamk logs`;
- metadados de depuração removidos: sem `SourceFile`, sem tabela de
  linhas, sem SMAP do Kotlin, sem asserções com nome de parâmetro e
  sem `Log.v/d` (o `Log.i/w/e` fica para diagnóstico e para o
  `tamk logs`; nunca logue segredo nem dado do usuário em info ou
  acima — ver [APP_LOGS.md](APP_LOGS.md));
- anotações de runtime e assinaturas genéricas são mantidas porque
  Compose, ciclo de vida, SavedState e a ponte JavaScript as leem por
  reflexão. Os metadados do Kotlin são reescritos pelo R8 já com os
  nomes ofuscados.

**Recursos:**

- encolhimento de recursos pelo R8 sobre os recursos linkados:
  recurso não alcançado pelo código nem pelo manifesto sai do pacote;
- caminhos de recurso encurtados e nomes de recurso colapsados na
  tabela (`res/layout/activity_main.xml` vira um caminho opaco e
  `id/txt_title` vira um valor único ofuscado).

**Manifesto (aplicado a todo build de distribuição, mesmo em projeto
antigo; o seu `AndroidManifest.xml` não é editado):**

- `android:debuggable="false"` forçado;
- `android:allowBackup="false"` forçado, com regras de backup e de
  extração de dados que excluem tudo (a regra de extração entra em
  projetos com `targetSdk` 31 ou maior);
- tráfego cleartext desligado e `networkSecurityConfig` só com CAs do
  sistema. Se o seu manifesto liga `usesCleartextTraffic="true"`
  explicitamente, o build mantém a exceção e avisa alto — prefira
  HTTPS e remova a exceção quando o servidor suportar;
- `android:extractNativeLibs="false"`: bibliotecas nativas ficam
  armazenadas sem compressão e alinhadas, mapeadas direto do APK.

**Verificação de assinatura em tempo de execução:**

Código gerado no build confere, no ponto mais cedo que cada versão do
Android permite, se o APK continua assinado com o certificado da
keystore usada naquele build (o hash SHA-256 do certificado vai
embutido, codificado). Se alguém alterar o APK e reassinar com outra
chave, o processo para com uma mensagem genérica, sem dizer o que
falhou e sem abrir janela. Também para se a flag de depurável for
ligada ou se o pacote for trocado. Trocar a keystore do projeto
atualiza o hash esperado automaticamente no próximo build, porque ele
é lido da keystore que assina.

A ordem real de inicialização de um processo Android é esta, e a
verificação ocupa cada camada dela:

1. **Factory de componentes** (`android:appComponentFactory`, API 28+):
   o Android instancia a factory antes de carregar a classe
   `Application`, e cria Activity, Service, Receiver e Provider por
   ela, em todo processo do app. A factory gerada lê o certificado do
   bloco de assinatura do próprio APK e confere antes de instanciar
   qualquer coisa; se não conferir, a `Application` real nem é criada
   (construtor, inicializadores estáticos e `attachBaseContext` dela
   não rodam) e uma `Application` de guarda encerra o processo. Se o
   projeto ou uma biblioteca declara uma factory, a gerada **estende**
   a declarada em vez de substituí-la — o construtor e os
   inicializadores estáticos dessa factory declarada são o único
   código de biblioteca que roda antes da conferência, por desenho da
   plataforma. Abaixo da API 28 o atributo é ignorado e valem as
   camadas seguintes.
2. **`Application.attachBaseContext`**: se o projeto não declara uma
   `Application` própria, a gerada confere com `Context` real antes
   dos providers, do `onCreate` e de qualquer componente. Se declara,
   ela é mantida como está — trocá-la quebraria código que faz cast
   para ela, e classe Kotlin é final por padrão, então também não dá
   para herdá-la com segurança. Nesse caso, na API 28+ a factory já
   conferiu antes do construtor dela; **abaixo da API 28, o
   construtor, os inicializadores estáticos e o `attachBaseContext`
   da sua `Application` rodam antes da conferência** (o build avisa).
   É o limite da plataforma nesse cenário: se ele importa para você,
   suba o `minSdk` para 28 ou não declare `Application` própria.
3. **Provider com `initOrder` máximo**, declarado no processo
   principal e em cada processo secundário que o manifesto usa
   (componente com `android:process` sobe o processo sem os providers
   do processo principal). Providers são instalados antes do
   `Application.onCreate` e antes da Activity/Service/Receiver que
   iniciou o processo, então essa camada cobre todo ponto de entrada
   mesmo se as camadas acima forem removidas de um manifesto
   adulterado. Qualquer outro provider com `initOrder` empatado no
   máximo é rebaixado para logo abaixo da guarda, para nenhum
   inicializador de biblioteca (por exemplo o do `androidx.startup`)
   rodar antes dela por empate de ordenação. A guarda também é
   `directBootAware`, para conferir quando um componente direct-boot
   sobe o processo antes do desbloqueio.

`android:zygotePreloadName` é removido no build de distribuição (com
aviso): código de preload roda no app-zygote antes de qualquer
conferência ser possível, e preload é dica de desempenho, nunca
requisito de funcionamento.

O que isso garante, sem exagero: código apenas **adicionado** a uma
cópia reassinada — provider, receiver, service, activity ou
`Application` — não executa antes de a conferência perceber a troca
de chave e encerrar o processo. O que não garante: quem edita o APK
pode também **remover** essas declarações do manifesto e do código, e
aí o app adulterado roda. Nenhuma verificação dentro do próprio APK
muda isso; ela eleva o custo de adulterar, não cria DRM.

## Assets web locais (WebApp interno)

No build de distribuição, os arquivos de `src/main/assets/` de um
WebApp não saem legíveis no APK: cada um é comprimido e cifrado com
AES-256-GCM, com nome opaco, e o runtime gerado no build
descriptografa sob demanda ao servir a página de uma origem virtual
https. `--debug` mantém legível. A chave fica em
`secret/web-assets.key`, ao lado da keystore.

O limite é o mesmo da verificação de assinatura: quem roda o app
pode extrair o conteúdo descriptografado em execução. A proteção
impede a leitura direta do HTML/CSS/JS na descompilação; não é DRM.
Detalhes em [WEBAPP_TEMPLATES.md](WEBAPP_TEMPLATES.md).

## Mapping: guarde, nunca publique

Cada build de distribuição grava em
`build/outputs/mapping/release/`:

- `mapping.txt` — a tradução nome ofuscado → nome original;
- `seeds.txt` e `usage.txt` — o que foi mantido e o que foi removido;
- `r8-rules.pro` — as regras exatas daquele build;
- `resources-obfuscation-map.txt` — caminhos/nomes de recurso.

Esses arquivos **nunca vão dentro do APK/AAB** (o build falha se
algum aparecer no pacote). Guarde a pasta junto da versão publicada:
sem o `mapping.txt` daquela versão, um stack trace de produção vira
nomes ilegíveis sem tradução. Não publique o mapping: ele desfaz a
ofuscação para quem tiver o APK.

## Build de depuração

`--debug` gera `<app>-<versão>-debug.apk`: depurável, sem
encolhimento, sem renomeação, sem verificação de assinatura. Os
nomes ficam legíveis de propósito no debug — é o build para você
depurar no seu aparelho, com stack trace e breakpoint nos nomes
reais. **Nunca distribua um build `--debug`**: ele entrega o código
legível e aceita depurador.

## Regras próprias e exceções

- Se o seu código usa reflexão ou serialização que o R8 não enxerga,
  crie um `proguard-rules.pro` na raiz do projeto com os `-keep`
  necessários. Ele é aplicado por último, depois das regras do tamk,
  do aapt2 e das bibliotecas. Uma exceção: **não** fixe o nome de um
  componente do manifesto (`-keep class ...MainActivity`) nem busque
  componente pelo nome original em string
  (`Class.forName("...MainActivity")`) — o manifesto de distribuição
  declara o componente com nome ilegível, então nome fixado e
  manifesto discordariam e o app não abriria. Nesse caso o build
  falha nomeando o componente, em vez de entregar um APK quebrado;
  remova o keep do nome e, se a reflexão precisa de membros, use
  `-keepclassmembers,allowobfuscation`. Para traduzir nome ilegível
  de volta, use o `mapping.txt` daquela versão.
- Se você busca recurso pelo nome com `getIdentifier()`, o nome
  colapsado quebra a busca. Exima esses recursos num `resources.cfg`
  na raiz do projeto, uma linha por recurso:
  `id/txt_title#no_collapse`.

## Limites reais (sem promessa impossível)

Ofuscação **não impede** engenharia reversa de forma absoluta. Quem
tem o APK tem o binário: pode descompilar, ler o código ofuscado,
seguir a lógica com calma e até remover a verificação de assinatura
e reassinar. Nenhuma ferramenta muda isso num app distribuído.

O que esta proteção faz de verdade:

- remove os nomes e a estrutura que tornam a leitura barata: o código
  descompilado vira ruído, sem nomes de classe/método, sem arquivo
  fonte, sem linhas, sem metadados legíveis — inclusive no manifesto
  e nas classes geradas da verificação, que não aparecem mais como
  placa apontando onde a conferência mora. Isso **dificulta achar e
  remover** a verificação; não a torna impossível de achar para quem
  segue o caminho de inicialização no código ofuscado;
- encolhe o pacote removendo o que não é usado;
- fecha as portas fáceis do manifesto (backup, cleartext, depurável);
- detecta adulteração reassinada com outra chave e recusa rodar.

Ou seja: eleva muito o custo de copiar, clonar ou adulterar o app.
Não é DRM, não substitui proteger segredo no servidor (segredo
embutido no APK deve ser tratado como público) e não dispensa
assinatura com keystore guardada: quem tem a sua keystore assina
como você.
