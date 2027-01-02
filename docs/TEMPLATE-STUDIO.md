# Template Studio — catálogo local de modelos

O editor da instância mantém as rotas REST /localTemplate/create, /edit,
 /find, /delete e /message/sendTemplate, usando o nome e idioma do modelo e
a versão otimista retornada pelo servidor. A mesma definição resulta na
compatibilidade Cloud interna. Não há integração Meta externa.

O Studio oferece editor visual, cabeçalho texto/imagem/vídeo/documento, corpo,
rodapé, amostras por variável, botões, autenticação de copiar código,
validação, prévia local, duplicação, catálogo/versionamento e arquivamento.
As amostras são mantidas somente no estado visual, nunca são enviadas ao
salvar. Um modelo não é enviado automaticamente. Ao selecionar envio,
o Studio solicita destinatário e os parâmetros de corpo, botão e mídia.
A prévia não faz fetch de mídia nem dos URLs dos botões. O operador confirma
explicitamente uma única solicitação de envio real; a resposta só confirma
aceitação do provedor, não leitura ou entrega. A edição JSON avançada
permanece opcional para o contrato REST original.

Cabeçalhos de texto/rodapés são fixos, iguais à referência Node 4610f24;
variáveis do corpo usam posições consecutivas. Identificadores rápidos,
código de cópia, complemento de URL e mídia são preenchidos no envio.
OTP COPY_CODE exige código alfanumérico informado pelo emissor; a validade
é informativa, não gestão ou verificação de credencial. A API valida novamente.

A Biblioteca traz os exatos 100 presets pt_BR do pacote histórico
ARGWS-Connect-WhatsApp-Meta-Templates-COMPLETO-2026-09-12:
40 marketing, 57 utilidade e 3 autenticação. 85 usam famílias aptas
a iniciar rascunho no runtime local (62 texto, 17 mídia, 4 cupom de cópia,
1 resposta rápida e 1 OTP copiar); o operador configura os detalhes de mídia,
botões e variáveis antes de salvar. As outras 15 são exibidas como referência
sem opção de criar/enviar. A classificação do preset é apenas referência
de uso; o catálogo local preserva a categoria contratual OPENING ou
AUTHENTICATION, sem simular classificação/aprovação oficial.

O catálogo histórico inclui 25 registros de capacidade, 20 famílias,
15 tipos de botão, os formatos auxiliares descritos e 20 exemplos
de definição encontrados nos diretórios meta-create/argws-normalized do
arquivo original. Cada capacidade do Studio informa suporte local ou
somente referência. LOCATION como cabeçalho, FLOW oficial, ofertas com
prazo nativo, catálogo de produto, SPM/MPM, carrosséis, ONE_TAP/ZERO_TAP,
CALL_PERMISSION_REQUEST, VOICE_CALL específico oficial, ordem e checkout
não são automaticamente disponibilizados como modelos enviáveis.
Ações de telefone do Studio são PHONE_NUMBER. Status, quality, TTL/pacing
e outros mecanismos oficiais não recebem aprovação ou valores fictícios.
A confirmação visual não realiza envio de dados de exemplo sem consentimento;
o teste automatizado usa somente transporte fictício.

Validação: npm test inclui o teste do compilador visual e biblioteca;
TestTemplateStudioGuidedDeliveryContract verifica os parâmetros montados
contra o compilador REST real e transporte fictício, inclusive mídia
local e respostas, versão obsoleta e identificadores duplicados.
