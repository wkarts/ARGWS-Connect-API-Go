# Implantação Connect API Go

- [develop](develop/): imagem `ghcr.io/wkarts/argws-connect-api-go:develop`.
- [production](production/): imagem `ghcr.io/wkarts/argws-connect-api-go:latest`.
- O diretório raiz continua compatível com implantações existentes que fixam CONNECT_IMAGE em uma release exata.
- Cada release nova inclui os dois ZIPs de canal, seus SHA-256 e inventário de digests oficiais. Os volumes são locais a cada pasta. Nunca altere diretamente um provedor existente sem backup/migração.

## Promoção
Um push de develop que termina CI e publicação de pré-release com sucesso propõe uma única PR develop → main. A automação confere repositório, refs, árvore resultante de merge e usa uma trava de concorrência. Se a árvore do merge divergir da árvore validada, não cria uma proposta enganosa: é necessária validação convencional. A PR existente evolui naturalmente quando develop muda; somente o bloco demarcado da PR pertencente ao bot é atualizado. Nenhuma PR é mesclada automaticamente.
  
PR develop → main usa prova do CI de push exato, mesma árvore e sucesso; se a prova faltar, falhar ou as árvores divergirem, executa CI tradicional na árvore real da PR, sem publicar. PR criada por GITHUB_TOKEN pode não desencadear outro workflow por regra GitHub; o corpo registra a prova do push já concluído. Se base/head mudarem, aguarde prova nova antes de decidir merge. Não houve alteração nas permissões do repositório. Caso criação seja negada, revise Settings → Actions → General → Workflow permissions → Allow GitHub Actions to create and approve pull requests. Não é necessário PAT ou segredo adicional.
