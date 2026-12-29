# Teste de concorrência sintético — 0.6.0

Teste com handlers reais da API (sem listener TCP), autenticação por token, isolamento por instância, histórico SQLite WAL e registro de ACK. Substitui exclusivamente o motor de transporte WhatsApp por fixture com IDs únicos. Sem Redis, RabbitMQ, MinIO, S3, chamadas reais ou contas reais. O ambiente de teste reportou 9 CPUs lógicas e aproximadamente 9,7 GiB RAM; não representa servidor de produção. Teste em 29/12/2026.

```sh
CONNECT_LOAD_TEST=1 go test ./internal/connect -run '^TestSyntheticConcurrentInstances$' -v -count=1 -timeout=180s
CONNECT_LOAD_TEST=1 go test -race ./internal/connect -run '^TestSyntheticConcurrentInstances$' -v -count=1 -timeout=180s
```

| Instâncias | Requisições | Tempo | req/s | p50 | p95 | p99 |
|---:|---:|---:|---:|---:|---:|---:|
| 100 | 2.000 | 0,721 s | 2.774 | 31,25 ms | 69,13 ms | 87,65 ms |
| 200 | 4.000 | 1,325 s | 3.019 | 56,77 ms | 129,29 ms | 171,81 ms |
| 500 | 10.000 | 3,168 s | 3.157 | 127,94 ms | 346,56 ms | 493,06 ms |

16 mil operações aceitas, 16 mil registros de mensagens e ACKs simulados exatamente correspondentes às requisições, contagem separada por instância, zero falhas. Com detector de corridas: aprovado nos três cenários; 500 instâncias, 10.000 requisições em 11,843 s, 844 req/s; zero erros reportados pelo detector.

Não se trata de teste de sockets WhatsApp, confirmação de entrega real, carga de mídia, filas externas, consumo RSS, cache Redis ou PostgreSQL. A fixture não inclui custo de criptografia e conexão do transporte. Os tempos não representam capacidade garantida de produção. Ainda é necessário testar carga sustentada, reconexões, falha por instância, durabilidade do outbox, pressão de memória e os backends selecionados.

Distribuição prevista: container Linux e pacote standalone Windows (SQLite integrado, Manager e dependências de mídia incluídas). Sem prometer os artefatos antes de build e validação próprios.
