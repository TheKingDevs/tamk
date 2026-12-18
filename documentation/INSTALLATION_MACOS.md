# 🍎 Instalação do TAMK no macOS

O binário do T.A.M.K é autossuficiente: templates e catálogo de
bibliotecas vão embutidos nele. A instalação coloca o executável em
`~/.local/bin/tamk`, sem sudo, sem implantar assets e sem editar
arquivos de shell. O estado do usuário fica em `~/.tamk`. Veja
[SELF_CONTAINED_BINARY.md](SELF_CONTAINED_BINARY.md).

## Dependências

Go 1.26+ para compilar (o instalador usa o Homebrew só se o Go não
existir); OpenJDK 21 e Kotlin para compilar APKs, ou deixe o
`tamk setup` baixar as ferramentas de build para `~/.tamk/tools`.

## Instalação

```bash
git clone https://github.com/TheKingDevs/tamk.git
cd tamk
bash scripts/install-macos.sh
tamk version
```

Se `~/.local/bin` não estiver no seu PATH, o instalador avisa e
mostra a linha exata para adicionar ao seu arquivo de shell:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

Um binário baixado de uma release pode precisar da quarentena
removida: `xattr -d com.apple.quarantine ~/.local/bin/tamk`.

## Atualização e remoção

`tamk update` substitui só o executável instalado, sem tocar em
`~/.tamk`. Para remover: `rm ~/.local/bin/tamk` e, se quiser apagar o
estado, `rm -rf ~/.tamk`.

## Migração de instalações antigas

Se existir `~/.tamk/templates/` ou `~/.tamk/libs/libraries.json` de
um instalador antigo, esses arquivos são overrides e vencem os assets
embutidos. Apague-os se não foram personalizados. Um binário antigo
em `~/.tamk/bin/` pode ser removido.
