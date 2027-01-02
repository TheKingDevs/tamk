# Sistema de Atualizações do T.A.M.K

Atualização manual com `tamk update`, com níveis de prioridade: só CRITICAL instala sem perguntar, todos os demais níveis perguntam antes. Nenhum comando checa atualização na inicialização.

---

## Visão Geral

- Verificação manual via GitHub API, só quando você roda `tamk update` (sem checagem na inicialização)
- Níveis de prioridade (CRITICAL → instala sem perguntar; PATCH/MAJOR/MINOR/OPTIONAL → pergunta)
- Cache de 6 horas para evitar requisições excessivas
- Notificações visuais com banners coloridos
- `UpdateUseCase.Check()` consulta a GitHub API, retorna info, exibe ao usuário

---

## Níveis de Atualização

| Nível | Descrição | Comportamento |
| :--- | :--- | :--- |
| 🔴 **CRITICAL** | Segurança, bugs críticos | Instalação **automática** |
| 🟡 **PATCH** | Correções menores | Pergunta antes de instalar |
| 🟢 **MAJOR** | Novas funcionalidades | **Pergunta** ao usuário |
| 🔵 **MINOR** | Melhorias incrementais | **Pergunta** ao usuário |
| ⚪ **OPTIONAL** | Cosmético/docs | **Pergunta** ao usuário |

### Detecção de Nível

1. **Versão semântica**: Compara major.minor.patch
2. **Palavras-chave nas notas de release**:
   - `critical`, `security`, `urgent` → CRITICAL
   - O nível vem da diferença semver (major/minor/patch); só `critical`/`security`/`urgent` nas notas elevam para CRITICAL
   - Mudança major → MAJOR
   - Mudança minor → MINOR

---

## Canal de atualização

A seleção respeita o canal do binário em execução:

- Binário estável só recebe release estável mais nova; nunca é
  empurrado para uma prerelease.
- Binário prerelease (a linha beta experimental) atualiza para a
  prerelease mais nova ou para a estável seguinte.
- Draft nunca é instalável; mesma versão e downgrade nunca são
  oferecidos. A ordenação é semver completa, incluindo
  prerelease (`2.0.0-beta.3` > `2.0.0-beta.2`, `2.0.0` >
  `2.0.0-beta.3`).
- Build de desenvolvimento com carimbo git-describe
  (`1.0.0-177-g06f745c`) pertence ao canal da versão base —
  estável nesse exemplo, beta em `2.0.0-beta.5-3-gabcdef0` — e
  ordena depois da própria tag e antes de qualquer release
  posterior. Sem release estável publicada, `tamk update`
  responde isso com clareza, nomeando a prerelease experimental
  só como download manual, com a mesma saída de "sem
  atualização"; nunca erro de parse da própria versão.

A correção do canal vale a partir da próxima publicação de cada
linha: binários já publicados que recusavam alvo prerelease
continuam precisando de download manual uma última vez.

---

## Como Usar

```bash
# Verificação manual
tamk update
```

---

## Funcionamento Interno

### Cache
- Local: per-user cache dir (`os.UserCacheDir()/tamk/update_cache.json`), falling back to the resolved temp root — never a predictable shared temp path, and never a bare `/tmp` inside Termux, where that path does not exist
- TTL: 6 horas
- Ignorado em `update` ou se corrompido

### Update Method

The binary is the whole distribution (templates and catalog are
embedded), so an update replaces exactly one file: the running
executable, in place, wherever it was installed (`$PREFIX/bin`,
`~/.local/bin`, `%LocalAppData%\Programs\tamk`). The exact release
asset for the platform is downloaded over HTTPS from this project's
releases, verified against the release `SHA256SUMS.txt` when
published and by running the staged binary before the swap. State
and overrides under `~/.tamk` are never touched. See
[SELF_CONTAINED_BINARY.md](SELF_CONTAINED_BINARY.md).

### Fluxo

```
1. `tamk update` (manual) → verificar GitHub API → cache válido?
2. Nova versão? → Detectar nível
3. Somente CRITICAL → instalar sem perguntar; PATCH/MAJOR/MINOR/OPTIONAL perguntam antes
4. Atualizar → Sucesso? → OK
```

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Update System</sub>
</div>
