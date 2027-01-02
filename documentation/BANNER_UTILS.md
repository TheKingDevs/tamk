# BANNER UTILITIES

Banners são construídos na camada CLI (`internal/delivery/cli/banner.go`) a partir da arte embutida de `assets/logo.ascii`, com `golang.org/x/term.GetSize()` para detecção de largura do terminal.

## Logger (`pkg/logger/logger.go`)

Logger baseado em `log/slog` com níveis customizados e cores ANSI.

### Níveis

- `LevelDebug(-4)` — cinza (`slog.LevelDebug`)
- `LevelInfo(0)` — azul (`slog.LevelInfo`)
- `LevelStep(2)` — ciano (customizado)
- `LevelSuccess(3)` — verde (customizado; 4 é o `slog.LevelWarn`)
- `LevelWarn(4)` — amarelo (`slog.LevelWarn`)
- `LevelError(8)` — vermelho (`slog.LevelError`)

### Inicialização

```go
logger.Init(verbose bool) // verbose = true ativa LevelDebug
```

### Funções

```go
logger.Debug(msg string, args ...any)
logger.Info(msg string, args ...any)
logger.Step(msg string, args ...any)
logger.Success(msg string, args ...any)
logger.Warn(msg string, args ...any)
logger.Error(msg string, args ...any)
```

### Constantes ANSI

```go
ansiReset, ansiCyan, ansiGreen, ansiYellow, ansiRed, ansiGray, ansiBlue
```

## Banner no CLI (`internal/delivery/cli/banner.go`)

A arte do logo é texto puro em `assets/logo.ascii` (cabeça do Android com antenas +
wordmark TAMK desenhados com caracteres de bloco), embutida no
binário via `go:embed` pelo pacote `assets/` — fonte única, nada é
lido do disco em runtime e nenhuma ferramenta externa é executada.
O formato do arquivo (variantes `@full` 58×9 e `@compact` 37×8,
colunas do robô, linha de legenda) está documentado no próprio
arquivo. A cor é aplicada pelo renderizador por região: robô em
verde Android (`#3DDC84`), wordmark em azul céu, legendas em cinza;
sem cor, o layout é idêntico.

- `renderBanner(width, captions, style)` — escolhe a arte completa,
  a compacta (terminal estreito, ex. celular em retrato) ou um
  wordmark em texto puro abaixo de 37 colunas; o robô nunca é
  truncado nem quebra no meio. Legendas (subtítulo, versão) ficam à
  direita do robô quando cabem e descem para baixo da arte quando
  não cabem.
- `currentBannerStyle()` / `logger.ColorEnabled()` — cor só em
  terminal real; nunca em pipe/log, com `NO_COLOR` presente ou
  `TERM=dumb`. Profundidade pela capacidade anunciada: truecolor
  (`COLORTERM=truecolor|24bit`), 256 cores (`TERM=*256color`) ou
  ANSI básico.
- `showBanner()` (wizard), shell interativo e `tamk version` (só em
  terminal; saída redirecionada mantém o texto puro estável para
  scripts) exibem o logo. O `help` não leva arte: é texto de
  referência, frequentemente capturado.
- `termWidth()` — largura real via `golang.org/x/term.GetSize()`
  (fallback 80 sem terminal); larguras estreitas são reportadas
  como são para o banner degradar graciosamente.
- `separator(char, color, width)` — linha repetindo caractere, sem
  escapes quando a cor está desligada.

```go
showSuccessBanner(name, projType, projPath, pkg string)
```

Não existem classes `Banner`, `DynamicBanner` ou enum `BannerStyle`
exportados; o estilo de cor é interno ao pacote CLI.

## Mudanças da v1.0.0

| Antes | Depois |
| :--- | :--- |
| `tput cols` para largura do terminal | `golang.org/x/term.GetSize()` |
| Ferramenta externa de ASCII art para o banner | Arte em texto puro embutida (`assets/logo.ascii`), renderizada em Go; nenhuma ferramenta externa é executada e não há cadeia de fallback de fontes |

---

