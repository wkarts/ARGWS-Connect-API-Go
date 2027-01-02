# Connect API Go — production

Um único `compose.yaml`: aplicação `ghcr.io/wkarts/argws-connect-api-go:latest`, PostgreSQL (metadados e sessão WhatsMeow), RabbitMQ e MinIO privado. Cache local Go, sem Redis/MySQL nesses canais.

**Para instalações novas.** Não substitua o .env de instalações existentes nem converta sessão automaticamente. Leia [PostgreSQL, backup e migração](../../docs/DOCKER-POSTGRES-AUTH.md) (DOCKER-POSTGRES-AUTH.md também incluído no ZIP) antes de ativar.

1. Copie .env.example para .env; `chmod 600 .env`. Gere **cinco valores distintos** `openssl rand -hex 32`: AUTHENTICATION_API_KEY, POSTGRES_PASSWORD, RABBITMQ_PASSWORD, MINIO_ROOT_PASSWORD e MINIO_APP_PASSWORD. Ajuste SERVER_URL ao HTTPS do seu proxy.
2. Crie somente um DATA_DIR novo: `sudo install -d -m 700 -o 10001 -g 10001 data`.
3. Execute `bash deploy.sh`. Valida perfil, credenciais sem imprimi-las, inicializa bucket privado, aguarda serviços. Publica apenas a porta HTTP da aplicação em 127.0.0.1:8080 no padrão.
4. Em Dockge/Portainer, use somente este compose e o .env; mantenha COMPOSE_PROFILES=postgres,minio,rabbitmq. Configuração PostgreSQL externa é possível com URI/schema próprios e auth PostgreSQL obrigatória. Se desativar RabbitMQ/MinIO, ajuste os campos de acordo com os comentários de .env.example; PostgreSQL fica obrigatório.
5. RabbitMQ habilitado globalmente, publicações de eventos por instância continuam opt-in. Para mídia, notificações de fila RabbitMQ sem conteúdo; SQL gerencia jobs/retries e MinIO armazena blobs privados.

Imagens próprias GHCR: PostgreSQL, RabbitMQ, MinIO com `:latest` revisado (não tag upstream flutuante). MinIO é construção de upstream arquivado; fonte correspondente e correções de dependências documentadas em [SOURCE-OFFER](../minio/SOURCE-OFFER.md) (também incluído no ZIP). CI77 aprovou a revisão do MinIO amd64/arm64, scan e fixture, mas manutenção futura não é garantida. A publicação da infraestrutura depende de autorização/main e a disponibilidade pública dos packages; não há publicação automática por PR. Fixe CONNECT_IMAGE/digests para rollback consistente. Preserve ./data, ./postgres, ./rabbitmq e ./minio; **não** use ZIP backup legado com auth PostgreSQL. Use [backup/restore Docker criptografado](BACKUP.md) pelo `backup-stack.py` incluído no ZIP deste canal; não faça cópia de PGDATA ativo. 
