# Find Hub nativo em Go — implementação incremental

O canal `GOOGLE-FIND-HUB` atual no Manager continua usando o adaptador
externo explicitamente identificado; não houve mudança de configuração,
credenciais, coleta de posições ou rotas nessa etapa.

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

Integração da vinculação autorizada no Manager (incluindo consentimento,
isolamento por instância e armazenamento cifrado), cadastro/FCM/MCS,
protocolos de chave e localização, ações autorizadas, rastreamento, eventos,
paridade REST e testes com conta/dispositivos autorizados. Até a homologação,
não marcar o adaptador externo como nativo, não ativar coleta na inicialização
nem habilitar localização sem autorização. O catálogo implementado ainda não
está encaminhado pela API pública ou Manager.
