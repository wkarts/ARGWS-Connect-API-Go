# Integração externa Traccar no Find Hub Go
 
O Find Hub nativo permanece independente e não instala Traccar, Node.js nem outro container. A integração Traccar é opcional; quando desabilitada, a configuração está disponível, mas nenhuma chamada remota é executada.
 
## Configuração
- Defina `TRACCAR_ENABLED=true` na instalação quando desejar a integração opcional.
- Defina `TRACCAR_ALLOWED_ORIGINS` com as origens HTTPS exatas da API e do receptor OsmAnd, separadas por vírgulas. Não inclua path, query, credenciais ou fragmento.
- Opcionalmente mantenha valores padrão em `TRACCAR_URL`, `TRACCAR_RECEIVER_URL`, `TRACCAR_TOKEN`. Mesmo os padrões precisam estar na allowlist. O token de instalação é utilizado somente para a origem da API configurada. Endereços privados precisam também da autorização de rede já existente (`ALLOWED_PRIVATE_HOSTS`).
- Use token dedicado a conta Traccar autorizada. Não reutilize chave global Connect|API, token de instância ou credencial Google. Não coloque token na URL. As credenciais ficam criptografadas no banco de configuração da instalação.
- No Manager, selecione a conta e configure a API/receptor externo. O teste autentica a consulta REST de um identificador sintético específico. Não testa o receptor OsmAnd com coordenadas.
- Para vincular, selecione explicitamente um dispositivo da própria conta. O catálogo deve estar completo e verificado há até 10 minutos e o provedor deve confirmar que a conta é proprietária e tem acesso. Quando o Google não devolve essas três flags, o vínculo é recusado. Não há varredura de terceiros. A integração usa identificador determinístico por instância/dispositivo e confirma, com o token autorizado, o ID remoto e os dois atributos de mapeamento. Não envia Google ID, IMEI, email, nome privado, posição ou bateria ao Traccar. O nome remoto é uma identificação opaca Connect|API.
- Alterações requerem administrador e TLS real ou loopback direto. Uma conexão reversa com TLS terminado fora do backend precisa manter o transporte seguro conforme a configuração atual; cabe ao administrador configurar isso, não se confia cabeçalho Forwarded para liberar segredo.
- Trocar servidor/receptor/token ou desabilitar invalida os vínculos locais anteriores; os dispositivos e históricos externos são mantidos. A remoção de vínculo é exclusivamente LOCAL, idempotente. Não exclui dispositivos/posições do servidor Traccar. Um vínculo remoto cujo ID mudou ou desapareceu exige desligar o vínculo local antes de nova criação.
 
## Contratos
As seis rotas já existentes são atendidas pelo Go, sem necessidade de upstream Node:
- GET/PUT `/findhub/traccar/configuration/{instanceName}`
- POST `/findhub/traccar/provision/{deviceId}/{instanceName}`
- GET/PUT/DELETE `/findhub/traccar/{deviceId}/{instanceName}`
 
GET retorna `available`, `mode`, `url`, `receiverUrl`, `hasToken`, `timeoutMs`, `state`, `internalAvailable:false`, `restVerifiedAt`, `positionForwardingAvailable:false`, `remoteDeleteAvailable:false`, `provisionRequiresVerifiedOwner:true`. POST retorna o vínculo confirmado. PUT por dispositivo só permite habilitar/desabilitar um vínculo existente, com o identificador e receptor previamente verificados. Nenhuma rota recebe coordenadas.
 
## Limites reais
O catálogo nativo continua incapaz de produzir posição Google autenticada, receber relatórios de localização ao vivo, tocar som ou acompanhar localização. Por isso esta etapa **não encaminha posições, não coleta telemetria do Traccar, não cria conexão WebSocket e não simula status online**. Não é homologação do rastreamento nem paridade de GPS com Node.js. UI deve manter controles de localização desabilitados e anunciar apenas configuração REST/vínculo confirmados. Exibição e relay de posições precisam de uma futura fonte autorizada e verificada; não se deve aceitar coordenadas livres nem capturar cookies/chaves Google pelo navegador.
 
Testes locais usam transporte mock e dados sintéticos: configuração desabilitada, allowlist, redirects, tokens criptografados e sem query/log, escopo por conta, dispositivo proprietário, catálogo completo/fresco, provisionamento idempotente e verificação remota, alteração concorrente na conta, bloqueio de recriação após mudança externa e desvinculação local sem POST de posições. Não houve conexão com servidor Traccar real ou conta Google real. Referência REST pública do Traccar: https://www.traccar.org/traccar-api/ .
