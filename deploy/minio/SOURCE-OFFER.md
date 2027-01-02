# MinIO Community — distribuição de infraestrutura Connect API Go

MinIO Server e MinIO Client (mc) são obras MinIO, Inc., distribuídas sob GNU AGPL v3 (ou posterior nos cabeçalhos aplicáveis). Não há alteração do código upstream nem atribuição de autoria ao Connect API Go. A imagem própria é construção derivada, **não** espelho OCI oficial byte a byte.

O último release oficial recomendado do Server é `RELEASE.2025-10-15T17-29-55Z` (correção de segurança de privilégio de sessão/STS; commit `9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a`). O release não fornece imagem/binário novo e instrui construir a partir da fonte. O repositório oficial foi arquivado; **não há promessa de manutenção corrente ou ausência de novas vulnerabilidades**. O Client `RELEASE.2025-08-13T08-35-41Z` (commit `7394ce0dd2a80935aded936b09fa12cbb3cb8096`) é o binário oficial assinado, SHA256 e minisign verificados por arquitetura. Não usamos imagens antigas vulneráveis; a aprovação da distribuição depende de build, testes e verificação de vulnerabilidades, sem ocultar as limitações de manutenção.

A fonte correspondente acompanha a imagem em `/usr/share/minio-source/minio/corresponding-source.tar.gz` e `/usr/share/minio-source/mc/corresponding-source.tar.gz`, incluindo o código upstream, dependências vendorizadas, LICENSE/CREDITS, inventário de módulos e receita da distribuição em `recipe/`. Qualquer destinatário pode extrair os arquivos diretamente da imagem sem credenciais ou pedido adicional após obter a imagem, por exemplo:

```sh
id=$(docker create ghcr.io/wkarts/argws-connect-api-go-minio:RELEASE.2025-10-15T17-29-55Z-wkarts.1)
docker cp "$id:/usr/share/minio-source" ./minio-source
docker rm "$id"
```

Fontes exatas oficiais: https://github.com/minio/minio/tree/9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a e https://github.com/minio/mc/tree/7394ce0dd2a80935aded936b09fa12cbb3cb8096. O arquivo build-lock.json registra hashes de fonte, binário, assinatura e bases OCI. A receita inclui o build reproduzível e os direitos de cópia, estudo, modificação e redistribuição nos termos das licenças preservadas.

O stack local não publica as portas do MinIO; o bucket é privado, o usuário dedicado tem somente leitura/escrita no prefixo do Connect API e nenhum acesso administrativo, o operador deve manter backup dos volumes e revisar atualizações de segurança antes de implantar.
