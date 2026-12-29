# Fachada Meta Cloud compatível

A fachada usa a mesma porta HTTP da Connect|API Go. Habilite `META_COMPAT_ENABLED=true` e use o token **local da instância** no cabeçalho `Authorization: Bearer ...`. A configuração `GET/PUT /compat/meta/{instanceName}` continua autenticada por `apikey`. Ela fornece os identificadores de telefone e WABA usados nas rotas Graph. Uma configuração importada exige habilitação explícita via `PUT {"enabled":true}`; modificar só a URL de webhook não a ativa. A credencial oficial do Graph não é devolvida como token local.

Contrato de referência: `src/api/compat/meta-cloud/meta-cloud-graph.router.ts`, blob 415d3f8b315c3ea4f0bbeba3fde88d4c5296f6d3; adaptador de mensagens blob 8977c4b42af7f0e58dfe3b095686805726293619; serializer de webhook blob 5737348e9c62943639c80aa6b0e74d1452bf3752; mapper de status blob 656f16f2f6b3bd35b86ad7d14c4157912a5a5bcd; controlador Graph blob fe64d9d0a3d6dd15800db66da749e9e68a02bcec. Todos da revisão Node 4610f24. A implementação diferencia os recursos reais de cada provider.

## Mensagens

`POST /graph/{version}/{phoneNumberId}/messages`:

- Texto, localização, reação (direção do registro existente no WhatsMeow), contatos e interativos button/list. A identidade do destinatário é validada; IDs ambíguos não são utilizados para confirmar leitura.
- Mídia por link (imagem, vídeo, documento, áudio e sticker), MIME/caption/filename; áudio pode indicar `voice:true`. Upload Graph e resolução por ID ainda pendentes neste incremento.
- `{"messaging_product":"whatsapp","status":"read","message_id":"..." }` usa somente mensagem recebida daquela instância, recusa ID ambíguo ou desconhecido e retorna `{"success":true}` apenas após o provider confirmar a operação.
- Templates e Flow: consulte [TEMPLATES-META.md](TEMPLATES-META.md) e o [OpenAPI suplementar](openapi-meta-templates.json).
- No Meta oficial, contatos e interativos button/list também usam o payload Graph validado. O caminho REST correspondente transforma os campos na estrutura Graph; CTA incompatível é recusada.

O resultado de envio contém o ID confirmado pelo transporte, não a confirmação de leitura/entrega. Se o provider aceitou e o armazenamento local falhou, a resposta é 202 com aviso de não reenviar automaticamente.

## Status

| Método | Caminho | Resultado |
|---|---|---|
| POST | /graph/{version}/{phoneNumberId}/status | Publicação texto/imagem/vídeo/áudio; link ou multipart. |
| GET | /graph/{version}/{phoneNumberId}/statuses | Histórico próprio, paginação page/limit, exclui removidos. |
| GET | /graph/{version}/{phoneNumberId}/statuses/{statusId}/views | Visualizações realmente registradas. |
| DELETE | /graph/{version}/{phoneNumberId}/statuses/{statusId} | Revogação de status próprio; sem sucesso inventado. |

O provider local WhatsMeow admite publicação com `all_contacts=true`, respeitando as configurações de privacidade do aparelho. Não converte `status_jid_list` em publicação geral. A seleção explícita de destinatários retorna indisponível até implementação segura. O provider Meta Business oficial não suporta status de aparelho por essas rotas.

Exemplo (dados fictícios, sem envio automático):

```json
{"messaging_product":"whatsapp","type":"text","text":{"body":"Aviso","background_color":"#FFFFFF"},"all_contacts":true}
```

## Webhooks

A URL configurada recebe envelopes `whatsapp_business_account` com `entry[].changes[].value`. Eventos `messages.upsert` suportam texto, mídia (referência/ID, MIME, legenda, nome), localização, contato, reação e respostas interativas reconhecidas; inclui eco de saída quando chega pelo provider. O ID de mídia no envelope não garante materialização por um endpoint de download ainda não implementado.

As atualizações `messages.update` mapeiam SERVER_ACK → sent, DELIVERY_ACK → delivered, READ/PLAYED → read e ERROR → failed; não mapeiam PENDING para entrega. Eventos de exclusão quando contêm status real DELETED → deleted. O timestamp do sinal é preservado quando conhecido; o timestamp de recepção é identificado separadamente quando necessário. JIDs PN/LID não são confundidos: o campo `connect_api` registra JIDs/alias verificados, e sem resolução conhecida não se inventa o telefone. Eventos de status broadcast/newsletter não viram mensagens individuais do Graph. O dispatcher usa a fila persistente existente; os consumidores devem tolerar retransmissões da entrega HTTP.

Não houve conta real, envio, consulta externa, publicação de status ou chamada durante os testes. As fixtures verificam autorização por instância, construção de payloads, diferenças de provider, validação, dados históricos, privacidade do status e envelopes de eventos. Ainda faltam upload/media ID/URL temporária, rotas Graph de transcrição, compatibilidades diferenciais restantes e homologação real. O [OpenAPI suplementar desta etapa](openapi-graph-compat.json) descreve somente as rotas aqui implementadas.
