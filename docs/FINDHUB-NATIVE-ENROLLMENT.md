# Google Find Hub — autorização do catálogo nativo Go

A criação de uma instância Find Hub exige apenas nome local e, na interface do catálogo nativo, o e-mail da conta Google. Esse e-mail é armazenado cifrado como intenção de vínculo; não implica autenticação, localização nem acesso ao catálogo. Não é necessário instalar um ZIP de extensão ou um container Node.js.

## Fluxo de vínculo

1. Abra o gerenciador por HTTPS de mesma origem da API ou acesso direto pelo endereço de loopback local seguro. Uma implantação com proxy TLS externo ainda precisa cumprir a verificação do backend, que não confia em cabeçalhos encaminhados para liberar credenciais.
2. Na instância Find Hub, clique em **Iniciar vinculação**. O backend exige administrador e gera um desafio de uso único, com validade de 10 minutos. O estado da conta informa se há desafio pendente, sem divulgar o segredo.
3. Se já possui o Android ID decimal e a credencial de conta AAS **provisionados por um fluxo autorizado para a sua própria conta**, informe-os nos campos protegidos; confirme a autorização. O gerenciador não solicita senha Google, cookies, códigos de recuperação, credenciais OAuth comuns, chaves de navegador ou do cofre.
4. Clique em **Verificar e vincular conta**. O servidor verifica o catálogo com o Google. Os campos, a confirmação e a prova de uso único são descartados no navegador antes do envio; não são armazenados em Web Storage, URL ou logs. O backend mantém somente o desafio hash e as credenciais aceitas cifradas. Se o resultado for incerto, atualize o estado: não há reenvio automático.
5. Apenas a resposta de catálogo confirmado permite sincronizar os dispositivos. Mesmo nessa situação, o modo nativo não adquire posições, inicia rastreamento, toca som nem simula conexão Google em tempo real.

A criação e leitura de status são separadas do acesso à conta. O login em https://android.com/find é o acesso oficial do Google e não transfere autorização à Connect|API. Não encontramos uma interface pública documentada para emitir AAS de uma conta pessoal pelo OAuth comum: a documentação oficial explica o acesso web/aplicativo pelo titular (https://support.google.com/accounts/answer/6160491), e a documentação de parceiros descreve integração de acessórios certificados, não uma API para vincular contas pessoais (https://developers.google.com/nearby/fast-pair/landing-page-find-hub). Por isso, **se você não dispõe de credencial previamente provisionada de forma autorizada, o vínculo nativo ainda não pode ser concluído**. Nenhuma captura de sessão do navegador, desbloqueio ou simulação de autorização foi adicionada.

Testes de interface e backend usam somente credenciais e catálogo sintéticos; não comprovam compatibilidade de uma conta Google real.
