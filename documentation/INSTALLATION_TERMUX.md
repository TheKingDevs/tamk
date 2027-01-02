# 📱 Instalação do TAMK no Termux (Android)

O binário do T.A.M.K é autossuficiente: templates e catálogo de
bibliotecas vão embutidos nele. Instalar é colocar o executável em
`$PREFIX/bin` — o único diretório do PATH padrão do Termux — e usar
de qualquer diretório. Não é preciso exportar `TAMK_HOME`, editar o
`~/.bashrc` nem implantar assets. O estado do usuário fica em
`~/.tamk`. Veja [SELF_CONTAINED_BINARY.md](SELF_CONTAINED_BINARY.md).

## Dependências

```bash
pkg update && pkg upgrade
pkg install -y golang openjdk-21 aapt2 aapt git
```

Só as ferramentas nativas vêm do `pkg` (`aapt2` e `aapt`, que traz o
`zipalign` — não existe pacote `zipalign`). O compilador Kotlin e os
jars `apksigner`/`d8`/`r8`/`bundletool` são multiplataforma: o
`tamk setup` (e o `tamk build`, com confirmação) baixa as versões
fixadas das fontes oficiais para `~/.tamk/tools`. Se algo faltar, o
`tamk build` interativo oferece instalar/baixar na hora; sem
terminal, ele imprime o comando exato.

## Instalação a partir do código-fonte

```bash
git clone https://github.com/TheKingDevs/tamk.git
cd tamk
make build-arm
cp bin/tamk-android-arm64 $PREFIX/bin/tamk
chmod +x $PREFIX/bin/tamk
```

`make build-arm` gera o binário `android/arm64`, que é o que o Termux
executa; um build `linux/arm64` desliga os caminhos específicos do
Termux.

## Instalação pelo script

```bash
bash scripts/install-termux.sh
```

O script compila e instala em `$PREFIX/bin/tamk` atomicamente, sem
implantar assets e sem editar arquivos de shell.

## Instalação a partir de uma release

```bash
pkg install wget
wget https://github.com/TheKingDevs/tamk/releases/download/<versão>/tamk-android-arm64
chmod +x tamk-android-arm64
mv tamk-android-arm64 $PREFIX/bin/tamk
```

Confira o download contra o `SHA256SUMS.txt` da release.

## Verificação e primeiros passos

```bash
tamk version
tamk setup     # instala/baixa as ferramentas fixadas, extrai o android.jar embutido (sem baixar SDK) e gera a keystore de debug
tamk create    # assistente de criação (de qualquer diretório)
tamk build     # dentro do projeto criado
```

## Atualização e remoção

`tamk update` substitui só o executável em `$PREFIX/bin`, sem tocar
em `~/.tamk`. Para remover: `rm $PREFIX/bin/tamk` e, se quiser apagar
o estado, `rm -rf ~/.tamk`.

## Migração de instalações antigas

Se existir `~/.tamk/templates/` ou `~/.tamk/libs/libraries.json` de
um instalador antigo, esses arquivos são overrides e vencem os assets
embutidos. Apague-os se não foram personalizados. Um binário antigo
em `~/.tamk/bin/` pode ser removido.

## Limites do Termux

Não há `/usr` nem `/tmp` utilizável no caminho padrão (o temporário é
`$PREFIX/tmp`), e `/sdcard` é `noexec`, sem symlink nem chmod — por
isso o binário fica em `$PREFIX/bin` e o estado em `~/.tamk`, ambos no
diretório privado do app. Fontes e detalhes em
[SELF_CONTAINED_BINARY.md](SELF_CONTAINED_BINARY.md).
