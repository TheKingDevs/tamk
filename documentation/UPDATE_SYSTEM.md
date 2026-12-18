# Sistema de Atualizações do T.A.M.K

Sistema de atualizações automáticas com níveis de prioridade.

---

## Visão Geral

- Detecção automática via GitHub API
- Níveis de prioridade (CRITICAL → auto-install, MAJOR/MINOR → prompt)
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
| ⚪ **OPTIONAL** | Cosmético/docs | **Notifica** apenas |

### Detecção de Nível

1. **Versão semântica**: Compara major.minor.patch
2. **Palavras-chave nas notas de release**:
   - `critical`, `security`, `urgent` → CRITICAL
   - O nível vem da diferença semver (major/minor/patch); só `critical`/`security`/`urgent` nas notas elevam para CRITICAL
   - Mudança major → MAJOR
   - Mudança minor → MINOR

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
1. Verificar GitHub API → cache válido?
2. Nova versão? → Detectar nível
3. Somente CRITICAL → auto-instalar; demais níveis perguntam antes
4. MAJOR/MINOR → Perguntar usuário
5. Atualizar → Sucesso? → OK
```

---

<div align="center">
  <sub>T.A.M.K v1.0.0 — Update System</sub>
</div>
