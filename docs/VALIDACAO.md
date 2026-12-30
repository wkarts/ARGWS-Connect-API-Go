# Validação local — versão candidata 0.6.0

## Contrato e categoria
Referência pública develop `ee6f24af5d93e35049bd04d208780b7ef6c7a8b8`; PR #249 head `4610f24de9156cb551bff8f6fd6ec6c92ce47df4`.
286 caminhos, 302 operações. 108 core Go, 135 executores Go em provedores externos opcionais, 49 adapters HTTP externos condicionados, 10 não implementadas. Total disponível em condições explicitamente documentadas: 292. Não é homologação nem 44 operações Find Hub nativas Google.

## Evidências
- Go 1.27.5 Linux amd64, WhatsMeow pin `v0.0.0-20261222190848-64f7de68a738`, SQLite CGO; AWS SDK v2 e AMQP client em versões fixadas. Nenhum broker/Google/Node embarcado.
- `go mod verify`, `go vet ./...`, `go test -race -count=1 -v ./...`: executados.
- `npm test` Manager: testes originais, TypeScript e bundle Vite, sem alterações de marca/atribuição.
- Build binário e smoke: health, criação instância isolada sem login, SQLite/WhatsMeow, estado escopado e Manager HTML/runtime config.
- v0.3: 26 testes anteriores preservados (webhooks, templates, mídia, proxy, speech com FFmpeg e providers fixtures, diagnóstico/armazenamento).
- v0.4: Find Hub adapter com fixture HTTP escopado, credencial cifrada, SSE e binário, remoção apenas local; n8n automática em fixture fakeEngine, dedupe/pausa e isolamento; payloads dos seis demais chatbots; Connect HUB ida e volta com autenticação e deduplicação; S3 PUT/HEAD/presign com SDK AWS e fixture local; SQS SendMessage com assinatura e URL FIFO; Pusher assinatura HTTP sem envio pago.
- RabbitMQ usa cliente AMQP oficial compatível, mandatory/confirm e URI externa, compilado. Não há broker local para homologar publish real.

- v0.5: Socket.IO v4/Engine.IO polling real com teste de escopo e entrega; Meta Graph via fixture de transporte, credencial isolada, envio e HMAC/deduplicação; facade Graph com teste de bearer, envio e outbox. Nenhuma conta Meta real.

- v0.6.0 (incremento inicial): rotas generateMessageTag, getAuthState e assertSessions nativas, identidade pública sanitizada e isolamento. Primitivas RTP/SRTP/SRTCP, STUN, H.264, Go WebRTC/DTLS/SCTP e sinalização portadas; testes de protocolo e rede virtual, sem chamada real.

## Limites e pendências
Nenhum login WhatsApp/Google, mídia real, mensagem real, serviço OpenAI/Google/pago, Pusher, SQS, RabbitMQ, S3 ou Connect HUB de produção foi utilizado. Fixtures são locais/sintéticas. Find Hub depende de serviço compatível autorizado; permanece sem protocolo Google nativo. Não foram executados Docker/GHCR/buildx, deploy, Manager visual em sessão autenticada real. Nenhuma alteração no Connect API original.
Ainda não existe suporte às 10 rotas listadas em 501: três internos Baileys, seis mídia VoIP, uma migração de sessão. Facade Graph é parcial e suas opções adicionais não estão contabilizadas no inventário original. Em rotas disponíveis, opções avançadas não homologadas (mídia/fluxos do chatbot, triggers avançados, transcrição streaming, importação Connect HUB, armazenamento externo cleanup Manager) são limitadas explicitamente.

## Publicação
Mesma PR inicial do projeto independente; branch feat/connect-api-go-whatsmeow develop. PR valida Go/Manager, builds amd64/arm64; publicação GHCR pré-release develop, main stable somente após merge autorizado. Não há merge/deploy automático.

## Limites técnicos das 10 operações — caminho de homologação
- Internos Baileys: createParticipantNodes, sendNode e signalRepositoryDecryptMessage dependem do formato ou estado criptográfico próprio do engine JS. WhatsMeow não é ABI Baileys. Não exportar chaves de sessão, decriptar por endpoint genérico nem enviar frames arbitrários para simular equivalência.
- Migração: novo vínculo deve ser autenticado legitimamente pelo mecanismo do provider. Não transportar chaves ou base de sessão entre engines sem conversor documentado, validado pelo fornecedor e teste seguro de integridade.
- VoIP: accept, end, mediaTicket, mute, offer e videoMediaTicket exigem implementação de mídia e sinalização de chamada correspondente, não somente HTTP/WebSocket. A referência contém engine próprio de chamadas e media session. Não há um contrato externo autônomo homologado nesta versão; o motor Go próprio em desenvolvimento deve integrar sessões, tickets, transporte e codecs, com testes de áudio/controle isolados e autorização de conta. Os endpoints não simulam chamada ou ticket.
- O inventário de 302 operações não inclui todas as extensões auxiliares Graph; a facade extra é parcial, explicitamente documentada, protegida por token da instância e desativada por padrão.

## Correção urgente 0.6.1 — pareamento e chamadas

- O código WhatsMeow vincula a vida do socket, fila de nós e reconexão ao contexto passado para ConnectContext. Antes, as requisições HTTP de criação/conexão/restauração cancelavam o contexto depois de retornar o QR ou iniciar a sessão, podendo interromper o pareamento e o keepalive. Agora o handshake é limitado pelo contexto da requisição, e o socket confirmado permanece com contexto da vida da instância; reinício/encerramento cancelam o contexto anterior.
- O Manager lê a sessão/QR por consulta autenticada sem criar outro vínculo, atualiza QR rotacionado e sinaliza falha/timeout com motivo sanitizado. Sem QR, token ou erro bruto em logs/estado da listagem. A resposta dedicada de pareamento é no-store.
- O menu Chamadas não é mais ocultado por configuração fixa. A capacidade real continua dependente de MLow e do padrão habilitado (desativável por configuração); sem codec, aparece indisponível sem simular áudio/vídeo. Instância desconectada não oferece ação de discagem.
- Configurador Windows: flags de chamadas, transcrição, ditado e Socket.IO; referência histórica anterior à remoção de Meta Cloud externa. Segredos vazios preservam a configuração. Não há ativação silenciosa de chamadas em instalação existente. Ainda requer validação com dispositivo real, duas chamadas bidirecionais e consentimento para uso de microfone/câmera.
- Testes offline de ciclo de vida do contexto (requisição encerrada, serviço encerrado, handshake cancelado), validade/expiração da imagem QR, capacidade e flags. Não representam confirmação de pareamento ou chamadas reais.

### Raiz HTTP compatível descritiva

`GET /` entrega os seis campos do produto Node (`status`, `message`, `version`, `clientName`, `manager`, `whatsappWebVersion`) e o identificador adicional do provider Go. `manager` usa `SERVER_URL` quando configurado, ou o host HTTP da própria consulta somente para informação; a versão Web é a efetivamente selecionada por WhatsMeow (`store.GetWAVersion()`), sem copiar o número da biblioteca Node. A versão do produto Go continua independente. Teste local com URL configurada, loopback e origem inválida sem exposição de credenciais.

## Candidato 0.6.2 — escopo Cloud e identidade

Cloud API interna usa WhatsMeow e o catálogo local original; integração oficial externa desativada inclusive com configuração legada, migração histórica preservada sem conexão. Chamadas habilitadas por padrão com codec disponível, opt-out explícito mantido. Nome padrão de registro Connect|API, configurável. Testes de contrato locais não substituem homologação real.

## Candidato 0.6.3 — templates com mídia nativa

REST e Cloud interna compartilham a compilação de componentes, com cabeçalho IMAGE/VIDEO/DOCUMENT por link seguro ou mídia local da instância, BODY/FOOTER e envio nativo. Fixtures verificam bytes e legenda do envio, formatos e isolamento de mídia por instância. Não há degradação silenciosa para texto, chamada à Meta externa ou aprovação oficial. Homologação em WhatsApp real pendente.

## Candidato 0.6.4 — templates interativos locais

Respostas rápidas, URL fixa/dinâmica, telefone e cópia de código via NativeFlow real, HEADER/BODY/FOOTER preservados e mídia tipada. Testes verificam o protobuf construído, parâmetros, isolamento, REST/Cloud local e ausência de fallback textual. Não há envio real ou integração Meta externa.

## Candidato 0.6.5 — catálogo Find Hub nativo experimental

Modo opt-in isolado por instância, desafio de vinculação único e consentimento explícito de conta previamente autorizada. Projeção cifrada, consulta explícita limitada e preservação de resultado parcial; sem FCM, localização, som, tracking ou login real. Testes sintéticos com provedor fictício; modo externo mantido. O OpenAPI explicita as diferenças de contrato e 501 para ações indisponíveis no modo nativo.

## Candidato 0.6.6 — autenticação local por código de cópia

Definição OTP COPY_CODE, aviso de segurança e validade informativa em pt/en, validação de igualdade do código do BODY e botão. Testes REST/Cloud local e protobuf NativeFlow CTA_COPY com código fictício, rejeição de ONE_TAP e prazo inválido. Nenhuma credencial, mensagem real ou integração Meta externa.

## Candidato 0.6.9 — oferta de chamada em LID confirmado

A comparação com WaCallManager.js original evidenciou a resolução do LID antes da oferta no Node. O Go enviava a oferta ao PN bruto. Agora a chamada confirma o PN exato, usa o LID do próprio registro WhatsMeow e exige que os dispositivos consultados pertençam ao mesmo destinatário. Não troca dígitos, não envia segunda oferta e não utiliza estado aberto antes da conexão autenticada. Falhas antes do envio distinguem destinatário, dispositivos, sessão de criptografia, identidade, privacidade e formato; confirmações inválidas, rejeições com código numérico, ausência de relay e timeout têm diagnóstico separado, sem dados brutos.

Testes com identidades fictícias e ACK sintéticos: LID confirmado, PN divergente, dispositivo estrangeiro, ausência de dispositivo, erro de preparação, rejeição sanitizada e ausência de confirmação. O resultado real de áudio e vídeo permanece dependente da homologação entre dispositivos autorizados.

Find Hub: chamadas de inscrição no Manager selecionam a credencial administrativa em memória apenas após confirmar o adaptador de catálogo nativo; modo externo permanece com token da instância. Não há repetição automática. Isso não cria fluxo de autorização Google nem habilita localização, som ou rastreamento.

## Candidato 0.6.10 — monitoramento local e progressão de chamadas

- Mesmo servidor Go e Manager no Windows e Docker: monitoramento local nativo por padrão, sem contêiner ou agente obrigatório. O agente externo explicitamente configurado continua compatível. Amostras numéricas HTTP persistentes por minuto, retenção de 31 dias, períodos com lacunas não tratados como zero, consulta administrativa, exportação JSONL gzip. Não há dados recuperáveis para períodos anteriores à coleta.
- Compara a referência Node.js `4610f24d`: preaccept do chamador após ACK, registro antecipado do relay, relaylatency e transporte 0/0 após preaccept remoto; atualização de assinaturas após atendimento, transporte 1/1 e mute. Sem reenvio de oferta e sem declarar mídia ativa antes da autenticação.
- 9º dígito brasileiro: resolve somente o número exato informado pela consulta do WhatsApp; aceita forma canônica 8/9 dígitos se o próprio provedor confirmou a equivalência e gravou o LID. Não busca outra linha por tentativa.
- Diagnóstico por etapas e estados, sem payloads ou segredos; tom de progresso local da interface somente enquanto a chamada confirmada estiver tocando, e rótulo de mídia separadamente.
- Find Hub integrado e sempre disponível, sem caixa de habilitação e sem serviço obrigatório adicional. O catálogo exige autorização; login, localização, som, rastreamento e integração Google real ainda não foram homologados. Não confundir disponibilidade do módulo com paridade Google.
- Regressões automatizadas locais para métricas com requisições reais, escopo e exportação, equivalência do PN, antecipação e cancelamento de registro e Manager; a chamada real bidirecional continua pendente de homologação.

## Candidato 0.6.11 — conexão do relay após aceite real

Relatório de homologação de 0.6.10: três ofertas confirmadas; duas com aceite remoto e estado connecting, falha de estabelecimento do relay em aproximadamente 0,2 s, e a terceira com recusa antes de aceite registrado. A informação comprova falha na mídia, não falha de envio da oferta. O detalhe do erro de dial ainda não estava disponível.

Comparação com Node.js `4610f24d`: relay SCTP e FNA/UDP explícitos, paralelismo de candidatos anunciados, PID 0 como sentinela quando ausente, porta de transporte 3478 também usada no Allocate. Portados sem alterar pin DTLS nem aceitar registros sem autenticação: seleção concorrente limitada a 3 SCTP e 2 FNA, assinaturas de STUN verificadas, somente candidatos da oferta/ACK autenticado, fechamento dos perdedores; não reenviar a oferta. A API mantém mídia inativa até estado aceito e registro verificado. O erro concreto agora tem fase ICE/DTLS/data channel/registro, contagem de candidatos e presença (não valores) de PIDs, sem endereços, chaves, tokens ou payload. Alias PN/LID de evento só se comprovado em ambas direções no store do SDK e corresponde ao dispositivo ofertado; múltiplas recusas de um mesmo alias não contam como múltiplos dispositivos. Recusa ocupada/indisponível é distinguida de falha local de mídia. Ainda é indispensável chamada real bidirecional para declarar paridade.

## Candidato 0.6.12 — token opaco de registro

Relatório de homologação 0.6.11 confirmou aceite remoto e `registration-context` em todos os candidatos SCTP/UDP-FNA antes do envio de registro. O ACK fornece token opaco binário separado de `auth_token` (ICE); o código aplicava indevidamente o limite SDP de 256 caracteres também ao token opaco base64. O limite SDP permanece na credencial ICE; o token de alocação mantém o limite de entrada, e todo frame respeita o teto de transporte de 1500 bytes. A variante v2 opcional não bloqueia v1/v4 quando seu username excede o teto. Nenhuma alteração em pinagem DTLS, autenticação STUN, SRTP, autorização, destino ou retentativa de chamada.

Fixtures sintéticas 512/1100 bytes em ambas as variantes verificam a alocação assinada e a preservação do ICE; limites e integridade continuam testados. A confirmação de mídia real depende da próxima homologação autorizada, não dos testes sintéticos.

## Candidato 0.6.13 — aceite de vídeo e diagnóstico por etapa

Homologação 0.6.12: cinco ofertas/registro UDP autenticados; duas sessões ativas (aproximadamente 33 e 37 s), duas falhas imediatas após aceite remoto antes de iniciar mídia, uma resposta de destino indisponível. O relatório anterior não registrava o tipo de chamada ou a subetapa de inicialização, portanto não permite atribuir a falha a um campo específico. A referência Node conserva os parâmetros de mídia da oferta quando o aceite correlacionado omite descritores: a implementação Go exigia desnecessariamente a repetição integral do formato. O aceite de saída agora mantém os formatos específicos ofertados (Opus 16k, H.264, keygen 2) em campos ausentes, rejeita seleção explicitamente incompatível e nunca ignora falha na decifragem de envelope de chave. Ofertas de entrada continuam estritas. A seleção do dispositivo, chave derivada e validação de relay permanecem as mesmas.

O diagnóstico registra somente a modalidade vídeo/áudio e a etapa de erro (identidade, codec, keygen, decifragem, plano, codec init, transporte, sessão), sem payload/credenciais. Cancelamento de candidatos SCTP quando o UDP vence não é mais classificado como timeout de ICE. Testes sintéticos de aceite sem repetição, H264, formato incompatível e manutenção da inspeção de ofertas; vídeo real ainda requer homologação.

## Candidato 0.6.14 — recuperação e sinalização de vídeo

Comparação adicional com o driver Node `4610f24d`: Go não possuía relatórios periódicos SR/SDES SRTCP, escalada PLI→FIR, renovação de inscrições do relay ou aprendizagem de SSRC de vídeo autenticado. O candidato acrescenta SR/SDES a cada segundo após envio de vídeo, atualização periódica das inscrições, PLI/FIR limitada e recepção por SSRC autenticado, com limite de oito fontes e 16 inscrições. Apenas um IDR completo de nova fonte altera a fonte ativa; a resposta RTX deve usar o SSRC ofertado e não pode misturar timestamps conflitantes. O relógio RTP pode reiniciar no assembler somente após pacote SRTP autenticado e novo ponto de recuperação, sem jamais reiniciar janela de replay/cifra. Um IDR de novo timestamp pode recuperar perdas de frames anteriores, não fragmentos incompletos.

Testes sintéticos: fonte real divergente, pacote adulterado/replay/RTX desconhecido, IDR e retomada de câmera, perda precedente, compound SR/SDES e SRTCP autenticado. Ainda é necessária homologação com dois dispositivos reais para confirmar vídeo e áudio bidirecionais; não há declaração de plena paridade. Find Hub pessoal continua sem um mecanismo de autorização nativa provado.

## Candidato 0.6.15 — encerramento remoto confirmado

Homologação 0.6.13: voz e vídeo inicializaram e chegaram a ativo; o relatório registrou término local de ambas sem confirmação do destino. O vídeo remoto continuou aguardando imagem. Comparação Node.js: normal terminate envia duração/audio_duration em milissegundos quando conectada e não inventa atributo reason; aguarda envio antes de limpar sessão. Go agora envia o mesmo formato para dispositivo aceito (ou conta e dispositivos comprovadamente ofertados antes de aceite), reserva o término uma vez, suspende mídia/captura imediatamente, registra ACK por ID/class/type quando presente na mesma conexão, independentemente do cancelamento HTTP do Manager. Sem CancelResponse inseguro, sem reenvio automático. ACK comprova aceitação pelo servidor WhatsApp, não a apresentação no telefone. Falha/timeout termina localmente com motivo explícito `termination-unconfirmed`; confirmação remota correlacionada também encerra. Interface libera câmera/microfone imediatamente.

Testes sintéticos: duração e destino, concorrência/duplicidade, ACK correto/sem type/errado/erro/timeout, captura bloqueada antes de conclusão. Não foi realizada chamada real automatizada; o vídeo depende da homologação da melhoria 0.6.14 incorporada nesta versão.

## Candidato 0.6.16 — padrões nativos e documentação

- Documentação REST, Graph interna, templates e eventos servida pelo Go a partir dos contratos OpenAPI embarcados, inclusive sem diretório do Manager; sem CDN, coleta, execução automática ou token persistido pelo visualizador. O iframe é permitido somente na própria origem e as demais rotas mantêm a política anterior.
- Restauração de sessões, chamadas, transcrição/dictado e Socket.IO habilitados por padrão em Windows e Docker. Configuração explícita de desativação permanece válida; transcrição depende das credenciais do provedor escolhido e voz/vídeo depende do build com codec.
- A documentação não altera as capacidades reais de Find Hub ou VoIP, nem comprova homologação de chamadas reais.

## Candidato 0.6.17 — Connect HUB

- Menus, OpenAPI e rotas novas utilizam Connect HUB, sem URL de código-fonte do HUB, sem domínio fixo ou integração externa da Meta.
- Canal WhatsApp nativo usa o contrato REST/Graph interno e webhooks; a ponte de texto de caixa API é separada, opt-in, com token cifrado, segredo de webhook e validação de conta/caixa/conversa. A configuração de caixas WhatsApp nativas como caixa API é rejeitada para prevenir duplicações. Caminhos, variáveis e tabelas antigos continuam internamente para compatibilidade e migração de instalações.
- Testes sintéticos: rotas canônicas e anteriores compartilham configuração e deduplicação; token de outra instância é rejeitado; caixa WhatsApp não é aceita na ponte; contrato de identidade native Graph usa WHATSAPP-WHATSMEOW. Nenhum HUB real recebeu eventos e nenhuma conta WhatsApp real foi utilizada.

## Candidato 0.6.18 — encerramento e recepção de vídeo

- Diagnóstico fornecido pelo operador (0.6.16): 10 chamadas chegaram a estado terminal no backend; vários eventos de encerramento remoto confirmados, 2 recusas explícitas registradas sem finalizar imediatamente (encerradas depois localmente). O operador confirmou vídeo da câmera local chegando ao telefone, vídeo remoto ausente e modal persistente após o fim.
- O Manager trata estado terminal explícito do snapshot corrente como autoridade mesmo com socket de vídeo pronto e evita anexar mídia a chamadas encerradas, respeitando a geração da instância/sessão. Ausência em snapshot bem-sucedido tem tolerância limitada de 8 segundos para áudio e vídeo. Erros HTTP não são tratados como lista vazia. A listagem não aguarda consulta redundante da conexão. O gateway envia fechamento normal mesmo se o canal de vídeo fecha antes de Done.
- Recusa remota explícita de dispositivo verificado é terminal; apenas ocupado/indisponível são agregados entre dispositivos ofertados, conforme referência anterior. A confirmação e o escopo do dispositivo selecionado permanecem exigidos.
- Recepção de vídeo: assinaturas de SSRC primário/RTX para candidatos do interlocutor previamente verificados, feedback de quadro-chave limitado antes de IDR autenticado, cache SPS/PPS por SSRC limitado e correspondência dos identificadores do slice. Sem reinicializar antirreplay ou relaxar SRTP. Contadores técnicos locais de RTP, autenticação, quadros/filas, RTX e feedback, sem payloads ou credenciais.
- A causa externa específica do vídeo remoto ainda não foi demonstrada; novos testes isolados e diagnóstico permitem homologação discriminada. Não foi efetuada chamada real neste ambiente.

## Candidato 0.6.19 — subguias de webhook

- Destinos numerados em uma única seção, navegação horizontal/teclado e seleção rápida, painel único, inclusão e remoção de destinos adicionais com persistência somente ao salvar. O principal permanece compatível com clientes existentes e pode ser desabilitado.
- Até 512 destinos por instância, incluindo o principal; limites de payload, filtros, autorização, regras de fila e mídia global preservados. Teste de persistência cobre destino 444, fronteira 512, rejeição do excesso, atualização legada e remoção. Nenhuma entrega real foi disparada. A capacidade configurável não representa uma promessa de vazão de entregas simultâneas.

### Transcrição em nuvem e catálogo

- Diagnóstico real recebido da versão 0.6.17 não continha tentativa de transcrição. Corrigida interpretação incorreta de RabbitMQ ausente na integração com fila nativa: configuração local, credencial, FFmpeg, resultado de reconhecimento e falha são estados distintos. Sem envio de áudio ou chave real em testes.
- Catálogo OpenAI consulta apenas /v1/models com filtro para transcrição de arquivo; Google valida credencial por OAuth e usa tabela oficial V1 de 30/12/2026, sem simular disponibilidade V2. Novo parâmetro languages[] para gpt-transcribe e compatibilidade language nos modelos anteriores. Idiomas BCP-47 no Google; pontuação apenas onde documentada. Windows permite selecionar modelo e idioma, importar JSON indicado pelo operador ou digitar códigos válidos; Docker usa ambiente e consulta administrativa.

### Recepção de vídeo por relays autenticados

A referência Node mantém as rotas autenticadas oferecidas pela chamada, enquanto a versão Go anterior escolhia uma única rota na primeira confirmação. A versão 0.6.19 conserva até cinco rotas de vídeo registradas (três SCTP e duas FNA), deduplicadas, com um único contexto SRTP/replay. RTP de saída permanece em uma rota principal; SRTCP já protegido é enviado às rotas registradas. A simulação cobre recepção do quadro H.264 exclusivamente na rota secundária, rejeição de registro não autenticado e replay entre rotas, além do encerramento. Os contadores registrados de RTP, autenticação, quadros, duplicação e rotas permitem a homologação com o telefone sem registrar payload, chaves ou identidade do contato. Não há comprovação de recepção do vídeo real do telefone até o novo teste.

## Candidato 0.6.20 — assistente de extensão Find Hub

O assistente Windows x64 é compilado separadamente e incluído no Manager em Windows e Docker. Rota administrativa fixa, verificação SHA-256 dos bytes antes do envio, sem URL ou arquivo escolhido pelo cliente HTTP. O instalador não inclui código que coleta cookies, credenciais ou chaves Google; o operador escolhe explicitamente o ZIP autorizado que já possui, verifica a origem e ativa/recarrega no navegador. A instalação de arquivos não equivale a vincular a conta, e o ZIP não é distribuído por esta rota. O serviço próprio permanece em Go e não exige container extra.

### Envio de mídia no teste da instância

O formulário existente mantém validação do destinatário, permissões, instância conectada e ausência de consultas ao histórico. Adiciona imagem, vídeo, áudio de anexo ou nota de voz OGG/Opus, e documento; usa multipart nos endpoints existentes, sem converter arquivo em base64. Limite nativo 20 MiB. Testes cobrem formatos, destino exato, instância autenticada, um único POST de envio, ausência de histórico e as opções de áudio. Nenhum envio real foi feito.

## Candidato 0.6.21 — recepção H.264 sem marcador RTP

Comparação com o receptor Node (H264Depacketizer): timestamp seguinte contíguo encerra um access unit completo, ainda que o marcador RTP esteja ausente. O Go preservava apenas frames com marcador. O novo receptor entrega até dois frames por entrada (anterior e atual) em ordem, rejeita falhas de sequência, FU-A incompleta, agregação inválida e frames antigos; não altera autenticação, políticas SRTP/replay ou roteamento. A telemetria `videoTimestampFrames` conta somente frames efetivamente aceitos pelo pipeline, sem conteúdo.

Fixtures: sequência 65535→0, marcador ausente, dois frames na mesma entrada, perda ou FU-A incompleta sem emissão parcial, agregação truncada, e tráfego SRTP autenticado pela sessão de mídia chegando à fila de vídeo. A captura do smartphone exige nova homologação; não se assume que a ausência de marcador seja a causa do incidente real sem o diagnóstico.

## Candidato 0.6.21 — menus de comunicação opcionais

A interface é um Manager da API. Conversas, Mensagens e Contatos (inclusive o seletor de contato no teste) ficam indisponíveis por padrão. O arquivo local `manager.conf` é criado sem sobrescrever preferências no diretório de dados; somente as chaves previstas, com valores booleanos exatos e a declaração explícita de concordância, habilitam cada recurso. Arquivo ausente, inválido, duplicado, excessivo ou não regular desabilita os três. O runtime não é armazenado em cache; recarregar a página aplica as mudanças. O serviço REST/Graph e a persistência da API permanecem inalterados; isso é uma restrição da interface, não uma revogação de tokens de API. Status públicos pela API e publicação/remoção de status dentro da instância continuam acessíveis, com as mesmas permissões.

Menu lateral: modo compacto no desktop (72 px, símbolo oficial e ícones com rótulos acessíveis), expandido por padrão, persistência local da preferência visual, mobile com abertura independente, barra superior e marca na mesma altura. Teste do estado real do store e estilos/controles declarados; verificação visual real permanece pendente.

O CI 0.6.20 compilou Windows mas o smoke de download do deployer retornou 503. O parser agora aceita o marcador binário GNU sha256sum (*nome), preservando nome exato, hash e autenticação. Teste de manifesto Windows CRLF, nome incorreto e adulteração; confirmar no próximo runner Windows.

## Candidato 0.6.22 — backup portátil e migração de sessões

Backup criptografado por chunks autenticados; fixture real com metadados SQLite, mensagens, arquivos e sessão nativa offline, verificação e recuperação em área isolada com bloqueio de ativação. O controlador HTTP testa o ciclo completo de criação, fechamento/reabertura do servidor sem conexão real, download, upload, verificação e restauração sem sobrescrever a origem. Testes de senha incorreta, adulteração, truncamento, nomes inseguros e proxy não autorizado. Originais S3 externos e configuração DPAPI não são exportados como parte do arquivo.

A migração de sessões usa envelope offline autenticado, verifica chaves, assinaturas, serialização Signal, contadores, identidade e inventário antes de escrever no sqlstore nativo. O exportador Node (ZIP embutido na distribuição Go, executado exclusivamente na cópia Node restaurada) verifica o backup original e escopo; fixtures da biblioteca 0.1.1 aprovadas, PostgreSQL integrado bloqueado por socket local neste ambiente. O importador Go funciona com fixture e CLI real; conversões com perdas críticas ou destino existente são recusadas. Não foi executada reconexão real. O preview de links nativo foi alinhado ao Node: resolução pública restrita, metadados reais, fallback para texto único, sem consultas a hosts privados.


## Candidato 0.6.23 — catálogo e Traccar, templates locais

- Projeção nativa de metadados já decodificados, sem IMEI, e-mails de terceiros ou chaves;
  três flags de acesso exigidas para confirmar propriedade; layout equivalente de catálogo sem posição fictícia.
- Traccar opcional: seis rotas REST nativas, allowlist HTTPS, token dedicado cifrado,
  vínculo idempotente e exclusivamente local ao desvincular. Testes usam servidor fictício.
  Nenhum rastreamento/encaminhamento de posições ou autenticação Google real foi homologado.
- Catálogo e envio de templates locais pelo Manager e webhook de resposta quick_reply nativa
  correlacionado à mensagem de origem. Sem aprovação Meta fictícia nem WhatsApp Flows de múltiplas telas.

- Recepção H.264: reordenação RTP/RTX limitada, expiração de unidades incompletas, recuperação IDR após perda e fila, continuidade por SSRC, orientação SEI quando informada pelo remetente e rotação manual de 90°. Diagnóstico por contadores sem dados de mídia. Não houve chamada real de homologação.
- Transcrição: sem teto temporal arbitrário por padrão, FFmpeg em trechos de 30s para o provedor, spool em disco privado fora do backup e de /tmp, falhas de formato/áudio vazio/recursos distintas. Sete trabalhos de uma instância, três reconhecimentos paralelos e exatamente sete chamadas fictícias; catálogo GET isolado da configuração/worker. Modelo/idioma continuam no Configurador Windows; sem chamadas reais aos provedores.
- Logo expandido 188px proporcional ao asset (height auto), compacto 34px; alinhamento topbar mantido.
- CI 0.6.22: suíte Linux e container aprovadas, Windows falhou no teste de importação por ACL herdada da pasta de fixture. Criação da fixture com DACL privativa, mantendo verificação de segurança.
- Windows: URI SQLite de disco local com autoridade vazia e ACL privada atômica para staging/session; preflight do binário real e testes críticos antes de FFmpeg, com suíte integral depois. Validação do novo pacote Windows ainda pendente.

## Candidato 0.6.24 — Template Studio e miniaplicativos locais

- Editor visual e prévia com variáveis, modelos históricos (100 exatos, 85 aptos a iniciar rascunhos locais, 15 referência sem simulação de envio), versionamento e envio guiado explicitamente confirmado; sem Meta externa. 
- Miniaplicativos por instância desativados por padrão, comando #numérico exato, versões imutáveis, respostas correlacionadas com mensagem e contato, botões/listas nativos, sessão cifrada e transição atômica sem repetição incerta; webhook de ação simbólica.
- Testes de catálogo, contrato REST, isolamento, concorrência e Manager usam fixtures. Renderização real no cliente WhatsApp segue pendente.

## Candidato 0.6.25 — regressões de mídia, transcrição e acabamento do Manager

- Diferença objetiva no driver Node: feedback PLI de vídeo usa bit de perfil (0x91), SR e SDES usam perfil nativo. Vetores obtidos executando as funções JS originais, comparados byte a byte, e testes locais SRTCP/relay. O perfil de feedback de áudio não foi alterado.
- RTX: três regressões reproduzem descarte de primários após retransmissão fora da janela/associação indevida pelo timestamp; reparo restrito à identidade verificada e janela ativa, sem afrouxar autenticação/replay. A homologação com celular real continua necessária.
- OpenAI: normalização de idioma efetivo (portuguese → pt), WAV multipart com MIME correto, classificações de erros de modelo, idioma e formato sem divulgar resposta sensível. Google normaliza código regional. Modelo/chave/configuração originais preservados. Regressões com HTTP local simulado, não inferência real.
- Find Hub: campo e-mail na criação e início de desafio de vínculo; importação apenas de credenciais previamente provisionadas por fluxo legítimo, sem coleta de sessão do navegador e sem extensão falsa. Sem provisionador autorizado, catálogo/posição permanecem indisponíveis. Conta/referência nunca marcadas conectadas por e-mail apenas.
- Backup: lista responsiva, ações por arquivo, assistentes por operação e confirmação visual explícita sem frase digitada; manutenção, senha, checksum e restauração em área isolada preservados.


## Candidato 0.6.26 — portabilidade do catálogo Find Hub

Referência Node develop 9d56d96e3eaaa62e1d98a2d59e411ebc15611122; sincronização, projeção, estados de autorização, avatar privado local e eventos de catálogo persistido conferidos em testes sintéticos. Manager responsivo, navegação e busca iguais ao fluxo de catálogo original, Traccar externo opcional; sem novos contêineres. A autenticação Google pelo navegador e a localização/rastreamento nativos não estão concluídos; ver `FINDHUB-NATIVE-SYNCHRONIZATION.md`. Nenhuma conta ou dispositivo real foi acessado.

O diagnóstico recebido às 04h48 (teste do usuário) registrou 316 pacotes de vídeo autenticados, zero atrasos, zero falhas de autenticação e zero lacunas de sequência, mas nenhum quadro exibido (246 descartes aguardando IDR e 28 unidades danificadas). O driver Node conserva todos os SSRC primários aprendidos; o Go substituía o destino de feedback ao receber outro fluxo. Reproduzido em fixture sintética com dois fluxos e recuperação IDR; agora mantém até oito destinos autenticados, priorizando o fluxo ativo saudável. Contadores de classes NAL, FU incompleto/inconsistente, IDR montado e alvos de feedback ajudam a distinguir causa residual sem armazenar imagem, chave ou identificadores privados. A causa da falta de quadro na chamada real não está confirmada; novo teste com os dois aparelhos é necessário.


## Candidato 0.6.27 — acabamento do Manager

Template Studio com abas Meus modelos/Biblioteca (100 modelos históricos, 85 reutilizáveis e 15 referências), busca, filtros, indicadores, menu compacto, editor e envio com prévia. Miniaplicativos com contexto de instância compacto, contadores, catálogo e sessões lado a lado, editor por etapa, prévia interativa, revisões e estado vazio. Validação Chromium 158 em 1600×1000 e 390×844/850 com API fictícia e bloqueio de tráfego externo; sem overflow horizontal, erros JavaScript ou mensagens reais. Os testes automatizados de visualização podem ser reproduzidos conforme MANAGER-QUALITY.md. Esta versão não adiciona capacidades de autenticação ou localização ao Find Hub.


## Candidato 0.6.28 — regras Find Hub Node

Portados controles de cancelamento de desafio/estado do protocolo, configuração de rastreamento GET/PUT cifrada por instância e política Node de validade de posições, preferência, fingerprints, disponibilidade, backoff, retenção e reconciliação. Testes Go de política e HTTP (incluindo isolamento e CAS) executados com dados fictícios, detector de concorrência, sem coleta Google, sem simulação de posição e sem ativação de scheduler. A API de localização e a emissão de autorização de conta pessoal continuam sem implementação; não constitui paridade integral ou homologação da conta.
