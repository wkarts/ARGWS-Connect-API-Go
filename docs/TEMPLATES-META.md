# Templates da Cloud API interna

Connect|API Go porta a fachada Cloud da Connect|API Node.js (revisão 4610f24de9156cb551bff8f6fd6ec6c92ce47df4). Não integra Graph API oficial nem WABA. A instância vinculada pelo WhatsMeow atende REST e Cloud na mesma aplicação/porta. O token Bearer Cloud é o token Connect|API.

## Contrato original

O código Node `local-template.definition.ts` e `local-template.service.ts` valida HEADER/BODY/FOOTER de texto, variáveis posicionais no BODY, versão e arquivamento. O catálogo é persistido, local à instância, com `source: connectapi_local` e `execution: rendered_text`. `APPROVED` indica contrato do catálogo local, não aprovação da Meta.

- REST: GET /localTemplate/find/{instanceName}; POST /localTemplate/create/{instanceName}; PUT /localTemplate/edit/{instanceName}; DELETE /localTemplate/delete/{instanceName}; POST /message/sendTemplate/{instanceName}.
- Cloud interna: GET /graph/{version}/{businessAccountId}/message_templates e POST /graph/{version}/{phoneNumberId}/messages. Bearer local e identidade da instância; catálogo, cursor, versão e renderização compartilhados com REST.
- Exemplo fictício: `{"to":"5511999991234","type":"template","template":{"name":"pedido","language":{"code":"pt_BR"},"connect_api_version":1,"components":[{"type":"body","parameters":[{"type":"text","text":"123"}]}]}}`. O modelo precisa existir na instância. O ID de envio provém do transporte, nunca de aprovação externa.

## Extensão solicitada

A primeira extensão local admite HEADER IMAGE, VIDEO ou DOCUMENT no catálogo e envia a mídia nativa com legenda BODY/FOOTER renderizada. Informe exatamente um parâmetro do tipo correspondente no componente header, com objeto de mídia contendo link HTTP(S) ou ID de mídia local autorizado; use filename quando necessário. Rótulo `native_media` distingue a execução da antiga `rendered_text`. A interface permite escolher o formato, sem salvar mídia ou credenciais na definição.

A ampliação restante de modelos locais para listas, carrosséis, modos adicionais de autenticação e formulários deve ser implementada pelo WhatsMeow conforme capacidade real do protocolo, sem usar a Meta externa. O catálogo textual é a paridade do original; a extensão de mídia é adicional. Ainda não são todos os tipos desejados. Flows nativos e componentes não suportados retornam erro explícito; enviar texto no lugar de um formulário não é equivalência.

As rotas anteriormente adicionadas de WABA/Graph externo, /webhook/meta e /meta/flows são desativadas (501). Os dados históricos cifrados existentes ficam preservados, sem remoção ou transmissão de credencial. O suplemento OpenAPI descreve somente o catálogo interno e as rotas executáveis de templates.

## Botões de templates locais

A definição opcional `BUTTONS` suporta `QUICK_REPLY`, `URL`, `PHONE_NUMBER` e `COPY_CODE` via mensagem interativa NativeFlow de WhatsMeow, com HEADER/BODY/FOOTER preservados como componentes nativos. Não se trata de HSM/Flow oficial Meta. Atualmente aceitamos até três respostas rápidas ou até dez ações; não misturamos respostas rápidas com ações. URL e telefone podem ser fixos, ou a URL pode ter sufixo `{{1}}` no caminho/parâmetro, sem alterar host/esquema da URL. A definição com mídia usa o mesmo cabeçalho tipado imagem/vídeo/documento do envio real; não substitui formatos.

Exemplo de definição local:
```json
{"name":"confirmacao","language":"pt_BR","components":[{"type":"BODY","text":"Olá {{1}}"},{"type":"BUTTONS","buttons":[{"type":"QUICK_REPLY","text":"Confirmar"}]}]}
```

No envio REST ou Cloud interna, os componentes são:

```json
[{"type":"body","parameters":[{"type":"text","text":"Cliente"}]},{"type":"button","sub_type":"quick_reply","index":"0","parameters":[{"type":"payload","payload":"pedido-exemplo"}]}]
```

O código de cópia exige `sub_type:"copy_code"`, parâmetro `{"type":"coupon_code","coupon_code":"EXEMPLO"}`; URL dinâmica exige `sub_type:"url"`, parâmetro `{"type":"text","text":"123"}`. Botões estáticos URL/PHONE_NUMBER não recebem argumentos. Índices são textuais, base zero; parâmetros ausentes, repetidos, incompatíveis ou excedentes são rejeitados antes de envio. A entrega visual precisa de homologação real.

## Autenticação local (OTP COPY_CODE)

Compatibilidade de definição local inspirada na documentação de autenticação da Meta, sem chamar Meta Graph. Exemplo:

```json
{"name":"verificacao","language":"pt_BR","category":"AUTHENTICATION","components":[{"type":"BODY","add_security_recommendation":true},{"type":"FOOTER","code_expiration_minutes":5},{"type":"BUTTONS","buttons":[{"type":"OTP","otp_type":"COPY_CODE","text":"Copiar código"}]}]}
```

O envio REST e Cloud interna usa componentes BODY e BUTTON com o mesmo código fornecido pelo emissor:

```json
[{"type":"body","parameters":[{"type":"text","text":"012345"}]},{"type":"button","sub_type":"url","index":"0","parameters":[{"type":"text","text":"012345"}]}]
```

O código deve ter 4–15 caracteres alfanuméricos e as duas ocorrências precisam coincidir. A API não gera, verifica nem administra o prazo do código; a validade de 1–90 minutos é um aviso textual, não TTL de entrega. Mensagem automática e aviso em português/inglês; outros idiomas usam texto explícito com {{1}} sem avisos automáticos. O envio é a uma única pessoa, sem atraso, citação ou menções. A entrega usa o botão CTA_COPY nativo, não autofill do sistema. ONE_TAP, ZERO_TAP, NO_BUTTONS e Flows oficiais continuam não suportados; nenhuma aprovação WABA/Meta é simulada. Testes locais usam somente código fictício.
