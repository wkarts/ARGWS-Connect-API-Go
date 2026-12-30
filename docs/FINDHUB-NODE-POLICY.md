# Find Hub: regras portadas do Node para Go, sem simular localização

Referência: Node develop 9d56d96e3eaaa62e1d98a2d59e411ebc15611122. O projeto mantém o mesmo contrato REST quando sua execução nativa foi efetivamente implementada. Esta revisão não completa a vinculação Google, o transporte de localização ou o rastreamento em tempo real.

- `GET/PUT /findhub/tracking/settings/{instanceName}`: configurações e valores padrão do Node, validação de intervalos, timeouts, retenção, reconciliação e atualização parcial. Configuração cifrada e isolada por instância, concorrência protegida por compare-and-swap, evento `findhub.tracking.update` após gravação persistida. O cabeçalho `X-Connect-FindHub-Tracking: inactive` identifica que não há execução nativa ativa.
- Política independente: validade de coordenadas, preferência de observações, fingerprint estável, disponibilidade, intervalos/backoff, retenção e maior lacuna de reconciliação, confrontados com casos sintéticos derivados do Node. Não há persistência de observações ou coleta real introduzida por essa política isolada.
- Cancelamento de desafio local e estado do protocolo conforme [controles de conta](FINDHUB-NATIVE-ACCOUNT-CONTROLS.md); não inicia, lê ou manipula a sessão de navegador.

Traccar externo segue opcional. Nenhum serviço externo obrigatório, autenticação real, rastreamento automático ou simulação de posições foi acrescido. O adaptador legado permanece separado; atualizações locais não promovem capacidades nativas indisponíveis. A autorização de localização, o transporte real, o histórico persistido e o mapa alimentado por posições reais continuam pendentes.
