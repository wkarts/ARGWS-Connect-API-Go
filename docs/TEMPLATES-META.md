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
