# 📦 Guia de Instalação

O T.A.M.K é um único binário autossuficiente: os templates de projeto
e o catálogo de bibliotecas vão embutidos no executável. Instalar é
copiar esse arquivo para um local global — não há árvore de assets
para implantar nem variável de ambiente obrigatória. O estado do
usuário (ferramentas baixadas, bibliotecas instaladas, caches,
keystores e overrides opcionais) fica em `~/.tamk` e é criado pelo
próprio tamk. Detalhes e justificativa em
[SELF_CONTAINED_BINARY.md](SELF_CONTAINED_BINARY.md).

---

## 📱 Termux (Android)

```bash
pkg update && pkg upgrade
pkg install -y golang openjdk-21 kotlin wget zip apksigner aapt2 git
git clone https://github.com/TheKingDevs/tamk.git
cd tamk
make build-arm
cp bin/tamk-android-arm64 $PREFIX/bin/tamk
chmod +x $PREFIX/bin/tamk
tamk version
```

Ou pelo instalador, que faz o mesmo:

```bash
bash scripts/install-termux.sh
```

👉 [Instruções detalhadas →](INSTALLATION_TERMUX.md)

---

## 🐧 Linux

```bash
git clone https://github.com/TheKingDevs/tamk.git
cd tamk
bash scripts/install-linux.sh   # instala em ~/.local/bin/tamk
tamk version
```

👉 [Instruções detalhadas →](INSTALLATION_LINUX.md)

---

## 🍎 macOS

```bash
git clone https://github.com/TheKingDevs/tamk.git
cd tamk
bash scripts/install-macos.sh   # instala em ~/.local/bin/tamk
tamk version
```

👉 [Instruções detalhadas →](INSTALLATION_MACOS.md)

---

## 🪟 Windows

```cmd
git clone https://github.com/TheKingDevs/tamk.git
cd tamk
scripts\install-windows.bat
```

Instala em `%LocalAppData%\Programs\tamk\tamk.exe` e adiciona o
diretório ao PATH do usuário. Abra um terminal novo depois.

👉 [Instruções detalhadas →](INSTALLATION_WINDOWS.md)

---

## Verificação

```bash
tamk version
tamk --help
tamk create
```

## Atualização

`tamk update` substitui só o executável instalado, no lugar, sem
tocar em `~/.tamk`. A partir de um checkout, `bash scripts/update.sh`
faz o mesmo depois de vet e testes.

## Desinstalação

```bash
# Termux
rm $PREFIX/bin/tamk

# Linux/macOS
rm ~/.local/bin/tamk

# Estado do usuário (opcional, apaga ferramentas e keystores)
rm -rf ~/.tamk
```

No Windows, apague `%LocalAppData%\Programs\tamk` e, se quiser o
estado, `%USERPROFILE%\.tamk`.

## Migração de instalações antigas

Instaladores antigos implantavam templates e o catálogo em `~/.tamk`.
Esses arquivos agora são overrides do usuário e continuam vencendo os
assets embutidos. Se você não os personalizou, apague
`~/.tamk/templates/` e `~/.tamk/libs/libraries.json` para usar os
assets embutidos da versão atual. Um binário antigo em `~/.tamk/bin/`
pode ser removido: o binário global o substitui.
