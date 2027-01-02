# Backup, restauração e portabilidade no Manager

**Novos canais Docker com sessões WhatsMeow em PostgreSQL:** o backup/restore portátil legado abaixo não inclui os schemas de autenticação e é recusado antes de parar o serviço. Siga o [backup Docker criptografado PostgreSQL, DATA_DIR e MinIO (backup-stack.py)](DOCKER-POSTGRES-AUTH.md). Verificar arquivo antigo permanece disponível. Não automatizamos conversão de sessões SQLite/Baileys para auth PostgreSQL nesta revisão. O fluxo abaixo continua válido para instalações de sessão SQLite/local legadas.

A versão Go reúne o núcleo de banco de dados, sessões e configurações locais num arquivo criptografado `.connectbak` próprio (assinatura CONNECT-GO-BACKUP-1). O formato não é o mesmo do backup da Node.js: não confundir os dois arquivos nem restaurar diretamente uma base Prisma sobre o Go.

## Manager

Acesse **Backup e restauração**, autentique-se como administrador em HTTPS direto ou loopback. Em Docker com proxy reverso, configure `CONNECT_BACKUP_TRUSTED_PROXY_IPS` com os IPs exatos dos proxies que terminam TLS e configuram corretamente X-Forwarded-Proto; nunca use curinga ou uma origem que encaminha cabeçalhos do cliente sem validação. A senha do backup é independente da chave administrativa, com no mínimo 16 bytes. Ela não entra nos logs ou no arquivo; guarde-a em local seguro.

No Manager, use **Criar backup** ou **Importar backup**; cada arquivo possui ações **Baixar**, **Verificar** e **Restaurar**. Os assistentes pedem a senha e a autorização explícita em linguagem comum, sem exigir digitação de uma frase técnica. A confirmação exata descrita abaixo continua sendo enviada internamente ao servidor. O assistente de criação pede que a senha seja repetida; a senha não fica retida no formulário após confirmar. A lista não presume integridade pela extensão: o estado Verificado refere-se apenas ao último trabalho confirmado pelo servidor. A aba Portabilidade e migração contém o utilitário offline Node.js e as etapas para corte em outro host. Nenhuma importação aciona restauração automaticamente.

- **Criar e verificar**: confirmação explícita `CRIAR BACKUP COM MANUTENCAO`. O servidor recusa novos trabalhos e espera as solicitações abertas por até 20 segundos. Se não puder drenar, a operação é recusada, sem encerrar trabalhos ativos. Depois de drenar, fecha os motores sem logout e os workers, preserva o armazenamento sob a trava da instalação, gera a cópia SQLite portátil usando a migração de armazenamento existente, verifica metadados e sessões, cifra e verifica o arquivo de backup. Em seguida reabre o mesmo serviço e respeita a configuração de restauração de sessões. Não cria outro container, não envia mensagens durante o backup. Reconcilie trabalhos pendentes ou resultados incertos previamente.
- **Baixar**: arquivo gerado na pasta protegida `DATA_DIR/backups`, somente administrador. No navegador compatível, o download é gravado em streaming no arquivo selecionado; o fallback de download pelo navegador tem limite de memória de 512 MiB. Para arquivos maiores, use a gravação em streaming ou CLI.
- **Verificar**: selecione backup local ou importe arquivo Go criptografado e informe a senha. O upload não é prova de integridade; a verificação lê a totalidade do arquivo, valida as tags GCM, sequência de chunks, manifesto e checksums de cada entrada.
- **Restaurar em área isolada**: confirmação `RESTAURAR EM AREA ISOLADA`. Cria `DATA_DIR/restores/<identificador>` com permissões protegidas. Não sobrescreve a instalação atual, não inicia WhatsApp, não reutiliza a sessão automaticamente. A cópia permanece bloqueada para ativação com o recibo validado e SHA-256 do plano.
- O corte de produção é separado: desligue a origem e o destino, valide o backup e utilize o comando offline `--activate-storage SHA256_DO_PLANO` com DATA_DIR absoluto da cópia restaurada e DATABASE_PROVIDER=sqlite. Em seguida teste uma instalação apontando para aquela pasta. Não execute origem e destino com a mesma sessão ao mesmo tempo. A escolha e implantação de uma nova pasta de dados são operações administrativas; o assistente não muda a configuração do serviço instalado silenciosamente.

## Escopo de armazenamento

SQLite, PostgreSQL e MySQL do Go são normalizados na cópia SQLite. O arquivo inclui banco, tokens cifrados e chave de leitura local, sessões WhatsMeow e manager.conf. Objetos externos S3/MinIO, dados de outros serviços, credenciais externas configuradas via ambiente e DPAPI do Windows não são incorporados como se fossem portáveis; o resumo indica referências externas de mídia, que requerem backup separado. Reconfigure chaves/URIs e serviços necessários no destino. Para recuperar metadados em PostgreSQL/MySQL, use o migrador offline existente partindo da cópia verificada e ativada em ambiente isolado.

A criptografia utiliza AES-256-GCM em registros autenticados de até 1 MiB, chave derivada com scrypt e salt aleatório. O arquivo é lido em streaming; há limite estrutural de 1 TiB de dados e 100 mil entradas. Arquivos vinculados, caminhos fora da lista permitida, entradas duplicadas, senha errada, sequência inválida, truncamento e adulteração são recusados. A verificação não escreve os dados em disco; restauração só escreve em diretório criado exclusivamente. A área temporária com dados locais é protegida (ACL no Windows, modo 0700 em Unix); use volume cifrado e acesso administrativo. Exclusão de arquivo não garante remoção física em SSD.

## CLI offline

Use a própria aplicação Go, somente com o serviço parado. Forneça a senha por entrada padrão protegida (não por argumentos, ambiente, chat ou log). Caminhos absolutos:

- `ConnectApiGo.exe --backup-create C:\\seguro\\instalacao.connectbak` (DATA_DIR absoluto, não sobrescreve backup existente).
- `ConnectApiGo.exe --backup-verify C:\\seguro\\instalacao.connectbak`.
- `ConnectApiGo.exe --backup-restore C:\\seguro\\instalacao.connectbak C:\\seguro\\destino-novo`.

No Docker/Linux execute o binário com equivalentes POSIX; preserve volume e permissões. Não execute o CLI de criação enquanto o servidor está usando DATA_DIR.

## Node.js → Go

Baixe o utilitário offline de migração Node.js na própria página Backup e restauração; o ZIP inclui código, documentação e fixtures, não contém sessões nem credenciais. Execute somente no ambiente Node.js restaurado e isolado. Na Node.js, verifique o backup original `.connectbak` pela ferramenta de backup existente e restaure em uma cópia isolada (PostgreSQL/MySQL/Redis/arquivos conforme o perfil). Não usar a restauração original para sobrescrever a produção. Importe os metadados com [NODE-MIGRATION.md](NODE-MIGRATION.md), depois o conversor de sessão offline autorizado seguindo [NODE-SESSION-MIGRATION.md](NODE-SESSION-MIGRATION.md). A conversão usa a representação compatível de Zapo/Baileys e a validação do armazenamento nativo WhatsMeow; casos não representáveis são rejeitados, não simulam conexão. A sessão real exige homologação depois de desligar a origem.
