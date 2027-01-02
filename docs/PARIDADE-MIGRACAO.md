# Contrato de migração e paridade — Connect API Go

Referência funcional: [Connect API Node develop](https://github.com/wkarts/ARGWS-Connect-API/tree/9d56d96e3eaaa62e1d98a2d59e411ebc15611122). Candidato analisado: `3564ed594ed412dae8e8adc282504d737f976023` (0.6.0). Esta é uma matriz de auditoria, não uma certificação de portabilidade.

## Critério de conclusão

A Cloud API é uma fachada interna, não integração oficial Meta. REST e Cloud usam WhatsMeow e o mesmo token local. As rotas de provider externo estão desativadas; dados históricos permanecem inativos. A mudança de linguagem e biblioteca não deve alterar o contrato do consumidor. Após homologação e migração dos dados, os clientes existentes devem poder trocar somente o apontamento da API. Preservar REST e Cloud API, autenticação, status HTTP/erros, schemas, valores default, regras de negócio, eventos, mídia, integrações, Manager e documentação de uso. A publicação como substituto integral depende de teste diferencial de comportamento e ensaio de dados e sessões com rollback.

## Inventário medido

| Superfície | Original | Candidato | Estado |
|---|---:|---:|---|
| REST OpenAPI | 302 | 292 | 10 operações pendentes |
| Cloud/Meta OpenAPI separado | 12 | não certificado | comparar cada rota e contrato |
| AsyncAPI | 38 canais | não certificado | comparar eventos e payloads |
| Schemas REST | 80 | 80 | CreateInstanceRequest divergente |

Nas 292 operações comuns não foram observadas diferenças estruturais em parâmetros, segurança, operationId e tags; três apresentam diferenças em requestBody e responses. Isso não demonstra paridade semântica.

### Operações REST ainda ausentes
- `POST /baileys/createParticipantNodes/{instanceName}`
- `POST /baileys/sendNode/{instanceName}`
- `POST /baileys/signalRepositoryDecryptMessage/{instanceName}`
- `POST /call/accept/{instanceName}`
- `POST /call/end/{instanceName}`
- `POST /call/mediaTicket/{instanceName}`
- `POST /call/mute/{instanceName}`
- `POST /call/offer/{instanceName}`
- `POST /call/videoMediaTicket/{instanceName}`
- `POST /instance/migrateProvider/{instanceName}`

### Operações com diferenças de contrato
- `POST /baileys/assertSessions/{instanceName}`: requestBody, responses
- `POST /baileys/generateMessageTag/{instanceName}`: requestBody, responses
- `POST /baileys/getAuthState/{instanceName}`: requestBody, responses

### Operações Cloud/Meta a validar
- `POST /{version}/{phoneNumberId}/messages`
- `POST /{version}/{phoneNumberId}/media`
- `POST /{version}/{phoneNumberId}/status`
- `GET /{version}/{phoneNumberId}/statuses`
- `DELETE /{version}/{phoneNumberId}/statuses/{statusId}`
- `GET /{version}/{phoneNumberId}/statuses/{statusId}/views`
- `POST /{version}/{phoneNumberId}/transcriptions`
- `GET /{version}/{phoneNumberId}/transcriptions/{jobId}`
- `DELETE /{version}/{phoneNumberId}/transcriptions/{jobId}`
- `POST /{version}/{phoneNumberId}/transcriptions/{jobId}/retry`
- `GET /{version}/{businessAccountId}/message_templates`
- `GET /{version}/{mediaId}`

### Eventos AsyncAPI a validar
- `application.startup`
- `instance.create`
- `instance.delete`
- `qrcode.updated`
- `connection.update`
- `status.instance`
- `messages.set`
- `messages.upsert`
- `messages.edited`
- `messages.update`
- `messages.delete`
- `send.message`
- `send.message.update`
- `contacts.set`
- `contacts.upsert`
- `contacts.update`
- `presence.update`
- `chats.set`
- `chats.update`
- `chats.upsert`
- `chats.delete`
- `groups.upsert`
- `groups.update`
- `group-participants.update`
- `call`
- `typebot.start`
- `typebot.change-status`
- `labels.edit`
- `labels.association`
- `creds.update`
- `messaging-history.set`
- `remove.instance`
- `logout.instance`

## Arquitetura e portabilidade

- O `compose.yaml` e `deploy/compose.yaml` base definem apenas o container Go. Os [canais de implantação](../deploy/README.md) oferecem PostgreSQL, RabbitMQ e MinIO padrão, cache local Go, sem MySQL/Redis nos novos canais. O Dockerfile compila o Manager com Node exclusivamente no build e incorpora os arquivos estáticos; o runtime inclui FFmpeg. Persistência ./data, PostgreSQL e auth PostgreSQL nos novos canais; SQLite WAL no fluxo legado/local. Não assumir que todos os recursos já têm implementação local.
- PostgreSQL e MySQL são opções documentadas e versionadas no original (`prisma/postgresql-schema.prisma`, `prisma/mysql-schema.prisma`, `.env.example` com PostgreSQL por padrão). O candidato originalmente tinha apenas SQLite; atualmente oferece PostgreSQL/MySQL de metadados e auth PostgreSQL nos novos canais. Definir abstração de persistência, migrations, testes por backend e conversão a partir de cópias autorizadas. Não obrigar a troca por SQLite nem apontar para o banco de produção em teste. Validar migração de instâncias, configuração, sessões, mensagens, contatos, chats, etiquetas, mídias, webhooks, templates e integrações.
- Redis original é opcional. `src/cache/cacheengine.ts`, `src/cache/rediscache.ts`, `src/cache/localcache.ts` e `src/config/env.config.ts` evidenciam cache Redis/local configurável; `src/utils/use-multi-file-auth-state-redis-db.ts` armazena credenciais e chaves de sessão em hash quando esse modo é utilizado. Não tratar Redis como dado descartável nessas instalações. Preservar configuração, migrar estado de forma explícita e verificar incompatibilidade entre formatos de sessão das bibliotecas.
- Preferir perfil de instalação única sem dependências externas obrigatórias: cache local, fila/outbox durável, armazenamento local e recuperação em reinícios, mantendo RabbitMQ e MinIO/S3; Redis do Node não é dependência do Go. O candidato já parametriza AMQP e S3, mas a equivalência local de mídias, retenção e integrações precisa de implementação e teste.
- PostgreSQL: opção para bases e concorrência maiores; pode usar servidor existente. Sem números de desempenho presumidos. SQLite no mesmo host não implica compartilhamento multi-host; Redis isoladamente não garante propriedade do socket nem entrega exatamente uma vez.
- Benchmark reproduzível pendente: mesma máquina, cenários frios/quentes, instâncias e carga idênticas, p50/p95/p99, CPU/RSS, throughput, erros, reinício e recuperação, comparar SQLite legado e PostgreSQL, cache local frio/quente e armazenamento local/S3. Decidir default pelos resultados, não pela quantidade de containers. Compatibilidade com MySQL precisa de evidência equivalente.
- Kafka, ZooKeeper, NATS não devem voltar como dependências obrigatórias, conforme arquitetura enxuta do original.

## Ordem de homologação

1. Matriz de operações e eventos por fonte, implementação e teste diferencial: sucesso, entradas inválidas, autenticação, erro upstream, persistência e isolamento por instância. Incluir Connect HUB, chatbots, webhooks por envio, status, preview, mídias e provedores; registrar cada lacuna.
2. Fechar chamadas de áudio/vídeo usando motor nativo e driver original; demonstrar integração real do ciclo de vida e mídia. Não confundir teste isolado de codec/relay com chamada WhatsApp operacional.
3. Testar contratos REST/Cloud/eventos e Manager integralmente; portar documentação oficial, exemplos, deploy e configuração, sem anunciar recursos não comprovados.
4. Ensaiar portabilidade e rollback em cópia com registros e sessões autorizados; comparar contagens, chaves de integração e comportamento; identificar explicitamente formato de sessão não migrável e necessidade eventual de novo pareamento. Nenhum tráfego real ou mudança de produção sem autorização.
5. Executar testes de carga, persistência, recuperação e configuração opcional. Só declarar substituição por troca de URL após homologar critérios anteriores.


## Evidência inicial de capacidade e distribuição

[Benchmark de concorrência sintético](DESEMPENHO-SINTETICO.md) com 100, 200 e 500 instâncias, 16 mil requisições e registros íntegros, inclusive com detector de corridas. Transporte WhatsApp simulado: não certifica conexões reais. Distribuição standalone solicitada apenas para Windows neste momento; Linux permanece via Docker.

## Busca de mensagens — avanço funcional

Fonte de referência: `src/api/services/channel.service.ts` em `4610f24de9156cb551bff8f6fd6ec6c92ce47df4`, blob `503e101c27aeb3be5f8bc39ce7adfe251993e97b` (método fetchMessages); `repository.service.ts` blob `793bb0c82ff0a8d7467758ff2fd3a85ac64c9ebf`. A comparação do comportamento trouxe a consulta Go além dos testes de mera presença de rota:

- WHERE por ID do registro, source, messageType, status, key.id, key.remoteJid, key.participants, key.fromMe e intervalo inclusivo messageTimestamp. `false` explícito é respeitado, corrigindo a omissão por truthiness no original. Alias where.remoteJid preservado; filtros não suportados ou datas inválidas não são ignorados. O sort permanece descendente, como no serviço original.
- Contagem e paginação usam os mesmos filtros na transação; ordenação descendente por timestamp com desempate determinístico; IDs Prisma importados preservados e ID local Go estável derivado da chave persistida quando não existe ID Prisma (não é um ID de entrega). O Manager solicita 150/250; não mais truncamento silencioso em 100. Limite explícito desta API de consulta: 1000 por página e 10000 páginas, com erro em vez de truncar.
- `MessageUpdate` contém estados comprovados, sempre correlacionados por instância, ID de protocolo e JID. `Media` contém exclusivamente nome/MIME histórico comprovado por vínculo e decifragem da instalação; não significa recuperação dos bytes. Associação `TranscriptionJob` ao resultado de mensagem ainda não portada; o histórico terminal já é consultável separadamente via REST/Graph. Não fabricar associações nem recibos.
- Testes de contrato sintéticos exercitam SQLite, PostgreSQL e MySQL reais descartáveis quando configurados, sem conta WhatsApp, além de filtro combinado, falsa associação entre instâncias, datas, precisão JSON e página real de 250 mensagens. Nenhuma alteração nos demais endpoints, no schema persistente ou na conexão. CI remoto precisa aprovar cada backend.

## Conversas — comportamento de findChats

Comparação direta com `fetchChats` e `cleanMessageData` do mesmo blob Node `503e101c27aeb3be5f8bc39ce7adfe251993e97b`. Aplicação de remoteJid e intervalo inclusivo messageTimestamp antes de escolher a última mensagem de cada conversa, com desempate estável. Datas incompletas/reversas e paginações conflitantes são rejeitadas. A consulta sem take/skip não tem truncamento silencioso; aceita take/skip originais e page/offset do Manager (200 por página). Para requisições explicitamente paginadas, limites de validação: tamanho máximo 1.000.000, skip máximo 1.000.000.000, page máximo 10.000.

O último registro contém ID de origem ou identidade Go estável, key, conteúdo, contexto, status e sessão comprovados. O campo pushName do último envio próprio é “Você”; o título da conversa permanece separado. O resumo remove base64 e detalhes de mídia conforme o serviço original, mantendo mediaUrl, captions, segundos e nomes previstos. Não altera conteúdo persistido, nem presume acesso ao arquivo. Contato, nome do grupo, metadados de janela e unreadCount são derivados apenas das informações importadas da mesma instância; são campos históricos, não confirmação de presença ou perfil ao vivo. Conversas históricas sem mensagens continuam visíveis na consulta sem intervalo por compatibilidade com a migração Go, mas não aparecem como falsos resultados de intervalo.

Testes de contrato sintéticos cobrem SQLite, PostgreSQL e MySQL descartáveis quando configurados: intervalo antes do ranking, isolamento por instância, preservação de precisão JSON e mídia no banco, chats sem mensagem, nome do grupo, paginação de 200/13 e GET por JID. Não há chamadas WhatsApp. A homologação com instâncias reais permanece separada.

### Contatos — `findContacts`

Conferência com `channel.service.ts` (`503e101c27aeb3be5f8bc39ce7adfe251993e97b`): igualdade de `remoteJid`, `id` e `pushName` no escopo da instância, normalização de telefone, `offset` como tamanho de página, `page` começando em 1, retorno sem recorte quando não há paginação, e classificação `group` / `contact` / `group_member` derivada de JID, nome e foto. O filtro é aplicado antes da paginação, sem truncamento silencioso; entradas inválidas ou paginação conflitante são rejeitadas explicitamente. O snapshot migrado conserva o ID do banco Node, os timestamps e a foto já registrados, identificado como histórico; não confundir ID de registro com JID. O retorno nativo conectado usa o JID estável do WhatsMeow e o nome conhecido pelo dispositivo, sem inventar ID Prisma, foto ou datas; estes campos podem ser nulos. Contatos nativos e históricos não são fundidos nem apresentados como sincronização real. O backend MySQL aplica comparação binária aos campos de igualdade para preservar distinção de maiúsculas/minúsculas. Testes com contatos sintéticos de duas instâncias, nomes distintos por caixa, classificação, 215 registros, filtros e páginas reproduzem o contrato; homologação em sessão real continua pendente.
