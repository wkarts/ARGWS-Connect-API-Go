# PostgreSQL para dados e sessões WhatsApp nos novos canais Docker

Os canais develop/production usam PostgreSQL para metadados e autenticação WhatsMeow. Não iniciam Redis, MySQL nem usam SQLite para as sessões. O binário ainda suporta SQLite local/Windows e MySQL de metadados no fluxo legado, sem mudar o formato das instalações existentes. RabbitMQ/MinIO permanecem na rede interna; Redis foi descartado em favor de cache em memória do Go.

## Instalação nova e compatibilidade

- `DATABASE_PROVIDER=postgresql` e `WHATSAPP_SESSION_PROVIDER=postgresql` são os padrões dos novos canais. Mesma base PostgreSQL, com lock de instalação e **um único schema privado de autenticação por deployment**. Todas as instâncias usam as mesmas tabelas WhatsMeow, isoladas pelo JID completo do dispositivo. Não compartilhe a mesma instalação/banco entre réplicas; WhatsMeow usa propriedade exclusiva.
- O arquivo privado `DATA_DIR/whatsapp-session-postgres.v2` e o registro `whatsapp_session_bindings` comprovam o vínculo entre a instalação, schema único cag_wa_<hash> e cada instância/dispositivo. São parte do backup. A tabela `whatsapp_session_bindings` relaciona UUID da instância com JID AD completo (inclui dispositivo), UNIQUE, nullable somente antes do pareamento/após logout. O DeviceContainer guarda o vínculo e dispositivo do SDK na mesma transação, não depende de evento posterior. Reabertura usa GetDevice pelo JID mapeado; não usa GetFirstDevice nem procura dispositivo por telefone, e recusa dispositivo ausente, divergente ou órfão. Exclusão remove a linha JID exata e suas FK no SDK, nunca DROP de tabelas/schemas. O SDK mantém LID map compartilhado no escopo do deployment, conforme seu modelo nativo. Não armazene sessões ou tokens no cache. Nenhuma credencial é gravada no cache, RabbitMQ ou log.
- **Instalação antiga:** o binário continua usando o provider de sessões definido no ambiente; ausência da nova variável mantém SQLite legado. Não aplique o novo .env sobre uma instalação antiga. Primeiro pare o serviço, faça backup íntegro e use um migrador offline homologado. Este candidato não implementa conversão de sessões SQLite/Baileys para PostgreSQL, e recusa habilitar PG auth se houver instâncias ou arquivos locais anteriores. Não recria auth nem exige pareamento silenciosamente. Fallback para SQLite, schema ausente ou JID vinculado incompatível são erros bloqueantes, não migração.
- Backup/restore portátil antigo e importadores de sessão que apenas incluem SQLite estão explicitamente bloqueados quando o novo provider está configurado; o Manager informa a limitação antes de entrar em manutenção. Não há alegação de que o ZIP legado preserve chaves em PostgreSQL.

## Backup operacional do novo stack

Faça backup coerente **com o aplicativo parado** e sem workers/instâncias concorrentes. Confirme que nenhuma outra instalação utiliza esse banco. Preserve a mesma versão, a configuração protegida `.env`, todo `./data` (token.key e marcadores), a íntegra dos schemas PostgreSQL e o bucket/volume MinIO. Não copie o diretório de dados físico PostgreSQL ativo.

Exemplo para uma instalação própria, depois de preparar diretório privado de backup (off-site/criptografado recomendado):

```bash
umask 077
mkdir -p ./backup-consistente
docker compose stop connect-api
docker compose exec -T postgres pg_dump -U connect_api -Fc connect_api_go > ./backup-consistente/postgres.dump
docker compose exec -T postgres pg_restore -l < ./backup-consistente/postgres.dump > ./backup-consistente/schema-inventory.txt
sudo tar -cpf - ./data > ./backup-consistente/data.tar
docker compose stop minio
sudo tar -cpf - ./minio > ./backup-consistente/minio.tar
cp .env ./backup-consistente/.env
sha256sum ./backup-consistente/postgres.dump ./backup-consistente/data.tar ./backup-consistente/minio.tar > ./backup-consistente/SHA256SUMS
# Após verificação, inicie infraestrutura/aplicativo; mantenha backup em local seguro.
bash deploy.sh
```

Não confunda a lista `pg_restore -l` ou checksums com restauração homologada. Restaure **somente em ambiente isolado**, para PostgreSQL vazio, mesma conta/propriedade/schema, DATA_DIR original e bucket correspondente. Não execute restore sobre banco existente nem duas instâncias autenticadas no WhatsApp ao mesmo tempo. A prova de preservação de dispositivo/Signal é feita com material sintético offline em CI; restauração completa operacional de cliente ainda deve ser homologada.

## Cache e RabbitMQ

- Cache local Go limitado: 2048 snapshots de contagens do painel/métricas, TTL de 5 segundos. Dados de negócio, autenticação, estado WhatsMeow e efeitos de operação sempre consultam o banco/engine autorizado. Hint local de recibo não-status, até 8192 chaves por 30 minutos, só após SQL persistido; não suprime webhook/outbox nem substitui a unicidade do banco. Status/broadcast fica fora do cache por causa da limpeza. Métricas administrativas indicam hits/misses.
- RabbitMQ continua com publicação de eventos por instância (habilite individualmente no Manager ou REST); configuração global permite o broker e declara topologia dedicada, não envia eventos de uma instância sem sua configuração.
- Para mídia, o RabbitMQ transporta somente notificações de trabalho (`{"wake":1}`) com confirmação/consumo. O SQL `media_jobs` mantém o estado durável, retry, unicidade e relógio de fallback; queda/duplicação do broker não apaga mídia. Os bytes da mídia WhatsApp recente suportada vão para MinIO privado. Uploads explícitos Graph pré-envio e transcrição/voz longa mantêm seus fluxos próprios, não há promessa de mover todo histórico ou arquivos de outros módulos. O volume RabbitMQ e o banco são independentes. Não se trata de RabbitMQ como armazenamento de áudio/imagem.

O layout experimental anterior de schema por instância (não publicado) não é convertido/adotado pelo novo marcador v2. A recuperação exige procedimento offline explícito. A instância usa autenticação compartilhada apenas em estrutura SQL; credenciais de cada JID não são compartilhadas entre contas.
