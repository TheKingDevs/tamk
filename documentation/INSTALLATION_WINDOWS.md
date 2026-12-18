# 🪟 Instalação do TAMK no Windows

O binário do T.A.M.K é autossuficiente: templates e catálogo de
bibliotecas vão embutidos nele. A instalação coloca o executável em
`%LocalAppData%\Programs\tamk\tamk.exe`, sem administrador, sem
implantar assets e sem definir `TAMK_HOME`. O estado do usuário fica
em `%USERPROFILE%\.tamk`. Veja
[SELF_CONTAINED_BINARY.md](SELF_CONTAINED_BINARY.md).

## Dependências

Go 1.26+ para compilar (https://go.dev/dl/); um JDK 21 para compilar
APKs, ou deixe o `tamk setup` baixar as ferramentas de build para
`%USERPROFILE%\.tamk\tools`.

## Instalação

```cmd
git clone https://github.com/TheKingDevs/tamk.git
cd tamk
scripts\install-windows.bat
```

O instalador adiciona `%LocalAppData%\Programs\tamk` ao PATH do
usuário uma única vez. Abra um terminal novo e verifique:

```cmd
tamk version
tamk create
```

Também dá para usar o `tamk-windows-amd64.exe` de uma release:
renomeie para `tamk.exe`, coloque em
`%LocalAppData%\Programs\tamk` e adicione esse diretório ao PATH do
usuário. Confira o download contra o `SHA256SUMS.txt` da release.

## Atualização e remoção

`tamk update` substitui só o executável instalado, sem tocar em
`%USERPROFILE%\.tamk`. Para remover, apague
`%LocalAppData%\Programs\tamk` e, se quiser apagar o estado,
`%USERPROFILE%\.tamk`.

## Migração de instalações antigas

Se existir `%USERPROFILE%\.tamk\templates\` ou
`%USERPROFILE%\.tamk\libs\libraries.json` de um instalador antigo,
esses arquivos são overrides e vencem os assets embutidos. Apague-os
se não foram personalizados. Um binário antigo em
`%USERPROFILE%\.tamk\bin\` pode ser removido.
