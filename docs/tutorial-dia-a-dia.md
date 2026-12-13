# Tutorial Prático: O Dia a Dia de Desenvolvedor com `bbstack`

Este guia mostra como usar o `bbstack` na rotina real de engenharia — alternando entre repositórios da empresa (`work`), projetos pessoais (`personal`), clones temporários desconhecidos (`quarantine`) e múltiplos agentes de IA (**Claude Code**, **Gemini CLI**, **OpenCode** e modelos web sem MCP) sem duplicar arquivos nos repositórios e sem vazar segredos ou contexto corporativo.

---

## Visão Geral do Fluxo Diário

```mermaid
flowchart LR
    S0["Setup Unico (1x)<br/>init + doctor + setup all"] --> S1["Inicio da Feature<br/>Hook L0 + explain + override"]
    S1 --> S2["Durante o Codigo<br/>remember + search + troca de agente"]
    S2 --> S3["Code Review<br/>bbstack:review + SKILL.md lint"]
    S3 --> S4["Troca de Contexto<br/>work <-> personal <-> quarantine"]
    S4 --> S5["Fim do Dia / Semana<br/>dream run -> dream review [a/r/s]"]
```

---

## Capítulo 0 — Setup Único (5 minutos)

Você faz esta etapa uma única vez na máquina. Seus repositórios **continuam exatamente onde já estão** no disco — não é preciso mover pastas nem criar symlinks manuais.

### 1. Instalar o binário (Zero-CGO)

```bash
CGO_ENABLED=0 go install github.com/b92c/bbstack/cmd/bbstack@latest
export PATH="$(go env GOPATH)/bin:$PATH"
```

### 2. Inicializar a estrutura XDG e os perfis

```bash
bbstack init --work-path "~/work/**" --personal-path "~/personal/**"
```

Isso cria:
- `~/.config/bbstack/` — `config.yaml`, `skills/` globais, `profiles/{personal,work}/` e um `.gitignore` defensivo (que bloqueia `profiles/work/` e bancos `.db`).
- `~/.local/share/bbstack/` — bancos SQLite isolados (`profiles/<perfil>/memory.db`), cache de stack e modelos locais.
- `~/.local/state/bbstack/` — trilhas de auditoria DLP (`audit-*.log`) e locks de execução.

### 3. Configurar compliance do perfil `work`

Edite `~/.config/bbstack/profiles/work/profile.yaml` para travar o isolamento corporativo, habilitar criptografia AES-XTS opcional em repouso e restringir qual LLM o Dream System pode chamar:

```yaml
name: work
isolation: strict          # exige match de caminho (~/work/**) além do git remote
match:
  git_remotes:
    - "github.com/minha-empresa/*"
  paths:
    - "~/work/**"

encryption:
  enabled: true
  key_ref: env:BBSTACK_WORK_DB_KEY   # nunca cole chaves literais no YAML

egress:
  allow_external_llms: true
  block_unlisted: true
  allowed_providers:
    - id: corp-vertex
      type: vertex_ai
      model: gemini-2.5-flash
      api_key_ref: env:CORP_VERTEX_KEY

dlp:
  enabled: true
  mode: redact_and_log     # ou block_on_match para impedir gravação quando achar segredo
  custom_patterns:
    - name: CORP_INTERNAL_TOKEN
      regex: "corp_live_[a-zA-Z0-9]{24,}"

dream:
  enabled: true
  provider_ref: corp-vertex
  daily_cost_cap_usd: 0.50

context:
  bootstrap_token_budget: 2500
  on_demand_token_budget: 6000
  embeddings: local_only
  embedding_model: bge-small-en-v1.5-q8
```

> [!TIP]
> Nunca salve segredos diretamente nos arquivos YAML. Use sempre `env:NOME_DA_VAR` ou `keychain:NOME_DO_SERVICO` (no macOS).

### 4. Validar saúde e conectar os agentes Tier-1

```bash
bbstack doctor
bbstack setup all
```

O `bbstack setup all` cria backups `.bbstack.bak` e registra o servidor MCP + hooks de ciclo de vida de forma idempotente no **Claude Code**, **Gemini CLI** e **OpenCode**.

### 5. (Opcional) Baixar um modelo local leve de embeddings

Para habilitar busca semântica 100% offline (combinada com FTS5 via RRF nos servidores MCP e no Dream System, sem pesar nos hooks de terminal):

```bash
bbstack models list
bbstack models pull bge-small-en-v1.5-q8   # ~33 MB (inglês + código)
# ou para notas bilíngues PT-BR + EN:
bbstack models pull multilingual-e5-small-q8
```

---

## Capítulo 1 — Manhã: Começando uma Feature no Repo Corporativo

Você entra em um serviço da empresa (`~/work/payments-api`) e abre o terminal com seu agente preferido:

```bash
cd ~/work/payments-api
```

### O que acontece automaticamente na abertura da sessão

O hook `SessionStart` executa em ~11 ms (com deadline estrito de 30 ms para nunca travar seu terminal), detecta o repositório e a stack (`go`, `grpc`, `postgres`, etc.) e injeta apenas o **L0 Manifest** (~50–150 tokens) com o perfil ativo (`work`), `repo_id` canônico e a lista de skills relevantes sugeridas.

### Checar exatamente o que o agente está recebendo

Antes ou durante a tarefa, use `bbstack explain` para inspecionar o orçamento de tokens e evitar *context bloat*:

```bash
bbstack explain --repo . --task "implementar retry idempotente no webhook"
```

Saída típica:
- `[L0] manifest` (~49 tokens)
- `[locked] security-baseline` (~38 tokens — regra global travada que nenhuma camada inferior pode sobrescrever)
- `[L1] code-review` (~55 tokens — resumo executivo, sem carregar exemplos longos ainda)
- `git status --porcelain`: **100% limpo**.

### Guardar peculiaridades locais do repositório sem sujar o Git

Esse serviço legado exige rodar `make proto` antes dos testes ou tem uma regra específica do seu time que não cabe no `README.md`? Crie um *External Override*:

```bash
bbstack override edit --repo .
```

O comando abre um arquivo seguro fora do repositório (dentro de `~/.config/bbstack/profiles/work/overrides/`), carregado automaticamente apenas quando você trabalha nesse repo (e compartilhado entre todos os `git worktree` dele).

### Iniciando o desenho com o agente via MCP

No chat do Claude Code, Gemini CLI ou OpenCode:
1. Acione o prompt MCP **`bbstack:architect`** (ou peça para o agente chamar `bbstack_get_context` com o resumo da tarefa).
2. Se precisar das instruções completas (**L2**) ou referências profundas (**L3**) de uma skill, o agente chama `bbstack_load_skill(skill_ids=["backend-go"], level="L2")`.

---

## Capítulo 2 — Meio-Dia: Alternando entre Agentes sem Perder Contexto

Imagine que você resolveu um bug sutil no Claude Code, atingiu o limite da janela ou quer delegar uma etapa mais barata para o OpenCode (com modelo local) ou Gemini CLI.

### 1. Registrar aprendizados no ato

Se você descobriu uma armadilha real do projeto (por exemplo, um caso de `N+1` ou uma quirk de configuração), grave como regra permanente para não repetir na próxima semana:

```bash
bbstack remember "Sempre usar gorm.Preload(\"Items\") em webhook_deliveries para evitar queries N+1" \
  --repo . \
  --kind anti_pattern \
  --pin
```

- `--pin` fixa a memória com `score` inicial alto e **isenta de decaimento temporal**.
- Quando o próprio agente descobre algo via MCP `bbstack_record_event`, o `bbstack` aplica o DLP automaticamente, restringe o escopo ao repositório atual (`repo`) e grava como `candidate` (evitando envenenamento de contexto global).

### 2. Trocar de agente no mesmo repositório

Ao abrir o **OpenCode** ou **Gemini CLI** na mesma pasta:
- Você **não precisa reexplicar nada**: o outro agente consulta `bbstack_search_memory` (ou você checa no terminal) e encontra a regra na hora:

```bash
bbstack memory search "webhook N+1" --repo .
bbstack memory list --repo . --pinned
```

### 3. Corrigir ou invalidar uma memória obsoleta na hora

Se uma regra antiga ficou errada após um upgrade de biblioteca:
- Pelo agente: ele chama `bbstack_feedback_memory(learning_id="lrn-...", verdict="outdated", reason="migrado para sqlc")`.
- Pelo terminal:

```bash
bbstack forget lrn-813ded66a739 --repo .
```

### 4. Precisou colar contexto em um chat web sem MCP?

Use o fallback universal que compila tudo dentro de um limite de tokens direto para o clipboard:

```bash
bbstack export-prompt --repo . --task "revisar migração de tabela webhooks" --budget 4000 | pbcopy
```

---

## Capítulo 3 — Tarde: Code Review Crítico com Skills Componíveis

### Criando sua própria Skill v2 reutilizável

Crie `~/.config/bbstack/skills/backend-go/SKILL.md`:

```markdown
---
schema_version: 2
id: backend-go
name: Go Backend Engineering
priority: 90
roles: [backend, code-review]
match:
  files: ["go.mod", "go.work"]
  dependencies:
    any: ["google.golang.org/grpc", "gorm.io/gorm"]
  intents: ["grpc", "api", "database", "concurrency"]
budget:
  summary_max_tokens: 150
  full_max_tokens: 1200
---

<!-- L1: SUMMARY -->
- Propague `context.Context` com deadline explícito em toda I/O e chamada gRPC.
- Faça wrap de erros com `%w` para preservar `errors.Is`/`errors.As`.

<!-- L2: FULL -->
## Regras Detalhadas de Go
1. Sempre feche `rows.Close()` e cheque `rows.Err()` após loops `sql.Rows`.
2. Nunca ignore erros de `Close()` em arquivos gravados.
```

Valide todas as suas skills (schema, ciclos em `requires` e estouro de tokens):

```bash
bbstack skills list
bbstack skills lint
```

### Rodando a revisão no agente

Use o prompt MCP **`bbstack:review`** antes de abrir o PR. O agente compõe automaticamente `code-review` + `security-baseline` + sua skill de stack (`backend-go`) + memórias `anti_pattern` do repositório.

---

## Capítulo 4 — Fim de Tarde: Mudando para Projeto Pessoal e Clones Desconhecidos

### 1. Troca limpa para `personal`

Quando você faz `cd ~/personal/meu-lab`, o `bbstack` resolve o perfil **`personal`**:
- Lê e grava apenas em `~/.local/share/bbstack/profiles/personal/memory.db`.
- É **fisicamente impossível** que uma busca ou contexto de `personal` acesse memórias, overrides ou skills de `work`.

### 2. Proteção automática em repositórios desconhecidos (`quarantine`)

Baixou um repositório aleatório de terceiros em `~/Downloads/repo-suspeito`?
- Como ele não casa com `~/work/**` nem `~/personal/**`, entra automaticamente em **`quarantine`**.
- Sessões, eventos, overrides, `git status` e chamadas externas de LLM ficam **bloqueados**, prevenindo exfiltração e *prompt injection* vindo de repositórios não confiáveis.

### 3. Auditoria de segredos (DLP)

Quer conferir se algum hook ou registro tentou salvar uma chave de API, JWT ou string de conexão com senha?

```bash
bbstack audit
```

O motor DLP local mascara automaticamente padrões sensíveis (`[REDACTED:OPENAI_KEY]`, `[REDACTED:DB_CONN_PASSWORD]`, etc.) antes de gravar no SQLite e antes de enviar qualquer resumo para LLMs.

---

## Capítulo 5 — Fechando o Dia / Sexta-Feira: Dream System & Evolução de Skills

Durante o uso normal, os hooks `post-tool` e `stop` capturam em segundo plano os comandos de build/teste rodados e os arquivos tocados. No fim do dia ou uma vez por semana, você consolida esse aprendizado.

### 1. Pré-visualizar a consolidação (sem alterar o banco)

```bash
bbstack dream run --profile personal --dry-run
```

### 2. Executar o Dream System

```bash
bbstack dream run --profile personal --now
```

O pipeline de consolidação:
1. Executa uma segunda passada do DLP antes de montar qualquer prompt.
2. Consulta o **Ground-Truth Correlator** no Git: se uma alteração do agente sofreu `git revert` ou reescrita manual logo após a sessão, o padrão é **penalizado (`-20`)**; commits mantidos e testados recebem reforço positivo (`+8`).
3. Extrai apenas aprendizados com citação verificável da sessão, deduplica com vizinhos locais e aplica decaimento temporal ($\lambda = 0.015$/dia) em memórias antigas nunca acessadas.
4. Quando uma regra atinge maturidade real (`score >= 85`, `confidence >= 0.75`, validada em `>= 3` sessões e `>= 2` dias distintos sem evidência negativa), gera uma **proposta de promoção** — nunca alterando seu `SKILL.md` sem permissão.

### 3. Revisar e aprovar promoções na TUI

```bash
bbstack dream review --profile personal
```

Na interface interativa você vê o *diff* exato para o `SKILL.md` do perfil e decide com confirmação `[y/N]`:
- **`a`** — Aprovar e aplicar patch atomicamente (com confirmação `y`/`N`, backup `.bak` e validação de schema em memória antes de gravar).
- **`r`** — Rejeitar proposta (com confirmação `y`/`N`, retornando o aprendizado para `verified`).
- **`s`** — Pular para revisar depois.
- **`q`** — Sair.

Para acompanhar histórico de execuções, tokens e custo estimado:

```bash
bbstack dream report --profile personal
```

### 4. Painel Interativo no Terminal (`bbstack dashboard` / `tui`)

Se preferir gerenciar tudo em um único painel interativo travado no perfil e repositório atual:

```bash
bbstack dashboard --repo .
# ou via alias:
bbstack tui --profile personal
```

Navegue entre as **6 abas** com `1`–`6` ou `Tab` / `Shift+Tab`:
1. **Overview (`1`)** — Perfil ativo, `repo_id`, stack detectada, status de quarentena e orçamento de tokens (`compiler.Compile`).
2. **Memories (`2`)** — Lista de memórias, filtro em tempo real (`/`), inspeção (`Enter`), fixar/desafixar (`p`) e esquecer (`f` com confirmação `y`/`N`).
3. **Skills (`3`)** — Catálogo com pontuação de roteamento para o repositório, status de lint e alternância de preview `L1`/`L2` (`v`).
4. **Override (`4`)** — Pré-visualização do override externo e abertura segura no `$EDITOR` (`e`).
5. **Dream (`5`)** — Promoções pendentes (`a` para aprovar com confirmação `y`/`N`, `r` para rejeitar com confirmação `y`/`N`, `s` para pular) e histórico de `dream_runs`.
6. **Audit / Health (`6`)** — Últimos eventos DLP do perfil atual e checagens de saúde isoladas ao perfil.

> [!NOTE]
> Em repositórios desconhecidos (**`quarantine`**), o `bbstack dashboard` trava automaticamente em modo **Overview somente leitura** — bloqueando troca de abas, abertura do SQLite, overrides, logs de auditoria e `git status`.

---

## Cheatsheet de Bolso

| Momento do Dia | Comando / Ação | O que resolve |
| :--- | :--- | :--- |
| **1x na máquina** | `bbstack init` + `bbstack setup all` | Cria perfis isolados e conecta Claude, Gemini e OpenCode. |
| **Antes de codar** | `bbstack explain --repo . --task "..."` | Mostra perfil ativo, stack, memórias e uso de tokens. |
| **Regra local do repo** | `bbstack override edit --repo .` | Notas do projeto sem sujar `git status` ou `.gitignore`. |
| **Fixar aprendizado** | `bbstack remember "..." --pin` | Salva regra verificada que sobrevive entre agentes e sessões. |
| **Listar memórias** | `bbstack memory list --repo .` | Lista memórias ativas/fixadas isoladas ao repositório e perfil. |
| **Buscar decisão** | `bbstack memory search "termo"` | Busca híbrida (FTS5 + embeddings locais) no perfil atual. |
| **Chat web sem MCP** | `bbstack export-prompt --repo . --budget 4000 \| pbcopy` | Exporta contexto enxuto para copiar/colar em qualquer LLM. |
| **Checar segurança** | `bbstack doctor` e `bbstack audit` | Valida isolamento, segredos redigidos e saúde das skills. |
| **Painel interativo** | `bbstack dashboard --repo .` (`bbstack tui`) | Controla Overview, Memories, Skills, Override, Dream e Audit/Health em uma TUI isolada por perfil. |
| **Fim da semana** | `bbstack dream run --now` -> `bbstack dream review` | Consolida sessões com Git ground truth e promove skills via TUI. |
