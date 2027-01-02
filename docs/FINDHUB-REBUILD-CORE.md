# Reconstrução Find Hub em Go — núcleo e limite de integração

Trabalho independente a partir da retirada do módulo anterior (PR #1, commit
`a42859b2693a62226ff358c744a2048df28afb02`). O novo domínio não reintroduz o código
de autenticação, transporte, endpoints, telas, extensão ou dados da versão removida.

## Proveniência das regras

Node original, develop `9d56d96e3eaaa62e1d98a2d59e411ebc15611122`:

- `src/api/integrations/channel/findhub/services/findhub-runtime.service.ts`
  blob `696751567183ad1d7945a22ae856db86b1718bf4`: `refreshDevices` faz upsert
  por instância e identificador do dispositivo, eventos após persistir; `devices/device`
  consultam escopo de instância; `positions` valida limite 1–1000 e período,
  ordena por data decrescente; `pruneHistory` retém conforme configurações;
  `settings/saveSettings` persistem opções.
- `src/api/integrations/channel/findhub/services/findhub-tracking.policy.ts`
  blob `808d47be365a27c9b3487f0477e011e642c6b44a`: preferências e limites
  de intervalo, timeout, idade, histórico e reconciliação. Defaults do código
  preservados, sem criar automaticamente timer, localização ou conexão.

O novo pacote `internal/findhubcore` oferece catálogo, escolha explícita de um
dispositivo, revalidação de autorização, reconciliação **individual e solicitada**,
histórico por dispositivo/período, retenção, deduplicação e configuração. Atualiza
o inventário por ID estável, preserva metadados em resposta parcial mas invalida
autoridade antiga e remove seleção quando a prova de propriedade não existe.
Nenhuma posição é estimada, simulada, fabricada ou buscada sem fonte específica.

O repositório Go `internal/connect/findhub_rebuild_store.go` usa o banco de
metadados existente, mesmo mecanismo de cifragem AAD e comparação atômica CAS.
Cada registro tem chave de instância + identidade opaca da conta. Não reutiliza,
migra, remove nem lê registros do módulo antigo. Todos os metadados de posição
ficam cifrados; nenhum evento contém coordenadas, chaves ou credenciais. Retenção
é aplicada ao configurar e após operação solicitada; não há worker em execução.

## Contrato de integração exigido

`Source` deverá ser implementado apenas por fonte efetivamente autorizada para a
conta e o dispositivo:

1. `Catalogue(ctx, Account)` responde inventário com a identidade opaca do
   provedor, instante de verificação, indicador de completude e provas reais
   de propriedade e consentimento visível. Não se deduz identidade por e-mail.
2. `AuthorizeOwnDevice(ctx, Account, deviceID)` revalida propriedade e
   consentimento individual no provedor. Retorna autorização vinculada à conta,
   instância, ID do aparelho e validade curta (menos de dez minutos).
3. `OwnDeviceObservations(ctx, DevicePermission)` retorna somente observações
   autorizadas daquela identidade, com fonte, data e coordenadas efetivamente
   recebidas; rejeição/interrupção é erro, nunca resultado inventado.
4. O serviço verifica origem, igualdade de contas e IDs, escopo, validade,
   revalidação, consistência e CAS antes de armazenar. Histórico exige
   nova autorização. Seleção não inicia coleta contínua ou em segundo plano.

Não há implementação de `Source` em produção e não há rota pública. A fixture
é apenas um teste, sem rede, e não é registrada no servidor. Uma implementação
real deverá manter o contrato, utilizar autorização concedida pelo provedor,
identificar discretamente a origem dos dados, limitar requisições concorrentes
e comprovar autorização/consentimento no dispositivo. Traccar externo pode ser
um destino opcional mediante configuração explícita após existir fonte legítima;
não substitui a origem Google e não é um requisito para executar Go.

## Bloqueio real da autorização Google

Os arquivos Node de autenticação `findhub-auth-broker.service.ts` (blob
4e72efe264e7baa8e7dcdc58cc0f0e087ee13d20),
`findhub-browser-auth.service.ts` (ce44a501b7eba3594026eda0d9ef370adba05584) e
`google-play-auth.client.ts` (81e97426f03090608c6cb256b21716b13a6d3bde) não
apresentam consentimento OAuth documentado e restrito ao Connect|API para Find Hub
pessoal. O vínculo original depende de artefatos de uma sessão Google e material
específico de autorização/criptografia. Essa etapa não foi copiada.

A documentação pública de escopos do Google
(https://developers.google.com/identity/protocols/oauth2/scopes) não lista os
escopos pessoais de Find Hub; a ajuda oficial
(https://support.google.com/accounts/answer/6160491) documenta uso pelo titular
na web/app, não uma API de vínculo de contas pessoais. Android Management
(https://developers.google.com/android/management/lost-mode) exige dispositivos
corporativos provisionados e cenário de perda visível, não substitui Find Hub.
Fast Pair (https://developers.google.com/nearby/fast-pair/landing-page-find-hub)
destina-se a fabricantes certificados de acessórios, não vinculação geral.

Sem fonte autorizada que cumpra o contrato não existe login Google nativo novo,
listagem real homologada, som, posição em mapa, rastreamento, histórico obtido do
Google ou encaminhamento Traccar. O núcleo está em staging para integração
futura, não deve ser publicado como produto funcional Find Hub.

## Verificação

Fixture Go com banco SQLite real e registros cifrados: catálogo de duas
identidades sintéticas, autorização e seleção do proprietário explícito,
observações fictícias fornecidas pelo adaptador de teste, consulta de histórico,
deduplicação, identidade de conta inadequada, rejeição de observação estrangeira,
revogação de consentimento, CAS e catálogo parcial. Nenhum acesso a conta,
aparelho, localização real, navegador ou serviço externo.
