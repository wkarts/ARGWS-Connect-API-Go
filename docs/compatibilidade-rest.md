# Matriz de compatibilidade REST

Referência develop `ee6f24af5d93e35049bd04d208780b7ef6c7a8b8`; PR #249 head `4610f24de9156cb551bff8f6fd6ec6c92ce47df4`. PR removia Kafka/NATS e Traccar Manager (6 operações) e adiciona phoneNumbers a webhooks.

286 caminhos; 302 operações do contrato atualizado; **147 com implementação Go; 155 HTTP 501 autenticado**. Implementadas não significa homologadas. As 5 rotas operations requerem agente externo; as 41 rotas speech dependem configuração cloud e modelos download retornam indisponível deliberadamente.

| Método e caminho | Estado e limite |
|---|---|
| `DELETE /chat/deleteMessageForEveryone/{instanceName}` | Implementação / homologação real pendente |
| `DELETE /chat/deleteStatus/{instanceName}/{statusId}` | Implementação / homologação real pendente |
| `DELETE /chat/removeProfilePicture/{instanceName}` | Implementação / homologação real pendente |
| `DELETE /connectAI/delete/{connectAIId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `DELETE /connectBot/delete/{connectBotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `DELETE /dify/delete/{difyId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `DELETE /findhub/traccar/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `DELETE /flowise/delete/{flowiseId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `DELETE /group/leaveGroup/{instanceName}` | Implementação / homologação real pendente |
| `DELETE /instance/delete/{instanceName}` | Implementação / homologação real pendente |
| `DELETE /instance/logout/{instanceName}` | Implementação / homologação real pendente |
| `DELETE /localTemplate/delete/{instanceName}` | Implementação / homologação real pendente |
| `DELETE /n8n/delete/{n8nId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `DELETE /openai/creds/{openaiCredsId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `DELETE /openai/delete/{openaiBotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `DELETE /template/delete/{instanceName}` | 501 — Templates oficiais Meta Graph exigem canal Graph/Credenciais separados |
| `DELETE /typebot/delete/{typebotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `DELETE /v1/speech/instances/{instanceName}/transcriptions/{jobId}` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `DELETE /v1/speech/transcriptions/{jobId}` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `DELETE /v1/transcriptions/{jobId}` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /` | Implementação / homologação real pendente |
| `GET /call/capabilities/{instanceName}` | Implementação / homologação real pendente |
| `GET /call/list/{instanceName}` | Implementação / homologação real pendente |
| `GET /chat/fetchPrivacySettings/{instanceName}` | Implementação / homologação real pendente |
| `GET /chat/findChatByRemoteJid/{instanceName}` | Implementação / homologação real pendente |
| `GET /chat/findPublishedStatusViews/{instanceName}/{statusId}` | Implementação / homologação real pendente |
| `GET /chat/findPublishedStatuses/{instanceName}` | Implementação / homologação real pendente |
| `GET /chatwoot/find/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /compat/meta/{instanceName}` | 501 — Contrato Meta/Baileys específico sem equivalência no adapter |
| `GET /connectAI/fetch/{connectAIId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /connectAI/fetchSessions/{connectAIId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /connectAI/fetchSettings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /connectAI/find/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /connectBot/fetch/{connectBotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /connectBot/fetchSessions/{connectBotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /connectBot/fetchSettings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /connectBot/find/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /diagnostics/events` | Implementação / homologação real pendente |
| `GET /diagnostics/export` | Implementação / homologação real pendente |
| `GET /diagnostics/status` | Implementação / homologação real pendente |
| `GET /dify/fetch/{difyId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /dify/fetchSessions/{difyId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /dify/fetchSettings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /dify/find/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /findhub/auth/extension/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/auth/status/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/device/avatar/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/device/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/devices/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/positions/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/protocol/flow/snapshot/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/protocol/flow/stream/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/protocol/inventory/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/protocol/state/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/traccar/configuration/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/traccar/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/tracking/settings/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/tracking/snapshot/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /findhub/tracking/stream/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `GET /flowise/fetch/{flowiseId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /flowise/fetchSessions/{flowiseId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /flowise/fetchSettings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /flowise/find/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /group/acceptInviteCode/{instanceName}` | Implementação / homologação real pendente |
| `GET /group/fetchAllGroups/{instanceName}` | Implementação / homologação real pendente |
| `GET /group/findGroupInfos/{instanceName}` | Implementação / homologação real pendente |
| `GET /group/inviteCode/{instanceName}` | Implementação / homologação real pendente |
| `GET /group/inviteInfo/{instanceName}` | Implementação / homologação real pendente |
| `GET /group/participants/{instanceName}` | Implementação / homologação real pendente |
| `GET /health` | Implementação / homologação real pendente |
| `GET /instance/connect/{instanceName}` | Implementação / homologação real pendente |
| `GET /instance/connectionState/{instanceName}` | Implementação / homologação real pendente |
| `GET /instance/fetchInstances` | Implementação / homologação real pendente |
| `GET /label/findLabels/{instanceName}` | Implementação / homologação real pendente |
| `GET /localTemplate/find/{instanceName}` | Implementação / homologação real pendente |
| `GET /manager-api/v1/embedding` | Implementação / homologação real pendente |
| `GET /manager-api/v1/storage/executions` | Implementação local SQLite status; não é gestão de S3 |
| `GET /manager-api/v1/storage/overview` | Implementação local SQLite status; não é gestão de S3 |
| `GET /manager-api/v1/storage/policy` | Implementação local SQLite status; não é gestão de S3 |
| `GET /metrics` | Métricas locais Prometheus; nomes connect_go_* |
| `GET /n8n/fetch/{n8nId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /n8n/fetchSessions/{n8nId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /n8n/fetchSettings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /n8n/find/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /openai/creds/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /openai/fetch/{openaiBotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /openai/fetchSessions/{openaiBotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /openai/fetchSettings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /openai/find/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /openai/getModels/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /operations/archives` | Adapter HTTP real para agente externo opcional (503 se não configurado) |
| `GET /operations/export` | Adapter HTTP real para agente externo opcional (503 se não configurado) |
| `GET /operations/history` | Adapter HTTP real para agente externo opcional (503 se não configurado) |
| `GET /operations/snapshot` | Adapter HTTP real para agente externo opcional (503 se não configurado) |
| `GET /operations/statistics` | Adapter HTTP real para agente externo opcional (503 se não configurado) |
| `GET /proxy/find/{instanceName}` | Implementação / homologação real pendente |
| `GET /pusher/find/{instanceName}` | 501 — Adapter externo de mensageria ainda não implementado; fila durável SQLite HTTP disponível |
| `GET /rabbitmq/find/{instanceName}` | 501 — Adapter externo de mensageria ainda não implementado; fila durável SQLite HTTP disponível |
| `GET /settings/find/{instanceName}` | Implementação / homologação real pendente |
| `GET /sqs/find/{instanceName}` | 501 — Adapter externo de mensageria ainda não implementado; fila durável SQLite HTTP disponível |
| `GET /template/find/{instanceName}` | 501 — Templates oficiais Meta Graph exigem canal Graph/Credenciais separados |
| `GET /typebot/fetch/{typebotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /typebot/fetchSessions/{typebotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /typebot/fetchSettings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /typebot/find/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `GET /v1/speech/dictation/{jobId}` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/health` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/instances/{instanceName}/dictation/{jobId}` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/instances/{instanceName}/health` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/instances/{instanceName}/live` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/instances/{instanceName}/models` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/instances/{instanceName}/ready` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/instances/{instanceName}/transcriptions` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/instances/{instanceName}/transcriptions/{jobId}` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/live` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/models` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/ready` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/transcriptions` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/speech/transcriptions/{jobId}` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/transcriptions` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/transcriptions/health` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /v1/transcriptions/{jobId}` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `GET /webhook/find/{instanceName}` | Implementação / homologação real pendente |
| `GET /webhook/meta` | 501 — Webhook oficial Meta Graph exige canal Graph/Credenciais separados |
| `GET /websocket/find/{instanceName}` | 501 — Contrato Socket.IO, rooms e adaptadores ainda não implementados; WebSocket puro não é equivalente |
| `POST /baileys/assertSessions/{instanceName}` | 501 — Interno Baileys/signal/frames/chaves, não equivalente ou seguro expor em WhatsMeow |
| `POST /baileys/createParticipantNodes/{instanceName}` | 501 — Interno Baileys/signal/frames/chaves, não equivalente ou seguro expor em WhatsMeow |
| `POST /baileys/generateMessageTag/{instanceName}` | 501 — Interno Baileys/signal/frames/chaves, não equivalente ou seguro expor em WhatsMeow |
| `POST /baileys/getAuthState/{instanceName}` | 501 — Interno Baileys/signal/frames/chaves, não equivalente ou seguro expor em WhatsMeow |
| `POST /baileys/getUSyncDevices/{instanceName}` | Alias de descoberta real WhatsMeow; contrato específico limitado |
| `POST /baileys/onWhatsapp/{instanceName}` | Alias de descoberta real WhatsMeow; contrato específico limitado |
| `POST /baileys/profilePictureUrl/{instanceName}` | Alias de descoberta real WhatsMeow; contrato específico limitado |
| `POST /baileys/sendNode/{instanceName}` | 501 — Interno Baileys/signal/frames/chaves, não equivalente ou seguro expor em WhatsMeow |
| `POST /baileys/signalRepositoryDecryptMessage/{instanceName}` | 501 — Interno Baileys/signal/frames/chaves, não equivalente ou seguro expor em WhatsMeow |
| `POST /business/getCatalog/{instanceName}` | 501 — Catálogo e coleções sem interface pública equivalente no SDK WhatsMeow utilizado |
| `POST /business/getCollections/{instanceName}` | 501 — Catálogo e coleções sem interface pública equivalente no SDK WhatsMeow utilizado |
| `POST /call/accept/{instanceName}` | 501 — Ausência de motor VoIP/mídia para aceitar/iniciar/controlar chamada |
| `POST /call/end/{instanceName}` | 501 — Ausência de motor VoIP/mídia para aceitar/iniciar/controlar chamada |
| `POST /call/mediaTicket/{instanceName}` | 501 — Ausência de motor VoIP/mídia para aceitar/iniciar/controlar chamada |
| `POST /call/mute/{instanceName}` | 501 — Ausência de motor VoIP/mídia para aceitar/iniciar/controlar chamada |
| `POST /call/offer/{instanceName}` | 501 — Ausência de motor VoIP/mídia para aceitar/iniciar/controlar chamada |
| `POST /call/reject/{instanceName}` | Implementação / homologação real pendente |
| `POST /call/videoMediaTicket/{instanceName}` | 501 — Ausência de motor VoIP/mídia para aceitar/iniciar/controlar chamada |
| `POST /chat/archiveChat/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/fetchBusinessProfile/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/fetchProfile/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/fetchProfilePictureUrl/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/findChats/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/findContacts/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/findMessages/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/findStatusMessage/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/getBase64FromMediaMessage/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/markChatUnread/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/markMessageAsPlayed/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/markMessageAsRead/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/sendPresence/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/updateBlockStatus/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/updateMessage/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/updatePrivacySettings/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/updateProfileName/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/updateProfilePicture/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/updateProfileStatus/{instanceName}` | Implementação / homologação real pendente |
| `POST /chat/whatsappNumbers/{instanceName}` | Implementação / homologação real pendente |
| `POST /chatwoot/set/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /chatwoot/webhook/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /connectAI/changeStatus/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /connectAI/create/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /connectAI/ignoreJid/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /connectAI/settings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /connectBot/changeStatus/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /connectBot/create/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /connectBot/ignoreJid/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /connectBot/settings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /diagnostics/cleanup/execute` | Implementação / homologação real pendente |
| `POST /diagnostics/cleanup/preview` | Implementação / homologação real pendente |
| `POST /diagnostics/client-events` | Implementação / homologação real pendente |
| `POST /dify/changeStatus/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /dify/create/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /dify/ignoreJid/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /dify/settings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /findhub/auth/browser/cancel/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/auth/browser/complete/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/auth/browser/exchange/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/auth/browser/start/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/auth/import/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/auth/start/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/devices/refresh/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/disconnect/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/locate/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/positions/reconcile/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/positions/reconcile/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/protocol/capture/archive/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/protocol/capture/catalog/{catalog}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/protocol/capture/device-update/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/protocol/capture/eid-info/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/protocol/capture/request/action/{action}/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/protocol/capture/request/catalog/{catalog}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/protocol/capture/request/eid-info/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/protocol/capture/request/security-unlock/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/sound/start/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/sound/stop/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/traccar/provision/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/tracking/start/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /findhub/tracking/stop/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `POST /flowise/changeStatus/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /flowise/create/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /flowise/ignoreJid/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /flowise/settings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /group/create/{instanceName}` | Implementação / homologação real pendente |
| `POST /group/revokeInviteCode/{instanceName}` | Implementação / homologação real pendente |
| `POST /group/sendInvite/{instanceName}` | Implementação / homologação real pendente |
| `POST /group/toggleEphemeral/{instanceName}` | Implementação / homologação real pendente |
| `POST /group/updateGroupDescription/{instanceName}` | Implementação / homologação real pendente |
| `POST /group/updateGroupPicture/{instanceName}` | Implementação / homologação real pendente |
| `POST /group/updateGroupSubject/{instanceName}` | Implementação / homologação real pendente |
| `POST /group/updateParticipant/{instanceName}` | Implementação / homologação real pendente |
| `POST /group/updateSetting/{instanceName}` | Implementação / homologação real pendente |
| `POST /instance/create` | Implementação / homologação real pendente |
| `POST /instance/migrateProvider/{instanceName}` | 501 — Migração de sessões/provedores não implementada; formatos distintos |
| `POST /instance/restart/{instanceName}` | Implementação / homologação real pendente |
| `POST /instance/setPresence/{instanceName}` | Implementação / homologação real pendente |
| `POST /label/handleLabel/{instanceName}` | Implementação / homologação real pendente |
| `POST /localTemplate/create/{instanceName}` | Implementação / homologação real pendente |
| `POST /localTemplate/edit/{instanceName}` | Implementação / homologação real pendente |
| `POST /manager-api/v1/storage/cleanup` | Implementação local SQLite status; não é gestão de S3 |
| `POST /manager-api/v1/storage/cleanup/preview` | Implementação local SQLite status; não é gestão de S3 |
| `POST /message/sendButtons/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendContact/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendList/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendLocation/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendMedia/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendPoll/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendPtv/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendReaction/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendStatus/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendSticker/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendTemplate/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendText/{instanceName}` | Implementação / homologação real pendente |
| `POST /message/sendWhatsAppAudio/{instanceName}` | Implementação / homologação real pendente |
| `POST /n8n/changeStatus/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /n8n/create/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /n8n/ignoreJid/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /n8n/settings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /openai/changeStatus/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /openai/create/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /openai/creds/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /openai/ignoreJid/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /openai/settings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /proxy/set/{instanceName}` | Implementação / homologação real pendente |
| `POST /pusher/set/{instanceName}` | 501 — Adapter externo de mensageria ainda não implementado; fila durável SQLite HTTP disponível |
| `POST /rabbitmq/set/{instanceName}` | 501 — Adapter externo de mensageria ainda não implementado; fila durável SQLite HTTP disponível |
| `POST /s3/getMedia/{instanceName}` | 501 — Armazenamento persistente S3 externo ainda não integrado (mídia transitória, status local e áudio speech local disponíveis) |
| `POST /s3/getMediaUrl/{instanceName}` | 501 — Armazenamento persistente S3 externo ainda não integrado (mídia transitória, status local e áudio speech local disponíveis) |
| `POST /settings/set/{instanceName}` | Implementação / homologação real pendente |
| `POST /sqs/set/{instanceName}` | 501 — Adapter externo de mensageria ainda não implementado; fila durável SQLite HTTP disponível |
| `POST /template/create/{instanceName}` | 501 — Templates oficiais Meta Graph exigem canal Graph/Credenciais separados |
| `POST /template/edit/{instanceName}` | 501 — Templates oficiais Meta Graph exigem canal Graph/Credenciais separados |
| `POST /typebot/changeStatus/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /typebot/create/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /typebot/ignoreJid/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /typebot/settings/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /typebot/start/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `POST /v1/speech/dictation` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/dictation/{jobId}/cancel` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/instances/{instanceName}/dictation` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/instances/{instanceName}/dictation/{jobId}/cancel` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/instances/{instanceName}/models/{modelId}/activate` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/instances/{instanceName}/models/{modelId}/download` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/instances/{instanceName}/transcriptions` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/instances/{instanceName}/transcriptions/upload` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/instances/{instanceName}/transcriptions/{jobId}/cancel` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/instances/{instanceName}/transcriptions/{jobId}/retry` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/models/{modelId}/activate` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/models/{modelId}/download` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/transcriptions` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/transcriptions/upload` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/transcriptions/{jobId}/cancel` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/speech/transcriptions/{jobId}/retry` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/transcriptions` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/transcriptions/cleanup` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/transcriptions/upload` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/transcriptions/{jobId}/cancel` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /v1/transcriptions/{jobId}/retry` | Implementação cloud opcional (OpenAI/Google); download local indisponível |
| `POST /verify-creds` | Implementação / homologação real pendente |
| `POST /webhook/meta` | 501 — Webhook oficial Meta Graph exige canal Graph/Credenciais separados |
| `POST /webhook/set/{instanceName}` | Implementação / homologação real pendente |
| `POST /websocket/set/{instanceName}` | 501 — Contrato Socket.IO, rooms e adaptadores ainda não implementados; WebSocket puro não é equivalente |
| `PUT /compat/meta/{instanceName}` | 501 — Contrato Meta/Baileys específico sem equivalência no adapter |
| `PUT /connectAI/update/{connectAIId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `PUT /connectBot/update/{connectBotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `PUT /diagnostics/settings` | Implementação / homologação real pendente |
| `PUT /dify/update/{difyId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `PUT /findhub/device/avatar/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `PUT /findhub/traccar/configuration/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `PUT /findhub/traccar/{deviceId}/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `PUT /findhub/tracking/settings/{instanceName}` | 501 — Protocolo Google Find Hub e autorização de localização são independentes de WhatsMeow |
| `PUT /flowise/update/{flowiseId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `PUT /manager-api/v1/embedding` | Implementação / homologação real pendente |
| `PUT /manager-api/v1/storage/policy` | Implementação local SQLite status; não é gestão de S3 |
| `PUT /n8n/update/{n8nId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `PUT /openai/update/{openaiBotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
| `PUT /typebot/update/{typebotId}/{instanceName}` | 501 — Executor e contrato do chatbot externo ainda não implementados; webhook HTTP disponível como integração genérica; speech OpenAI é independente |
