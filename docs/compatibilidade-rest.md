# Matriz de compatibilidade REST

Referência develop `ee6f24af5d93e35049bd04d208780b7ef6c7a8b8`; PR #249 head `4610f24de9156cb551bff8f6fd6ec6c92ce47df4`.

286 caminhos; 302 operações. **290 operações implementadas em Go ou adapter condicionado; 4 não implementadas e 8 rotas externas Meta intencionalmente desativadas (HTTP 501).** As seis ações de mídia VoIP estão condicionadas ao modo experimental e ao codec nativo; homologação externa ainda pendente.

- 108 core Go/WhatsMeow/SQLite.
- 133 executores Go condicionados a configuração/provedor opcional (speech, chatbots, brokers, S3 e VoIP experimental).
- 49 rotas historicamente classificadas como adapters (44 Find Hub, 5 Operations); seis das rotas Find Hub/Traccar também têm execução REST nativa limitada, sem encaminhamento de posição; GET/PUT do avatar são nativos locais, além do catálogo autorizado.
- 4 não implementadas e 8 externas Meta fora do escopo.

Nenhuma homologação real inferida. Opções não implementadas são explicitamente recusadas.

| Método e caminho | Categoria | Estado e limite |
|---|---|---|
| `DELETE /chat/deleteMessageForEveryone/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `DELETE /chat/deleteStatus/{instanceName}/{statusId}` | native-core | Go nativo; homologação real pendente |
| `DELETE /chat/removeProfilePicture/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `DELETE /connectAI/delete/{connectAIId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `DELETE /connectBot/delete/{connectBotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `DELETE /dify/delete/{difyId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `DELETE /findhub/traccar/{deviceId}/{instanceName}` | external-adapter | REST nativo opcional para Traccar configurado e autorizado; sem envio de posições nem exclusão remota. Adaptador antigo preservado. |
| `DELETE /flowise/delete/{flowiseId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `DELETE /group/leaveGroup/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `DELETE /instance/delete/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `DELETE /instance/logout/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `DELETE /localTemplate/delete/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `DELETE /n8n/delete/{n8nId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `DELETE /openai/creds/{openaiCredsId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `DELETE /openai/delete/{openaiBotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `DELETE /template/delete/{instanceName}` | out-of-scope | Integração externa Meta desativada (501); Cloud interna e catálogo local permanecem. |
| `DELETE /typebot/delete/{typebotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `DELETE /v1/speech/instances/{instanceName}/transcriptions/{jobId}` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `DELETE /v1/speech/transcriptions/{jobId}` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `DELETE /v1/transcriptions/{jobId}` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /` | native-core | Go nativo; homologação real pendente |
| `GET /call/capabilities/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /call/list/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /chat/fetchPrivacySettings/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /chat/findChatByRemoteJid/{instanceName}` | native-core | Consulta escopada, mesma projeção de findChats; homologação real pendente |
| `GET /chat/findPublishedStatusViews/{instanceName}/{statusId}` | native-core | Go nativo; homologação real pendente |
| `GET /chat/findPublishedStatuses/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /connecthub/find/{instanceName}` | native-optional-provider | Go nativo: integração texto com inbox existente; webhook autenticado, sem importação/merge/anexos |
| `GET /compat/meta/{instanceName}` | native-core | Facade Graph parcial opcional: identidade, webhook texto, envio básico e habilitação por instância (migração exige ativação explícita); não equivale à extensão Graph completa |
| `GET /connectAI/fetch/{connectAIId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /connectAI/fetchSessions/{connectAIId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /connectAI/fetchSettings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /connectAI/find/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /connectBot/fetch/{connectBotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /connectBot/fetchSessions/{connectBotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /connectBot/fetchSettings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /connectBot/find/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /diagnostics/events` | native-core | Go nativo; homologação real pendente |
| `GET /diagnostics/export` | native-core | Go nativo; homologação real pendente |
| `GET /diagnostics/status` | native-core | Go nativo; homologação real pendente |
| `GET /dify/fetch/{difyId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /dify/fetchSessions/{difyId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /dify/fetchSettings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /dify/find/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /findhub/auth/extension/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /findhub/auth/status/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /findhub/device/avatar/{deviceId}/{instanceName}` | external-adapter | Avatar local nativo e adaptador externo: PNG limitado, escopo de conta/dispositivo; sem requisição Google ou URL externa. |
| `GET /findhub/device/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /findhub/devices/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /findhub/positions/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /findhub/protocol/flow/snapshot/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /findhub/protocol/flow/stream/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /findhub/protocol/inventory/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /findhub/protocol/state/{instanceName}` | external-adapter | Estado real e sanitizado do catálogo e das capacidades nativas. Sem conexão de localização fictícia. Adaptador externo preservado. |
| `GET /findhub/traccar/configuration/{instanceName}` | external-adapter | REST nativo opcional para Traccar configurado e autorizado; sem envio de posições nem exclusão remota. Adaptador antigo preservado. |
| `GET /findhub/traccar/{deviceId}/{instanceName}` | external-adapter | REST nativo opcional para Traccar configurado e autorizado; sem envio de posições nem exclusão remota. Adaptador antigo preservado. |
| `GET /findhub/tracking/settings/{instanceName}` | external-adapter | Configuração e validação de rastreamento portadas do Node; persistência cifrada por instância, sem ativar coleta ou agendamento enquanto não houver fonte de localização autorizada. Adaptador externo preservado. |
| `GET /findhub/tracking/snapshot/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /findhub/tracking/stream/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `GET /flowise/fetch/{flowiseId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /flowise/fetchSessions/{flowiseId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /flowise/fetchSettings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /flowise/find/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /group/acceptInviteCode/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /group/fetchAllGroups/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /group/findGroupInfos/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /group/inviteCode/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /group/inviteInfo/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /group/participants/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /health` | native-core | Go nativo; homologação real pendente |
| `GET /instance/connect/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /instance/connectionState/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /instance/fetchInstances` | native-core | Go nativo; homologação real pendente |
| `GET /label/findLabels/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /localTemplate/find/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /manager-api/v1/embedding` | native-core | Go nativo; homologação real pendente |
| `GET /manager-api/v1/storage/executions` | native-core | Go nativo: limpeza status SQLite; não é gestão S3 |
| `GET /manager-api/v1/storage/overview` | native-core | Go nativo: limpeza status SQLite; não é gestão S3 |
| `GET /manager-api/v1/storage/policy` | native-core | Go nativo: limpeza status SQLite; não é gestão S3 |
| `GET /metrics` | native-core | Go nativo; homologação real pendente |
| `GET /n8n/fetch/{n8nId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /n8n/fetchSessions/{n8nId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /n8n/fetchSettings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /n8n/find/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /openai/creds/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /openai/fetch/{openaiBotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /openai/fetchSessions/{openaiBotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /openai/fetchSettings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /openai/find/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /openai/getModels/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /operations/archives` | external-adapter | Adapter externo HTTP para agente operacional opcional; 503 sem configuração |
| `GET /operations/export` | external-adapter | Adapter externo HTTP para agente operacional opcional; 503 sem configuração |
| `GET /operations/history` | external-adapter | Adapter externo HTTP para agente operacional opcional; 503 sem configuração |
| `GET /operations/snapshot` | external-adapter | Adapter externo HTTP para agente operacional opcional; 503 sem configuração |
| `GET /operations/statistics` | external-adapter | Adapter externo HTTP para agente operacional opcional; 503 sem configuração |
| `GET /proxy/find/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /pusher/find/{instanceName}` | native-optional-provider | Go nativo: outbox e publicação externa real opt-in; não embarca broker |
| `GET /rabbitmq/find/{instanceName}` | native-optional-provider | Go nativo: outbox e publicação externa real opt-in; não embarca broker |
| `GET /settings/find/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /sqs/find/{instanceName}` | native-optional-provider | Go nativo: outbox e publicação externa real opt-in; não embarca broker |
| `GET /template/find/{instanceName}` | out-of-scope | Integração externa Meta desativada (501); Cloud interna e catálogo local permanecem. |
| `GET /typebot/fetch/{typebotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /typebot/fetchSessions/{typebotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /typebot/fetchSettings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /typebot/find/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `GET /v1/speech/dictation/{jobId}` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/health` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/instances/{instanceName}/dictation/{jobId}` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/instances/{instanceName}/health` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/instances/{instanceName}/live` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/instances/{instanceName}/models` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/instances/{instanceName}/ready` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/instances/{instanceName}/transcriptions` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/instances/{instanceName}/transcriptions/{jobId}` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/live` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/models` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/ready` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/transcriptions` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/speech/transcriptions/{jobId}` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/transcriptions` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/transcriptions/health` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /v1/transcriptions/{jobId}` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `GET /webhook/find/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `GET /webhook/meta` | out-of-scope | Integração externa Meta desativada (501); Cloud interna e catálogo local permanecem. |
| `GET /websocket/find/{instanceName}` | native-core | Socket.IO v4 real, opcional; rooms e autenticação escopada; sem mídia VoIP |
| `POST /baileys/assertSessions/{instanceName}` | native-core | Confirma sessões existentes ou busca e aplica prekeys de dispositivos individuais com o Signal do WhatsMeow; retorna se criou alguma. Rejeita força de substituição para preservar sessão/trust. Homologação real pendente. |
| `POST /baileys/createParticipantNodes/{instanceName}` | unsupported | 501 — Interno Baileys/signal/frames/chaves, não equivalente ou seguro expor em WhatsMeow |
| `POST /baileys/generateMessageTag/{instanceName}` | native-core | Gera ID de requisição do WhatsMeow para sessão autenticada; não reutiliza formato Baileys interno. Homologação real pendente. |
| `POST /baileys/getAuthState/{instanceName}` | native-core | Retorna me/account com dados de identidade assinada públicos em Buffer JSON; não expõe chaves privadas, token ou estado de sessão Signal. Homologação real pendente. |
| `POST /baileys/getUSyncDevices/{instanceName}` | native-core | Go nativo: alias de descoberta via WhatsMeow; API interna não exposta |
| `POST /baileys/onWhatsapp/{instanceName}` | native-core | Go nativo: alias de descoberta via WhatsMeow; API interna não exposta |
| `POST /baileys/profilePictureUrl/{instanceName}` | native-core | Go nativo: alias de descoberta via WhatsMeow; API interna não exposta |
| `POST /baileys/sendNode/{instanceName}` | unsupported | 501 — Interno Baileys/signal/frames/chaves, não equivalente ou seguro expor em WhatsMeow |
| `POST /baileys/signalRepositoryDecryptMessage/{instanceName}` | unsupported | 501 — Interno Baileys/signal/frames/chaves, não equivalente ou seguro expor em WhatsMeow |
| `POST /business/getCatalog/{instanceName}` | out-of-scope | Integração externa Meta desativada (501); Cloud interna e catálogo local permanecem. |
| `POST /business/getCollections/{instanceName}` | out-of-scope | Integração externa Meta desativada (501); Cloud interna e catálogo local permanecem. |
| `POST /call/accept/{instanceName}` | native-optional-provider | VoIP nativo experimental: habilitado por padrão com build MLow; pode ser desativado; teste real pendente |
| `POST /call/end/{instanceName}` | native-optional-provider | VoIP nativo experimental: habilitado por padrão com build MLow; pode ser desativado; teste real pendente |
| `POST /call/mediaTicket/{instanceName}` | native-optional-provider | VoIP nativo experimental: habilitado por padrão com build MLow; pode ser desativado; teste real pendente |
| `POST /call/mute/{instanceName}` | native-optional-provider | VoIP nativo experimental: habilitado por padrão com build MLow; pode ser desativado; teste real pendente |
| `POST /call/offer/{instanceName}` | native-optional-provider | VoIP nativo experimental: habilitado por padrão com build MLow; pode ser desativado; teste real pendente |
| `POST /call/reject/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /call/videoMediaTicket/{instanceName}` | native-optional-provider | VoIP nativo experimental: habilitado por padrão com build MLow; pode ser desativado; teste real pendente |
| `POST /chat/archiveChat/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/fetchBusinessProfile/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/fetchProfile/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/fetchProfilePictureUrl/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/findChats/{instanceName}` | native-core | Intervalo antes do ranking, take/skip e página Manager, mídia compactada; homologação real pendente |
| `POST /chat/findContacts/{instanceName}` | native-core | Filtros exatos, paginação, classificação grupo/contato/membro e snapshot histórico escopado; homologação real pendente |
| `POST /chat/findMessages/{instanceName}` | native-core | Filtros originais, página/offset e recibos por chave; Media histórico comprovado. Associação TranscriptionJob e homologação real pendentes. |
| `POST /chat/findStatusMessage/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/getBase64FromMediaMessage/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/markChatUnread/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/markMessageAsPlayed/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/markMessageAsRead/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/sendPresence/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/updateBlockStatus/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/updateMessage/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/updatePrivacySettings/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/updateProfileName/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/updateProfilePicture/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/updateProfileStatus/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /chat/whatsappNumbers/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /connecthub/set/{instanceName}` | native-optional-provider | Go nativo: integração texto com inbox existente; webhook autenticado, sem importação/merge/anexos |
| `POST /connecthub/webhook/{instanceName}` | native-optional-provider | Go nativo: integração texto com inbox existente; webhook autenticado, sem importação/merge/anexos |
| `POST /connectAI/changeStatus/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /connectAI/create/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /connectAI/ignoreJid/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /connectAI/settings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /connectBot/changeStatus/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /connectBot/create/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /connectBot/ignoreJid/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /connectBot/settings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /diagnostics/cleanup/execute` | native-core | Go nativo; homologação real pendente |
| `POST /diagnostics/cleanup/preview` | native-core | Go nativo; homologação real pendente |
| `POST /diagnostics/client-events` | native-core | Go nativo; homologação real pendente |
| `POST /dify/changeStatus/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /dify/create/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /dify/ignoreJid/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /dify/settings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /findhub/auth/browser/cancel/{instanceName}` | external-adapter | Cancela exclusivamente desafio local pendente com prova de sessão válida, autorização administrativa e TLS/loopback. Não realiza login Google. Adaptador externo preservado. |
| `POST /findhub/auth/browser/complete/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/auth/browser/exchange/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/auth/browser/start/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/auth/import/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/auth/start/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/devices/refresh/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/disconnect/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/locate/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/positions/reconcile/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/positions/reconcile/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/protocol/capture/archive/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/protocol/capture/catalog/{catalog}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/protocol/capture/device-update/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/protocol/capture/eid-info/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/protocol/capture/request/action/{action}/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/protocol/capture/request/catalog/{catalog}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/protocol/capture/request/eid-info/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/protocol/capture/request/security-unlock/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/sound/start/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/sound/stop/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/traccar/provision/{deviceId}/{instanceName}` | external-adapter | REST nativo opcional para Traccar configurado e autorizado; sem envio de posições nem exclusão remota. Adaptador antigo preservado. |
| `POST /findhub/tracking/start/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /findhub/tracking/stop/{deviceId}/{instanceName}` | external-adapter | Adapter externo: serviço Find Hub compatível/verificado e token de instância dedicado; não é protocolo Google nativo |
| `POST /flowise/changeStatus/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /flowise/create/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /flowise/ignoreJid/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /flowise/settings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /group/create/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /group/revokeInviteCode/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /group/sendInvite/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /group/toggleEphemeral/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /group/updateGroupDescription/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /group/updateGroupPicture/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /group/updateGroupSubject/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /group/updateParticipant/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /group/updateSetting/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /instance/create` | native-core | Go nativo; homologação real pendente |
| `POST /instance/migrateProvider/{instanceName}` | unsupported | 501 — Migração de sessão/provedor pelo endpoint não implementada: formatos distintos. Conversor offline opt-in e estrito documentado em NODE-SESSION-MIGRATION.md; reconexão real não homologada. |
| `POST /instance/restart/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /instance/setPresence/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /label/handleLabel/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /localTemplate/create/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /localTemplate/edit/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /manager-api/v1/storage/cleanup` | native-core | Go nativo: limpeza status SQLite; não é gestão S3 |
| `POST /manager-api/v1/storage/cleanup/preview` | native-core | Go nativo: limpeza status SQLite; não é gestão S3 |
| `POST /message/sendButtons/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendContact/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendList/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendLocation/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendMedia/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendPoll/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendPtv/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendReaction/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendStatus/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendSticker/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendTemplate/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendText/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /message/sendWhatsAppAudio/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /n8n/changeStatus/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /n8n/create/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /n8n/ignoreJid/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /n8n/settings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /openai/changeStatus/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /openai/create/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /openai/creds/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /openai/ignoreJid/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /openai/settings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /proxy/set/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /pusher/set/{instanceName}` | native-optional-provider | Go nativo: outbox e publicação externa real opt-in; não embarca broker |
| `POST /rabbitmq/set/{instanceName}` | native-optional-provider | Go nativo: outbox e publicação externa real opt-in; não embarca broker |
| `POST /s3/getMedia/{instanceName}` | native-optional-provider | Go nativo: consulta de mídia enviada a bucket privado externo e URL assinada; depende configuração |
| `POST /s3/getMediaUrl/{instanceName}` | native-optional-provider | Go nativo: consulta de mídia enviada a bucket privado externo e URL assinada; depende configuração |
| `POST /settings/set/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /sqs/set/{instanceName}` | native-optional-provider | Go nativo: outbox e publicação externa real opt-in; não embarca broker |
| `POST /template/create/{instanceName}` | out-of-scope | Integração externa Meta desativada (501); Cloud interna e catálogo local permanecem. |
| `POST /template/edit/{instanceName}` | out-of-scope | Integração externa Meta desativada (501); Cloud interna e catálogo local permanecem. |
| `POST /typebot/changeStatus/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /typebot/create/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /typebot/ignoreJid/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /typebot/settings/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /typebot/start/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `POST /v1/speech/dictation` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/dictation/{jobId}/cancel` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/instances/{instanceName}/dictation` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/instances/{instanceName}/dictation/{jobId}/cancel` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/instances/{instanceName}/models/{modelId}/activate` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/instances/{instanceName}/models/{modelId}/download` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/instances/{instanceName}/transcriptions` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/instances/{instanceName}/transcriptions/upload` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/instances/{instanceName}/transcriptions/{jobId}/cancel` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/instances/{instanceName}/transcriptions/{jobId}/retry` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/models/{modelId}/activate` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/models/{modelId}/download` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/transcriptions` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/transcriptions/upload` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/transcriptions/{jobId}/cancel` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/speech/transcriptions/{jobId}/retry` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/transcriptions` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/transcriptions/cleanup` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/transcriptions/upload` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/transcriptions/{jobId}/cancel` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /v1/transcriptions/{jobId}/retry` | native-optional-provider | Go nativo: queue/control SQLite + reconhecimento cloud opcional OpenAI/Google; sem modelo local |
| `POST /verify-creds` | native-core | Go nativo; homologação real pendente |
| `POST /webhook/meta` | out-of-scope | Integração externa Meta desativada (501); Cloud interna e catálogo local permanecem. |
| `POST /webhook/set/{instanceName}` | native-core | Go nativo; homologação real pendente |
| `POST /websocket/set/{instanceName}` | native-core | Socket.IO v4 real, opcional; rooms e autenticação escopada; sem mídia VoIP |
| `PUT /compat/meta/{instanceName}` | native-core | Facade Graph parcial opcional: identidade, webhook texto, envio básico e habilitação por instância (migração exige ativação explícita); não equivale à extensão Graph completa |
| `PUT /connectAI/update/{connectAIId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `PUT /connectBot/update/{connectBotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `PUT /diagnostics/settings` | native-core | Go nativo; homologação real pendente |
| `PUT /dify/update/{difyId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `PUT /findhub/device/avatar/{deviceId}/{instanceName}` | external-adapter | Avatar local nativo e adaptador externo: PNG limitado, escopo de conta/dispositivo; sem requisição Google ou URL externa. |
| `PUT /findhub/traccar/configuration/{instanceName}` | external-adapter | REST nativo opcional para Traccar configurado e autorizado; sem envio de posições nem exclusão remota. Adaptador antigo preservado. |
| `PUT /findhub/traccar/{deviceId}/{instanceName}` | external-adapter | REST nativo opcional para Traccar configurado e autorizado; sem envio de posições nem exclusão remota. Adaptador antigo preservado. |
| `PUT /findhub/tracking/settings/{instanceName}` | external-adapter | Configuração e validação de rastreamento portadas do Node; persistência cifrada por instância, sem ativar coleta ou agendamento enquanto não houver fonte de localização autorizada. Adaptador externo preservado. |
| `PUT /flowise/update/{flowiseId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `PUT /manager-api/v1/embedding` | native-core | Go nativo; homologação real pendente |
| `PUT /manager-api/v1/storage/policy` | native-core | Go nativo: limpeza status SQLite; não é gestão S3 |
| `PUT /n8n/update/{n8nId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `PUT /openai/update/{openaiBotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
| `PUT /typebot/update/{typebotId}/{instanceName}` | native-optional-provider | Go nativo: configuração/sessões/execução HTTP de texto para provedor externo; opções avançadas, mídia, trigger advanced e OpenAI assistant não implementados |
