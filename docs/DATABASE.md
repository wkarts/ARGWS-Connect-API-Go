# Banco de dados e armazenamento durável

## Instalação nova

O binário tem SQLite integrado por padrão. Não precisa de Redis, Kafka, RabbitMQ, MinIO ou PostgreSQL para funcionar como servidor WhatsMeow local. PostgreSQL é opcional para **metadados da aplicação**, incluindo empresas/instâncias, mensagens, recibos, configurações, templates, integrações e filas duráveis.

| Configuração | SQLite (padrão) | PostgreSQL opcional |
|---|---|---|
| DATABASE_PROVIDER | sqlite | postgresql |
| DATABASE_CONNECTION_URI | vazio | URI PostgreSQL protegida |
| DATABASE_SCHEMA | vazio | connect_api_go (padrão) |
| DATA_DIR | pasta persistente | mesma pasta persistente |
| Sessões WhatsMeow | SQLite por instância | SQLite por instância, local |
| Mídia externa | opcional S3/MinIO | opcional S3/MinIO |

Exemplo para instalação nova (valores fictícios, não versionar credenciais):

```dotenv
DATABASE_PROVIDER=postgresql
DATABASE_CONNECTION_URI=postgresql://connect_go:SENHA@postgres.interno:5432/connect?sslmode=verify-full
DATABASE_SCHEMA=connect_api_go
```

Use usuário e banco dedicados; se a política do servidor não permite CREATE SCHEMA, o administrador pode provisionar previamente um schema **vazio** com propriedade/permissões adequadas. A aplicação não usa schema public nem tabelas Prisma originais. O parâmetro Prisma `schema=public` na URI é descartado em favor do schema Go dedicado. Não use `sslmode=disable` fora de testes locais isolados; configure a autoridade certificadora conforme o ambiente. A configuração padrão Compose não sobe nem expõe uma porta PostgreSQL, apenas encaminha as variáveis para o servidor. A API, Manager, WebSockets e documentação permanecem na mesma porta HTTP.

No instalador Windows, selecione SQLite ou PostgreSQL antes da primeira configuração, informe URI e schema na opção PostgreSQL. A URI é campo secreto; não aparece na consulta de configuração. O teste administrativo verifica autenticação/conexão sem criar schema, alterar dados ou enviar mensagem. A opção de armazenamento e a pasta persistente ficam bloqueadas após configuração; rotação da credencial não muda o banco autorizado.

## Proteções e recuperação

- Instalação SQLite existente não é automaticamente substituída por PostgreSQL. A aplicação recusa `connect.db`/seus arquivos WAL ou sessões existentes na escolha inicial de PostgreSQL. Não altera uma base Node/Prisma.
- PostgreSQL usa schema dedicado e um identificador aleatório da instalação, conferido com `database.backend` e a identidade criptográfica de `token.key`. Se outro banco ou outra chave for usado, falha sem inventar um banco vazio. Não há fallback para SQLite.
- A conexão PostgreSQL única possui lock consultivo de sessão; outro processo não pode assumir a mesma base enquanto a conexão estiver ativa. Se a conexão é perdida, não reconecta silenciosamente, o servidor sinaliza indisponibilidade e o binário inicia encerramento. Não é clustering/alta disponibilidade nem garantia de failover instantâneo entre hosts.
- SQLite conserva o modelo de conexão única e WAL. PostgreSQL conserva a atomicidade, unicidade e chaves estrangeiras; as consultas estáticas são traduzidas do dialeto, sem executar SQL fornecido pela API.
- Pare o servidor antes de um backup consistente. Em SQLite preserve toda a pasta DATA_DIR (connect.db, sessões, token.key e arquivos associados). Em PostgreSQL preserve, na mesma janela, dump do schema da aplicação e toda DATA_DIR, incluindo database.backend, token.key e sessões. Teste restauração em ambiente isolado com AUTO_CONNECT=false. A perda da chave impede recuperar os tokens cifrados. Proteja dumps, arquivos e logs por ACL/criptografia de volume e controles do banco.
- Não copie credenciais, chaves de sessão ou dados reais para fixtures. O importador offline parcial Node/Prisma PostgreSQL está documentado em [NODE-MIGRATION.md](NODE-MIGRATION.md). MySQL, Redis opcional para escala, conversão de sessões existentes e armazenamento de sessão remoto não são declarados completos neste incremento. A portabilidade da URL da API não substitui reversivelmente uma migração de dados.

## Validação

Os contratos originais permanecem exercitados em SQLite. Para repetir a suíte inteira em PostgreSQL descartável, configure `CONNECT_TEST_POSTGRES_URI` e `CONNECT_TEST_POSTGRES_ALL` apontando exclusivamente a um banco de testes e execute:

```sh
go test -race -count=1 ./internal/connect
CONNECT_LOAD_TEST=1 go test ./internal/connect -run '^TestSyntheticConcurrentInstances$' -v -count=1
```

Cada teste cria schema exclusivo e o remove ao finalizar. Os testes de perda de ownership encerraram somente uma conexão sintética criada pelo próprio teste. Usam engines fictícios e dados sintéticos, não contam mensagens reais, nem testam o serviço WhatsApp. A CI inclui PostgreSQL 17.6 descartável; o produto não distribui esse servidor.


### Teste de carga local (29/12/2026)
Mesmo fixture de 20 envios por instância, servidores fictícios de WhatsApp, PostgreSQL 17.6 real em loopback e SQLite local, em execuções separadas no mesmo ambiente de desenvolvimento. Sem Redis. Registros e ACKs de servidor **sintéticos** conferidos exatamente.

| Instâncias | Requisições | SQLite req/s | PostgreSQL req/s | SQLite p95 | PostgreSQL p95 |
|---:|---:|---:|---:|---:|---:|
| 100 | 2.000 | 1.523,52 | 229,86 | 192 ms | 948 ms |
| 200 | 4.000 | 1.678,08 | 205,79 | 346 ms | 2,17 s |
| 500 | 10.000 | 2.229,18 | 209,12 | 573 ms | 4,78 s |

Todos os 16 mil registros/recibos por backend foram confirmados no banco correspondente sem falhas no fixture. SQLite foi consideravelmente mais rápido para este cenário de processo único com banco local. PostgreSQL atende uma necessidade diferente (metadados externos e backup central). Ambos usam uma conexão de escrita conservadora nesta implementação; o desempenho em produção com WhatsApp, mídia, rede, disco, webhooks e carga de longa duração não foi medido. Não extrapolar para SLA ou justificar Redis obrigatório.
