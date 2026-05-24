# log-light

Um concentrador de logs ultraleve e de alta performance escrito em Go, projetado para substituir o peso do OpenSearch em ecossistemas locais.

- **RAM em operação normal: < 50 MB**
- **Sem dependências externas de runtime** — binário único, sem JVM, sem Elasticsearch
- **Armazenamento em chunks gzip** inspirado no Grafana Loki
- **Extensível** — adicione novos serviços via config ou novas fontes via interface `Tailer`

---

## Índice

1. [Arquitetura](#arquitetura)
2. [Estrutura de Pastas](#estrutura-de-pastas)
3. [Como Rodar](#como-rodar)
4. [API Reference](#api-reference)
5. [Configuração Completa](#configuração-completa)
6. [Adicionando Novos Serviços](#adicionando-novos-serviços)
7. [Design do Storage](#design-do-storage)
8. [Roadmap](#roadmap)

---

## Arquitetura

```
┌─────────────────────────────────────────────────────────────────┐
│                          log-light                              │
│                                                                 │
│  ┌──────────────┐    ┌─────────────────┐    ┌───────────────┐  │
│  │  HTTP API    │    │  Tailer Manager │    │  Chunk        │  │
│  │              │    │                 │    │  Storage      │  │
│  │ POST /logs   │───▶│  FileTailer x N │───▶│               │  │
│  │ GET  /query  │◀───│  (polling 500ms)│    │  in-memory    │  │
│  │ GET  /health │    │                 │    │  buffers      │  │
│  └──────────────┘    └─────────────────┘    │       │       │  │
│                                             │       ▼       │  │
│  Clientes externos:                         │  flush loop   │  │
│  • Nginx, Ngrok                             │  (timer/size) │  │
│  • Webhooks, OpenClaw                       │       │       │  │
│  • Prometheus                               └───────┼───────┘  │
│  • Qualquer app via HTTP                            │           │
└────────────────────────────────────────────────────┼───────────┘
                                                     ▼
                                         ./data/{service}/{level}/
                                         └── 1705312200000000000.log.gz
                                         └── 1705312230000000000.log.gz
                                             (JSON lines, gzip)
```

### Fluxo de dados

| Fonte | Caminho |
|-------|---------|
| Qualquer app HTTP | `POST /api/v1/logs` → `ChunkStorage.Write()` |
| Arquivo de log local | `FileTailer` → `LineParser` → `ChunkStorage.Write()` |
| Buffer cheio ou timer | `ChunkStorage` → flush → `./data/<service>/<level>/<ts>.log.gz` |
| Query | `GET /api/v1/query` → varrer chunks + memória → resposta JSON |

---

## Estrutura de Pastas

```
log-light/
├── cmd/
│   └── log-light/
│       └── main.go              # Ponto de entrada, graceful shutdown
├── internal/
│   ├── api/
│   │   ├── handler.go           # Handlers HTTP (ingest, query, health)
│   │   └── server.go            # HTTP server com timeout e shutdown
│   ├── config/
│   │   └── config.go            # Carregamento de config YAML
│   ├── model/
│   │   └── log.go               # Struct LogEntry + constantes de Level
│   ├── storage/
│   │   ├── storage.go           # Interface Storage + QueryFilter
│   │   └── chunk_storage.go     # Implementação com chunks gzip
│   └── tailer/
│       ├── tailer.go            # Interfaces Tailer e LineParser
│       ├── parser.go            # Parsers: plain e JSON
│       ├── file_tailer.go       # Monitoramento de arquivo com polling
│       └── manager.go           # Gerencia múltiplos Tailers
├── configs/
│   └── log-light.yaml           # Configuração principal
├── data/                        # Chunks em disco (criado em runtime)
├── go.mod
└── README.md
```

---

## Como Rodar

### Pré-requisitos

- Go 1.22.2+

### Build

```bash
go build -o log-light.exe ./cmd/log-light
```

### Rodar

```bash
./log-light.exe -config configs/log-light.yaml
```

Ou direto pelo `go run`:

```bash
go run ./cmd/log-light -config configs/log-light.yaml
```

### Verificar saúde

```bash
curl http://localhost:8080/api/v1/health
```

Resposta esperada:
```json
{"status":"ok","time":"2024-01-15T10:30:00Z"}
```

---

## API Reference

### `POST /api/v1/logs` — Ingestão de Logs

Aceita um único objeto ou um array de objetos `LogEntry`.

**Schema do payload:**

```json
{
  "timestamp":    "2024-01-15T10:30:00Z",
  "service_name": "nginx",
  "level":        "INFO",
  "message":      "GET /health 200 1ms",
  "labels": {
    "env":  "local",
    "host": "ws01"
  }
}
```

| Campo | Tipo | Obrigatório | Descrição |
|-------|------|-------------|-----------|
| `timestamp` | RFC3339 | Não | Padrão: `time.Now()` |
| `service_name` | string | Não | Padrão: `"unknown"` |
| `level` | string | Não | `DEBUG`, `INFO`, `WARN`, `ERROR`, `FATAL`. Padrão: `INFO` |
| `message` | string | Sim | Mensagem do log |
| `labels` | object | Não | Metadados adicionais (key-value) |

**Exemplo — objeto único:**

```bash
curl -X POST http://localhost:8080/api/v1/logs \
  -H "Content-Type: application/json" \
  -d '{"service_name":"minha-api","level":"ERROR","message":"conexao recusada"}'
```

**Exemplo — batch (array):**

```bash
curl -X POST http://localhost:8080/api/v1/logs \
  -H "Content-Type: application/json" \
  -d '[
    {"service_name":"nginx","level":"INFO","message":"GET / 200"},
    {"service_name":"nginx","level":"WARN","message":"slow request 3200ms"}
  ]'
```

**Resposta `202 Accepted`:**
```json
{"ingested": 2, "status": "accepted"}
```

---

### `GET /api/v1/query` — Consulta de Logs

| Parâmetro | Tipo | Descrição |
|-----------|------|-----------|
| `service` | string | Filtra por `service_name` (match exato) |
| `level` | string | Filtra por nível (case-insensitive) |
| `start` | RFC3339 | Retorna logs após este timestamp |
| `end` | RFC3339 | Retorna logs antes deste timestamp |
| `limit` | int | Máximo de resultados (padrão: 1000) |

**Exemplos:**

```bash
# Últimos 50 logs do nginx
curl "http://localhost:8080/api/v1/query?service=nginx&limit=50"

# Apenas erros nas últimas horas
curl "http://localhost:8080/api/v1/query?level=ERROR&start=2024-01-15T08:00:00Z"

# Logs de um serviço em uma janela de tempo
curl "http://localhost:8080/api/v1/query?service=openclaw&start=2024-01-15T10:00:00Z&end=2024-01-15T11:00:00Z"
```

**Resposta `200 OK`:**
```json
{
  "count": 2,
  "entries": [
    {
      "timestamp": "2024-01-15T10:30:00Z",
      "service_name": "nginx",
      "level": "ERROR",
      "message": "upstream timed out",
      "labels": {"env": "local"}
    }
  ]
}
```

---

### `GET /api/v1/health` — Health Check

```bash
curl http://localhost:8080/api/v1/health
# {"status":"ok","time":"2024-01-15T10:30:00Z"}
```

---

## Configuração Completa

**`configs/log-light.yaml`**

```yaml
server:
  address: "0.0.0.0"   # interface de bind
  port: 8080

storage:
  path: "./data"
  chunk_max_entries: 1000      # flush quando buffer atingir N entradas
  flush_interval_seconds: 30   # flush a cada N segundos (o que vier primeiro)
  max_memory_mb: 50            # referência para tuning

tailers:
  - path: "/var/log/nginx/access.log"
    service_name: "nginx"
    format: "plain"            # "plain" ou "json"
    labels:
      env: "local"
      type: "access"
```

### Formatos de tailer suportados

| `format` | Descrição |
|----------|-----------|
| `plain` | Linha de texto puro. Detecta nível automaticamente (ERROR, WARN, etc.) |
| `json` | JSON por linha. Extrai campos `message`/`msg`/`log` e `level`/`severity` |

---

## Adicionando Novos Serviços

### Via arquivo de config (zero código)

Adicione uma entrada em `tailers:` no YAML e reinicie:

```yaml
tailers:
  - path: "C:/apps/meu-servico/app.log"
    service_name: "meu-servico"
    format: "plain"
    labels:
      team: "backend"
```

### Via HTTP (integração de aplicação)

Qualquer linguagem que faz HTTP POST pode enviar logs:

```python
# Python
import requests, datetime
requests.post("http://localhost:8080/api/v1/logs", json={
    "service_name": "meu-script",
    "level": "INFO",
    "message": "processamento concluído",
    "timestamp": datetime.datetime.utcnow().isoformat() + "Z"
})
```

```javascript
// Node.js / fetch
await fetch("http://localhost:8080/api/v1/logs", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({
    service_name: "meu-worker",
    level: "ERROR",
    message: "falha ao processar mensagem"
  })
});
```

### Implementando um novo LineParser (Go)

Para um formato de log customizado (ex: logs do Prometheus ou do Ngrok com estrutura específica), crie um parser na pasta `internal/tailer/`:

```go
// internal/tailer/parser_prometheus.go
package tailer

import (
    "log-light/internal/config"
    "log-light/internal/model"
    "regexp"
)

type PrometheusLineParser struct{}

var prometheusRe = regexp.MustCompile(`level=(\w+)\s+msg="([^"]+)"`)

func (p *PrometheusLineParser) Parse(line string, cfg config.TailerConfig) (ParsedLine, error) {
    m := prometheusRe.FindStringSubmatch(line)
    if m == nil {
        return ParsedLine{ServiceName: cfg.ServiceName, Level: model.LevelInfo, Message: line}, nil
    }
    return ParsedLine{
        ServiceName: cfg.ServiceName,
        Level:       strings.ToUpper(m[1]),
        Message:     m[2],
        Labels:      cfg.Labels,
    }, nil
}
```

Depois plugue o novo parser em `NewFileTailer` baseado no campo `cfg.Format`:

```go
// em file_tailer.go
func NewFileTailer(cfg config.TailerConfig, store storage.Storage) *FileTailer {
    var parser LineParser
    switch cfg.Format {
    case "prometheus":
        parser = &PrometheusLineParser{}
    default:
        parser = &DefaultLineParser{}
    }
    return &FileTailer{cfg: cfg, store: store, parser: parser, done: make(chan struct{})}
}
```

### Implementando um novo Tailer (ex: syslog UDP, Docker Events)

Implemente a interface `Tailer`:

```go
type Tailer interface {
    Start() error
    Stop() error
}
```

Registre no `Manager` em `manager.go` baseado em um campo `type:` na config.

---

## Design do Storage

### Chunks no disco

Cada par `(service_name, level)` forma um **stream**. Entradas são acumuladas em memória e escritas em disco como chunks gzip quando:

1. O buffer atinge `chunk_max_entries` entradas, **ou**
2. O timer de `flush_interval_seconds` dispara

Estrutura de diretórios:

```
data/
└── nginx/
│   ├── info/
│   │   ├── 1705312200000000000.log.gz
│   │   └── 1705312230000000000.log.gz
│   └── error/
│       └── 1705312215000000000.log.gz
└── openclaw/
    └── debug/
        └── 1705312220000000000.log.gz
```

Cada arquivo `.log.gz` contém linhas de JSON (`\n`-delimitado):

```json
{"timestamp":"2024-01-15T10:30:00Z","service_name":"nginx","level":"INFO","message":"GET / 200"}
{"timestamp":"2024-01-15T10:30:01Z","service_name":"nginx","level":"INFO","message":"GET /health 200"}
```

### Controle de memória

- Buffer por stream: máx `chunk_max_entries` × `~500 bytes/entry` ≈ **500 KB por stream**
- Com 50 streams simultâneos: ~25 MB — dentro da meta de 50 MB
- Ajuste `chunk_max_entries` para controlar o tradeoff latência/memória

### Detecção de rotação de logs

O `FileTailer` detecta automaticamente quando um arquivo é truncado (rotação) e reinicia a leitura do início.

---

## Roadmap

- [ ] Retenção automática: deletar chunks mais antigos que N dias
- [ ] Endpoint `DELETE /api/v1/logs` para limpeza manual
- [ ] Parser específico para Nginx access log (campos estruturados)
- [ ] Parser para Docker json-file com campo `stream`
- [ ] Suporte a fsnotify para reduzir latência do tailer (substituir polling)
- [ ] Métricas Prometheus (`/metrics`) — entradas ingeridas, chunks escritos, RAM usada
- [ ] Interface Web mínima (TUI ou HTML) para visualizar logs em tempo real
- [ ] Autenticação básica (API key) para o endpoint de ingestão
