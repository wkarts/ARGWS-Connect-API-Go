# Validação local — versão 0.3.0

## Contrato congelado
- Origem pública: wkarts/ARGWS-Connect-API develop `ee6f24af5d93e35049bd04d208780b7ef6c7a8b8`.
- PR #249 head `4610f24de9156cb551bff8f6fd6ec6c92ce47df4`; remove 6 operações Kafka/NATS/Traccar Manager e inclui filtro phoneNumbers.
- 286 caminhos, 302 operações; 147 implementadas, 155 explícitas 501. Ver matriz e limitations.
- Go 1.27.5 Linux amd64, WhatsMeow pin `v0.0.0-20261222190848-64f7de68a738`, SQLite CGO. Manager original Vue build estático, preserva licença/atribuições.

## Evidências executadas
- `go mod verify`: PASS.
- `go vet ./...`: PASS.
- `go test -race -count=1 ./...`: PASS (26 testes; incluindo todos paths não suportados).
- `npm ci`, `npm test` no Manager: PASS (testes originais, estrutura/idioma, TypeScript e build Vite).
- `go build -buildvcs=false -trimpath -ldflags="-s -w"`: PASS.
- Smoke HTTP binário real: health, create sem login, instância SQLite/WhatsMeow, scoped connectionState, Manager HTML + runtime config.
- Testes novos: phone filters normalizados por destino, escopo e preservação legado; Manager iframe com CAS e bloqueio wildcard; operações HTTP via fixture local; speech multipart, WAV/FFmpeg real com recognizer simulado, deduplicação e isolamento; request OpenAI multipart e Google OAuth/JWT + reconhecimento via fixtures sem rede real; diagnóstico sanitizado, export e limpeza confirmada; armazenamento de status local, preservação de conversas e histórico; credencial proxy cifrada e host allowlist; Manager estático.

## Ainda não validado
Não houve login WhatsApp, envio de mensagem/mídia/chamada, acesso a serviços OpenAI/Google reais, limpeza de produção, execução de Docker/GHCR, deploy ou homologação visual/fiscal em conta real. O Manager original compila, mas a compatibilidade com sessão real, telas de integração e contratos opcionais depende de validação. Em particular listas Native Flow, status, grupo/foto, aliases de descoberta e eventos devem ser homologados. Os modelos cloud não são instalados, e a configuração de downloads responde indisponibilidade; fala não é streaming e não devolve segmentos temporizados nesta fase.
Não há suporte automático ao canal oficial Meta, Find Hub, media VoIP, chatbots externos, S3 externo, Socket.IO e brokers externos ainda pendentes. As 5 rotas operations exigem serviço externo configurado. Nenhum dos serviços removidos pela PR #249 foi reintroduzido.

## Publicação proposta
Branch `feat/connect-api-go-whatsmeow`, PR para develop.
Título: `feat(core): servidor Go com WhatsMeow, Manager e transcrição cloud`.
Implementação incremental, sem modificar Connect API atual. CI valida PR; após merge autorizado develop publicar pré-release/GHCR; main publicar stable. A primeira release requer validação do pipeline no repositório destino, build das duas arquiteturas e homologação controlada.
