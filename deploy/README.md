# Distribuição Docker por canal

Escolha [develop](develop/) (imagem develop) ou [production](production/) (imagem latest). Cada diretório contém um único compose.yaml e .env.example. SQLite e MinIO privado são padrão nesses canais. PostgreSQL/MySQL/RabbitMQ/Redis opcionais via COMPOSE_PROFILES; Redis não é requisito do Go. Os espelhos próprios usam latest revisado; versões canônicas preservam rollback. Evidências MinIO e fonte: [SOURCE-OFFER](minio/SOURCE-OFFER.md).

O deploy base legado permanece compatível e não passa a exigir MinIO. Release só empacota arquivos públicos de configuração, nunca .env real nem volumes. Leia o README de cada canal.
