# Transcrição de gravações longas

A transcrição local normaliza áudio em PCM mono 16 kHz com FFmpeg. A inferência continua exclusivamente no provedor OpenAI ou Google configurado. Cada trecho de 30 segundos é enviado em ordem, com WAV de aproximadamente 960 kB, e o resultado é composto em um único trabalho. Cancelamento interrompe a fila; não há reenvio automático de uma solicitação de resultado incerto.

Não há limite padrão de uma hora nem prazo total fixo de 15 minutos para transcrição. O tempo de processamento depende do áudio e do provedor. A gravação do Manager apresenta o tamanho acumulado e respeita apenas a capacidade da instalação e uma política explícita de duração, quando configurada. O ditado, um recurso de captura curta, conserva o padrão de 60 segundos e o prazo próprio.

## Capacidades da instalação

As capacidades locais não são o limite por solicitação definido pelo provedor remoto. Elas são configuráveis no Configurador Windows ou no ambiente Docker:

| Variável | Padrão | Finalidade |
| --- | ---: | --- |
| TRANSCRIPTION_MAX_AUDIO_BYTES | 52428800 (50 MiB) | Tamanho do arquivo de origem armazenado na fila/banco. Aceita até 250 MiB nesta arquitetura atual. |
| TRANSCRIPTION_MAX_DECODED_BYTES | 1073741824 (1 GiB) | Espaço reservado ao PCM temporário de cada trabalho. Pode ser ampliado até 16 GiB conforme o espaço em disco. |
| TRANSCRIPTION_MAX_DURATION_SECONDS | 0 | Política opcional de duração; zero significa sem teto temporal. |
| TRANSCRIPTION_NORMALIZE_TIMEOUT_SECONDS | 600 | Prazo para finalizar a decodificação; configurável até 3600 s. |

O PCM temporário é gravado no diretório privado `.speech-pcm` dentro do DATA_DIR, não em `/tmp` (tmpfs de 160 MiB no Docker). Os arquivos são liberados ao fechar; no reinício, a aplicação recupera somente os próprios arquivos regulares reconhecidos. O diretório não é incluído no backup portátil. Use volume de dados local com espaço suficiente e criptografia em repouso quando necessário.

Não há limite fixo de 50 trabalhos ou 5 por instância. O escalonador inicia vários trabalhos em paralelo (2–8 automaticamente, conforme CPU; `SPEECH_MAX_CONCURRENT_JOBS` pode definir 1–32 workers). A capacidade pendente é medida em bytes, não quantidade de chamadas. `SPEECH_MAX_PENDING_AUDIO_BYTES` (1250 MiB), `SPEECH_MAX_STORED_AUDIO_BYTES` (2 GiB) e `SPEECH_MAX_ACTIVE_AUDIO_BYTES` (512 MiB) são parâmetros ajustáveis da instalação. A memória em uso inclui decodificação, HTTP e leitura das fontes; reserve também espaço temporário para cada worker. Um 429 do provedor interrompe o início de novos trabalhos por um intervalo curto, sem reenviar automaticamente uma requisição incerta.

As cotas globais de armazenamento e trabalhos pendentes continuam protegendo a instalação; um arquivo não é descartado ou truncado para caber no provedor. O Manager recebe as capacidades efetivas no estado do serviço. O catálogo de modelos/idiomas é configurado no aplicativo Windows; no Manager, o painel Voz apenas mostra o estado.

## Diagnóstico

* EMPTY_AUDIO: a origem está vazia ou não produziu amostras.
* INVALID_AUDIO: não foi possível decodificar uma faixa de áudio íntegra.
* AUDIO_DECODED_LIMIT: a área temporária configurada para PCM é insuficiente.
* AUDIO_TEMP_STORAGE: falha ao escrever/ler área temporária.
* AUDIO_DURATION_LIMIT: somente quando existe política explícita de duração ou se trata do ditado.
* AUDIO_NORMALIZATION_TIMEOUT: prazo de decodificação esgotado.

Os diagnósticos não expõem conteúdo de áudio, transcrição, tokens, credenciais ou nomes de arquivos. Testes sintéticos incluem WAV vazio, WebM/Opus, Ogg e um FLAC de 5401 segundos (PCM superior a 160 MiB) com 181 chamadas simuladas ao reconhecedor; não enviam qualquer áudio ao provedor.
