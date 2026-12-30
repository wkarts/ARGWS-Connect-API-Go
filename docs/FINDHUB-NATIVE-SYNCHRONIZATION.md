# Catálogo e sincronização Find Hub: Node.js → Go

## Referência verificada

Fonte Node.js develop verificada em `9d56d96e3eaaa62e1d98a2d59e411ebc15611122` (router, controller, runtime e avatar idênticos aos blobs de `4610f24de9156cb551bff8f6fd6ec6c92ce47df4`):
- `src/api/integrations/channel/findhub/protocol/nova.client.ts`: catálogo SPOT primeiro, quatro seletores complementares em paralelo (Android, Auto, Fast Pair e Supervised), identidade Google estável, prioridade SPOT, timestamp mais recente.
- `src/api/integrations/channel/findhub/services/findhub-runtime.service.ts`: descoberta, upsert por instância + identificador Google, sincronização de metadados, evento DEVICES_UPDATED, conexão de transporte distinta de inventário; rastreamento, reconciliação, posições, som, Traccar e retenção são fluxos adicionais e não equivalem ao catálogo.

A versão Go já implementa a consulta Nova e a projeção de metadados do catálogo com o mesmo conjunto de seletores e precedência, desde que receba autorização de conta anteriormente provisionada por fluxo autorizado. Não existe vínculo só ao informar e-mail. Catálogo e conexão de localização são estados distintos, inclusive para um catálogo vazio validado.

## Correções da sincronização

- O estado de sincronização passa a expor `lastAttemptAt` (ISO UTC ou vazio), `refreshAvailable` (respeita 60 segundos entre tentativas, com recuperação de uma operação abandonada após 120 segundos), `catalogueCount` (somente quando há vínculo de catálogo pronto ou desatualizado) e `failureCode` (código fixo, sem resposta bruta do Google ou segredo).
- Em resposta parcial do provedor, metadados anteriores ausentes da nova resposta são preservados como `catalogueStale:true`, sem comprovação atual de propriedade. Linhas de acesso da própria conta contraditórias também não comprovam propriedade.
- Falha temporária mantém o catálogo histórico como desatualizado, com prova de propriedade invalidada. Falha de autorização (incluindo resposta vinculada a conta diferente) remove credencial e catálogo, exige novo vínculo e não reutiliza registros de autorização anterior. Desvinculação remove credenciais e mantém o catálogo local cifrado e inacessível, com prova de propriedade revogada; a identidade histórica da conta permanece para evitar reatribuição de vínculos de uma instância a outra conta.
- Falha ao persistir por concorrência é tratada como falha real; nenhuma resposta afirma alteração que não foi confirmada no banco.
- Um resultado realmente vazio e completo é válido, ao contrário de uma falha total de consulta. Nenhuma retentativa é feita automaticamente em rejeição ou rate limit primários.
- A migração é aditiva no registro cifrado existente; nenhuma tabela nova, nenhuma leitura de perfil de navegador, migração de segredos externos ou alteração na instalação.

## Avatar e apresentação do catálogo

O contrato original `GET/PUT /findhub/device/avatar/{deviceId}/{instanceName}` admite PNG RGB/RGBA até 256 × 256 e 128 KiB, remove chunks de metadados e não carrega URLs. O Go preserva essa regra, guarda a imagem cifrada por instância e dispositivo, retorna apenas `avatarVersion` nas listagens e mantém a imagem após sincronizações. O evento `findhub.devices.updated` é emitido somente após a persistência, sem bytes de imagem. A interface usa o fluxo visual original de conta, catálogo, detalhes, pesquisa, sincronização, avatar e Traccar opcional, sem inventar posições.

## Limites que ainda impedem equivalência integral do Node.js

A API de catálogo deixa localização, som e rastreamento indisponíveis. Isso não é um problema resolvível por interface: o fluxo Node completo depende do vínculo de conta, transporte autenticado de mensagens do Google e material criptográfico específico para as ações autorizadas. Nenhuma extração de cookies, chaves/cofre ou sessão do navegador, contorno de autenticação ou obtenção de localização de terceiros foi adicionada. A extensão manual/serviço Node não são exigidos pelo catálogo Go. Não se promete suporte a posições, histórico, mapas com coordenadas reais, WebSocket de localização, toque remoto ou sincronização Traccar de posições sem uma interface de provedor que legitime essas operações. O Traccar nativo opcional existente mantém seus limites. Metadados sensíveis como IMEI e e-mails de outros titulares não fazem parte da projeção pública.

Os testes usam apenas transporte e credenciais sintéticos, não acessam Google ou aparelhos reais e não confirmam funcionamento real após login na conta.
