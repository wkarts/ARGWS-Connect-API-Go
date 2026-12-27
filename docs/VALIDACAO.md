# Validação local — versão 0.4.0

## Contrato e categoria
Referência pública develop `ee6f24af5d93e35049bd04d208780b7ef6c7a8b8`; PR #249 head `4610f24de9156cb551bff8f6fd6ec6c92ce47df4`.
286 caminhos, 302 operações. 101 core Go, 127 executores Go em provedores externos opcionais, 49 adapters HTTP externos condicionados, 25 não implementadas. Total disponível em condições explicitamente documentadas: 277. Não é homologação nem 44 operações Find Hub nativas Google.

## Evidências
- Go 1.27.5 Linux amd64, WhatsMeow pin `v0.0.0-20261222190848-64f7de68a738`, SQLite CGO; AWS SDK v2 e AMQP client em versões fixadas. Nenhum broker/Google/Node embarcado.
- `go mod verify`, `go vet ./...`, `go test -race -count=1 -v ./...`: executados.
- `npm test` Manager: testes originais, TypeScript e bundle Vite, sem alterações de marca/atribuição.
- Build binário e smoke: health, criação instância isolada sem login, SQLite/WhatsMeow, estado escopado e Manager HTML/runtime config.
- v0.3: 26 testes anteriores preservados (webhooks, templates, mídia, proxy, speech com FFmpeg e providers fixtures, diagnóstico/armazenamento).
- v0.4: Find Hub adapter com fixture HTTP escopado, credencial cifrada, SSE e binário, remoção apenas local; n8n automática em fixture fakeEngine, dedupe/pausa e isolamento; payloads dos seis demais chatbots; Chatwoot ida e volta com autenticação e deduplicação; S3 PUT/HEAD/presign com SDK AWS e fixture local; SQS SendMessage com assinatura e URL FIFO; Pusher assinatura HTTP sem envio pago.
- RabbitMQ usa cliente AMQP oficial compatível, mandatory/confirm e URI externa, compilado. Não há broker local para homologar publish real.

## Limites e pendências
Nenhum login WhatsApp/Google, mídia real, mensagem real, serviço OpenAI/Google/pago, Pusher, SQS, RabbitMQ, S3 ou Chatwoot de produção foi utilizado. Fixtures são locais/sintéticas. Find Hub depende de serviço compatível autorizado; permanece sem protocolo Google nativo. Não foram executados Docker/GHCR/buildx, deploy, Manager visual em sessão autenticada real. Nenhuma alteração no Connect API original.
Não existe suporte às 25 rotas listadas em 501, incluindo mídia VoIP, internals criptográficos Baileys, migração de sessão, catálogo comercial e canal/compat Meta, Socket.IO. Em rotas disponíveis, opções avançadas não homologadas (mídia/fluxos do chatbot, triggers avançados, transcrição streaming, importação Chatwoot, armazenamento externo cleanup Manager) são limitadas explicitamente.

## Publicação
Mesma PR inicial do projeto independente; branch feat/connect-api-go-whatsmeow develop. PR valida Go/Manager, builds amd64/arm64; publicação GHCR pré-release develop, main stable somente após merge autorizado. Não há merge/deploy automático.
