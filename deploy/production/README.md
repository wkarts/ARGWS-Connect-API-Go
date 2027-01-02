# Connect API Go — canal production

Imagem oficial: `ghcr.io/wkarts/argws-connect-api-go:latest`. Este canal é independente dos volumes de outras instalações. Para rollback, defina `CONNECT_IMAGE` com tag de release ou digest verificado e preserve o backup de `./data` e do banco escolhido. Não use o diretório de um stack Node ou outro canal.

## Implantar

1. Copie `.env.example` para `.env` e restrinja permissões (`chmod 600 .env`).
2. Gere chave administrativa com `openssl rand -hex 32`. Ajuste `SERVER_URL` para a URL HTTPS do proxy. A porta do app é a única publicada e inicia em `127.0.0.1:8080`; use `CONNECT_BIND=0.0.0.0` somente se o acesso direto estiver autorizado e protegido.
3. Para uma instalação nova, prepare `./data`: `sudo install -d -m 700 -o 10001 -g 10001 data`. Não altere permissões/dados de instalação existente sem backup.
4. SQLite é padrão: `bash deploy.sh sqlite`. Não há Redis, banco nem RabbitMQ obrigatórios.
5. Para PostgreSQL local, gere `POSTGRES_PASSWORD` com `openssl rand -hex 32`, salve no .env e execute `bash deploy.sh postgres`.
6. Para MySQL 8.4 local, gere dois valores hex diferentes para `MYSQL_PASSWORD` e `MYSQL_ROOT_PASSWORD` e execute `bash deploy.sh mysql`. Não combine PostgreSQL e MySQL.
7. Para RabbitMQ local, gere `RABBITMQ_PASSWORD` e acrescente `rabbitmq` ao comando escolhido (ex.: `bash deploy.sh sqlite rabbitmq`). Configure a integração por instância no Manager. O overlay habilita declare automático de exchange/queue para o broker dedicado; desative `RABBITMQ_LOCAL_AUTO_DECLARE` quando a topologia for administrada externamente.

Em Dockge/Portainer, use o arquivo base `compose.yaml` e os overlays explicitamente escolhidos, com perfil correspondente: `docker compose -f compose.yaml -f compose.postgres.yaml --profile postgres up -d --wait`. Aplique os mesmos requisitos de senha forte. Não cole config resolvida que contenha chaves.

As conexões locais dos overlays usam redes Docker internas, portas de banco/broker NÃO são publicadas, e as contas do app não são root. PG/MySQL armazenam metadados da aplicação; sessão WhatsMeow e chave local continuam em `./data`. O banco não pode ser trocado por simples alteração de .env: use a migração explícita/backup já oferecida pelo app. Para banco/broker externo, use o arquivo base, parâmetros `DATABASE_PROVIDER`, `DATABASE_CONNECTION_URI`, `DATABASE_SCHEMA`, `RABBITMQ_ENABLED`, `RABBITMQ_URI` e TLS apropriado. O perfil local utiliza conexão sem TLS apenas na rede interna.

## Imagens de infraestrutura

- PostgreSQL 17.6: `ghcr.io/wkarts/argws-connect-api-go-postgres:17.6`
- MySQL 8.4.9: `ghcr.io/wkarts/argws-connect-api-go-mysql:8.4.9`
- RabbitMQ 4.2.0 management: `ghcr.io/wkarts/argws-connect-api-go-rabbitmq:4.2.0-management`
- Redis 7.4.8 alpine: `ghcr.io/wkarts/argws-connect-api-go-redis:7.4.8-alpine` é somente espelho disponível para futura integração. O Go não implementa Redis como dependência operacional, então nenhum serviço Redis é iniciado.

As tags acima são canônicas e o alias `latest` de cada espelho aponta para o mesmo digest revisado. A publicação ocorre somente no CI de push aprovado em main; uma PR apenas valida manifestos e Compose, não cria imagens. Até a primeira publicação e liberação de visibilidade pública GHCR, overlays locais podem estar indisponíveis; verifique o resultado do CI e a visibilidade de cada pacote. Os arquivos .env e volumes nunca são empacotados.
