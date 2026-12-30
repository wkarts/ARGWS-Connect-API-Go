# Miniaplicativos locais — Connect API Go

Este recurso realiza jornadas conversacionais no próprio WhatsApp com mensagens
nativas WhatsMeow: botões de resposta (1–3 opções), lista de seleção (4–10) ou
mensagem final. Não são WhatsApp Flows oficiais multi-screen do WABA; as
rotas externas Meta continuam desativadas. Não há HTML/JavaScript arbitrário,
execução de código, coleta de histórico, nem chamada a provedor Meta.

O recurso começa **desabilitado por instância**. A ativação é explícita e as
demais mensagens continuam pelo fluxo normal de conversas, bots, eventos e
webhooks. Um contato precisa enviar exatamente um comando registrado, por
exemplo `#PONTO` ou `#13456`. Use 1 a 16 letras ASCII sem acento ou números,
sem espaços ou símbolos, precedidos por um único # na mensagem. A comparação
não distingue maiúsculas e minúsculas (`#ponto` e `#PONTO` são o mesmo comando),
mas continua exata em toda a mensagem. Não se inicia uma jornada por prefixo, trecho de mensagem,
evento de grupo, status, mensagem antiga ou recebida da própria conta.

## Manager

Em **Miniaplicativos**, selecione a instância WhatsMeow. A área permite
criar e editar uma jornada, definir o comando alfanumérico e a etapa inicial,
mensagens, opções, destinos, código de ação no terminal, consultar revisões
e simular a navegação localmente. Salve uma versão, habilite a definição e
confirme a habilitação da instância. Para homologar o cliente, envie o comando
de um contato autorizado. Novas etapas começam sem opções; uma etapa final precisa de mensagem, sem opção. As mensagens de validação identificam a etapa ou opção inválida, o ciclo e a etapa não alcançada. O endereço antigo /manager/fluxos é preservado. A prévia do Manager não envia mensagens. A lista de
sessões exibe estado, versão e etapa, sem telefone nem conteúdo de conversa.
É possível cancelar uma sessão que aguarda envio/resposta; mensagens já
remetidas não serão removidas.

## API nativa

Todas as operações estão restritas à instância associada ao `apikey`
autorizado (ou chave administrativa). A instância precisa ser WhatsMeow.

| Operação | Endpoint |
| --- | --- |
| Ler configuração | GET /miniapps/{instanceName}/settings |
| Habilitar/desabilitar | PUT /miniapps/{instanceName}/settings |
| Catálogo | GET /miniapps/{instanceName}/definitions |
| Salvar versão | PUT /miniapps/{instanceName}/definitions/{code} |
| Consultar revisão imutável | GET /miniapps/{instanceName}/definitions/{code}/{version} |
| Sessões recentes (até 100) | GET /miniapps/{instanceName}/sessions |
| Cancelar uma sessão | POST /miniapps/{instanceName}/sessions/{sessionId}/cancel |

O código na rota e no JSON é informado sem #. Ambos devem identificar o
mesmo comando de 1 a 16 letras ASCII ou dígitos; as letras são gravadas em
maiúsculas. O mesmo código em outra caixa não cria uma segunda definição na
mesma instância. Códigos numéricos já existentes, inclusive zeros à esquerda,
não sofrem alteração. A versão continua somente numérica.

Exemplo de definição, versão 0 significa criação. Para editar, envie a
versão corrente; a API rejeita versões concorrentes ou criação duplicada com HTTP 409.

```json
{
  "code": "PONTO",
  "name": "Atendimento",
  "version": 0,
  "enabled": true,
  "start": "inicio",
  "nodes": [
    {
      "id": "inicio",
      "text": "Escolha um serviço",
      "options": [
        { "id": "agendar", "label": "Agendar", "next": "final" },
        { "id": "sair", "label": "Encerrar", "next": "saida" }
      ]
    },
    { "id": "final", "text": "Solicitação recebida.", "options": [], "action": "AGENDAR" },
    { "id": "saida", "text": "Até logo!", "options": [] }
  ]
}
```

Habilitar: `{"enabled":true,"confirm":true}`. Cancelar:
`{"confirm":true}`. A definição tem máximo de 32 etapas alcançáveis e sem
ciclos, 10 opções por etapa, e um terminal sem opções. As versões são
preservadas e a sessão segue a revisão com que iniciou. Editar uma definição
não modifica o roteiro de sessões em andamento. Desabilitar a definição ou a
instância impede novas etapas quando processadas; um envio que já começou
não pode ser desfeito.

## Integridade, eventos e privacidade

A máquina de estados correlaciona uma seleção somente quando vêm do mesmo
contato direto verificado, o ID opaco de opção e a mensagem original da etapa
correspondem, e a sessão de 15 minutos ainda está válida. Não se aceita um
texto solto como resposta; as demais mensagens seguem o comportamento normal.
Não se aceita confirmação sem a referência da mensagem. Alguns clientes
WhatsApp podem não renderizar ou não devolver a referência necessária; nesses
casos não há avanço automático indevido.

As transições são persistidas em armazenamento cifrado e a fila utiliza
compare-and-swap antes do envio. Um resultado incerto, tentativa interrompida
ou serviço desconectado não é reenviado automaticamente. Sessões de processos
interrompidos não são retomadas a partir de envios pendentes/ambíguos; uma
resposta nova à mensagem já confirmada pode continuar a sessão válida.
Recibos de comandos já observados impedem reativação após conclusão, mesmo se recebidos novamente. Dados de sessão e recibos de ativação são mantidos somente por até 24 horas após a última alteração,
com limpeza periódica. Não se armazena texto livre ou histórico para o motor.

O webhook normal de mensagem permanece inalterado. O evento configurável
`MINIAPP_TRANSITION` (`miniapp.transition` no payload) contém apenas a
correlação: ID da sessão, código, versão, etapa, status, ID da resposta
anterior e da mensagem enviada e, se o terminal foi aceito, seu campo opcional
`action` e os códigos de opções selecionadas naquele roteiro (`choices`, sem texto livre). Integrações podem mapear esse código a ações próprias; a API não
executa transações de negócio nem chama URLs arbitrárias. Assim como outros
eventos sem chave de mensagem, este evento não é enviado a destinos com
filtro de telefone, para não contornar o filtro de privacidade. Não use o
evento como confirmação de entrega da mensagem ou como confirmação de
pagamento; o status descreve apenas aceitação do envio pelo provedor.

## Validação

Testes locais simulam a ativação e as respostas de um contato, rejeição de
contato/instância diferentes, grupos, comandos antigos, IDs e referências
incorretos, transições concorrentes, revisões imutáveis, erro ambíguo de
envio e construção de protobuf nativo para botões e listas. Testes do Manager
verificam rotas autenticadas, escopo e ausência de reenvio automático. A
renderização e resposta em cliente WhatsApp real ainda necessitam homologação
autorizada; os testes não enviam mensagens reais.

### Teste de ponta a ponta do editor (opcional)

Após instalar dependências e construir o Manager (`cd manager && npm ci && npm run build`),
execute na raiz com Node, Playwright e Chromium disponíveis:

```sh
CONNECT_MINIAPP_BROWSER_TEST=1 go test ./internal/connect -run '^TestMiniAppManagerBrowserIntegration$' -count=1 -v
```

Para uma instalação local de Playwright/Chromium, use `PLAYWRIGHT_MODULE` e
`CHROMIUM_EXECUTABLE` com os caminhos correspondentes. O teste abre Chromium
contra uma API Go com SQLite temporário e engine fictício, cadastra `#PONTO`
no modal, reproduz e corrige um ciclo na etapa final, percorre a prévia,
habilita a definição e a instância explicitamente e verifica a persistência,
duplicidade e execução do fluxo com entrada/respostas sintéticas. O tráfego
externo é bloqueado; nenhum WhatsApp real é acessado.
