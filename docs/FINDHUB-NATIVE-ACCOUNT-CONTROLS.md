# Find Hub: compatibilidade de controle local da conta

Referência Node.js develop 9d56d96 (arquivos auditados via GitHub: `findhub-auth-broker.service.ts`, blob 4e72efe2; `findhub-browser-auth.service.ts`, blob ce44a501; `google-play-auth.client.ts`, blob 81e97426). A autenticação original depende de artefatos de uma sessão Google e material de autorização/criptografia específico; não foi identificado ali um grant OAuth documentado, restrito ao aplicativo Connect|API, capaz de autorizar o catálogo e as ações Find Hub sem acesso a esses artefatos.

O [registro oficial de escopos OAuth do Google](https://developers.google.com/identity/protocols/oauth2/scopes) não lista Find Hub, android_device_manager ou spot. A [ajuda oficial Find Hub](https://support.google.com/accounts/answer/6160491) descreve acesso do titular na web/aplicativo e localização criptografada; não fornece uma API pública de vínculo da conta pessoal. A inexistência desses identificadores na documentação consultada não prova que nenhuma interface privada exista, mas não autoriza simular uma concessão OAuth nem tratar login Google comum como autorização Find Hub.

## Operações efetivamente portadas nesta revisão

- `POST /findhub/auth/browser/cancel/{instanceName}`: contrato de prova de sessão e resposta CANCELLED idêntico ao esquema Node (nome histórico da rota); o Go cancela exclusivamente um desafio nativo local pendente, de uso único. Administrador, HTTPS ou loopback direto, prova válida, escopo de instância e atualização atômica obrigatórios. Rejeita replay e prova de outra instância; não cancela/apaga conta anteriormente vinculada nem aciona Google.
- `GET /findhub/protocol/state/{instanceName}`: diagnóstico JSON de estado sanitizado com os campos comuns do Node (auth, e2ee, push, connected) e estado real do catálogo nativo. Não expõe identificadores de conta, credenciais, material criptográfico, nem afirma que existe conexão de push/location quando só o catálogo foi autorizado.

O fluxo de criação, catálogo com autorização legitimamente fornecida, controle de renovação, avatar local e Traccar REST existente continuam separados. Não há cópia de cookies, sessão de navegador, chaves, senhas, token de sessão, extensão de captura, concessão de dados de localização ou novo requisito de runtime Node.

Testes de HTTP reais contra servidor Go com provider sintético: cancelamento, rejeição de escopo/replay, preservação de conta anterior, impossibilidade de importar desafio cancelado e diagnóstico verídico. Nenhuma consulta à conta Google ou dispositivo real.
