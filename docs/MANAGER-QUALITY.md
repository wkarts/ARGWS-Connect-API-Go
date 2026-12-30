# Qualidade visual e funcional do Manager

As telas de gestão devem usar a mesma hierarquia, densidade, componentes, espaçamentos e estados do Manager. Não basta a compilação TypeScript:

- Verificar conteúdo vazio, realista e texto longo; busca e filtros, menus, confirmação, estado de erro e ações.
- Testar viewport desktop (1600 × 1000) e mobile (390 px de largura), sem rolagem horizontal do documento ou de diálogos; controles de edição e confirmação devem permanecer acessíveis.
- Preservar autenticação e escopo por instância, configurações opt-in, contrato do backend e estados não suportados sem simulá-los.
- Capturas de homologação devem usar dados fictícios; nenhum envio real ou consulta externa.

## Reproduzir os testes visuais

Os testes são opcionais para desenvolvimento e usam Chromium/Playwright instalados pelo responsável pela homologação. Não adicionam navegador ao runtime, nem serviços obrigatórios ao produto ou ao Docker.

1. Em `manager`, execute `npm ci` e `npm run build`.
2. Disponibilize Playwright em Node (ou indique o módulo via `PLAYWRIGHT_MODULE`) e Chromium (ou informe `CHROMIUM_EXECUTABLE`). Não use um perfil pessoal de navegador: os testes usam contextos isolados e servidor HTTP de fixture em loopback.
3. Execute `npm run test:visual`. Os testes bloqueiam solicitações externas, usam respostas sintéticas e gravam screenshots em `MANAGER_VISUAL_OUTPUT` (por padrão: diretório temporário).
4. Inspecione os screenshots e confira a aprovação de todas as interações. O teste local de formulário não comprova envio, recebimento ou renderização real no aplicativo WhatsApp.

O catálogo de templates demonstra 100 modelos, 85 habilitados para reutilização local em rascunho e 15 somente de referência. O teste de miniaplicativos demonstra edição, prévia, versões, consentimento, cancelamento e estados de erro, usando exclusivamente um backend fictício.
