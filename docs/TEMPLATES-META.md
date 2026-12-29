# Templates da Cloud API interna

Connect|API Go porta a fachada Cloud da Connect|API Node.js (revisão 4610f24de9156cb551bff8f6fd6ec6c92ce47df4). Não integra Graph API oficial nem WABA. A instância vinculada pelo WhatsMeow atende REST e Cloud na mesma aplicação/porta. O token Bearer Cloud é o token Connect|API.

## Contrato original

O código Node `local-template.definition.ts` e `local-template.service.ts` valida HEADER/BODY/FOOTER de texto, variáveis posicionais no BODY, versão e arquivamento. O catálogo é persistido, local à instância, com `source: connectapi_local` e `execution: rendered_text`. `APPROVED` indica contrato do catálogo local, não aprovação da Meta.

- REST: GET /localTemplate/find/{instanceName}; POST /localTemplate/create/{instanceName}; PUT /localTemplate/edit/{instanceName}; DELETE /localTemplate/delete/{instanceName}; POST /message/sendTemplate/{instanceName}.
- Cloud interna: GET /graph/{version}/{businessAccountId}/message_templates e POST /graph/{version}/{phoneNumberId}/messages. Bearer local e identidade da instância; catálogo, cursor, versão e renderização compartilhados com REST.
- Exemplo fictício: `{"to":"5511999991234","type":"template","template":{"name":"pedido","language":{"code":"pt_BR"},"connect_api_version":1,"components":[{"type":"body","parameters":[{"type":"text","text":"123"}]}]}}`. O modelo precisa existir na instância. O ID de envio provém do transporte, nunca de aprovação externa.

## Extensão solicitada

A primeira extensão local admite HEADER IMAGE, VIDEO ou DOCUMENT no catálogo e envia a mídia nativa com legenda BODY/FOOTER renderizada. Informe exatamente um parâmetro do tipo correspondente no componente header, com objeto de mídia contendo link HTTP(S) ou ID de mídia local autorizado; use filename quando necessário. Rótulo `native_media` distingue a execução da antiga `rendered_text`. A interface permite escolher o formato, sem salvar mídia ou credenciais na definição.

A ampliação restante de modelos locais para botões, listas, carrosséis, autenticação e formulários deve ser implementada pelo WhatsMeow conforme capacidade real do protocolo, sem usar a Meta externa. O catálogo textual é a paridade do original; a extensão de mídia é adicional. Ainda não são todos os tipos desejados. Flows nativos e componentes não suportados retornam erro explícito; enviar texto no lugar de um formulário não é equivalência.

As rotas anteriormente adicionadas de WABA/Graph externo, /webhook/meta e /meta/flows são desativadas (501). Os dados históricos cifrados existentes ficam preservados, sem remoção ou transmissão de credencial. O suplemento OpenAPI descreve somente o catálogo interno e as rotas executáveis de templates.
