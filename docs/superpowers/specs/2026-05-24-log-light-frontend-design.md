# log-light Frontend SPA — Design Spec

**Data:** 2026-05-24  
**Status:** Aprovado

---

## Contexto

O log-light é um motor de coleta e consulta de logs ultra-leve. Até agora expõe apenas uma API HTTP. Este spec descreve a adição de um frontend analítico interativo — inspirado no Kibana/OpenSearch, mas sem nenhuma dependência externa pesada — servido diretamente pelo binário Go via `embed.FS`.

---

## Decisões de Arquitetura

| Decisão | Escolha | Razão |
|---|---|---|
| Estrutura frontend | 3 arquivos (`index.html` + `style.css` + `app.js`) | Separação de responsabilidades; JS será substancial |
| Serving | `embed.FS` (`//go:embed all:web`) | Binário único, zero dependência de arquivos externos |
| Busca textual | Server-side (`q=` param no `/query`) | Funciona em qualquer volume; não depende de entries já carregados |
| Roteamento SPA vs API | `ServeMux` padrão Go | `/api/v1/*` tem match mais longo e sempre ganha sobre `/` |

---

## Estrutura de Arquivos

```
web/
├── index.html    — shell HTML: header, barra de filtros, histograma, lista, rodapé
├── style.css     — tema escuro, variáveis CSS, animações, responsivo
└── app.js        — state machine, fetch/debounce, histograma SVG, render, auto-refresh
```

---

## Layout & Visual

### Estrutura de tela
```
┌──────────────────────────────────────────────────────────────────────┐
│  ◉ log-light   [🔍 busca livre..................] [24h ▾]  [▶ 5s ▾] │
├──────────────────────────────────────────────────────────────────────┤
│  Service  [Todos] [Nginx] [Docker] [Prometheus] [Ngrok] [OpenClaw]   │
│  Level    [Todos] [INFO]  [WARN]   [ERROR]                           │
├──────────────────────────────────────────────────────────────────────┤
│  ▂▁▃▄▄▇█▅▃▂▁▄▅▅▆▇█▄▂▁  ← histograma SVG empilhado                 │
│  10:00          12:00          14:00           16:00                 │
├──────────────────────────────────────────────────────────────────────┤
│  10:30:01  [INFO]  nginx     GET /health 200                         │
│▶ 10:30:02  [WARN]  nginx     slow query detected                     │
│  ┌─────────────────────────────────────────────┐                     │
│  │ { "timestamp": "...", "level": "WARN", ... }│                     │
│  └─────────────────────────────────────────────┘                     │
│  10:30:03  [ERROR] worker   db connection timeout                    │
│                                                                      │
│  [─── carregar 100 anteriores ───]                                   │
└──────────────────────────────────────────────────────────────────────┘
```

### Tema
- Fundo: `#0d1117`
- Fonte: `JetBrains Mono`, fallback `monospace`
- Cores por level:
  - `INFO`  → `#3fb950` (verde)
  - `WARN`  → `#d29922` (âmbar)
  - `ERROR` → `#f85149` (vermelho)
  - `DEBUG` / outros → `#8b949e` (cinza)

### Histograma
- SVG puro gerado por JS
- Barras empilhadas por level (verde/âmbar/vermelho)
- Granularidade automática por range:
  - 15min → buckets de 30s
  - 1h    → buckets de 5min
  - 24h   → buckets de 1h
- Tooltip `<title>` em cada barra com contagem por level

---

## Backend — Mudanças

### `internal/storage/storage.go`
Adicionar campo ao `QueryFilter`:
```go
Query string  // substring case-insensitive em Message e Raw
```

### `internal/storage/chunk_storage.go`
No loop de filtragem do método `Query`, após os filtros existentes:
```go
if f.Query != "" {
    q := strings.ToLower(f.Query)
    if !strings.Contains(strings.ToLower(e.Message), q) &&
       !strings.Contains(strings.ToLower(e.Raw), q) {
        continue
    }
}
```

### `internal/api/handler.go`
No `queryLogs`, após os filtros existentes:
```go
filter.Query = q.Get("q")
```

### `internal/api/server.go`
```go
import "embed"
import "io/fs"

//go:embed all:web
var webFS embed.FS

// no NewServer, após registrar rotas de API:
sub, _ := fs.Sub(webFS, "web")
mux.Handle("/", http.FileServer(http.FS(sub)))
```

---

## Frontend — Arquitetura

### State central (`app.js`)
```js
const state = {
  filters: { service: '', level: '', q: '', range: '1h' },
  entries: [],       // entries carregados até agora
  cursor: null,      // timestamp ISO do entry mais antigo (para "load more")
  autoRefresh: 0,    // 0 = desativado | 2 | 5 (segundos)
  playing: false,
  intervalId: null,
}
```

### Ciclo de dados (fetch por mudança de filtro)
1. Qualquer mudança de filtro → debounce (300ms para facetas/range, 400ms para `q`)
2. `GET /api/v1/query?service=…&level=…&q=…&start=…&end=…&limit=100`
3. `state.entries = response.entries` ← **replace** (filtro mudou, lista recomeça)
4. `renderList()` + `renderHistogram()`

### "Load more" (lazy loading)
- Pega `timestamp` do entry mais antigo em `state.entries` como novo `end`
- Nova query com `limit=100`, resultado **append** em `state.entries`
- Botão some se retornar 0 entries

### Histograma (SVG)
- Divide o range em N buckets
- Conta entries por bucket + level
- Gera `<rect>` empilhados; cada barra tem `<title>` com contagem
- Re-renderiza a cada fetch

### Auto-refresh
- `setInterval(() => fetchNew(), ms)` com o `intervalId` armazenado em state
- Play/Pause liga/desliga o intervalo sem alterar filtros
- `fetchNew()` é diferente do ciclo principal: usa `start = timestamp do entry mais recente` em `state.entries` para buscar apenas logs novos e fazer **prepend** (não replace) na lista
- Histograma é re-renderizado a cada prepend

### Debounce
- Filtros de faceta (service, level, range): 300ms
- Campo de busca textual `q`: 400ms

---

## Verificação

```bash
# Build com frontend embutido
go build ./...

# Rodar
./log-light.exe

# Testes unitários (backend não regrediu)
go test ./...

# Acessar no browser
http://localhost:8080/

# Testar busca server-side
curl "http://localhost:8080/api/v1/query?q=nginx&level=error"
```

Verificar manualmente:
- [ ] Filtros de faceta atualizam a lista reativamente
- [ ] Busca textual chega ao backend (ver query params no Network tab)
- [ ] Histograma renderiza barras proporcionais ao volume
- [ ] Click em linha expande JSON formatado
- [ ] "Load more" faz nova requisição com cursor temporal
- [ ] Auto-refresh prepend novos entries sem perder scroll
- [ ] `go test ./...` continua com 14 testes passando
