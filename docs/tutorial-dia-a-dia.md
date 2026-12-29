# Tutorial Prático: Usando o `bbstack` no Dia a Dia (Direto pela sua IA)

> [Read this guide in English](daily-workflow.md)

Você **não precisa decorar flags ou comandos de terminal** para aproveitar o `bbstack`. A forma mais prática de usar no dia a dia é simplesmente **pedir para a sua IA** (**Antigravity**, **Claude Code**, **OpenCode** ou **Gemini CLI**) configurar, consultar, salvar e atualizar o seu contexto — enquanto tudo permanece **100% local e privado** na sua máquina, com isolamento físico entre `work` e `personal`.

---

## Passo 0 — Instalação e Setup Pedindo para a IA

### 1. Instale o binário (uma única vez)

```bash
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
TAR="bbstack_0.1.0_${OS}_${ARCH}.tar.gz"
curl -fsSLO "https://github.com/b92c/bbstack/releases/download/v0.1.0/${TAR}"
curl -fsSLO "https://github.com/b92c/bbstack/releases/download/v0.1.0/checksums.txt"
sha256sum -c --ignore-missing checksums.txt 2>/dev/null \
  || shasum -a 256 -c --ignore-missing checksums.txt
tar -xzf "${TAR}" bbstack && sudo mv bbstack /usr/local/bin/bbstack
rm -f "${TAR}" checksums.txt
```

*(Ou via Go: `CGO_ENABLED=0 go install github.com/b92c/bbstack/cmd/bbstack@v0.1.0`)*

### 2. Cole este prompt na sua IA para configurar tudo

Abra o **Antigravity**, **Claude Code** ou **OpenCode** e mande:

> **"Configure o `bbstack` nesta máquina para mim. Todos os repositórios em `~/work/**` pertencem ao perfil `work` (`isolation: strict`) e os em `~/repos/**` pertencem ao perfil `personal`. Rode `bbstack init`, conecte todos os meus agentes (`bbstack setup all`), crie as regras de instrução para que vocês sempre consultem e atualizem o contexto via MCP, e valide tudo com `bbstack doctor`."**

A própria IA vai:
- Criar os bancos SQLite fisicamente isolados em `~/.local/share/bbstack/profiles/{work,personal}/memory.db`;
- Fazer backup automático (`.bbstack.bak`) e registrar o servidor MCP + hooks em **Claude Code**, **Antigravity**, **Gemini CLI** e **OpenCode**;
- Configurar as regras de uso automático (por exemplo, `GEMINI.md`, `CLAUDE.md`, `AGENTS.md`);
- Validar saúde, isolamento e ausência de segredos literais via `bbstack doctor`.

> **Privacidade por padrão:** nunca cole chaves ou tokens em arquivos YAML. Para criptografia em repouso no perfil corporativo, peça: *"Ative criptografia AES-XTS no perfil `work` usando referência de variável de ambiente (`env:BBSTACK_WORK_DB_KEY`)."*

---

## Como Usar no Dia a Dia (Prompts Prontos)

### 1. Começando uma tarefa em qualquer repositório

Quando você abre um projeto, os hooks (`SessionStart`) já injetam o contexto mínimo automaticamente — sem poluir seu `git status`. Se quiser garantir que a IA busque tudo antes de codar:

> **"Antes de começar, consulte o contexto e as memórias deste repositório no `bbstack` para a tarefa: `<descreva sua tarefa>`."**

Por baixo dos panos, a IA chama `bbstack_get_context` e carrega apenas as skills relevantes (`bbstack_load_skill`) respeitando o orçamento de tokens.

### 2. Salvando decisões, regras e armadilhas pelo chat

Descobriu um bug chato, uma convenção do time ou uma decisão de arquitetura? Não precisa sair do chat:

> **"Registre no `bbstack` que neste repositório sempre usamos `BEGIN IMMEDIATE` nas transações de escrita SQLite WAL para evitar `SQLITE_BUSY`."**

> **"Salve como regra fixa (`--pin`) no meu perfil `personal` que minha máquina tem 8 GB de RAM, então sempre priorize modelos locais leves como `qwen2.5:3b`."**

- A IA grava via `bbstack_record_event` (ou `bbstack remember --pin` quando você pedir regra fixa), sempre passando pelo **DLP local** que remove tokens, JWTs, chaves PEM/PGP e URIs de banco com senha.

### 3. Trocando de agente no meio da tarefa

Atingiu o limite do Claude Code e quer continuar no **Antigravity** ou **OpenCode**? Basta abrir o outro agente na mesma pasta e dizer:

> **"Consulte o `bbstack` sobre o que já decidimos e os últimos problemas encontrados neste repositório antes de continuar a refatoração."**

Os dois agentes compartilham o **mesmo banco local** do perfil ativo — zero necessidade de reexplicar o projeto.

### 4. Atualizando ou invalidando regras antigas

Mudou de biblioteca ou uma regra antiga ficou obsoleta? Fale direto com a IA:

> **"Atualize o `bbstack`: aquela regra antiga de usar `gorm.Preload` ficou obsoleta porque migramos para `sqlc`. Marque ela como `outdated` e registre o novo padrão."**

A IA chama `bbstack_feedback_memory` (com `verdict="outdated"`) ou `bbstack forget` e persiste a nova decisão.

### 5. Isolamento automático: `work` ↔ `personal` ↔ `quarantine`

Você não precisa ficar trocando perfil manualmente:
- `~/work/**` → abre o banco isolado **`work`** (`isolation: strict`);
- `~/repos/**` → abre o banco isolado **`personal`**;
- Qualquer clone temporário desconhecido → entra automaticamente em **`quarantine`** (somente leitura L0, **zero escrita** em banco e **zero envio** para LLMs externos).

Quer conferir se um repo está isolado do jeito certo? Pergunte para a IA:

> **"Rode `bbstack explain` neste repositório e me mostre qual perfil está ativo, quais memórias estão sendo injetadas e quantos tokens estão em uso."**

### 6. Consolidando aprendizados (Dream System & Dashboard)

No fim da semana (ou quando quiser revisar o que o `bbstack` aprendeu):

> **"Rode `bbstack dream run --profile personal` usando meu Ollama local e me diga se há diffs pendentes para revisar."**

Depois, no terminal, abra a interface interativa para aprovar (`a`), rejeitar (`r`) ou pular (`s`) qualquer sugestão antes que qualquer `SKILL.md` seja alterado:

```bash
bbstack dream review
# ou explore tudo em um só lugar:
bbstack dashboard
```

---

## Referência Rápida de CLI (Opcional)

Se preferir rodar direto no terminal em vez de pedir para a IA:

| Ação | Comando |
| :--- | :--- |
| Inicializar perfis | `bbstack init --work-path "~/work/**" --personal-path "~/repos/**"` |
| Conectar todos os agentes | `bbstack setup all` |
| Diagnosticar saúde e isolamento | `bbstack doctor` |
| Ver perfil, tokens e memórias ativas | `bbstack explain --repo . --task "<tarefa>"` |
| Salvar regra permanente (`--pin`) | `bbstack remember "<regra>" --kind rule --pin` |
| Listar / buscar memórias | `bbstack memory list` · `bbstack memory search "<termo>"` |
| Remover uma memória | `bbstack forget <id>` |
| Abrir dashboard TUI | `bbstack dashboard` |
| Revisar sugestões do Dream | `bbstack dream review` |
| Exportar prompt (chat web sem MCP) | `bbstack export-prompt --repo . --task "<tarefa>" \| pbcopy` |
| Validar integridade (`eval`) | `bbstack eval` |
