# Motor VoIP nativo em Go

## Objetivo
Reimplementar em Go o driver de vídeo e a infraestrutura Voice/Video da Connect API original em `src/api/integrations/channel/whatsapp/voip/engine` (referência 4610f24de9156cb551bff8f6fd6ec6c92ce47df4). WhatsMeow conserva a sessão e a sinalização; o Go controla mídia e o ciclo de vida. Sem Node.js, servidor externo, fallback de provider ou chamada simulada.

## Incremento atual
- RTP v2, RTCP compound e feedback PLI/FIR; H.264 RFC 6184 e empacotamento específico SPS/PPS/IDR; receiver limitado e rejeição de acessos incompletos por perda.
- SRTP/SRTCP AES-CM/HMAC-SHA1, derivação por dispositivo, replay por SSRC, rollover e autenticação antes de feedback, sem reuso de índice. Vetores RFC3711 e RFC5769.
- STUN com integridade e fingerprint, IDs de transação e inscrições SSRC, transporte UDP e SCTP sobre WebRTC/DTLS com certificado fixado. Pion é biblioteca Go integrada, não serviço.
- Construção de stanzas offer/accept/preaccept/terminate/reject/mute respeitando destinatário e criador; estado só fica ativo depois de mídia autenticada.
- Adapter interno usa a sessão WhatsMeow existente para encrypt/decrypt de chave de chamada por dispositivo. Não expõe nó bruto, chave privada ou plaintext de terceiros à API.
- Driver de áudio encapsulado em `internal/voip/audio`: PCM 16 kHz mono, frames de 60 ms, fila limitada, DTX, PLC e codec SMPL/MLow nativo ligado estaticamente do fonte com SHA-256 verificado; build sem codec retorna erro explícito (não substitui por Opus comum).
- Três rotas de compatibilidade adicionais: generateMessageTag (identificador de requisição nativo), getAuthState (me/account públicos com Buffer JSON, sem segredos), assertSessions (prekeys nativas; sem forçar reset). Autenticação por instância existente.

## Pendências necessárias para chamadas reais
1. Parser de ack/relay e seleção de endpoints autenticados (token e PID, SDP e FNA); registro e keepalive de relay, coordenação multi-dispositivo e latência.
2. Integrar eventos WhatsMeow offer/preaccept/accept/relaylatency/transport/terminate/reject ao gerenciador de chamadas, processamento de chaves e mídia; controle de fila, finalização, timeout, mute/hold.
3. Integrar driver de áudio MLow, feed e playout ao relógio RTP, H.264 RTX/subscrições/feedback; bridge PCM/H264 binário com tickets efêmeros autenticados e validação da instância; manter Manager original.
4. Testes integrais isolados, controle de credenciais e homologação com duas contas/dispositivos reais explicitamente autorizados. Sem testes reais executados até aqui.

As seis rotas de mídia continuam 501 até integração completa; `capabilities` segue sinalização/reject somente, não declara áudio/vídeo disponíveis. Nenhum ticket falso. Os testes de SDP, estado, vetores criptográficos, H.264, UDP loopback e ICE/DTLS/SCTP em rede virtual são evidências de componentes, não de interoperabilidade com relay real do WhatsApp.

### Correlação nativa da oferta e eventos (incremento de integração)

O adaptador registra o identificador da stanza **antes** de transmitir uma oferta pela conexão WhatsMeow já autenticada. Um gate por instância/geração mantém até oito waiters nativos, sem cancelar/fechar canais de callback em concorrência com o leitor da biblioteca. Timeout ou falha no write classifica a oferta como incerta e não faz replay; uma resposta tardia é drenada em privado e não transforma o resultado já devolvido em sucesso. A capacidade somente volta após o callback ou término da conexão/geração. A configuração de relay só fica disponível após ACK correlacionado, classe/tipo corretos e validação dos candidatos. Nenhuma credencial ou nó bruto é devolvido pela API.

O tracker interno de chamada usa o call ID, criador e dispositivo exato realmente presente no envelope criptografado da oferta; o alias PN/LID precisa estar previamente mapeado pela sessão nativa e não é deduzido de um atributo recebido. Preaccept não confirma atendimento. Accept correlacionado seleciona um único dispositivo e aguarda o ACK; transport/relaylatency não significam mídia ativa. Eventos de outro dispositivo/conta ou grupo não tomam posse da chamada individual. A mídia só pode mudar para Active após evidência autenticada em outra etapa. Ofertas recebidas têm tamanho/profundidade limitados e são retidas apenas no tracker privado, sem decriptar ratchet automaticamente; política existente rejectCall permanece.

Fixtures locais testam ordem de registro/envio, ACK incorreto, timeout e ACK tardio, vaga limitada, ausência de retry, múltiplos dispositivos, aliases e rejeição de grupo. Ainda não há handshake de chamadas reais, tickets de voz/vídeo nem API de chamada operacional; as rotas 501 permanecem até integração e validação real do driver. Não se inicia nenhuma chamada por construir o servidor ou receber evento.

### Registro e manutenção da conexão de relay SCTP

O registro nativo implementa as variantes de Binding e Allocate documentadas no driver Zapo original: ufrag real do Pion, token, subscrições SSRC/PID, prioridade e tie-breaker, HMAC SHA-1 e fingerprint quando previstos, e o endereço anunciado IPv4. A versão sem MESSAGE-INTEGRITY é enviada exclusivamente pelo canal DTLS com certificado fixado, nunca tratada como prova autenticada. As respostas exigem transação pendente e tipo correto; um MAC inválido nunca é aceito como resposta sem assinatura. O identificador de roteamento estável é latched apenas após resposta autenticada. Os controles são separados dos pacotes RTP/SRTCP; PING/PONG correlacionados, registro limitado, atualização de SSRC e cancelamento encerram o relay sem deixar processo externo. Nenhuma resposta de registro ou pong, por si só, implica chamada ativa.

A fixture local comprova os quatro formatos previstos, HMAC/identidade/transação, rejeição de respostas não autenticadas como prova de mídia, demultiplexação e encerramento. O caminho SCTP está preparado para o driver de mídia; FNA/UDP, endereço XOR IPv6 e integração dos codecs/rotas de chamadas ainda requerem implementação/homologação. Não houve chamadas reais nem tráfego para endpoints de terceiros durante os testes.
