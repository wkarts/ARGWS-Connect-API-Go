# Fachada Meta Cloud compatível

A fachada interna segue o Node.js e usa a mesma porta HTTP da Connect|API Go e o mesmo transporte WhatsMeow. Não consulta a Graph API externa da Meta. A fachada é nativa, disponível por padrão, e usa o token **local da instância** no cabeçalho `Authorization: Bearer ...`. A configuração `GET/PUT /compat/meta/{instanceName}` continua autenticada por `apikey`. Ela fornece os identificadores locais de telefone e conta compatíveis com as rotas Graph. Configurações importadas que tinham a API habilitada permitem requisições Graph locais; a entrega externa de webhook exige habilitação explícita via `PUT {"enabled":true}`. Modificar só a URL de webhook não a ativa; `webhookEnabled` informa a ativação separadamente. Uma instância explicitamente desabilitada permanece desabilitada. Não é necessário token Meta.

Contrato de referência: `src/api/compat/meta-cloud/meta-cloud-graph.router.ts`, blob 415d3f8b315c3ea4f0bbeba3fde88d4c5296f6d3; adaptador de mensagens blob 8977c4b42af7f0e58dfe3b095686805726293619; serializer de webhook blob 5737348e9c62943639c80aa6b0e74d1452bf3752; mapper de status blob 656f16f2f6b3bd35b86ad7d14c4157912a5a5bcd; controlador Graph blob fe64d9d0a3d6dd15800db66da749e9e68a02bcec. Todos da revisão Node 4610f24. A implementação diferencia os recursos reais de cada provider.

## Mensagens

`POST /graph/{version}/{phoneNumberId}/messages`:

- Texto, localização, reação (direção do registro existente no WhatsMeow), contatos e interativos button/list. A identidade do destinatário é validada; IDs ambíguos não são utilizados para confirmar leitura.
- Mídia por link ou ID autorizado (imagem, vídeo, documento, áudio e sticker), MIME/caption/filename; áudio pode indicar `voice:true`. O ID devolvido por upload pode ser reutilizado sem baixar novamente o arquivo.
- `{"messaging_product":"whatsapp","status":"read","message_id":"..." }` usa somente mensagem recebida daquela instância, recusa ID ambíguo ou desconhecido e retorna `{"success":true}` apenas após o provider confirmar a operação.
- Templates e Flow: consulte [TEMPLATES-META.md](TEMPLATES-META.md) e o [OpenAPI suplementar](openapi-meta-templates.json).
- Interativos são encaminhados ao motor local. Combinações não suportadas são recusadas, nunca simuladas.

O resultado de envio contém o ID confirmado pelo transporte, não a confirmação de leitura/entrega. Se o provider aceitou e o armazenamento local falhou, a resposta é 202 com aviso de não reenviar automaticamente.

## Status

| Método | Caminho | Resultado |
|---|---|---|
| POST | /graph/{version}/{phoneNumberId}/status | Publicação texto/imagem/vídeo/áudio; link, ID de mídia ou multipart. |
| GET | /graph/{version}/{phoneNumberId}/statuses | Histórico próprio, paginação page/limit, exclui removidos. |
| GET | /graph/{version}/{phoneNumberId}/statuses/{statusId}/views | Visualizações realmente registradas. |
| DELETE | /graph/{version}/{phoneNumberId}/statuses/{statusId} | Revogação de status próprio; sem sucesso inventado. |

O provider local WhatsMeow admite publicação com `all_contacts=true`, respeitando as configurações de privacidade do aparelho. Não converte `status_jid_list` em publicação geral. A seleção explícita de destinatários retorna indisponível até implementação segura.

Exemplo (dados fictícios, sem envio automático):

```json
{"messaging_product":"whatsapp","type":"text","text":{"body":"Aviso","background_color":"#FFFFFF"},"all_contacts":true}
```

## Webhooks

A URL configurada recebe envelopes `whatsapp_business_account` com `entry[].changes[].value`. Eventos `messages.upsert` suportam texto, mídia (referência/ID, MIME, legenda, nome), localização, contato, reação e respostas interativas reconhecidas; inclui eco de saída quando chega pelo provider. O ID de mídia no envelope é resolvido pelo registro da mensagem da instância. A materialização só é confirmada após obtenção real e verificação dos bytes; erro do provider não inventa arquivo ou tamanho.

As atualizações `messages.update` mapeiam SERVER_ACK → sent, DELIVERY_ACK → delivered, READ/PLAYED → read e ERROR → failed; não mapeiam PENDING para entrega. Eventos de exclusão quando contêm status real DELETED → deleted. O timestamp do sinal é preservado quando conhecido; o timestamp de recepção é identificado separadamente quando necessário. JIDs PN/LID não são confundidos: o campo `connect_api` registra JIDs/alias verificados, e sem resolução conhecida não se inventa o telefone. Eventos de status broadcast/newsletter não viram mensagens individuais do Graph. O dispatcher usa a fila persistente existente; os consumidores devem tolerar retransmissões da entrega HTTP.

Não houve conta real, envio, consulta externa, publicação de status ou chamada durante os testes. As fixtures verificam autorização por instância, construção de payloads, diferenças de provider, validação, dados históricos, privacidade do status e envelopes de eventos. Os recursos de mídia e transcrição abaixo ampliam o contrato. Ainda faltam equivalências diferenciais, mídia de cabeçalho/template por ID conforme o provider, audiência de status direcionada e homologação real. O [OpenAPI suplementar desta etapa](openapi-graph-compat.json) descreve somente as rotas aqui implementadas.


## Upload, media ID e download temporário

- `POST /graph/{version}/{phoneNumberId}/media`: multipart `file`, `messaging_product=whatsapp` (opcional), `type` MIME (opcional). Retorna `{"id":"..."}` após persistir bytes reais no banco de metadados configurado, sem disparar mensagem ou fazer chamada ao provider. SQLite, PostgreSQL ou MySQL podem ser usados; não exige MinIO ou Redis.
- `GET /graph/{version}/{mediaId}`: autenticação Bearer local da instância dona do ID. Retorna `id`, `mime_type`, `file_size`, `sha256` (hex) e `url`. Quando a origem é uma mensagem ainda não materializada, obtém o conteúdo pelo provider daquela instância e verifica tamanho/hash; não inventa mídia com base apenas no histórico. ID ambíguo não é resolvido por aproximação. Para a consulta que gera link, configure `SERVER_URL` com a URL canônica alcançável pelo cliente (loopback explícito apenas em instalações estritamente locais; para ERP remoto, a URL pública/privada roteável). O upload e o envio por ID não dependem desse parâmetro, mas a consulta retorna 503 com instrução se ele não estiver configurado, antes de baixar do provider. O Host da requisição não é usado para gerar o link.
- `GET /graph/{version}/{mediaId}/content?token=...`: URL temporária retornada pela consulta. Token opaco aleatório vinculado à instância, versão e ID, validade de cinco minutos; reinício do processo ou desativação da fachada invalida o ticket. O token local da API não aparece na URL. O download entrega os bytes verificados, como anexo, com `Cache-Control: private, no-store`. Não compartilhe esta URL além de quem deve acessar o arquivo.
- Nos envios de mídia, informe `image.id`, `video.id`, `audio.id`, `document.id` ou `sticker.id`; em status, o tipo de mídia também aceita `id`. ID de outra instância não é acessível. Se indicar `link` e `id`, o link explícito mantém precedência conforme o contrato original. Cabeçalhos de templates IMAGE, VIDEO e DOCUMENT usam mídia por link/ID local e legenda renderizada.

Os arquivos persistidos ficam na tabela `graph_media`, com relação à instância; não são eliminados por expiração do ticket nem pela limpeza de status. A exclusão autorizada da instância remove seus próprios registros. O inventário administrativo e `/metrics` mostram quantidade e bytes lógicos da mídia Graph. Inclua o banco no backup e na migração offline; o ticket não é migrado. O limite de arquivo segue o limite de mídia já existente do servidor (20 MiB), sem dependência de cache ou bucket externo. Não é uma nova política de restrição do CLI.

## Transcrições

A fachada encaminha ao mesmo serviço/fila persistente das transcrições REST, com OpenAI ou Google configurado pelo operador; não executa Whisper local. Não cria outro processo/serviço.

- `POST /graph/{version}/{phoneNumberId}/transcriptions`: JSON com `message_id` (mensagem de áudio daquela instância), `language` e `model` opcionais; ou multipart `audio` ou `file`. Resposta 202 com `id`, `status`, `transcription` e `connect_api.source`. O header `Idempotency-Key` usa a proteção de duplicidade existente.
- `GET /graph/{version}/{phoneNumberId}/transcriptions/{jobId}`: estado real e texto quando concluído. A aceitação não significa que a IA já transcreveu.
- `POST /graph/{version}/{phoneNumberId}/transcriptions/{jobId}/retry`: retry explicitamente solicitado de job falho/cancelado quando a fonte retida existir; não reenvia job incerto automaticamente.
- `DELETE /graph/{version}/{phoneNumberId}/transcriptions/{jobId}`: remove job inativo ou cancela e remove antes da execução quando ainda em fila. Para processamento em curso, solicita cancelamento e retorna 409 até o worker parar; repita DELETE depois, sem resposta falsa de exclusão. A resposta distingue `source_removed` (upload do job) de `source_retained` (mensagem original preservada).

A configuração e os limites operacionais são os da fila cloud existente. Nenhuma transcrição real, cobrança de IA ou uso de conta real foi realizado nos fixtures Graph desta etapa.


Templates internos também podem declarar `BUTTONS` locais com QUICK_REPLY, URL, PHONE_NUMBER ou COPY_CODE (consulte TEMPLATES-META.md). São enviados como NativeFlow e não aprovados/executados pela Meta externa. A combinação HEADER mídia + botões utiliza a mesma mídia tipada com BODY/FOOTER nativos; sem fallback textual.
