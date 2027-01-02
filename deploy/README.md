# Distribuição Docker por canal

Escolha [develop](develop/) (imagem develop) ou [production](production/) (imagem latest). Cada diretório contém um único compose.yaml e .env.example. PostgreSQL para dados e sessões WhatsMeow, RabbitMQ e MinIO privado padrão; cache Go em memória. Sem Redis/MySQL nos novos canais. Espelhos próprios latest revisados. [Sessões, compatibilidade e backup](../docs/DOCKER-POSTGRES-AUTH.md), [fonte MinIO](minio/SOURCE-OFFER.md).

O deploy base legado e o binário Windows/local mantêm os providers já existentes. Não há migração automática de sessão SQLite para PostgreSQL. O ZIP de canal contém apenas arquivos públicos de configuração/documentação, nunca .env real nem volumes.
