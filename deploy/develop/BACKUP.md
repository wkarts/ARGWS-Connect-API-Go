# Backup e restauração do Connect API Go Docker (PostgreSQL + WhatsMeow + MinIO)

O canal Docker autocontido tem uma rotina de manutenção própria, incluída nos ZIPs develop/production. Ela não usa o `.connectbak` antigo, que preserva o formato Windows/SQLite e continua sujeito ao contrato anterior. O Manager e a CLI de backup portátil recusam auth PostgreSQL, orientando esta rotina; não ganham acesso ao socket Docker nem permissões de host.

## Escopo e requisitos

- Host Linux com Docker Compose v2, Python 3 (3.10+) e GnuPG 2.4 compatível, execução pelo administrador local. Use o arquivo Compose canônico do mesmo canal, sem overrides, uma única instalação, PostgreSQL/MinIO/RabbitMQ locais e `.env` com modo 600. A ferramenta compara a configuração resolvida com os containers existentes e recusa divergências.
- Pare entradas, clientes, webhooks e **todas** as réplicas do aplicativo de forma ordenada. Não use kill -9. O aplicativo precisa estar parado antes de criar o backup; a ferramenta deixa-o parado, inclusive se falhar. Não opere outra estação/container sobre o mesmo banco/bucket. A rede interna é verificada e o lock da instalação é mantido na captura.
- A ferramenta inclui: `pg_dump -Fc` lógico do banco inteiro (metadados, schema compartilhado WhatsMeow, JIDs, tokens cifrados, Signal, outbox, media_jobs etc.), `./data` completo (token.key, markers, registros e configurações), `.env` e Compose, e snapshot frio de todo `./minio` incluindo metadados/bucket/IAM. Além do SHA-256/tamanho de cada arquivo do pacote, calcula SHA-256 de cada objeto vigente no bucket e digest das linhas de todas as tabelas dos dois schemas. Não registra objetos/chaves/tokens em logs.
- RabbitMQ é infraestrutura de transporte: filas de wake, cache e broker não compõem a fonte de verdade de SQL/media jobs. Aquelas mensagens de eventos externos que já foram entregues ao broker mas ainda não consumidas **não** são preservadas por esta rotina; a ferramenta recusa backup se houver mensagens prontas/não confirmadas em filas que não sejam wake de mídia; drene consumidores/filas externas conforme seu contrato antes do backup. O restore cria broker vazio conforme Compose. Não há replay automático de efeitos externos.
- Imagens exatas são registradas com ID/digests. Mantenha essas revisões disponíveis no host de destino; a ferramenta recusa tags apontando outra imagem e não faz pull automático; se mudou, recupere a mesma imagem por digest/transferência OCI autorizada. O volume MinIO é snapshot físico frio, restaurado **somente na mesma revisão/arquitetura**; no PostgreSQL usa dump lógico. Não copia PGDATA ativo.
- Externos PostgreSQL/S3, instalações legadas SQLite/Baileys ou mais de um deployment no banco exigem estratégia específica; não são exportados silenciosamente. Migração de sessão SQLite para PG não é incluída nesta entrega.
- O arquivo `.connectstack.gpg` contém credenciais e dados pessoais. Restaure apenas arquivos de backup da sua própria instalação confiável, nunca arquivos recebidos de terceiros. GPG cifra AES-256 com integridade autenticada (MDC), senha longa, distinta e fornecida por prompt sem eco; guarde-a separada. Programa não persiste a senha. Use destino privado, preferencialmente disco criptografado, off-site, espaço suficiente para várias cópias (dump/tars temporários e criptografados), e política de retenção própria. Staging temporário é protegido e removido no fim, não há promessa de apagar resíduos físicos em SSD. Nunca publique o backup.

## Criar e verificar

No diretório canônico do canal (.env, compose.yaml, backup-stack.py e validate-config.py), identifique o projeto Compose exato. Exemplo ilustrativo:

```bash
umask 077
docker compose -p connect-go stop -t 120 connect-api
sudo python3 backup-stack.py create --root "$PWD" --project connect-go \
  --archive /mnt/backup-privado/connect-20270102.connectstack.gpg --confirm SOURCE-STOPPED
sudo python3 backup-stack.py verify \
  --archive /mnt/backup-privado/connect-20270102.connectstack.gpg
```

O destino do arquivo deve ser inexistente e fora da instalação. O arquivo final só aparece quando pacote completo e cifrado está pronto. Se houver falha, não use resultado parcial. MinIO é reiniciado após snapshot; o app não. Verificação autentica e compara SHA-256/tamanho/estrutura; somente restauração isolada comprova o conteúdo operacional.

## Restauração e ativação separadas

Em host isolado com as imagens originais disponíveis, execute a ferramenta da mesma revisão/canal:

```bash
sudo python3 backup-stack.py restore \
  --archive /mnt/backup-privado/connect-20270102.connectstack.gpg \
  --target /srv/connect-restored --project connect-restored --confirm NEW-ISOLATED
```

O alvo deve **não existir** e o projeto Docker ser novo. O comando autentica e verifica antes de criar o alvo; recompõe a configuração a partir do template confiável, preserva o .env original em `source.env` e Compose em `source.compose.yaml`; reconstitui os volumes, restaura PostgreSQL vazio em uma transação, abre somente a camada de armazenamento para validar identidade/markers/token keys/bindings WhatsMeow e digest SQL, lê e compara todos os objetos MinIO, verifica o bucket privado/app principal, depois para infra. O app não inicia, não publica portas, não tem rede externa e AUTO_CONNECT=false durante validação. Não faz login real, não renova sessões nem gera QR. Em falha, marcador `RESTORE-INCOMPLETE`, infraestrutura interrompida, origem intacta; não reutilize aquele alvo, investigue e execute novo restore em outro diretório.

Somente após `RESTAURACAO_ISOLADA_VERIFICADA` e `RESTORE-VERIFIED`, com a origem **definitivamente parada** (incluindo outros hosts com as mesmas credenciais), confira caminhos de proxy, versão e serviços. Para cutover explícito na instalação nova:

```bash
cd /srv/connect-restored
sudo test -f RESTORE-VERIFIED
sudo test ! -e RESTORE-INCOMPLETE
# Antes destes comandos, confirme que origem não pode reiniciar nem reconectar.
sudo cp source.env .env
sudo chmod 600 .env
sudo cp source.compose.yaml compose.yaml
sudo docker compose -p connect-restored up -d --no-build --pull never --wait
```

Verifique acesso por HTTPS, instâncias e mídias. Só após validar o cutover, mova `RESTORE-VERIFIED` para `RESTORE-ACTIVATED` (`sudo mv RESTORE-VERIFIED RESTORE-ACTIVATED`) para liberar o deploy normal. Só então ajuste proxy/DNS para o novo host, conforme seu ambiente. Não execute `deploy.sh` automaticamente no destino antes do cutover, pois poderia puxar imagens mais novas; o marcador permanece como evidência. Em crise, desligue completamente o destino **antes** de reativar a origem; se o destino já recebeu tráfego, reconcilie dados e efeitos externos, pois reversão simples perderia dados posteriores ao backup. Não execute ambos. Não há rollback destrutivo nem restore sobre volumes existentes.

## Testes

O CI usa PostgreSQL/MinIO/RabbitMQ descartáveis, duas instâncias WhatsMeow com JIDs sintéticos distintos, chaves Signal sintéticas, media_jobs, media_objects e outbox, objetos privados. A fixture usa backup/verify/restore reais, verifica os hashes e reabre as duas credenciais sem QR, depois exclui uma instância no alvo e comprova que a outra e a origem permanecem. Arquivo adulterado, senha incorreta, caminhos perigosos e destino existente são recusados. Não usa clientes reais; homologação de produção continua a cargo do operador.
