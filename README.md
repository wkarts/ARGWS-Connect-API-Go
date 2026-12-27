# Connect API Go

Servidor REST independente em Go e WhatsMeow. Aplicação única, sem Node.js, Redis, RabbitMQ, serviços de voz ou modelos locais para executar o núcleo de WhatsApp. Usa SQLite local e armazenamento de sessões fornecido pelo próprio WhatsMeow. O Manager original é servido como bundle estático pelo Go, sem Node em runtime.

## Escopo desta versão 0.3.0

Esta é uma implementação testável de 147 de 302 operações do contrato PR #249, não uma substituição integral já homologada de todos os canais, integrações e serviços do contrato 1.5.1. A [matriz REST](docs/compatibilidade-rest.md) registra todas as operações do contrato original e distingue as implementadas das que ainda retornam HTTP 501. O [OpenAPI do subconjunto](docs/openapi.json) serve como referência de desenvolvimento; GenericResponse da origem não prova equivalência sem homologação.

- Instâncias isoladas, criação, listagem, QR PNG e código de pareamento, estado, reconexão de dispositivos registrados, restart, logout, exclusão local.
- Token global no header `apikey`, tokens por instância e escopo na listagem; token de instância cifrado AES-256-GCM no banco, com hash separado para comparação; chave local 0600. A listagem devolve o token somente ao administrador global ou ao próprio titular, conforme o contrato legado.
- Mensagens de texto, localização, contato, enquete, reação, imagem/vídeo/documento/áudio, sticker WebP e PTV; upload multipart, base64, data URI e URLs HTTP(S) validadas.
- Grupos: criação, consulta, participantes, convite, imagem JPEG, configuração, descrição, assunto e mensagens temporárias. Perfil: status, nome, foto, privacidade e perfil comercial. Chat: presença, leitura, reprodução, arquivamento, marcação como não lida, bloqueio, edição e exclusão de mensagem.
- Native Flow real via protobuf para botões reply/copy/url/call/PIX estático (sem transação), listas single-select, status com audiência global explicitamente autorizada, catálogo local de templates versionados com variáveis posicionais BODY. Visualização no cliente WhatsApp ainda precisa de homologação.
- Etiquetas e associações via appstate; importação de histórico recebido opt-in e persistência de estados/recibos de status. Settings aplicam leitura automática, status, presença e filtro de grupos. Rejeição de chamadas recebidas conhecidas, sem motor VoIP.
- Webhook por instância, destinos adicionais, eventos e por-evento, fila durável local com tentativas limitadas. Payloads não incluem a chave API; configuração deve usar cabeçalho específico do destino. Fila tem semântica **pelo menos uma vez**; consumidores devem fazer deduplicação.
- Envelopes legados de mensagem são normalizados com precedência dos campos raiz.
- O uso do alias `WHATSAPP-BAILEYS` é opcional (`ALLOW_LEGACY_BAILEYS_ALIAS=true`) **apenas para novas sessões**; a tecnologia real retornada é sempre `WHATSAPP-WHATSMEOW`. Não há migração de sessão Baileys/Zapo.

### Limitações explícitas

As 155 operações restantes são explicitamente identificadas por causa na matriz: Meta Graph, Google Find Hub, Baileys interno, STT, chatbots, brokers, gestão externa, Socket.IO, catálogo comercial e motor de mídia VoIP, entre outras. Não inclui Windows CLI, conversão de mídia ou link preview automático.

Notas de voz exigem OGG/Opus já normalizado, stickers WebP e fotos do perfil/grupo JPEG. Limite de mídia: 20 MiB; enriquecimento base64 opcional de webhook até 10 MiB. Não modifica codec, não efetua pagamentos e não converte listas em catálogo de produtos. Status requer allContacts=true e sem lista de números explícita, respeitando privacidade da conta. Importa apenas histórico efetivamente recebido quando opt-in; consultas usam registros locais, não o histórico remoto completo. Filtros avançados podem retornar 501. A semântica e apresentação de dados, mídia interativa, perfil, privacidade, grupos, status, chamadas e eventos precisam ser aferidas com conta WhatsApp de homologação. Nenhum envio real foi feito.

WhatsMeow usa protocolo do WhatsApp Web, não a API oficial Cloud, e pode sofrer alterações do serviço ou restrições de conta. Não publicitar como integração homologada pela Meta.

## Manager e integrações

Acesse `/manager/`. O frontend original mantém visual, marca e atribuição e foi adaptado ao provider WhatsMeow. A autenticação continua com apikey de administrador. Os recursos disponíveis vêm de configuração runtime do Go. O bundle é criado por `npm ci && npm run build` em `manager/`; em execução local defina `MANAGER_DIR="$PWD/manager/dist"`. O Docker da raiz inclui esse bundle.

- Configuração de iframe persistida com versão e origens HTTPS explícitas; padrão bloqueado, sem wildcard. CSP e Permissions-Policy aplicadas no Manager.
- Diagnóstico local: metadados técnicos, consulta paginada, JSONL/gzip, retenção e limpeza com prévia e confirmação. Não aceita conteúdo de mensagens, tokens, stack traces ou URLs de requisição.
- Armazenamento: estatísticas e limpeza de **metadados locais de status** com plano expirável, confirmação, validação do registro e histórico. Não apaga mídia externa nem revoga status no WhatsApp. Não há armazenador S3 persistente implementado.
- Monitoramento /operations: agente HTTP externo opcional, configurado explicitamente por URL/token e hostname permitido, nunca embarcado.
- Proxy HTTP/HTTPS/SOCKS5: host em `ALLOWED_PROXY_HOSTS`, senha cifrada, escrita administrativa, aplicação no próximo restart/conexão. Não testa contra serviço externo nem confirma conectividade automaticamente.
- Filtro webhook `phoneNumbers`: principal e cada destino adicional, até 100 números, preserva regras omitidas no legado; listas vazias limpam explicitamente. LIDs e grupos não são tratados como telefones; lotes filtrados antes da fila.
- Cloud speech: `SPEECH_ENABLED=false` por padrão. OpenAI (`SPEECH_PROVIDER=openai`, `SPEECH_MODEL=whisper-1`, `SPEECH_OPENAI_API_KEY`) ou Google (`SPEECH_PROVIDER=google`, `SPEECH_MODEL=latest_long`, service account JSON/arquivo). Credenciais em segredo local, sem modelos offline, sem broker. FFmpeg normaliza áudio privado em janelas de 30 segundos; Go chama os endpoints HTTPS fixos oficiais. Áudio de upload e áudio WhatsApp armazenado, ditado, fila durável SQLite, isolamento, idempotência e cancelamento. Não existe fallback local nem download de modelo. Ativação implica envio do áudio ao provedor e pode gerar custo. Nenhuma chamada cloud é feita no startup; a prontidão de inferência depende de trabalho real autorizado. Jobs interrompidos são marcados failed, nunca reenviados automaticamente. Limites: transcrição 25 MiB/1h, ditado 5 MiB/60s, um worker interno, duas admissões; até 50 jobs pendentes, 5 por escopo. Fontes temporárias retidas por até 30 dias (ditado concluído descartado, outros até 5 min), resultados mantidos. Sem timestamps segmentados ou streaming STT nesta versão. Backups do volume também contêm esses dados.
- Três aliases Baileys de consulta usam SDK real (onWhatsapp, profilePictureUrl, getUSyncDevices sem opção de ignorar cache); internals de sessão/signal continuam 501.

### Distribuição e deploy

CI valida PR com Go/race, FFmpeg, testes e build Manager, smoke offline, imagens amd64/arm64. Push develop publica GHCR e pré-release `vX.Y.Z-dev.N`; main publica imagem e release estável `vX.Y.Z`. Uma versão estável já apontando para outro commit bloqueia publicação. Sem promoção/merge automático. Nenhum deploy de produção foi realizado.

Use os arquivos `deploy/compose.yaml`, `deploy/.env.example`, `deploy/deploy.sh` de uma release. Configure a tag imutável, chave e volume privado UID 10001. O script não altera .env; faz pull, up e aguarda health. Para rollback restaure a tag anterior e o backup consistente de ./data se necessário. Evite trocar versão sobre sessão ativa sem backup. O deployer nativo Windows do projeto anterior não foi portado.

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
- Preserve conjuntamente `connect.db`, arquivos SQLite das sessões e `token.key` no backup consistente com o serviço parado. O arquivo de chave é gerado localmente, não versionado; sua perda impede leitura dos tokens cifrados. Tokens estão cifrados, mas demais dados SQLite/credenciais de sessão não têm criptografia geral pelo aplicativo; use volume cifrado e permissões do SO.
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
