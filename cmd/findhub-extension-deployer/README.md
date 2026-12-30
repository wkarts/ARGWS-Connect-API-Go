# Connect|API — auxiliar de instalação Find Hub (Windows x64)

Este executável prepara, localmente, um ZIP existente que o próprio usuário
seleciona e confirma. Não possui extensão embutida, não baixa extensão, não
executa scripts do ZIP e não acessa o navegador, conta Google, senhas, chaves
privadas, cookies ou armazenamento de sessão.

1. Execute **sem elevação de administrador**.
2. Selecione somente o ZIP obtido de uma fonte que você reconhece e confia.
3. Confira a versão, o ID público e o SHA-256 exibidos. O ID estável
   `dcnejnlafhanlldafkijledmonimkgng` (chave pública MV3) e o hash não
   substituem a verificação de origem/assinatura do conteúdo.
4. Autorize a preparação. O alvo é a pasta local conhecida do usuário
   `ARGWS\ConnectFindHubAuth\extension` em LocalAppData. Substituições precisam de
   confirmação e preservam a pasta antiga como `extension.backup-*`.
5. Abra a pasta e, se desejar, o gerenciador de extensões do Chrome ou Edge.
   Ative manualmente o modo desenvolvedor se permitido pelas suas políticas,
   selecione **Carregar sem compactação** e a pasta preparada. Para uma extensão
   já carregada dessa pasta, use **Recarregar** manualmente.

O auxílio não altera políticas, perfis, flags ou configurações do navegador.
A preparação de arquivos não confirma vínculo de conta Google ou funcionamento
do Find Hub. Nenhum dispositivo será localizado pelo executável.

Build a partir da raiz do repositório:

```sh
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H windowsgui" -o Connect-FindHub-Auth-Deploy.exe ./cmd/findhub-extension-deployer
```

Os testes em `internal/extensiondeploy` usam ZIPs fictícios com a chave
**pública** da identidade estável para verificar limites, traversal, duplicação
de caminhos, links e preservação de backups; nenhuma extensão real é ativada.
