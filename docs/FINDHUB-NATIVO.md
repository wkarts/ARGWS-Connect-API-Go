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

O modo de catálogo nativo está disponível por padrão; `FINDHUB_NATIVE_ENABLED=false` o desativa. O Configurador Windows e Compose incluem a opção; o adaptador externo permanece separado. Criar `POST /instance/create` com `integration:"GOOGLE-FIND-HUB", findHubMode:"native"` cria um vínculo local fechado, sem chamada ao Google. Não ativa localização, som, tracking, FCM ou login em navegador. Sem credenciais válidas, não há catálogo disponível.

O administrador, por TLS direto ou loopback HTTP sem cabeçalhos de encaminhamento, pode iniciar `POST /findhub/auth/start/{instanceName}` com `email`; recebe desafio de uso único, válido dez minutos. `POST /findhub/auth/import/{instanceName}` exige `sessionId`, `bridgeToken`, a mesma `email`, `androidId`, `accountToken` e `authorizedAccount:true` de uma inscrição previamente autorizada. Esta etapa não implementa obtenção de credenciais Google, captura de cookies, troca de artefatos do navegador, chaves de localização ou contorno de desafios de integridade. Não aceita dados FCM/sharedKey não utilizados. Não envie credenciais por chat, logs ou conexões intermediárias não verificadas.

A importação consome a prova atomicamente antes da consulta de catálogo. A conta vinculada e o catálogo, quando verificados, são cifrados com isolamento de instância e AAD; dados de acesso, IMEI e outras informações pessoais desnecessárias não são copiados para a projeção. O armazenamento usa os registros de integração existentes, sem nova tabela. A autorização de catálogo retorna `CATALOGUE_READY` e `ready:false` quanto à conexão completa; estado de socket permanece fechado. A conta verificada não pode ser substituída por outra no mesmo identificador. `GET /findhub/devices/{instanceName}` lê projeção local, `POST /findhub/devices/refresh/{instanceName}` consulta explicitamente o Google com intervalo mínimo de 60 s e sem repetir automaticamente. Uma resposta parcial não elimina dispositivos anteriores; falhas transitórias deixam catálogo stale de forma explícita. O cabeçalho X-Connect-FindHub-Catalogue indica complete/partial/stale. Desvincular apaga credenciais locais, preserva a projeção cifrada sem expô-la antes de novo vínculo. Exclusão da instância remove somente seus dados locais. Todos os comandos de localização/som/tracking continuam retornando 501 neste modo.

Manager mostra o catálogo experimental e não oferece ações de rastreamento inexistentes. Os testes utilizam apenas provedores fictícios, demonstram desafio único, TLS/loopback, impedimento de outra conta/instância, armazenamento cifrado, projeção limitada, preservação parcial e ausência de tráfego automático. Não houve autenticação, localização ou ação em conta Google real; homologação e o fluxo completo de vinculação continuam pendentes.

## Portabilidade incremental — núcleo de transporte

Além do catálogo, o candidato local porta a requisição SPOT de envelope de chave do proprietário, verifica a chave de desbloqueio autorizada com AES-GCM, e implementa framing, login, heartbeat, confirmação persistida e decriptografia WebPush do receptor MCS em Go. Fixtures sintéticas de wire, fragmentação, corrupção, chave incorreta, duplicidade e cancelamento são testadas sem tráfego Google real. O receptor ainda não é ativado pelo servidor: a vinculação original precisa de inscrição legítima do dispositivo e autorização/desbloqueio do proprietário da conta, sem contornar desafios Google. Não se anuncia localização, som ou tracking nativo a partir dessa camada isolada.

### Correção de escopo de autorização no Manager

As operações de início e importação consultam o estado da própria instância antes de escolher a credencial. O modo native_catalogue exige a chave administrativa validada, mantida apenas em memória; o modo externo preserva seu token e contrato. Falha de status ou ausência de chave administrativa impede a inscrição, sem retentativa. O fluxo real de autorização Google continua pendente, e nenhum dispositivo ou conta real foi utilizado nos testes.
