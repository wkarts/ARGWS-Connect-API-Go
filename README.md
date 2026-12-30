# Connect API Go

Servidor REST independente em Go e WhatsMeow. Aplicação única, sem Node.js, Redis, RabbitMQ embarcado, serviços de voz ou modelos locais para executar o núcleo de WhatsApp. Usa SQLite local por padrão, admite PostgreSQL e MySQL 8.4 externos opcionais para os metadados e mantém as sessões no armazenamento local do próprio WhatsMeow. O Manager original é servido como bundle estático pelo Go, sem Node em runtime.

## Escopo desta versão candidata 0.6.27

O fluxo de chamadas trata o encerramento remoto e a recusa explícita como terminais; o Manager fecha câmera, áudio e modal ao receber o estado atualizado. Recuperação de vídeo remoto usa candidatos verificados do interlocutor, parametrização H.264 por fluxo e diagnóstico técnico local sem mídia. O receptor H.264 também admite uma fronteira de timestamp RTP contígua quando o NAL está completo, como no Node, sem relaxar autenticação ou proteção contra perdas. A homologação real de vídeo bidirecional segue necessária.

Por padrão, Conversas, Mensagens e Contatos ficam ocultos e suas rotas no Manager são desabilitadas. Para optar por algum recurso, edite `manager.conf` no diretório de dados (Windows: pasta de dados configurada; Docker: `./data/manager.conf`). O arquivo é criado automaticamente sem sobrescrever uma instalação existente:

```ini
SHOW_CONVERSATIONS=false
SHOW_MESSAGES=false
SHOW_CONTACTS=false
CONSENT=
```

Altere apenas as chaves desejadas para `true` e preencha `CONSENT=CONCORDO EM HABILITAR A VISUALIZACAO DE DADOS PRIVADOS`. Em seguida recarregue o Manager. Conversas inclui as mensagens da conversa; o menu Mensagens é independente. Contatos habilita também a seleção de contatos nos testes. Não há opção no Configurador visual. O menu Status e os controles de publicar/remover status na instância não dependem desses parâmetros. A configuração não revoga acesso REST/Graph autorizado nem altera armazenamento ou integrações.

O [Template Studio](docs/TEMPLATE-STUDIO.md) oferece editor visual, catálogo histórico e prévia, sem aprovação Meta fictícia. A biblioteca tem 100 modelos visíveis na tela principal (85 reutilizáveis e 15 de referência). O catálogo e editor de modelos e miniaplicativos usam layout responsivo e [testes visuais reproduzíveis](docs/MANAGER-QUALITY.md). [Miniaplicativos locais](docs/MINIAPPS-LOCAIS.md) são jornadas opcionais por instância, ativadas por comando explícito (#13456), com botões/listas nativos; não são WhatsApp Flows oficiais.

O Find Hub nativo apresenta catálogo e metadados verificados por conta, com organização de telas baseada no Node.js, sincronização, avatar local e [fluxo de vínculo autorizado](docs/FINDHUB-NATIVE-ENROLLMENT.md) para credenciais previamente provisionadas legitimamente. O campo de e-mail indica a conta, não prova autenticação. [Portabilidade e sincronização](docs/FINDHUB-NATIVE-SYNCHRONIZATION.md) registra os estados e limites do contrato. A integração opcional [Traccar externo](docs/FINDHUB-TRACCAR.md) configura e vincula dispositivos via REST; localização, vínculo Google pelo navegador e encaminhamento de posições nativos ainda não estão disponíveis. Não há extensão de vínculo distribuída; login Google oficial externo não vincula esta instância.

O Manager oferece backup criptografado, verificação e restauração em área isolada, sem sobrescrever a instalação ativa. Consulte [Backup e portabilidade](docs/BACKUP.md), incluindo a migração offline de sessões Node quando forem integralmente representáveis.

A documentação REST, Graph interna, templates e eventos fica disponível em `/manager/docs/` no próprio binário, também no Docker. Não exige CDN nem outro processo. A restauração de sessões, chamadas (com o codec incluído), Socket.IO, transcrição e ditado iniciam habilitados por padrão; transcrição exige credenciais configuradas e desativações explícitas são respeitadas.

Recursos nativos disponíveis na inicialização: REST e Graph interna simultâneas, chamadas quando o binário inclui codec, Socket.IO por instância, catálogo Find Hub, transcrição e ditado quando houver credenciais. O nome padrão do dispositivo é `Connect|API`; a personalização é opcional. O Manager usa as capacidades reais do WhatsMeow para chamadas, sem o bloqueio estático legado. Nenhuma integração externa é acionada automaticamente. Para destinatários novos, o envio consulta somente o número solicitado no WhatsApp e valida o PN exato e confirma o vínculo PN/LID gravado pelo WhatsMeow, sem substituir o número, adicionar dígitos ou reenviar automaticamente. A sessão só é pronta depois do evento Connected e socket autenticado, conforme CLI 0.4.2. A API distingue falhas de sessão, destinatário, limite, timeout e protocolo sem expor dados sensíveis.

Esta é uma implementação testável de 290 de 302 operações (seis de VoIP experimentais; oito operações da integração externa Meta foram desativadas por definição do produto) do contrato PR #249, não uma substituição integral já homologada de todos os canais, integrações e serviços do contrato 1.5.1. A [matriz REST](docs/compatibilidade-rest.md) registra todas as operações do contrato original e distingue as implementadas das que ainda retornam HTTP 501. O [OpenAPI do subconjunto](docs/openapi.json) serve como referência de desenvolvimento; GenericResponse da origem não prova equivalência sem homologação.

- Instâncias isoladas, criação, listagem, QR PNG e código de pareamento, estado, reconexão de dispositivos registrados, restart, logout, exclusão local.
- Token global no header `apikey`, tokens por instância e escopo na listagem; token de instância cifrado AES-256-GCM no banco, com hash separado para comparação; chave local 0600. A listagem devolve o token somente ao administrador global ou ao próprio titular, conforme o contrato legado.
- Mensagens de texto, localização, contato, enquete, reação, imagem/vídeo/documento/áudio, sticker WebP e PTV; upload multipart, base64, data URI e URLs HTTP(S) validadas.
- Grupos: criação, consulta, participantes, convite, imagem JPEG, configuração, descrição, assunto e mensagens temporárias. Perfil: status, nome, foto, privacidade e perfil comercial. Chat: presença, leitura, reprodução, arquivamento, marcação como não lida, bloqueio, edição e exclusão de mensagem.
- Native Flow real via protobuf para botões reply/copy/url/call/PIX estático (sem transação), listas single-select, status com audiência global explicitamente autorizada, catálogo local de templates versionados com variáveis posicionais e cabeçalhos IMAGE/VIDEO/DOCUMENT executados via mídia nativa, além de botões de resposta, URL, telefone e cópia em mensagens interativas locais. Autenticação local OTP COPY_CODE usa código fornecido pelo emissor e CTA_COPY, sem autofill ou gestão do código. Visualização no cliente WhatsApp ainda precisa de homologação.
- Etiquetas e associações via appstate; importação de histórico recebido opt-in e persistência de estados/recibos de status. Settings aplicam leitura automática, status, presença e filtro de grupos. Rejeição de chamadas recebidas conhecidas; motor VoIP nativo experimental opcional.
- Webhook por instância, destinos adicionais, eventos e por-evento, fila durável local com tentativas limitadas. Payloads não incluem a chave API; configuração deve usar cabeçalho específico do destino. Fila tem semântica **pelo menos uma vez**; consumidores devem fazer deduplicação.
- Envelopes legados de mensagem são normalizados com precedência dos campos raiz.
- O uso do alias `WHATSAPP-BAILEYS` é opcional (`ALLOW_LEGACY_BAILEYS_ALIAS=true`) **apenas para novas sessões**; a tecnologia real retornada é sempre `WHATSAPP-WHATSMEOW`. Não há migração de sessão Baileys/Zapo.

### Motor nativo de voz e vídeo (em desenvolvimento)

O driver de videochamadas da Connect API é a referência para uma implementação própria em Go, sem Node ou serviço externo. A base RTP/SRTP/SRTCP, STUN, H.264, transporte UDP/DTLS/SCTP e sinalização WhatsMeow está em `internal/voip`; o transporte foi testado em rede virtual isolada, não com relays do WhatsApp. As seis operações de mídia e gateways WebSocket estão implementadas e testadas com fixtures isoladas, habilitadas por padrão quando o build inclui MLow; a homologação real permanece pendente. O operador pode desabilitar com `CONNECT_NATIVE_VOIP_ENABLED=false`. Tickets são emitidos exclusivamente para mídia real de chamada já aceita, vinculados ao runtime; não há chamadas ou tickets simulados. Consulte [a implementação e as evidências](docs/VOIP.md).

### Limitações explícitas

As quatro operações ainda não implementadas são os internos criptográficos Baileys e migração de sessão. A paridade comportamental do VoIP ainda precisa de homologação real. Implementação não equivale a homologação: 108 operações de core Go, 141 executores Go com serviços/recursos opcionais, 49 adapters externos de compatibilidade (44 Find Hub e 5 Operations). Não inclui Windows CLI ou conversão geral de mídia WhatsApp. Link preview local condicionado à consulta pública autorizada e segura.

Notas de voz exigem OGG/Opus já normalizado, stickers WebP e fotos do perfil/grupo JPEG. Limite de mídia: 20 MiB; enriquecimento base64 opcional de webhook até 10 MiB. Não modifica codec, não efetua pagamentos e não converte listas em catálogo de produtos. Status requer allContacts=true e sem lista de números explícita, respeitando privacidade da conta. Importa apenas histórico efetivamente recebido quando opt-in; consultas usam registros locais, não o histórico remoto completo. Filtros avançados podem retornar 501. A semântica e apresentação de dados, mídia interativa, perfil, privacidade, grupos, status, chamadas e eventos precisam ser aferidas com conta WhatsApp de homologação. Nenhum envio real foi feito.

WhatsMeow usa protocolo do WhatsApp Web, não a API oficial Cloud, e pode sofrer alterações do serviço ou restrições de conta. Não publicitar como integração homologada pela Meta.

## Banco de dados
SQLite é integrado e continua padrão. PostgreSQL e MySQL 8.4 são opções de metadados persistentes, ambas exercitadas com servidores reais descartáveis na CI, sem Redis obrigatório nem mudança de porta HTTP. A configuração Windows/Compose admite as opções; as sessões WhatsMeow e a chave local permanecem em DATA_DIR. Há migração offline verificada entre os três bancos da versão Go, com ativação explícita do destino e preservação das sessões no formato WhatsMeow. O importador parcial de metadados Node/PostgreSQL e Node/MySQL preserva dados e configurações compatíveis, com plano SHA-256 e diferenças explícitas (consulte [NODE-MIGRATION.md](docs/NODE-MIGRATION.md)). O conversor de sessões Node agora tem exportador/importador offline restritos e validação criptográfica sintética; casos com perdas críticas são recusados, e a reconexão real ainda exige homologação. Isso não representa implantação multi-réplica; consulte [configuração, segurança, backup e testes](docs/DATABASE.md).

## Integrações opcionais v0.5.0

Nenhum serviço externo é necessário para WhatsMeow: todas as integrações abaixo são opt-in e não adicionam Node, Kafka/NATS, ZooKeeper, Traccar, brokers ou armazenamento ao Compose. O operador mantém tokens/segredos em volume/variáveis protegidas e valida destinatários antes de ativar.

### Google Find Hub (adaptador externo e catálogo nativo experimental)

No modo externo as 44 rotas são encaminhadas por Go a um serviço Find Hub compatível **preexistente e autorizado**. O protocolo Google privado, a autenticação assistida, E2EE, localização, ações e implementação de dispositivo permanecem a cargo desse serviço; não há captura própria de cookies/PIN/chaves, nem login Google implementado em Go. Configure `FINDHUB_UPSTREAM_URL` e `FINDHUB_UPSTREAM_INSTANCES_JSON` com nome local → objeto `{"remoteName":"conta","token":"token-dedicado-da-instancia"}`. Permita hostname privado apenas quando necessário. O cadastro `GOOGLE-FIND-HUB` valida exatamente uma instância remota com o token dedicado, armazena vínculo cifrado e emite apikey local diferente. API REST, SSE e downloads binários são encaminhados com escopo fixo, sem cookies ou chave global. Exclusão da instância apenas desvincula o registro local; a conta remota é preservada. Desconectar explicitamente usa rota upstream. Não reintroduz Traccar, nem afirma paridade nativa/homologação Google. O Manager distingue o modo externo do catálogo nativo experimental, integrado e sempre disponível (o vínculo autorizado continua necessário). O catálogo nativo não depende de Node e aceita exclusivamente inscrição previamente autorizada pelo administrador; não realiza login Google, localização, som, tracking ou FCM. Veja [escopo e contrato nativos](docs/FINDHUB-NATIVO.md).

### Chatbots e Connect HUB

`CHATBOT_ENABLED=false` por padrão. `CHATBOT_ALLOWED_HOSTS` é uma lista de hostnames exatos de provedores externos; HTTP somente se `CHATBOT_ALLOW_HTTP=true` (HTTPS recomendado). Os sete adapters n8n, Flowise, Dify, ConnectAI, ConnectBot, Typebot e OpenAI têm rotas CRUD/sessões/configurações e executores de texto reais. OpenAI usa credencial por instância e endpoint oficial de chat completions; não implementa Assistants/functions arbitrárias. Dify usa chat/completion/workflow/agent (SSE). A API envia ao destino autorizado somente metadados necessários da conversa; token Connect não é repassado automaticamente. O operador pode configurar uma credencial de callback separada, com destino aprovado.

A fila durável do banco configurado processa somente texto individual recente (PN JID), com deduplicação por chave, um bot escolhido por conversa, sessões, triggers por palavra ou all, fallback, pausa/encerramento e limites de envio. Não há replay automático de processamento interrompido, para evitar cobrança/duplicação. Triggers avançados, debounce de múltiplas mensagens, listeningFromMe/stopBotFromMe, rich media/áudio/interactive bot output e ferramentas OpenAI não implementados e não devem ser habilitados. Boas práticas: revisar respostas antes de habilitar, configurar finalidade do bot e consentimento ao repassar conteúdo a provedor. O webhook genérico continua disponível.

Connect HUB: o canal WhatsApp nativo do HUB usa REST, Graph interna e webhooks na mesma API; configure o endereço da instalação e o token no próprio HUB, sem URL fixa. A ponte para caixa API separada usa `CONNECT_HUB_ENABLED=false` por padrão; usa inbox preexistente, token dedicado, segredo de webhook próprio (HMAC raw-body ou header injetado por gateway autenticado). Configuração verifica conta/inbox, identifica contato sem merge e mapeia conversa; texto WhatsApp → inbox e mensagem outgoing autorizada → WhatsApp, deduplicada. Não importa históricos, não cria inbox automaticamente, não captura mensagens privadas, não suporta anexos/edição/deleção remota nesta fase.

### Publicadores externos e S3

- Pusher: `PUSHER_ENABLED=false`, configuração por instância, assinatura HMAC HTTP real, canal privado obrigatório, limite 10 KiB; operador configura autorização dos assinantes. 
- RabbitMQ: `RABBITMQ_ENABLED=false`, URI externa, topic exchange por instância, routing key por evento, publisher confirm e mandatory. `RABBITMQ_AUTO_DECLARE=false` por padrão; recurso pode ser preexistente. Não embarca RabbitMQ, não apaga filas.
- SQS: `SQS_ENABLED=false`, credenciais AWS e região/conta; FIFO externo preexistente `<instance>_<event>.fifo`, SDK assina e usa ID estável para dedupe. Não cria/apaga filas.
- Outbox durável por integração; três tentativas limitadas e mesma identidade; entregas podem ser duplicadas após confirmação incerta. QR/login e material de autenticação não são encaminhados a esses publicadores. Não se inclui apikey nos payloads.
- S3: `S3_ENABLED=false`, bucket privado preexistente e chave dedicada, endpoint AWS/MinIO opcional, SDK assinado. Mídias WhatsApp recentes até 20 MiB são baixadas e gravadas sob prefixo `connect-go/<instance>/<id>`, índice após PUT confirmado, URLs assinadas limitadas por escopo/expiry. Não muda ACL/políticas; nenhuma limpeza automática de objetos externos/sessões. Excluir vínculo local não apaga objeto externo. Gestão storage do Manager ainda mostra exclusivamente metadados do banco configurado de status, não inventário S3.

## Manager e integrações

Acesse `/manager/`. O frontend original mantém visual, marca e atribuição e foi adaptado ao provider WhatsMeow. A autenticação continua com apikey de administrador. Os recursos disponíveis vêm de configuração runtime do Go. O bundle é criado por `npm ci && npm run build` em `manager/`; em execução local defina `MANAGER_DIR="$PWD/manager/dist"`. O Docker da raiz inclui esse bundle.

- Configuração de iframe persistida com versão e origens HTTPS explícitas; padrão bloqueado, sem wildcard. CSP e Permissions-Policy aplicadas no Manager.
- Diagnóstico local: metadados técnicos, consulta paginada, JSONL/gzip, retenção e limpeza com prévia e confirmação. Não aceita conteúdo de mensagens, tokens, stack traces ou URLs de requisição.
- Armazenamento: estatísticas e limpeza de **metadados locais de status** com plano expirável, confirmação, validação do registro e histórico. Não apaga mídia externa nem revoga status no WhatsApp. Não há armazenador S3 persistente implementado.
- Monitoramento /operations: agente HTTP externo opcional, configurado explicitamente por URL/token e hostname permitido, nunca embarcado.
- Proxy HTTP/HTTPS/SOCKS5: host em `ALLOWED_PROXY_HOSTS`, senha cifrada, escrita administrativa, aplicação no próximo restart/conexão. Não testa contra serviço externo nem confirma conectividade automaticamente.
- Webhooks: subguias numeradas por destino (até 512, incluindo o principal), navegação rápida, configuração independente de URL, cabeçalhos, filtros e eventos. O principal pode ser desativado; destinos adicionais podem ser excluídos ao salvar. O volume de entregas cresce com o número de destinos ativos. A mídia base64 continua comum à instância.
- Filtro webhook `phoneNumbers`: principal e cada destino adicional, até 100 números, preserva regras omitidas no legado; listas vazias limpam explicitamente. LIDs e grupos não são tratados como telefones; lotes filtrados antes da fila.
- Teste de instância: texto, imagem, vídeo, áudio como anexo (ou nota de voz OGG/Opus) e documento de qualquer tipo suportado pelo provedor. Seleção explícita do destinatário e arquivo, upload multipart por instância, limite de mídia existente de 20 MiB, legenda opcional exceto áudio. Não consulta mensagens/conversas nem reenvia automaticamente; envios reais seguem a persistência normal da API.
- Assistente Find Hub: download autenticado **Baixar instalador Windows da extensão** no Manager, para instalações Windows ou Docker. Selecione o ZIP legítimo da extensão que já possui; o instalador local verifica formato, limites, identidade pública e mostra o SHA-256. A origem do ZIP deve ser conferida pelo operador. A extensão não é ativada automaticamente e nenhuma política ou perfil do navegador é modificado. Sem taxa de loja ou serviço adicional. O assistente instala arquivos selecionados, não captura credenciais e não implica vinculação da conta; a autorização nativa continua exigindo uma fonte legítima de credenciais/consentimento compatível.
- Cloud speech: `SPEECH_ENABLED=true` por padrão; somente disponível com credenciais e FFmpeg. OpenAI (`SPEECH_PROVIDER=openai`, `SPEECH_MODEL=gpt-transcribe`, `SPEECH_OPENAI_API_KEY`) ou Google (`SPEECH_PROVIDER=google`, `SPEECH_MODEL=latest_long`, service account JSON/arquivo). Credenciais em segredo local, sem modelos offline, sem broker. FFmpeg normaliza áudio privado em janelas de 30 segundos; Go chama os endpoints HTTPS fixos oficiais. Áudio de upload e áudio WhatsApp armazenado, ditado, fila durável do banco configurado, isolamento, idempotência e cancelamento. Não existe fallback local nem download de modelo. Ativação implica envio do áudio ao provedor e pode gerar custo. Nenhuma chamada cloud é feita no startup; a prontidão de inferência depende de trabalho real autorizado. Jobs interrompidos são marcados failed, nunca reenviados automaticamente. Capacidade de transcrição configurável, sem limite padrão de uma hora; o áudio é enviado em trechos de 30 segundos. Consulte [Transcrição de gravações longas](docs/TRANSCRIPTION-LONG-AUDIO.md). Ditado: 5 MiB/60s por padrão. Transcrição paralela dimensionada automaticamente por CPU (configurável); fila sem limite fixo por contagem, com cotas operacionais de memória e armazenamento ajustáveis. Fontes temporárias retidas por até 30 dias (ditado concluído descartado, outros até 5 min), resultados mantidos. Sem timestamps segmentados ou streaming STT nesta versão. Backups do volume também contêm esses dados.
- Catálogo de voz: no Configurador Windows, informe a credencial e clique em **Carregar modelos e idiomas**; selecione ou digite os valores, salve e reinicie o serviço. Credencial guardada pode ser reutilizada sem revelar o valor. No Docker, use `docker compose exec connect-api /usr/local/bin/connect-api --speech-catalog` (ou consulte `GET /v1/speech/catalog` com chave administrativa) e ajuste `SPEECH_MODEL`/`SPEECH_LANGUAGE` no ambiente. A consulta não envia áudio. OpenAI lista modelos visíveis pela chave, filtra os de transcrição e usa `gpt-transcribe` por padrão quando o modelo está vazio; modelos legados explicitamente configurados são preservados. A API atual usa `languages[]` no novo modelo e `language` no legado. Google autentica a conta de serviço e usa os pares modelo/idioma da [tabela oficial V1](https://docs.cloud.google.com/speech-to-text/docs/v1/speech-to-text-supported-languages) (consulta OAuth não prova acesso à inferência). [Documentação OpenAI](https://developers.openai.com/api/docs/guides/speech-to-text). Modelos V2 não são exibidos como V1. Diagnóstico técnico diferencia configuração, fila e erro do provedor sem armazenar credenciais ou conteúdo, e não requer RabbitMQ. Antes de trocar provedor/modelo, conclua os trabalhos pendentes.

- Três aliases Baileys de consulta usam SDK real (onWhatsapp, profilePictureUrl, getUSyncDevices sem opção de ignorar cache); internals de sessão/signal continuam 501.

### Distribuição e deploy

CI valida PR com Go/race, FFmpeg, testes e build Manager, smoke offline, imagens amd64/arm64. Push develop publica GHCR e pré-release `vX.Y.Z-dev.N`; main publica imagem e release estável `vX.Y.Z`. Uma versão estável já apontando para outro commit bloqueia publicação. Sem promoção/merge automático. Nenhum deploy de produção foi realizado.

Use os arquivos `deploy/compose.yaml`, `deploy/.env.example`, `deploy/deploy.sh` de uma release. Configure a tag imutável, chave e volume privado UID 10001. O script não altera .env; faz pull, up e aguarda health. Para rollback restaure a tag anterior e o backup consistente de ./data se necessário. Evite trocar versão sobre sessão ativa sem backup. A distribuição Windows possui instalador e configurador nativos (homologação real do WhatsApp pendente).

## Executar localmente

Go 1.27.5 e compilador C são necessários (SQLite CGO). Pinned versions em `go.mod/go.sum`.

```bash
go mod verify
go test ./...
go vet ./...
go build -buildvcs=false -trimpath -o connect-api ./cmd/connect-api
export DATA_DIR="$PWD/data"
export AUTHENTICATION_API_KEY="$(openssl rand -hex 32)"
export SERVER_URL="http://localhost:8080"
./connect-api
```

Guarde a chave global em secret manager/configuração privada e não a regenere a cada boot. O valor de exemplo é propositalmente vazio. `GET /health` é a verificação de disponibilidade, sem divulgar chaves ou dados da sessão.

## Docker/Compose

```bash
cp .env.example .env
# Preencha AUTHENTICATION_API_KEY com chave forte e exclusiva.
mkdir -p data
sudo chown 10001:10001 data
chmod 700 data
docker compose up -d --build
```

Montagem relativa `./data`. O container roda como UID/GID 10001, sem capacidades, filesystem raiz somente leitura e diretório temporário limitado. Para produção, use HTTPS via proxy reverso, TLS, limite de requisições e acesso de rede restrito. Não exponha o servidor sem autenticação e proxy adequados.

A publicação GHCR é configurada para PR (teste/build sem push) e push nas branches develop/main e tags SemVer (push autorizado pelo workflow). O nome é derivado do repositório em minúsculas. Nenhum pacote foi publicado nesta entrega; o proprietário precisa manter a visibilidade do repositório/pacote conforme sua política.

## Fluxo REST

1. `POST /instance/create`, header global `apikey`, JSON: `{"instanceName":"homologacao","integration":"WHATSAPP-WHATSMEOW","qrcode":false}`. Salve o `hash` retornado.
2. `GET /instance/connect/homologacao`, header da instância ou global. Resposta QR ou estado; opcional `?number=<telefone internacional>` para pareamento.
3. `GET /instance/connectionState/homologacao`; aguarde `instance.state=open`.
4. Só após autorização explícita, teste envio para um destino de homologação em `POST /message/sendText/homologacao`, sem repetir automaticamente em caso de timeout.
5. `POST /webhook/set/homologacao`, JSON `{"webhook":{"enabled":true,"url":"https://seu-endpoint.example","events":["MESSAGES_UPSERT","CONNECTION_UPDATE"]}}`.
6. `DELETE /instance/logout/homologacao` encerra a autenticação registrada. `DELETE /instance/delete/homologacao` remove a instância e seu armazenamento local; com conexão aberta tenta logout remoto antes. Se desconectada, exclusão local não garante desvinculação no telefone.

O motor não envia ou retransmite mensagens automaticamente no boot. `AUTO_CONNECT=true` reconecta apenas sessões registradas. O código QR tem validade limitada. Envio não confirmado pelo cliente deve ser verificado no aparelho antes de repetir.

## Segurança e dados

- Nunca copiar/exportar `data` de produção para homologação: contém sessões sensíveis, mensagens e configuração.
- Preserve conjuntamente o banco de metadados, os arquivos SQLite das sessões e `token.key` no backup consistente com o serviço parado. Para PostgreSQL/MySQL preserve também o dump do schema/banco e `database.backend`; veja [bancos e recuperação](docs/DATABASE.md). O arquivo de chave é gerado localmente, não versionado; sua perda impede leitura dos tokens cifrados. Tokens estão cifrados, mas demais dados SQLite/credenciais de sessão não têm criptografia geral pelo aplicativo; use volume cifrado e permissões do SO.
- URLs de mídia e webhook bloqueiam por padrão destinos privados/especiais e redirecionamentos para outros hosts. `ALLOWED_PRIVATE_HOSTS` permite nomes exatos somente quando necessários. Nunca liberar redes inteiras ou endereços de metadata.
- Não há logging de conteúdo de mensagem, tokens ou resposta bruta do provedor. O mecanismo de fila guarda eventos e cabeçalhos para retransmissão. Entregas esgotadas permanecem na base para diagnóstico; gestão de dead-letter/retenção automática ainda pendente.
- Uma réplica por volume. Não compartilhar banco/sessões entre múltiplas instâncias Bun/Node/Go nem entre processos. Para HA/cluster, precisa de lease distribuído e store compartilhado validado. Não exponha rotas nas quais não deseja que titulares de token executem ações.
- Operações não suportadas retornam erro 501; não geram uma resposta fictícia de sucesso.

## Evidências nesta entrega

Testes de contrato e integração local com engine falso e inicialização real de SQLite/WhatsMeow sem login, além de smoke test do binário. Os comandos e resultados efetivos estão em `docs/VALIDACAO.md`. Docker e GHCR não foram executados/publicados nesta máquina se não houver Docker instalado. Nenhuma autenticação WhatsApp real foi realizada.

## Desenvolvimento

- `cmd/connect-api`: processo HTTP, configurações e encerramento gracioso.
- `internal/connect`: contrato REST, autenticação, armazenamento, segurança de rede, normalização e adapter WhatsMeow.
- `docs/compatibilidade-rest.md`: matriz do contrato congelado.
- `docs/openapi.json`: subconjunto de referência para a API implementada.
- `.github/workflows/ci.yml`: testes e publicação GHCR.

## Socket.IO v4 e Cloud API interna

- `WEBSOCKET_ENABLED=true` ativa Engine.IO v4 / Socket.IO: polling e upgrade WebSocket; chave local no auth/header/query, namespaces e rooms por instância, origens explícitas (`WEBSOCKET_ALLOWED_ORIGINS`). `WEBSOCKET_GLOBAL_EVENTS` é opt-in. Não fornece mídia VoIP.
- A Cloud API interna é nativa e independe de flag global, na mesma porta HTTP e na mesma instância WhatsMeow. A autenticação Bearer usa o token local, não credenciais Meta. O contrato segue a fachada Graph da versão Node.js: mensagens, mídia, status, webhooks compatíveis, transcrição e templates locais. Consulte [Graph Compatibility](docs/GRAPH-COMPAT.md) e [Templates](docs/TEMPLATES-META.md).
- Não existe integração externa com a Graph API da Meta, WABA ou onboarding Meta nesta distribuição. Registros históricos de provider Business importados permanecem inativos e protegidos, sem reconexão automática. Recursos avançados não implementados pelo motor local retornam erro explícito.
- `WHATSAPP_DEVICE_NAME=Connect|API` define o nome de registro padrão do dispositivo. Alterações do nome exigem reinício do serviço e se aplicam ao novo pareamento; não desconectam dispositivos já vinculados automaticamente.
