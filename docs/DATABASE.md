# Banco de dados e armazenamento durável

## Instalação nova

O binário Windows/local tem SQLite integrado por padrão. Nos novos canais Docker PostgreSQL guarda metadados e sessões WhatsMeow (ver [sessões e backup](DOCKER-POSTGRES-AUTH.md)); Redis/MySQL não são iniciados. Não precisa de Redis, Kafka, RabbitMQ, MinIO ou PostgreSQL para funcionar como servidor WhatsMeow local. PostgreSQL e MySQL 8.4 são opções de **metadados da aplicação**, incluindo empresas/instâncias, mensagens, recibos, configurações, templates, integrações e filas duráveis.

| Configuração | SQLite (padrão) | PostgreSQL opcional | MySQL 8.4 opcional |
|---|---|---|---|
| DATABASE_PROVIDER | sqlite | postgresql | mysql |
| DATABASE_CONNECTION_URI | vazio | URI PostgreSQL protegida | URI MySQL protegida |
| DATABASE_SCHEMA | vazio | connect_api_go (padrão) | nome do banco dedicado na URI |
| DATA_DIR | pasta persistente | mesma pasta persistente | mesma pasta persistente |
| Sessões WhatsMeow | SQLite por instância | PostgreSQL em um schema privado por deployment nos novos canais; SQLite somente legado | SQLite por instância, local legado |
| Mídia externa | opcional S3/MinIO | opcional S3/MinIO | opcional S3/MinIO |

Exemplo para instalação nova (valores fictícios, não versionar credenciais):

```dotenv
DATABASE_PROVIDER=postgresql
DATABASE_CONNECTION_URI=postgresql://connect_go:SENHA@postgres.interno:5432/connect?sslmode=verify-full
DATABASE_SCHEMA=connect_api_go
```

Use usuário e banco dedicados; se a política do servidor não permite CREATE SCHEMA, o administrador pode provisionar previamente um schema **vazio** com propriedade/permissões adequadas. A aplicação não usa schema public nem tabelas Prisma originais. O parâmetro Prisma `schema=public` na URI é descartado em favor do schema Go dedicado. Não use `sslmode=disable` fora de testes ou rede local isolada do perfil Docker; configure a autoridade certificadora conforme o ambiente. O Compose legado não sobe nem expõe PostgreSQL; os [novos canais Docker](../deploy/README.md) usam PostgreSQL dedicado na rede interna sem publicar portas. A API, Manager, WebSockets e documentação permanecem na mesma porta HTTP.

Para MySQL 8.4, provisione antecipadamente **um banco dedicado e vazio** (não a base antiga Prisma), com permissão de tabelas/índices para o usuário dedicado. Exemplo:

```dotenv
DATABASE_PROVIDER=mysql
DATABASE_CONNECTION_URI=mysql://connect_go:SENHA@mysql.interno:3306/connect_go?tls=true
DATABASE_SCHEMA=connect_go
```

O nome do banco na URI e DATABASE_SCHEMA, quando informado, devem coincidir. TLS com verificação é padrão; tls=false é reservado para ambiente isolado de teste. O adaptador utiliza InnoDB, modo SQL estrito e comparação binária utf8mb4. Campos de dados extensos são LONGTEXT/LONGBLOB; identificadores indexados usam VARCHAR(191) compatível com os índices compostos do InnoDB e os identificadores originais, sem truncamento silencioso. O adaptador não transforma upserts em ON DUPLICATE KEY UPDATE indiscriminado: verifica a chave de conflito específica, e somente o erro 1062 é coalescido no caminho de deduplicação. MySQL usa GET_LOCK e a mesma identidade do armazenamento remoto; a perda de conexão exige reinício/revalidação. Não há serviço MySQL incluso na distribuição nem nova porta da API.

No instalador Windows, selecione SQLite, PostgreSQL ou MySQL antes da primeira configuração, informe URI e schema na opção PostgreSQL. A URI é campo secreto; não aparece na consulta de configuração. O teste administrativo verifica autenticação/conexão sem criar schema, alterar dados ou enviar mensagem. A opção de armazenamento e a pasta persistente ficam bloqueadas após configuração; rotação da credencial não muda o banco autorizado.

## Proteções e recuperação

- Instalação SQLite existente não é automaticamente substituída por PostgreSQL. A aplicação recusa `connect.db`/seus arquivos WAL ou sessões existentes na escolha inicial de PostgreSQL. Não altera uma base Node/Prisma.
- PostgreSQL e MySQL usam schema/banco dedicado e um identificador aleatório da instalação, conferido com `database.backend` e a identidade criptográfica de `token.key`. Se outro banco ou outra chave for usado, falha sem inventar um banco vazio. Não há fallback para SQLite.
- A conexão PostgreSQL única possui lock consultivo de sessão; outro processo não pode assumir a mesma base enquanto a conexão estiver ativa. Se a conexão é perdida, não reconecta silenciosamente, o servidor sinaliza indisponibilidade e o binário inicia encerramento. Não é clustering/alta disponibilidade nem garantia de failover instantâneo entre hosts.
- SQLite conserva o modelo de conexão única e WAL. PostgreSQL conserva a atomicidade, unicidade e chaves estrangeiras; as consultas estáticas são traduzidas do dialeto, sem executar SQL fornecido pela API.
- Pare o servidor antes de um backup consistente. Em SQLite preserve toda a pasta DATA_DIR (connect.db, sessões, token.key e arquivos associados). Em PostgreSQL/MySQL legado preserve dump de metadados e DATA_DIR. Para sessões PostgreSQL preserve o dump de todo o banco com schema de sessão compartilhado e DATA_DIR pelo [procedimento específico](DOCKER-POSTGRES-AUTH.md). Teste restauração em ambiente isolado com AUTO_CONNECT=false. A perda da chave impede recuperar os tokens cifrados. Proteja dumps, arquivos e logs por ACL/criptografia de volume e controles do banco.
- **Com S3/MinIO opcional habilitado:** o banco guarda a chave/metadados da mídia, mas os bytes ficam no bucket. O conjunto recuperável deve incluir o banco, DATA_DIR e os objetos referenciados (mesma janela consistente, bucket/prefixo e versões aplicáveis). Preserve ACL/políticas e credenciais por procedimento seguro do operador; não reutilize URLs assinadas antigas. Sem os objetos, o histórico pode aparecer e o endpoint autenticado de nova URL retorna 404. Em homologação isolada, verifique a mídia restaurada pelo tamanho e SHA-256 dos bytes baixados com nova URL; inclua controle negativo: metadado recuperado sem objeto não é restauração bem-sucedida. Nenhuma exigência de bucket para o perfil SQLite/local. No Windows em outra máquina, reprovisione a configuração administrativa pelo configurador suportado em vez de copiar como portável a proteção DPAPI.

- Não copie credenciais, chaves de sessão ou dados reais para fixtures. O importador offline parcial Node/Prisma PostgreSQL está documentado em [NODE-MIGRATION.md](NODE-MIGRATION.md). A importação Node MySQL e o backend MySQL 8.4 passaram a suíte de integração com servidor MySQL descartável na CI; Cache em memória foi adotado; conversão offline de sessões SQLite/Baileys existentes para auth PostgreSQL continua pendente. A portabilidade da URL da API não substitui reversivelmente uma migração de dados.

## Validação

Os contratos originais permanecem exercitados em SQLite. Para repetir a suíte inteira em PostgreSQL descartável, configure `CONNECT_TEST_POSTGRES_URI` e `CONNECT_TEST_POSTGRES_ALL` apontando exclusivamente a um banco de testes e execute:

```sh
go test -race -count=1 ./internal/connect
CONNECT_LOAD_TEST=1 go test ./internal/connect -run '^TestSyntheticConcurrentInstances$' -v -count=1
```

Cada teste cria schema exclusivo e o remove ao finalizar. Os testes de perda de ownership encerraram somente uma conexão sintética criada pelo próprio teste. Usam engines fictícios e dados sintéticos, não contam mensagens reais, nem testam o serviço WhatsApp. A CI inclui PostgreSQL 17.6 descartável; o binário não contém esse servidor; o novo canal Docker usa o espelho GHCR com alias revisado de PostgreSQL.


### Teste de carga local (29/12/2026)
Mesmo fixture de 20 envios por instância, servidores fictícios de WhatsApp, PostgreSQL 17.6 real em loopback e SQLite local, em execuções separadas no mesmo ambiente de desenvolvimento. Sem Redis. Registros e ACKs de servidor **sintéticos** conferidos exatamente.

| Instâncias | Requisições | SQLite req/s | PostgreSQL req/s | SQLite p95 | PostgreSQL p95 |
|---:|---:|---:|---:|---:|---:|
| 100 | 2.000 | 1.523,52 | 229,86 | 192 ms | 948 ms |
| 200 | 4.000 | 1.678,08 | 205,79 | 346 ms | 2,17 s |
| 500 | 10.000 | 2.229,18 | 209,12 | 573 ms | 4,78 s |

Todos os 16 mil registros/recibos por backend foram confirmados no banco correspondente sem falhas no fixture. SQLite foi consideravelmente mais rápido para este cenário de processo único com banco local. PostgreSQL atende uma necessidade diferente (metadados externos e backup central). Ambos usam uma conexão de escrita conservadora nesta implementação; o desempenho em produção com WhatsApp, mídia, rede, disco, webhooks e carga de longa duração não foi medido. Não extrapolar para SLA ou justificar Redis obrigatório.

### Validação MySQL

O código e testes unitários de dialeto/configuração executam localmente; a suíte integral inclui MySQL Community Server 8.4.9 descartável na CI, com as mesmas rotas de contrato, teste de isolamento, perda de ownership, colisão de chave única diferente, FK inválida, payload longo e migração sintética de PostgreSQL/MySQL para SQLite/MySQL. Localmente, o servidor MySQL oficial 8.4.9 foi verificado e inicializado, mas o sandbox não permitiu seu socket Unix. O teste local não iniciou o servidor MySQL nesse ambiente. A suíte de contrato e importação Node em MySQL 8.4.9 real passou na CI 52522726708; não é homologação de instalação com contas WhatsApp reais. O binário final não contém o servidor MySQL. Para executar em ambiente próprio descartável, estabeleça CONNECT_TEST_MYSQL_URI e CONNECT_TEST_MYSQL_ALL (jamais banco real) e rode a suíte; os fixtures criam e descartam somente bancos sintéticos de nomes próprios.

## Migração offline entre bancos da própria Connect API Go

O comando de manutenção não inicia HTTP, workers ou WhatsApp. Permite copiar metadados entre SQLite, PostgreSQL e MySQL, além do formato **já WhatsMeow** de sessão local. Não é conversão de chaves Baileys/Zapo/Node. Para o importador Node, siga NODE-MIGRATION.md.

1. Pare completamente o serviço de origem, mantenha-o parado e faça backup consistente de banco, DATA_DIR e objetos S3 quando existentes. Não use a mesma conta vinculada simultaneamente em duas instalações copiadas.
2. Escolha um DATA_DIR de destino distinto, vazio, sob diretório privado (ACL/criptografia apropriadas). Para PostgreSQL/MySQL provisione schema/banco dedicado vazio. Configure as variáveis de origem CONNECT_STORAGE_SOURCE_DIR, CONNECT_STORAGE_SOURCE_PROVIDER, CONNECT_STORAGE_SOURCE_URI e CONNECT_STORAGE_SOURCE_SCHEMA; para SQLite não especifique URI/schema. DATA_DIR, DATABASE_PROVIDER, DATABASE_CONNECTION_URI, DATABASE_SCHEMA identificam o destino. Use configuração protegida/variáveis do processo para URIs, não argumentos nem logs.
3. Execute `ConnectApiGo.exe --migrate-storage` (ou o binário Linux). O relatório apresenta contagens, pendências e SHA-256 do plano; sem escrita nos dados de destino. O lock de instalação deve estar disponível. Se houver trabalho pendente/incerto (outbox com tentativas restantes, bots, mídia, transcrição, webhooks ou Fluxos processando), reconcilie-o na origem antes de refazer o plano. Não reenviamos nem excluímos automaticamente para facilitar a migração.
4. Execute `ConnectApiGo.exe --migrate-storage --apply <planSha256>`. O comando relê a origem em snapshot somente leitura e confere o SHA exato. Inicializa o destino vazio com a chave original, mantém cada ID/seq/rowid, texto/binário/inteiro, relações e valores cifrados das 37 tabelas, verifica contagens e hash canônico dentro da transação, recalibra as sequências PostgreSQL e copia/confere os arquivos auth.db/WAL/journal das sessões paradas. A identidade do backend de destino é nova. Não migra objetos S3 nem credenciais DPAPI do serviço; esses devem ser restaurados separadamente. Schema desconhecido ou filas pendentes bloqueiam a aplicação do plano.
5. O destino fica bloqueado por `storage-migration.pending`, inclusive após uma cópia bem-sucedida, até a decisão explícita de corte. Compare o relatório e restaure/valide os objetos S3 em ambiente isolado; assegure que a instalação anterior permanecerá parada. Em seguida execute `ConnectApiGo.exe --activate-storage <planSha256>` com a configuração de destino. O comando relê o recibo e verifica os metadados, chave e arquivos de sessão antes de liberar a inicialização. A origem não é apagada ou alterada; não a reinicie com as mesmas sessões. Faça a primeira inicialização com AUTO_CONNECT=false para conferir o ambiente e reprovisione a configuração administrativa pelo configurador. Nenhuma rota pública ativa a migração.
6. Se qualquer etapa falhar, preserve a origem e o destino bloqueado para diagnóstico. Não reaproveite parcialmente o destino, não remova o marcador manualmente nem refaça em banco não vazio; use um destino novo após verificar o erro. Não confunda o retorno de migração com login/telefonia ou entrega real.

Fixtures sintéticos: SQLite→SQLite, SQLite→PostgreSQL 17.6→SQLite com incremento de mensagens e sequências, verificação de token cifrado, texto, binário e ordem; bloqueio de schema desconhecido, origem somente leitura, pendências e adulteração da sessão. O fixture MySQL 8.4.9 SQLite→MySQL→SQLite também passou no CI 52527926324. Não foi usado banco de cliente, sessão real ou tráfego WhatsApp.

**Controle de corte:** antes de copiar sessões, registre a configuração da origem, interrompa o serviço e desabilite sua reinicialização automática (no Windows, por exemplo, o administrador registra o tipo de inicialização anterior e configura o serviço específico ConnectApiGo como desabilitado; em Docker, desabilite a política de restart e mantenha o container parado). Em VM descartável, valide que a origem permanece parada mesmo após reboot antes de autorizar o corte; essa homologação de reboot Windows ainda não foi executada. Os locks são por pasta/backend, não entre cópias da mesma sessão. A primeira inicialização do destino deve ocorrer em rede isolada e AUTO_CONNECT=false, pois essa opção apenas pula a restauração automática e não desliga HTTP. Se houve tráfego/escritas no destino, reconcilie os novos registros antes de qualquer retorno à origem. Nunca reinicie ambos com as mesmas sessões.


**Mídia Graph local:** a tabela graph_media preserva bytes binários, MIME, nome, SHA-256 e tamanho por instância. Faz parte do snapshot canônico e do backup do mesmo banco (SQLite, PostgreSQL ou MySQL). Os formatos imediatamente anteriores são aceitos: 35 tabelas (ausentes graph_media e integration_records) ou 36 tabelas (ausente apenas integration_records). A origem fica sem alterações e o destino recebe as tabelas aditivas vazias. O plano explicita sourceLegacyWithoutGraphMedia e sourceLegacyWithoutIntegrationRecords. Nenhuma outra combinação de tabelas desconhecidas/ausentes é aceita. Para ativar uma migração preparada com binário anterior, use a versão que gerou o recibo e depois atualize; não remova manualmente a proteção. Tickets públicos de download são efêmeros e não fazem parte do backup. A mídia local persiste até exclusão autorizada da instância; a limpeza de status não remove arquivos Graph. O inventário administrativo informa seus bytes lógicos.

**Histórico de integrações:** integration_records guarda recibos oficiais de templates e snapshots cifrados de sessões de chatbot, sem reativação. Faz parte do manifesto de 37 tabelas e utiliza a mesma chave local da instalação; preserve DATA_DIR e o banco, juntos, no backup. O campo record_name pode conter nomes de 255 caracteres; remote_id preserva o ID externo sem truncamento.
