# log-light

Um concentrador e visualizador de logs ultraleve escrito em Go — **< 50 MB de RAM**, binário único portátil com frontend analítico embutido. Substitui o peso do OpenSearch/Kibana em ambientes locais e servidores sem recursos abundantes.

```
◉ log-light  [buscar nos logs…]  [1 hora ▾]  [▶ off ▾]
─────────────────────────────────────────────────────────
Service  [Todos] [Nginx] [Docker] [Prometheus] [Ngrok] [OpenClaw]
Level    [Todos] [INFO]  [WARN]   [ERROR]
─────────────────────────────────────────────────────────
▂▁▃▄▄▇█▅▃▂▁  ← histograma SVG de volumetria por level
─────────────────────────────────────────────────────────
10:30:01  INFO   nginx    GET /health 200 — 1ms
10:30:02  WARN   nginx    slow query detected
          { "timestamp": "...", "level": "WARN", ... }
10:30:03  ERROR  worker   db connection timeout
```

---

## Índice

1. [Arquitetura do Sistema](#1-arquitetura-do-sistema)
2. [Como Executar Localmente](#2-como-executar-localmente)
3. [Documentação da API](#3-documentação-da-api)
4. [Deploy no Ubuntu Server](#4-deploy-no-ubuntu-server)
5. [Configuração Completa](#5-configuração-completa)
6. [Integrando Novos Serviços](#6-integrando-novos-serviços)

---

## 1. Arquitetura do Sistema

### Visão geral

```
┌─────────────────────────────────────────────────────────────────────┐
│                         log-light.exe / log-light                   │
│                    (binário único — sem dependências externas)       │
│                                                                     │
│  ┌─────────────────────────────────────────────────────────────┐   │
│  │                       HTTP Server :8080                      │   │
│  │                                                             │   │
│  │  GET  /              ──▶  Frontend SPA (embed.FS)           │   │
│  │  GET  /api/v1/health ──▶  Health check                      │   │
│  │  POST /api/v1/logs   ──▶  Ingestão (objeto único ou array)  │   │
│  │  GET  /api/v1/query  ──▶  Consulta com filtros + busca      │   │
│  └─────────────────────────────────────────────────────────────┘   │
│           │                           │                             │
│           ▼                           ▼                             │
│  ┌─────────────────┐       ┌──────────────────────┐               │
│  │  Tailer Manager │       │    Chunk Storage      │               │
│  │                 │       │                       │               │
│  │  FileTailer x N │──────▶│  in-memory buffers    │               │
│  │  (polling 500ms)│       │  por stream           │               │
│  │                 │       │  (service + level)    │               │
│  │  Suporte:       │       │          │            │               │
│  │  • plain text   │       │          ▼ flush      │               │
│  │  • JSON lines   │       │  ./data/<svc>/<lvl>/  │               │
│  └─────────────────┘       │  └── <ts>.log.gz      │               │
│                            │     (JSON lines gzip) │               │
│                            └──────────────────────┘               │
└─────────────────────────────────────────────────────────────────────┘
         ▲                           ▲
         │ POST /api/v1/logs         │ tailer
    Qualquer app HTTP          Arquivos de log locais
    (Nginx, Docker,            (Nginx, Docker, Ngrok,
     scripts, CI...)            Prometheus, etc.)
```

### Componentes

| Pacote | Responsabilidade |
|---|---|
| `cmd/log-light` | Ponto de entrada, graceful shutdown (SIGINT/SIGTERM) |
| `internal/api` | HTTP server, handlers, **frontend embutido via `embed.FS`** |
| `internal/storage` | Interface `Storage` + implementação `ChunkStorage` |
| `internal/tailer` | `FileTailer`, parsers (plain/JSON), `Manager` |
| `internal/config` | Carregamento do YAML de configuração |
| `internal/model` | `LogEntry` struct + constantes de level |

### Frontend integrado

O dashboard analítico (HTML + CSS + JS puro) está compilado **dentro do binário** via `//go:embed all:web`. Nenhum servidor web separado, nenhum Node.js, nenhum processo extra — o mesmo `log-light` que recebe os logs também serve a interface em `http://localhost:8080/`.

Funcionalidades do frontend:
- **Filtros por faceta** — Service e Level com pills reativos
- **Busca textual** — campo livre conectado ao backend (`?q=`)
- **Time range** — janelas de 15 min, 1 hora e 24 horas
- **Mini-histograma SVG** — barras empilhadas por level (INFO/WARN/ERROR), granularidade automática
- **Inspector de logs** — lista estilo terminal, clique para expandir JSON
- **Lazy loading** — 100 entradas iniciais + botão "carregar anteriores"
- **Auto-refresh** — Play/Pause com intervalos de 2s ou 5s

### Modelo de memória

```
RAM total ≈ (N streams) × (chunk_max_entries) × (~500 bytes/entry)

Exemplo padrão:
  50 streams × 1000 entradas × 500 bytes = 25 MB  ✓
```

O flush acontece quando o buffer de um stream atinge `chunk_max_entries` **ou** quando o timer de `flush_interval_seconds` dispara — o que ocorrer primeiro. Após o flush, a memória é liberada.

### Design do storage em disco

Cada par `(service_name, level)` forma um **stream** com seu próprio diretório:

```
data/
├── nginx/
│   ├── info/
│   │   ├── 1705312200000000000.log.gz
│   │   └── 1705312230000000000.log.gz
│   └── error/
│       └── 1705312215000000000.log.gz
└── worker/
    └── error/
        └── 1705312220000000000.log.gz
```

Cada `.log.gz` contém JSON lines (uma entrada por linha, comprimido com gzip):

```json
{"timestamp":"2024-01-15T10:30:00Z","service_name":"nginx","level":"INFO","message":"GET / 200"}
{"timestamp":"2024-01-15T10:30:01Z","service_name":"nginx","level":"INFO","message":"GET /health 200"}
```

O nome do arquivo é o timestamp Unix em nanosegundos — isso permite ao motor de consulta pular chunks inteiros fora do range de tempo solicitado sem descomprimí-los.

---

## 2. Como Executar Localmente

### Pré-requisitos

- [Go 1.22+](https://go.dev/dl/)

### Build

```powershell
go build -o log-light.exe ./cmd/log-light/...
```

### Rodar

```powershell
# Com o binário compilado
.\log-light.exe

# Ou direto pelo go run (sem compilar antes)
go run ./cmd/log-light/...

# Apontando para um config customizado
.\log-light.exe -config configs/log-light.yaml
```

O servidor sobe em `http://localhost:8080/`. Abra no browser para acessar o dashboard.

### Testes

```powershell
go test ./...
```

### Parar

`Ctrl+C` — o servidor executa graceful shutdown, aguardando requisições em voo por até 30 segundos antes de encerrar.

---

## 3. Documentação da API

### `GET /api/v1/health`

Verifica se o servidor está no ar.

```bash
curl http://localhost:8080/api/v1/health
```

**Resposta `200 OK`:**
```json
{
  "status": "ok",
  "time": "2024-01-15T10:30:00Z"
}
```

---

### `POST /api/v1/logs` — Ingestão

Aceita um **único objeto** ou um **array** de `LogEntry`. Campos omitidos recebem defaults automaticamente.

**Schema:**

| Campo | Tipo | Obrigatório | Default |
|---|---|---|---|
| `timestamp` | string (RFC3339) | Não | `time.Now()` |
| `service_name` | string | Não | `"unknown"` |
| `level` | string | Não | `"INFO"` |
| `message` | string | Sim | — |
| `labels` | object (string→string) | Não | — |

**Níveis aceitos:** `DEBUG` · `INFO` · `WARN` · `ERROR` · `FATAL`

#### Exemplo — objeto único

```bash
curl -X POST http://localhost:8080/api/v1/logs \
  -H "Content-Type: application/json" \
  -d '{
    "service_name": "minha-api",
    "level": "ERROR",
    "message": "conexão recusada ao banco",
    "labels": { "env": "prod", "host": "srv01" }
  }'
```

**Resposta `202 Accepted`:**
```json
{ "status": "accepted", "ingested": 1 }
```

#### Exemplo — array (batch)

```bash
curl -X POST http://localhost:8080/api/v1/logs \
  -H "Content-Type: application/json" \
  -d '[
    {"service_name":"nginx","level":"INFO","message":"GET /health 200 — 1ms"},
    {"service_name":"nginx","level":"WARN","message":"upstream response 1823ms"},
    {"service_name":"worker","level":"ERROR","message":"db timeout após 30s"}
  ]'
```

**Resposta `202 Accepted`:**
```json
{ "status": "accepted", "ingested": 3 }
```

---

### `GET /api/v1/query` — Consulta

Todos os parâmetros são opcionais e combináveis.

| Parâmetro | Tipo | Descrição |
|---|---|---|
| `service` | string | Filtra por `service_name` (match exato, case-sensitive) |
| `level` | string | Filtra por nível (case-insensitive: `info`, `INFO`, `Info`) |
| `q` | string | **Busca textual** — substring case-insensitive em `message` e `raw` |
| `start` | RFC3339 | Retorna logs **após** este timestamp |
| `end` | RFC3339 | Retorna logs **antes** de este timestamp |
| `limit` | int | Máximo de resultados (default: `1000`) |

**Resposta `200 OK`:**
```json
{
  "count": 2,
  "entries": [
    {
      "timestamp": "2024-01-15T10:30:02Z",
      "service_name": "nginx",
      "level": "WARN",
      "message": "upstream response 1823ms",
      "labels": { "env": "local" }
    }
  ]
}
```

#### Exemplos

```bash
# Todos os logs da última hora (sem filtro)
curl "http://localhost:8080/api/v1/query"

# Apenas erros do nginx
curl "http://localhost:8080/api/v1/query?service=nginx&level=error"

# Busca textual por "timeout" em qualquer serviço
curl "http://localhost:8080/api/v1/query?q=timeout"

# Busca por "connection refused" nos logs de erro do worker
curl "http://localhost:8080/api/v1/query?service=worker&level=error&q=connection+refused"

# Janela de tempo específica
curl "http://localhost:8080/api/v1/query?start=2024-01-15T10:00:00Z&end=2024-01-15T11:00:00Z"

# Combinando tudo — últimos 50 warns do nginx nas últimas 2 horas
curl "http://localhost:8080/api/v1/query?service=nginx&level=warn&start=2024-01-15T08:00:00Z&limit=50"
```

---

## 4. Deploy no Ubuntu Server

### 4.1 Cross-compilação no Windows → Linux

O Go compila nativamente para outras plataformas sem instalar nada extra. Execute no PowerShell do Windows:

```powershell
# Gera o binário Linux x64 (compatível com Ubuntu 20.04+, Debian, etc.)
$env:GOOS   = "linux"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"   # binário estático, sem dependência de libc

go build -o log-light-linux ./cmd/log-light/...
```

O arquivo `log-light-linux` resultante (~8 MB, autocontido) é tudo que você precisa copiar para o servidor.

```powershell
# Copiar para o servidor via SCP
scp log-light-linux usuario@seu-servidor:/opt/log-light/log-light
scp configs/log-light.yaml usuario@seu-servidor:/opt/log-light/configs/log-light.yaml
```

### 4.2 Preparar o servidor

```bash
# Conectar ao servidor
ssh usuario@seu-servidor

# Criar diretório de instalação e dados
sudo mkdir -p /opt/log-light/data
sudo mkdir -p /opt/log-light/configs

# Dar permissão de execução ao binário
sudo chmod +x /opt/log-light/log-light

# Testar manualmente antes de configurar o serviço
/opt/log-light/log-light -config /opt/log-light/configs/log-light.yaml
# Ctrl+C para parar
```

### 4.3 Configuração de produção

Edite `/opt/log-light/configs/log-light.yaml` para o ambiente de produção:

```yaml
server:
  address: "0.0.0.0"
  port: 8080

storage:
  path: "/opt/log-light/data"
  chunk_max_entries: 1000
  flush_interval_seconds: 30
  max_memory_mb: 50

tailers:
  # Nginx
  - path: "/var/log/nginx/access.log"
    service_name: "nginx"
    format: "plain"
    labels:
      env: "prod"
      type: "access"

  - path: "/var/log/nginx/error.log"
    service_name: "nginx"
    format: "plain"
    labels:
      env: "prod"
      type: "error"

  # Sua aplicação (substitua pelo path real)
  # - path: "/var/log/minha-api/app.log"
  #   service_name: "minha-api"
  #   format: "json"
  #   labels:
  #     env: "prod"
```

### 4.4 Serviço systemd

Crie o arquivo de unidade do systemd:

```bash
sudo nano /etc/systemd/system/log-light.service
```

Cole o conteúdo abaixo:

```ini
[Unit]
Description=log-light — concentrador de logs ultraleve
Documentation=https://github.com/raffaelvasconcelos/log-light
After=network.target
Wants=network-online.target

[Service]
Type=simple
User=www-data
Group=www-data

# Diretório de trabalho (os paths relativos no config são resolvidos daqui)
WorkingDirectory=/opt/log-light

# Binário e config
ExecStart=/opt/log-light/log-light -config /opt/log-light/configs/log-light.yaml

# Reiniciar automaticamente em caso de crash (aguarda 5s entre tentativas)
Restart=on-failure
RestartSec=5s

# Limites de recursos
LimitNOFILE=65536
MemoryMax=128M

# Logs do processo vão para o journald
StandardOutput=journal
StandardError=journal
SyslogIdentifier=log-light

# Hardening mínimo
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

### 4.5 Ativar e iniciar o serviço

```bash
# Ajustar ownership do diretório para o usuário do serviço
sudo chown -R www-data:www-data /opt/log-light

# Recarregar o systemd e ativar o serviço
sudo systemctl daemon-reload
sudo systemctl enable log-light
sudo systemctl start log-light

# Verificar status
sudo systemctl status log-light
```

Saída esperada:
```
● log-light.service — log-light — concentrador de logs ultraleve
     Loaded: loaded (/etc/systemd/system/log-light.service; enabled)
     Active: active (running) since ...
   Main PID: 12345 (log-light)
```

### 4.6 Comandos de operação

```bash
# Ver logs em tempo real
sudo journalctl -u log-light -f

# Ver últimas 100 linhas de log
sudo journalctl -u log-light -n 100

# Reiniciar o serviço (ex: após atualizar o binário)
sudo systemctl restart log-light

# Parar o serviço
sudo systemctl stop log-light

# Verificar health via curl
curl http://localhost:8080/api/v1/health
```

### 4.7 Atualizar o binário

```powershell
# No Windows: recompilar e enviar
$env:GOOS="linux"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
go build -o log-light-linux ./cmd/log-light/...
scp log-light-linux usuario@seu-servidor:/opt/log-light/log-light
```

```bash
# No servidor: reiniciar para carregar o novo binário
sudo systemctl restart log-light
```

---

## 5. Configuração Completa

**`configs/log-light.yaml`** — referência de todos os campos:

```yaml
server:
  address: "0.0.0.0"          # Interface de bind (use 127.0.0.1 para expor só localmente)
  port: 8080

storage:
  path: "./data"               # Diretório dos chunks em disco
  chunk_max_entries: 1000      # Entradas em memória por stream antes do flush
  flush_interval_seconds: 30   # Flush periódico em segundos (o que chegar primeiro)
  max_memory_mb: 50            # Referência de tuning (não é um hard limit de OS)

tailers:
  # ── Nginx ──────────────────────────────────────────
  - path: "/var/log/nginx/access.log"
    service_name: "nginx"
    format: "plain"            # "plain" (texto puro) ou "json" (JSON por linha)
    labels:
      env: "local"
      type: "access"

  # ── Docker (json-file log driver) ──────────────────
  - path: "/var/lib/docker/containers/<ID>/<ID>-json.log"
    service_name: "meu-container"
    format: "json"
    labels:
      env: "local"

  # ── Ngrok ──────────────────────────────────────────
  - path: "/tmp/ngrok.log"
    service_name: "ngrok"
    format: "json"

  # ── Aplicação customizada ──────────────────────────
  - path: "/var/log/minha-api/app.log"
    service_name: "minha-api"
    format: "plain"
    labels:
      team: "backend"
      component: "api"
```

### Formatos de tailer

| `format` | Comportamento |
|---|---|
| `plain` | Linha de texto puro. Detecta level automaticamente pelas palavras-chave `ERROR`, `WARN`, `INFO`, `DEBUG` na linha. |
| `json` | JSON por linha. Extrai campos `message`/`msg`/`log` como mensagem e `level`/`severity` como nível. |

---

## 6. Integrando Novos Serviços

### Via arquivo de config (zero código)

Adicione uma entrada em `tailers:` no YAML e reinicie o servidor:

```yaml
tailers:
  - path: "/var/log/meu-servico/app.log"
    service_name: "meu-servico"
    format: "plain"
    labels:
      team: "backend"
```

### Via HTTP (push de qualquer linguagem)

```python
# Python
import requests
requests.post("http://localhost:8080/api/v1/logs", json={
    "service_name": "meu-script",
    "level": "INFO",
    "message": "processamento concluído — 1423 registros"
})
```

```javascript
// JavaScript / Node.js
await fetch("http://localhost:8080/api/v1/logs", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({
    service_name: "meu-worker",
    level: "ERROR",
    message: "falha ao processar mensagem da fila"
  })
});
```

```bash
# Shell / curl
curl -X POST http://localhost:8080/api/v1/logs \
  -H "Content-Type: application/json" \
  -d '{"service_name":"deploy-script","level":"INFO","message":"deploy v1.4.2 concluído"}'
```
