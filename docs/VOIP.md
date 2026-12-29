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
