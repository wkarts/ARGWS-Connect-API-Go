# Templates Meta e WhatsApp Flows

Implementação incremental. Fonte contratual: documentação oficial [WABA message templates](https://developers.facebook.com/docs/graph-api/reference/whats-app-business-account/message_templates/), [Message Template](https://developers.facebook.com/docs/graph-api/reference/whats-app-business-hsm/) e [WhatsApp Flows](https://developers.facebook.com/documentation/business-messaging/whatsapp/flows/changelog). Os recursos disponíveis dependem da versão Graph configurada, elegibilidade e permissões da WABA. Não há aprovação local de templates oficiais.

## Canais e segurança

- REST: `/template/create/{instanceName}`, `/template/edit/{instanceName}`, `/template/delete/{instanceName}`, `/template/find/{instanceName}`, `/message/sendTemplate/{instanceName}`; continuam usando o token Connect API por instância.
- Fachada Cloud opcional (`META_COMPAT_ENABLED=true`): `GET /graph/{version}/{businessAccountId}/message_templates` e `POST /graph/{version}/{phoneNumberId}/messages`. O Bearer é o token Connect API, não o token Meta. O escopo WABA/telefone é validado. As credenciais Graph permanecem cifradas no servidor; não são copiadas para links de paginação.
- Canal WHATSAPP-BUSINESS: componentes oficiais e o recibo Graph são delegados ao provedor configurado, preservando JSON aninhado; aprovação, erros, custos e elegibilidade são determinados pela Meta. Aceitação/estado `held_for_quality_assessment` não é entrega. Não repetir automaticamente.
- Canal WHATSAPP-WHATSMEOW: catálogo e execução de templates locais persistidos, com validação de versão e parâmetros e indicação explícita `connectapi_local/rendered_text`. Não simula template aprovado pela Meta nem converte Flow em mensagem de texto comum.

## Exemplos de formatos (fictícios, não trafegar em produção sem autorização)

Envio pela Cloud:

```json
{
  "messaging_product": "whatsapp",
  "to": "5511999991234",
  "type": "template",
  "template": {
    "name": "acompanhar_pedido",
    "language": {"code": "pt_BR"},
    "components": [
      {"type":"body","parameters":[{"type":"text","parameter_name":"cliente","text":"Exemplo"}]},
      {"type":"button","sub_type":"flow","index":"0","parameters":[{"type":"action","action":{"flow_token":"fixture","flow_action_data":{"pedido":"1"}}}]}
    ]
  }
}
```

O mesmo objeto `name`, `language` e `components` é aceito no REST `/message/sendTemplate/{instanceName}`, acrescentando `number` em vez de `to`. O template precisa existir/aprovado quando exigido pela Meta.

Envio de Flow separado pelo Graph, em instância Business com Flow elegível:

```json
{"messaging_product":"whatsapp","to":"5511999991234","type":"interactive","interactive":{"type":"flow","body":{"text":"Cadastro"},"action":{"name":"flow","parameters":{"flow_message_version":"3","flow_id":"12345678901","flow_cta":"Abrir"}}}}
```

## Estado de paridade

A interface existente Modelos de mensagem passa a incluir um painel Business oficial para templates e formulários via API, com CRUD de rascunhos, edição JSON, envio explícito e confirmações nas transições; exemplos de componentes avançados aceitam ajuste por JSON. Não é ainda um designer visual completo de telas. O primeiro incremento suporta delegação dos objetos de criação/envio de templates por REST, templates/vínculo Flow pelo Graph e consulta paginada da biblioteca por WABA. Componentes não são reduzidos pelo adaptador oficial: HEADER/body/footer/botões, named/positional, carousel/album/limited-time offer, catálogos, autenticação/OTP, Flow e outras extensões ficam sujeitos à validação oficial. Isso não comprova suporte ou aprovação de toda combinação; testes diferenciais de cada tipo continuam pendentes. Campos de orçamento/otimização de anúncios não são operações do catálogo e são rejeitados, não ativados silenciosamente.

## Gestão de WhatsApp Flows (primeira etapa)

A instância deve ser WHATSAPP-BUSINESS, com WABA/telefone já verificados e token Meta de permissões adequadas. A listagem e cada operação por ID são validadas no catálogo da WABA configurada; um ID pertencente a outra conta não autoriza consulta ou alteração.

| Método e caminho REST | Ação |
|---|---|
| GET /meta/flows/find/{instanceName} | Lista paginada da WABA |
| POST /meta/flows/create/{instanceName} | Cria rascunho com name/categories, endpoint_uri opcional, clone_flow_id da mesma WABA ou flow_json |
| GET /meta/flows/get/{instanceName}/{flowId} | Estado, validade, versão e saúde informados pela Meta |
| PUT /meta/flows/edit/{instanceName}/{flowId} | Altera metadados |
| POST /meta/flows/assets/{instanceName}/{flowId} | Envia flow_json como arquivo FLOW_JSON multipart para validação da Meta |
| POST /meta/flows/publish/{instanceName}/{flowId} | Publica explicitamente, confirm=true |
| POST /meta/flows/deprecate/{instanceName}/{flowId} | Descontinua explicitamente, confirm=true |
| DELETE /meta/flows/delete/{instanceName}/{flowId} | Solicita exclusão explícita, confirm=true |
| POST /meta/flows/send/{instanceName} | Envia interactive Flow com number e objeto interactive oficial |

Além disso, a fachada Cloud tem GET/POST /graph/{version}/{businessAccountId}/flows (lista/cria rascunho) e POST /graph/{version}/{phoneNumberId}/messages para envio. Os IDs e resultados são retornados pelo provedor; nenhum estado simulado. Publicação não ocorre automaticamente na criação. Consultar as [requisições oficiais Meta Flows](https://www.postman.com/meta/whatsapp-business-platform/request/30jvxag/create-flow) para os campos e a documentação de [versões](https://developers.facebook.com/documentation/business-messaging/whatsapp/flows/changelog).

Pendências de entrega integral: endpoints Graph adicionais por ID, preview/download seguro de assets, migração entre WABAs autorizadas, data exchange criptografado, retorno assinado de respostas/Webhooks, interface gráfica no Manager com editor de Flow e templates oficiais, interoperabilidade com o contrato Node, testes de tipos e permissões reais em conta autorizada. Não publicitar esses recursos como concluídos antes da verificação.

## Troca de dados criptografada com ERP (Meta Data API)

Ative o canal oficial Meta, configure `META_WEBHOOK_APP_SECRET`, TLS público e o endpoint da instância em **Modelos de mensagem → Troca de dados** no Manager. O administrador configura URL HTTPS do ERP, segredo de assinatura de pelo menos 32 caracteres e opção de exigir JWT de sessão (Data API 4.0). A aplicação gera uma chave RSA de 2048 bits uma única vez, cifra a configuração no armazenamento da instância e disponibiliza somente a chave **pública**. Registro na Meta requer ação explícita separada; não há rotação automática. O serviço não transmite sua chave privada.

| Método | Caminho | Funcionamento |
|---|---|---|
| GET | /meta/flow-endpoint/{instanceName} | Estado, URL e chave pública (dados administrativos restritos) |
| PUT | /meta/flow-endpoint/{instanceName} | Admin: habilitar, callbackURL, callbackSecret, requireTokenSignature; chave criada se ausente |
| POST | /meta/flow-endpoint/{instanceName} | Admin: registrar public key no telefone da WABA, `{"confirm":true}` |
| POST | /meta/flows/session/{instanceName} | Gerar token imprevisível vinculado ao número e à instância; flowId opcional verificado na WABA, ttlSeconds de 60 a 86400 |
| POST | /webhook/meta/flows/{instanceName} | Endpoint público assinado por Meta: `encrypted_aes_key`, `encrypted_flow_data`, `initial_vector` |

Use o token retornado em `interactive.action.parameters.flow_token` ou no parâmetro de ação do botão Flow do template. O Manager permite gerar a sessão diretamente no editor de envio. Com o endpoint interno habilitado, token fornecido deve pertencer ao destinatário/instância e ao callback configurado; uma alteração de URL invalida sessões anteriores. Sem endpoint local habilitado, continuamos preservando o envio dos tokens de integradores externos.

O endpoint verifica o HMAC Meta `X-Hub-Signature-256` **antes** da descriptografia. Usa RSA-OAEP SHA-256, AES-128-GCM com IV de 16 bytes e cifra a resposta com IV invertido, conforme [exemplo oficial Go](https://github.com/WhatsApp/WhatsApp-Flows-Tools/blob/main/examples/endpoint/go/flows-endpoint/main.go). JWT HS256 de token é verificado quando fornecido ou configurado como obrigatório; não substitui o HMAC externo. `ping` responde cifrado sem chamar o ERP. `INIT`, `BACK` e `data_exchange` exigem sessão ativa. Respostas de formulário `nfm_reply` são processadas pelo webhook oficial assinado; sessões conhecidas devem corresponder ao destinatário.

O endpoint ERP recebe JSON por POST com instanceName, flowId, recipient, version, action, screen, data e flow_token. Verifique `X-Connect-Signature-256` (HMAC SHA-256 do corpo com o segredo configurado) e `Idempotency-Key`. Não use esses dados sem validar a assinatura. Retorne objeto `{"screen":"NEXT","data":{...}}` compatível com a definição Flow; para `SUCCESS`, preserve o token dentro de `data.extension_message_response.params.flow_token`. A Connect API **não inventa** regras ou respostas do ERP.

A reserva da requisição e o resultado cifrado são duráveis. Repetições do mesmo conteúdo reutilizam o resultado bem-sucedido e não repetem a chamada ERP; após falha/resultado incerto, o endpoint interrompe o reenvio automático (HTTP 503). A sessão expira por padrão após uma hora. No perfil SQLite, limpezas por expiração e limites de capacidade protegem o armazenamento. Não registrar payload, chave ou segredo em logs. Escopo/assinatura/decriptografia/idempotência foram testados com fixture TLS local; homologação em conta Meta real e interoperabilidade Data API v4 ainda necessárias.
