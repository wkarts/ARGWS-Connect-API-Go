# Migração offline Connect|API Node → Connect|API Go (incremento de metadados)

## Escopo e pré-requisitos

O migrador de metadados continua independente. A versão posterior oferece [importador offline de sessões](NODE-SESSION-MIGRATION.md) com exportador Node autorizado, rejeição de perdas críticas e verificação nativa do destino. Sessões não são transportadas automaticamente por esta operação; somente os casos comprovadamente representáveis podem ser importados, e a reconexão real permanece pendente.

O objetivo é preservar contratos e dados de clientes ao mudar o servidor. **Não é ainda uma troca de URL transparente para sessões WhatsApp existentes.** O utilitário é local, fora da API HTTP, e nunca inicia um servidor, pareia dispositivo, recebe/envia mensagens ou chama webhooks. A versão inicial lê PostgreSQL da Connect API Node na estrutura Prisma auditada (referência `4610f24de9156cb551bff8f6fd6ec6c92ce47df4`; `prisma/postgresql-schema.prisma` blob `f436be86bdb7d06cc586497e9657912fd0a93c6a`). O schema Prisma MySQL também foi identificado (blob `472c9842ef1c51357d909da8534d021e32ca1941`), e o leitor MySQL 8.4 foi implementado com projeção e decodificação próprias, em validação de CI real nesta etapa.

Use uma **cópia consistente de homologação** do banco antigo, uma conta restrita à leitura do schema e uma instalação de destino vazia, com SQLite, PostgreSQL ou MySQL 8.4 Go dedicado (MySQL em validação). Faça backup antes de qualquer migração real. Mantenha o servidor antigo inalterado e o novo parado; não aponte clientes nem inicie a nova conexão até validar a migração e parear os dispositivos de forma autorizada.

Configure `CONNECT_MIGRATION_SOURCE_URI` (segredo, somente no ambiente do processo), `CONNECT_MIGRATION_SOURCE_SCHEMA` (padrão public), `DATA_DIR` absoluto em modo de aplicação e o backend de destino conforme [DATABASE.md](DATABASE.md). Não passe URI/token em argumentos, logs, Git ou chat. Proteja variáveis e arquivos pelo mecanismo do operador. O plano não contém nomes, números, tokens, mensagens ou endereços de integração; o SHA é uma confirmação local da parte mapeada da cópia, não um backup.

## Operação

### 1. Planejamento somente leitura

```sh
connect-api --migrate-node
```

No Windows: `ConnectApiGo.exe --migrate-node`. Em Docker (com o ambiente do operador já protegido e apontando para o destino de homologação):

```sh
docker compose run --rm --no-deps -e CONNECT_MIGRATION_SOURCE_URI -e CONNECT_MIGRATION_SOURCE_SCHEMA connect-api --migrate-node
```

A transação PostgreSQL/MySQL usa REPEATABLE READ e READ ONLY verificado sobre colunas explícitas. Para MySQL informe URI mysql:// com o banco/schema antigo e credencial de leitura, usando a opção tls conforme DATABASE.md. O leitor MySQL converte JSON e booleanos por coluna, sem confundir os dialetos. O planejador retorna contagem por modelo mapeado, contagens de modelos/atributos não mapeados, ajustes, quantidade de pareamentos requeridos e SHA-256. A leitura dos históricos é linha a linha; o banco de origem valida unicidade das chaves de mensagem e identidade do recibo, evitando mapas Go de todo o histórico. Não cria a base de destino. Valida falhas de formato sem exibir conteúdo sensível.

### 2. Aplicação explícita (destino vazio)

```sh
connect-api --migrate-node --apply SHA256_DO_PLANO
```

Se houver registros não mapeados ou ajustes com perda/alteração de comportamento, o processo recusa aplicação, a menos que o operador decida conscientemente por importar somente a parte suportada e acrescente `--allow-partial`. Essa opção **não** torna a migração completa; a origem continua intocada. Não a utilize para promover um serviço com dados incompletos para produção. A escolha só é válida para o SHA do plano analisado e a versão do formato do importador (`importerFormat`). Se a origem mudou, execute o planejamento novamente.

O importador adquire a mesma trava local que o servidor (Win32 share lock/Unix flock), abre o backend alvo e grava tudo em uma transação. Retém IDs e tokens por instância (tokens protegidos pela chave local; não imprime valores), recusa destino populado e grava recibo interno de migração. Repetir o SHA já importado é no-op, sem reenviar mensagens, duplicar registros ou sobrescrever. A importação não cria a pasta de sessões nem jobs de entrega. Se o commit não for confirmado, confira o recibo e não reexecute às cegas. Não há rollback destrutivo automático; mantenha a origem/backup e descarte apenas o destino de testes se necessário.

## Cobertura efetiva desta etapa

| Modelo Node | Conversão |
|---|---|
| Instance | Para Zapo/Baileys/WhatsMeow: ID, nome, token local exato cifrado, número, identidade/perfil histórico e criação; provider Go, estado fechado, novo pareamento. Para Meta oficial com phone ID e WABA ID válidos: mantém ID, nome, credencial Meta cifrada e associação WABA inativa. A origem reutilizava o token Meta na autenticação da API local; Go gera token local distinto (alteração explicitamente sinalizada), recuperável pelo administrador na API existente. Antes de ativar, configure segredos de webhook e confirme credencial/telefone/WABA pelo fluxo normal de conexão. Provider/estado anterior em auditoria interna. Providers fora do escopo ou Meta incompleto são contados sem selecionar tokens/registros. |
| Setting | flags originais, msgCall, limite de chamadas parametrizado. Sem registro, configurações seguras padrão sinalizadas no plano. |
| Webhook | destinos, cabeçalhos, eventos, flags, whitelist e destinos adicionais; validados sem tráfego real. |
| Proxy | parâmetros e credenciais protegidos; host ainda deve estar na allowlist explícita do servidor Go. |
| Rabbitmq, Sqs, Websocket, Pusher | configuração da instância e credenciais quando aplicável, cifradas; serviços globais continuam dependentes da configuração do operador. Pusher usa canal privado derivado/TLS obrigatório, mudança sinalizada. |
| Connect HUB | Configuração, flags, token cifrado, identificação e datas da origem. Importado desabilitado; a chave de webhook dedicada e o inbox existente devem ser confirmados pelo operador. Bulk import/merge não é automaticamente executado; diferenças sinalizadas. |
| MetaCompatibility | URL e estado original preservados. A fachada Graph nativa permite chamadas locais quando o estado original era habilitado; a entrega externa de eventos exige ativação explícita via PUT enabled=true. Estado original desabilitado permanece respeitado. |
| OpenaiCreds, OpenaiBot, Typebot, Dify, ConnectBot, Flowise, N8n, ConnectAI e sete modelos de settings | IDs, campos/JSON, opções e credenciais cifradas. Bots inicialmente desativados; ativação exige revisão do operador, validações e allowlists existentes. Fallback ausente/de outra empresa nunca é ativado; preservado como referência histórica. Opções sem equivalência (debounce, triggers outbound, ferramentas OpenAI incompatíveis, transcrição automática do bot) são contabilizadas, não executadas. |
| Chat, Contact | snapshot histórico de nomes, JIDs, labels, não lidas, avatar e datas. Chats reais têm precedência para última mensagem; contatos enquanto offline identificados como snapshot, provider conectado continua fonte de contatos ativos. |
| Message | ID original, chave PN/LID e payload sem converter inteiros JSON para float64, contexto, remetente, tipo, source, timestamp, status e vínculo original `sessionId` validado na mesma instância e preservado também em registro cifrado independente de futuros upserts da mensagem. Sem disparar novo evento. |
| Media | Metadados históricos cifrados, ID Prisma do registro e mensagem, chave/JID do pai, nome do arquivo, tipo, MIME e data original (PostgreSQL DATE, MySQL TIMESTAMP; sem horário artificial). Não publica em `media_objects`, não gera URL assinada e não afirma recuperação de bytes. Requer recuperação coordenada do armazenamento externo. |
| TranscriptionJob | Apenas estados terminais `completed`, `failed`, `cancelled` com escopo comprovado; recibo público original e referência da fonte cifrados. Histórico consultável nos endpoints normais REST/Graph, sem áudio recuperado/reexecução, sem restaurar leases, filas ou trabalhadores. Jobs ativos e escopos de empresas excluídas são contabilizados, não promovidos a administração global. |
| MessageUpdate | status por chave/empresa/mensagem validada, coalescência de status repetido sinalizada. Prisma não possui data do evento nessa tabela; retorno createdAt é nulo, não inventado. Poll/participante do recibo ainda não mapeados (contados). |
| Label, LocalTemplate | identificação e conteúdo local suportado; template incompatível com contrato de execução Go é recusado, não truncado. |
| Template | recibo original de criação oficial (ID Meta, nome, resposta, URL de webhook e datas), cifrado por instância em `integration_records`. Não converte a resposta guardada em template aprovado/local; listagem/envio continua dependendo da Meta. |
| IntegrationSession | todas as sessões de integração, inclusive múltiplas para o mesmo JID, IDs, status, parâmetros, contexto e vínculos originais cifrados; só histórico, nenhum bot é reativado e nenhuma sessão remota retomada. |
| ManagerEmbeddingSetting, ManagerOptionalServiceSetting | configuração histórica por modelo/serviço em `manager_settings` (chaves `node-migration:`); embedding fica desativado, sem fallback de ambiente. Origens aceitas pelo Go e versão preservadas para ativação administrativa explícita; serviços opcionais não são provisionados nem ativados. |
| StorageCleanupPolicy, StorageCleanupExecution | política original e regras retidas em snapshot, versão e retenções locais válidas migradas; timer/órfãos desativados e lease antigo nunca reutilizado. Histórico de execuções importado com contadores inteiros e escopo, identificando execuções inacabadas como interrompidas. Não remove mídia nem reexecuta limpeza. |

Os registros de providers não suportados em modelos conhecidos também são contados, sem selecionar suas credenciais. Outros modelos (sessões criptográficas, providers descontinuados, tarefas de transcrição não terminais, filas e demais metadados) são contabilizados sem ler seus valores. Atributos ainda não mapeados em modelos suportados, incluindo vínculos Connect HUB e metadados de desconexão, são contados no plano. A presença de uma rota REST implementada não comprova a cobertura de migração. Não altera nem remove nenhuma tabela Prisma. A migração de mídia externa exige backup/recuperação coordenada de objetos no bucket além dos metadados; ver [DATABASE.md](DATABASE.md), sem contar a listagem de histórico como recuperação de anexos.

O formato `node-metadata/v6` inclui 39 modelos projetados (isso não implica paridade funcional integral). Os dois modelos de histórico de integrações exigem `integrationSnapshotRequiresVerification`; os quatro modelos administrativos acima são preservados com revisão obrigatória antes de ativar comportamento; a aprovação parcial inclui os contadores `managerSettingsRequireReview` e `cleanupExecutionInterrupted` para execuções inacabadas. A listagem de execuções administrativas mantém a janela original de 24 horas; registros mais antigos ficam retidos no banco, não como execução em andamento. A fonte auditada confirma os singletons ID 1 e escopos global/instance em `manager-storage.service.ts` (blob `5e58c634d21b590a7f345b5cb4809535ccf7fd39`) e `manager-embedding.service.ts` (blob `3c8f0a474220b9a52fef05ae201577a4e0c36654`). O formato anterior exige novo planejamento se mudar para v6. A mídia exige aprovação parcial `mediaBytesRequireRecovery`; vínculos órfãos ou entre instâncias são recusados. O snapshot dos metadados não representa arquivos recuperados. Nenhuma leitura de bucket é feita.

O histórico cifrado de integrações usa a chave da instalação, com identificação por instância, tipo e ID. O recibo de criação da Meta é preservado na forma da resposta real, sem registrar credencial no corpo. A URL de webhook histórica é preservada, mas não é disparada automaticamente após importação. A auditoria do serviço original `template.service.ts` (blob `5bf0ba5d65995c35e7cbd1411894c7d6ffb93bd7`) confirma que o Node lista na Meta e grava localmente apenas o recibo de criação; remover só após confirmação do provedor. O envio do template oficial ainda exige conta/WABA ativa e validação da Meta.

## Sessões: por que não copiar o armazenamento antigo

Auditoria de `src/api/services/provider-session-migration.service.ts` (blob `5e4260e8700a3afeedb452eba9fb0105dca8e654`) confirma que a migração Node existente converte **apenas Baileys ↔ Zapo** via `wa-store-migrate`. Baileys distribui credenciais/keys em Redis, Prisma Session e/ou arquivos JSON. Zapo usa store PostgreSQL `zapo_` parametrizável com domains auth, Signal, prekeys, sender keys, app state, tokens, contacts e outros. O WhatsMeow pin `v0.0.0-20261222190848-64f7de68a738` possui formato distinto: contas ADVSignedDeviceIdentity, Noise/Identity/SignedPreKey, registration, secrets, LID, sessão/ratchet, identity/prekeys/senderkeys, app-state sync/MAC, tokens e buffers na estrutura sqlstore. O arquivo Session.creds não é um auth.db WhatsMeow. Nenhuma credencial real foi lida; o utilitário apenas conta essas tabelas.

Uma conversão de sessão sem novo pareamento precisa provar a representação exata de cada domínio criptográfico (incluindo identidade, chaves assinadas, sessões/ratchets, LID, app state e tokens), rejeitar perdas críticas, preservar rollback e impedir dois dispositivos/processos usando a mesma sessão. Não basta copiar chaves ou IDs. Até existir conversor e homologação explícita, será necessário parear novamente cada instância Go. Nunca desconecte automaticamente a sessão anterior para testar.

## Evidências

Fixture com schemas PostgreSQL descartáveis, dois tenants, tokens fictícios, configurações, mensagens com inteiro JSON maior que 2^53, recibos, templates, contatos/chats, integração e dados não mapeados. Planejamento não criou destino; SHA falso e migração parcial sem consentimento foram recusados. A parte suportada foi importada para SQLite e PostgreSQL real 17.6; consultada sem conta WhatsApp, com isolamento, preservação de credenciais cifradas e sem jobs. Repetição no-op, rollback ao forçar falha sintética e verificação de origem sem alterações. Testes em CI executam somente banco descartável; nunca usar CONNECT_TEST_POSTGRES_URI/ALL com dados reais.

A suíte MySQL 8.4 real na CI inclui importação da estrutura Prisma MySQL sintética, MySQL como destino e a migração PostgreSQL→MySQL; o sandbox não iniciou o MySQL local por restrição de socket Unix. Não declare homologado até o CI correspondente concluir.

**Auditoria Meta oficial:** `channel.service.ts` (blob 503e101c27aeb3be5f8bc39ce7adfe251993e97b), `instance.controller.ts` (81d431e8aa03a21cb5bb9b186f30cc8fe5760bfe), `auth.guard.ts` (06da0da0fee2112fd148c0793cd8d9b09c8f88c4) e `whatsapp.business.service.ts` (be43048d8920197eba3dc7abefbd8122b1b145da) confirmam que o Node atribui o mesmo token à instância, à autenticação local e ao Bearer usado no Graph. A migração não replica essa reutilização de credencial: exige aprovação parcial, conserva o acesso Meta como segredo cifrado e emite novo token de API local, distinto e acessível somente via autorização administrativa da instalação. Meta oficial não usa QR/pareamento WhatsMeow. A ativação depende da configuração global e verificação explícita da associação Meta; nenhuma consulta Graph durante o importador.


### Histórico de transcrição
A fonte `transcription.service.ts` (blob `895516fbe2cef52cf5bca58a1c863df9e1abfe9b`) confirma a projeção pública, estados e escopo por instância/admin global. A importação v6 exige aprovação parcial `speechHistoryRequiresRecovery`, preserva campos nulos, textos, segmentos e precisão JSON; `queueWaitMs` fica nulo quando nunca houve início comprovado. Guarda a referência da fonte e os dados públicos cifrados na mesma tabela de histórico, não expõe bucket/chave/cipher, não inicia trabalho e não importa tokens/leases de execução. `historical=true` e `sourceAvailable=false` distinguem os recibos. Retry retorna 410 até novo envio de áudio; DELETE exclui apenas o registro local autorizado, sem afirmar que removeu ou reteve a fonte externa. O banco Node fica intacto. O histórico de escopos órfãos ou trabalhos ativos permanece contabilizado em `TranscriptionJob.nonterminalOrUnscoped`. Não é suporte a Whisper local, nem conversão dos brokers e workers antigos.
