# Find Hub nativo em Go — implementação incremental

O canal `GOOGLE-FIND-HUB` oferece dois modos separados: adaptador externo existente e catálogo nativo experimental disponível por padrão. Não há coleta de posições nesta etapa.

## Componentes nativos já implementados

- `internal/findhub/catalogue.go`: seletor protobuf, parser limitado
  (4 MiB, 65.536 campos, 10.000 dispositivos), decodificação dos catálogos
  SPOT, Android, Auto, FastPair e supervisionados. Preserva identificadores
  canônicos e alternativos, metadados de registro, capacidades, indicadores
  sem interpretação não comprovada, tier de bateria e evidências de acesso.
  Chaves de registro não são retornadas; apenas fingerprints.
- `internal/findhub/nova.go`: cliente do catálogo com fonte explícita
  de token do próprio vínculo autorizado. Prioridade SPOT, consulta
  complementar, deduplicação e timestamp de resposta mais recente.
  Não repete requisição após bloqueio do seletor primário por autenticação
  ou limite. Falhas parciais são explícitas; não são inventários vazios.
  Não segue redirecionamentos e limita o corpo da resposta.
- `internal/findhub/auth.go`: obtenção do token de serviço ADM a partir
  de dados de conta já fornecidos por uma vinculação autorizada; não
  captura cookies, senha, OAuth de navegador ou chaves. Rejeita divergência
  de conta, respostas malformadas e desafios de autenticação/integridade.
  Não realiza tentativa alternativa nem expõe conteúdo de erro do provedor.

A referência é o código original do Connect|API Node.js no commit
`4610f24de9156cb551bff8f6fd6ec6c92ce47df4`, em
`src/api/integrations/channel/findhub/`: protobuf, FindHub Proto, Nova,
tipos e troca de token de serviço. Os endpoints internos do provedor têm
contrato não oficial; o teste sintético não confirma suporte vigente em
uma conta real. Não há dependência de servidor Node.js nesse núcleo.

## Verificação

Testes exclusivamente sintéticos: wire de referência, catálogos legados e
modernos, identificador supervisionado sem inventar ID canônico, acesso,
fingerprints sem material bruto, erro de wire/tamanho, precedência entre
seletores, autenticação e limites sem repetição, challenge de integridade e
divergência de conta. Transporte simulado sem acesso ao Google.

## Ainda pendente

Obtenção de credenciais via fluxo de vinculação autorizado no Manager, cadastro/FCM/MCS,
protocolos de chave e localização, ações autorizadas, rastreamento, eventos,
paridade REST e testes com conta/dispositivos autorizados. Até a homologação,
não marcar o adaptador externo como nativo, não ativar coleta na inicialização
nem habilitar localização sem autorização. O catálogo abaixo já está encaminhado pela API e Manager, sem afirmar paridade do canal completo.

## Catálogo autorizado por instância (experimental, inscrição autorizada)

O módulo de catálogo nativo é integrado e está sempre disponível, sem ativação no Configurador Windows ou Compose; o adaptador externo permanece separado para compatibilidade explícita. Criar `POST /instance/create` com `integration:"GOOGLE-FIND-HUB", findHubMode:"native"` cria um vínculo local fechado, sem chamada ao Google. Não ativa localização, som, tracking, FCM ou login em navegador. Sem credenciais válidas, não há catálogo disponível.

O administrador, por TLS direto ou loopback HTTP sem cabeçalhos de encaminhamento, pode iniciar `POST /findhub/auth/start/{instanceName}` com `email`; recebe desafio de uso único, válido dez minutos. `POST /findhub/auth/import/{instanceName}` exige `sessionId`, `bridgeToken`, a mesma `email`, `androidId`, `accountToken` e `authorizedAccount:true` de uma inscrição previamente autorizada. Esta etapa não implementa obtenção de credenciais Google, captura de cookies, troca de artefatos do navegador, chaves de localização ou contorno de desafios de integridade. Não aceita dados FCM/sharedKey não utilizados. Não envie credenciais por chat, logs ou conexões intermediárias não verificadas.

A importação consome a prova atomicamente antes da consulta de catálogo. A conta vinculada e o catálogo, quando verificados, são cifrados com isolamento de instância e AAD; dados de acesso, IMEI e outras informações pessoais desnecessárias não são copiados para a projeção. O armazenamento usa os registros de integração existentes, sem nova tabela. A autorização de catálogo retorna `CATALOGUE_READY` e `ready:false` quanto à conexão completa; estado de socket permanece fechado. A conta verificada não pode ser substituída por outra no mesmo identificador. `GET /findhub/devices/{instanceName}` lê projeção local, `POST /findhub/devices/refresh/{instanceName}` consulta explicitamente o Google com intervalo mínimo de 60 s e sem repetir automaticamente. Uma resposta parcial não elimina dispositivos anteriores; falhas transitórias deixam catálogo stale de forma explícita. O cabeçalho X-Connect-FindHub-Catalogue indica complete/partial/stale. Desvincular apaga credenciais locais, preserva a projeção cifrada sem expô-la antes de novo vínculo. Exclusão da instância remove somente seus dados locais. Todos os comandos de localização/som/tracking continuam retornando 501 neste modo.

Manager mostra o catálogo experimental e não oferece ações de rastreamento inexistentes. Os testes utilizam apenas provedores fictícios, demonstram desafio único, TLS/loopback, impedimento de outra conta/instância, armazenamento cifrado, projeção limitada, preservação parcial e ausência de tráfego automático. Não houve autenticação, localização ou ação em conta Google real; homologação e o fluxo completo de vinculação continuam pendentes.

## Portabilidade incremental — núcleo de transporte

Além do catálogo, o candidato local porta a requisição SPOT de envelope de chave do proprietário, verifica a chave de desbloqueio autorizada com AES-GCM, e implementa framing, login, heartbeat, confirmação persistida e decriptografia WebPush do receptor MCS em Go. Fixtures sintéticas de wire, fragmentação, corrupção, chave incorreta, duplicidade e cancelamento são testadas sem tráfego Google real. O receptor ainda não é ativado pelo servidor: a vinculação original precisa de inscrição legítima do dispositivo e autorização/desbloqueio do proprietário da conta, sem contornar desafios Google. Não se anuncia localização, som ou tracking nativo a partir dessa camada isolada.

### Correção de escopo de autorização no Manager

As operações de início e importação consultam o estado da própria instância antes de escolher a credencial. O modo native_catalogue exige a chave administrativa validada, mantida apenas em memória; o modo externo preserva seu token e contrato. Falha de status ou ausência de chave administrativa impede a inscrição, sem retentativa. O fluxo real de autorização Google continua pendente, e nenhum dispositivo ou conta real foi utilizado nos testes.


## Acesso Google no Manager e limites do modo nativo

O modo nativo pertence ao mesmo processo e à mesma instalação Connect|API Go, no Windows e no Docker. Não depende de contêiner adicional, Node, Chrome auxiliar ou extensão. Entretanto, a existência do módulo de catálogo não constitui autorização de uma conta pessoal: criar uma instância é somente criar um registro local. O Manager distingue autorização pendente, recusada, em verificação, catálogo verificado, parcial e desatualizado. A atualização do estado lê a projeção local; consultar o provedor continua uma ação explícita somente quando o vínculo já foi legitimamente verificado. Uma falha de atualização não é repetida automaticamente.

O botão **Abrir Google Find Hub oficial** leva a [android.com/find](https://android.com/find) em nova aba, sem identificadores, tokens, parâmetros privados, redirecionamento de autenticação ou callbacks para o Go. O proprietário faz login diretamente no Google e consulta somente dispositivos que possui ou para os quais está autorizado. Isso não vincula a instância Connect|API, não importa dados e não permite rastreamento integrado. Não existe nesta versão um formulário de senha, cookies ou tokens Google nem um exportador de credenciais. O contrato administrativo de catálogo já existente permanece restrito a vínculos legitimamente provisionados; não é um mecanismo público de login.

O código original Node inclui extensão experimental e artefatos de autenticação privada do navegador, descritos em `browser-extensions/findhub-auth/README.md` na referência original. Não foi portado esse mecanismo, nem a coleta de credenciais, o contorno de verificações ou a extração de dados de navegador. Conforme as fontes oficiais:

- [Google Account Help: Find Hub](https://support.google.com/accounts/answer/6160491?hl=en): o fluxo do usuário é autenticar-se no aplicativo ou site oficial.
- [Partner Integration Guide for Google's Find Hub Network](https://developers.google.com/nearby/fast-pair/landing-page-find-hub): trata da homologação de acessórios/firmware e não fornece SDK/API específica para essa integração. Não é uma API pública de catálogo ou localização de uma conta pessoal.
- [Android Management API: inscrição de dispositivos](https://developers.google.com/android/management/provision-device) e [Lost Mode](https://developers.google.com/android/management/lost-mode): gerenciamento empresarial de aparelhos explicitamente inscritos; Lost Mode se limita a aparelhos corporativos elegíveis.
- [Fleet Engine](https://developers.google.com/maps/documentation/mobility/fleet-engine/essentials): serviço de frota, tarefas, viagens e localização fornecida por aplicativos/Driver SDK autorizados. Não lê dispositivos pessoais de uma conta Google.

As opções empresariais são integrações distintas, exigem inscrição e autorização próprias e não estão implementadas por este ajuste. Não foi encontrado um contrato público de OAuth/API que permita a um backend Go de terceiros vincular uma conta pessoal Find Hub e ler sua localização. Não se anuncia paridade de rastreamento com a referência Node. O adaptador externo preexistente permanece separado e somente disponível quando explicitamente configurado pelo administrador.

O fluxo realtime só inicia quando o status autenticado identifica explicitamente o adaptador externo configurado. Catálogo nativo, modo desconhecido e erro de autenticação não abrem SSE, não consultam posições e não repetem respostas 501. Isso evita chamadas inválidas em cartões, popups e telas de instância.

## Extensão de catálogo e integração externa opcional
O Manager utiliza a organização de conta e dispositivos da versão de referência
com metadados realmente recebidos do provider. Não divulga IMEI, e-mails de
terceiros ou identificadores de chaves. Propriedade verificada é derivada
somente das três evidências de acesso do provider. Posições e estado de
rastreamento não são simulados. Consulte [Traccar externo](FINDHUB-TRACCAR.md)
para configuração e vínculo REST; o encaminhamento de posições permanece
indisponível até a implementação de uma fonte de localização autorizada.
O assistente ZIP de extensão existente não é uma extensão de autenticação.
