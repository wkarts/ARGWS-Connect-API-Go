# Modelos locais e interações da Cloud interna

A implementação original Node.js (4610f24d) oferecia um catálogo por instância de modelos de texto (HEADER/BODY/FOOTER), com a rota Graph `GET /graph/{version}/{businessAccountId}/message_templates`, e envio de modelos renderizados. O Manager tinha uma página de Fluxos sem implementação. O adaptador Graph aceitava botões de resposta e listas, mas não oferecia cadastro/publicação de WhatsApp Flows oficiais.

A versão Go mantém esse contrato e oferece opções nativas adicionais no catálogo local: cabeçalho de imagem, vídeo ou documento, botões de resposta, URL, telefone e copiar código, e autenticação local OTP por copiar código. Utilize o catálogo da instância no Manager para criar, revisar, habilitar, editar, arquivar ou enviar um modelo específico. O envio exige destinatário e confirmação explícita, e não é repetido automaticamente.

O estado `APPROVED` atende aos consumidores do catálogo de compatibilidade **local**. `source: connectapi_local`, `approval_scope: local` e `official_approval: false` informam que não houve solicitação ou aprovação em WABA externo. Não é uma aprovação de modelo oficial.

O REST `POST /message/sendTemplate/{instanceName}` e a Cloud interna `POST /graph/{version}/{phoneNumberId}/messages` executam o mesmo modelo/versionamento por instância. Um versionamento explicitamente incorreto é recusado. A aceitação pelo provedor não é uma confirmação de entrega. Eventos reais do provedor atualizam o estado posterior.

## Jornada interativa local

A API Cloud interna já aceita `type: interactive` com `interactive.type: button` ou `list`. Use o webhook Graph configurado para a instância para receber as respostas. A resposta nativa WhatsMeow a um botão quick_reply é traduzida para `interactive.type: button_reply` e inclui o identificador selecionado e, quando presente na mensagem, a referência `context.id` à mensagem original. As listas continuam retornando `list_reply`.

Um sistema integrado pode correlacionar a resposta à mensagem/instância e enviar o próximo menu ou formulário. Valide sempre o estado da jornada no servidor; um identificador de resposta não é prova de identidade, autorização nem aprovação de operação financeira.

Não há executor de WhatsApp Flows oficiais, editor de múltiplas telas, publicação de Flow JSON na Meta ou execução de miniaplicativos HTML/JavaScript pelo WhatsApp pareado. Os botões e listas representam interações nativas reais, e não uma simulação desses recursos. O funcionamento em dispositivos reais deve ser homologado; os testes sintéticos validam a API, protobuf e webhook sem enviar mensagens reais.
