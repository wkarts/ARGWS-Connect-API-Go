# Migração offline de sessão Node.js → Go (uma instância)
 
Esta ferramenta temporária roda no ambiente Node.js **da origem**, com as dependências instaladas do Connect|API Node.js (referência 4610f24de9156cb551bff8f6fd6ec6c92ce47df4). Não adiciona Node, PostgreSQL ou Redis ao runtime Go. Não inicia o servidor Node, não abre socket WhatsApp, não faz logout, não altera configuração da instalação, nem chama serviços remotos. Não substitui a migração do catálogo, tokens da API, webhooks, templates, mídia, mensagens ou demais dados de negócio: a finalidade é exclusivamente autenticação e estado de protocolo de **uma instância**. Mantenha o backup original íntegro.

## Procedimento obrigatório
1. Valide a janela de manutenção e desligue a instância Node **sem logout/desvinculação**. Mantenha-a desligada durante o corte. Não execute a mesma identidade em dois clientes de protocolo.
2. Obtenha um backup `.connectbak` consistente da instalação. Use a chave original da instalação em arquivo privado separado (modo 0600; não no argumento, ambiente, histórico ou log).
3. Em uma área local privada e descartável, restaure o dump e o armazenamento de sessões do backup em cópias isoladas. Não use o script de restauração sobre a instalação em produção. O dump PostgreSQL deve ser restaurado em um banco dedicado cujo nome começa com `connect_migration_`. O servidor PostgreSQL deve estar **sem TCP**, usando apenas um socket Unix em diretório 0700 do operador. Crie usuário dedicado `connect_migration_*` com somente SELECT nas tabelas pertinentes (sem superusuário, criação de banco/role ou replicação). Redis, quando aplicável, deve conter somente a cópia restaurada, usar socket Unix privado, usuário ACL dedicado `connect_migration_*` (somente leitura do hash da instância exata, HGETALL/HLEN e comandos de conexão indispensáveis), sem TCP e sem acesso ao Redis original. Não exponha nenhum SQL, arquivo ou conteúdo de sessão. Caso use arquivos Baileys, a pasta restaurada e a subpasta da instância devem ser 0700; os arquivos de sessão da cópia devem ser 0600. Não altere as permissões da instalação em uso.
4. Calcule SHA-256 do arquivo `.connectbak` e crie documento de comprovação local (0600). `sourceStopped` e `restoredOfflineCopy` são declarações do operador: o exportador verifica criptograficamente o backup e seus checksums internos, mas **não consegue comprovar que o banco já restaurado é o conteúdo daquele dump nem que o processo em produção está parado**. Somente declare após conferir a restauração e parada. A mesma SHA deve ser fornecida explicitamente ao comando.

Exemplo de documento de comprovação para Zapo (todos os valores são exemplos fictícios, sem credencial):
```json
{
  "sourceStopped": true,
  "restoredOfflineCopy": true,
  "externalProviderSession": false,
  "backupSHA256": "<SHA-256 do backup verificado>",
  "storage": "zapo-postgresql",
  "postgresSocketDir": "/copia-local-privada/pg-socket",
  "postgresPort": 5432,
  "postgresDatabase": "connect_migration_homologacao",
  "postgresUser": "connect_migration_reader",
  "postgresPasswordFile": "/copia-local-privada/pg-password",
  "zapoPrefix": "zapo_"
}
```
A chave `postgresPasswordFile` é opcional quando a autenticação local isolada não exige senha. Use o prefixo Zapo exato da instalação. Para Baileys, substitua `storage` por `baileys-files` e informe `instancesDir` (pasta privada da cópia com subpastas identificadas pelo ID). O modo normal Node com Redis habilitado e `CACHE_REDIS_SAVE_INSTANCES=false` é `baileys-prisma-redis`: credenciais em `Session`, chaves em Redis; com `CACHE_REDIS_SAVE_INSTANCES=true`, use `baileys-redis`. Para Redis, informe também `redisSocket`, `redisPrefix` (valor original de CACHE_REDIS_PREFIX_KEY), `redisDatabase` (índice numérico original), `redisUsername` e, se necessário, `redisPasswordFile`. O nome do hash é fixamente `<prefixo>:instance:<id>`, conforme Node original.

5. Execute a partir da fonte Node.js que tenha as dependências exatas do lock original. Crie previamente dois diretórios de saída privados, idealmente separados. O comando cria a chave bruta aleatória de 32 bytes e o envelope autenticado (AES-256-GCM, magic/AAD `CONNECT-WA-SESSION-1\\n`) em arquivos novos, 0600; nunca sobrescreve.
```sh
node scripts/connect-export-wa-session.cjs \
  --backup /copia-local-privada/origem.connectbak \
  --backup-key-file /copia-local-privada/chave-backup \
  --proof /copia-local-privada/proof.json \
  --instance-id ID_EXATO_ORIGINAL \
  --confirm-sha256 SHA256_EXATA \
  --output /saida-privada/session.enc \
  --handoff-key-file /chave-privada/session.key
```

O único resultado em texto é status, contagens agregadas por domínio, perdas permitidas e contagens históricas preservadas no backup, sem identificadores, chaves ou conteúdo. A senha/chave da instalação não integra o envelope. Transfira envelope e chave separadamente por canais autorizados. Importe primeiro em preflight offline pelo Go, confira plano e somente aplique com confirmação explícita de origem desligada. Conserve backup original para rollback; não descarte dados ou reutilize a identidade em paralelo. A chave é sensível mesmo sem o envelope.
 
## Critérios e limitações
- Sem escaneamento de banco ou Redis por dados de outras instâncias: consultas parametrizadas por ID, transação PostgreSQL REPEATABLE READ READ ONLY; o Redis seleciona um hash exato. A leitura de esquema verifica tabelas Zapo conhecidas/necessárias sem alterar a origem.
- Revalida os dados duplicados de identidade em Zapo, inventaria todos os domínios do protocolo, exige correspondência de contagens após o conversor `wa-store-migrate@0.1.1`. Reconcilia os pares LID/PN autoritativos, preserva MACs de app-state e corrige a unidade de timestamp de tokens Zapo (segundos na fonte, milissegundos no IR). NCT salt é uma linha sentinela separada. Message secrets exigem correspondência inequívoca de ID, remetente e chat original. O cache de lista de dispositivos pode ser reconstruído: única perda explicitamente aceita, com quantidade contabilizada.
- A migração é recusada para chaves desconhecidas/corrompidas, tabelas Zapo ausentes/desconhecidas, dados conflitantes, identidade/pareamento incompleto, distribuição ativa de sender keys, retry pendente, ratchets Baileys com perda declarada pelo conversor, incremento de pre-key impossível de representar nativamente (Go usa máximo ID + 1), signed pre-key pendente, credenciais externas, MySQL, provas incompletas ou registros de privacidade/chat ambíguos. Não inventa estado, não faz novo pareamento silencioso, não apaga a origem.
- Esses bloqueios significam que **não há garantia de migrar todas as sessões existentes sem novo QR**. Uma sessão bloqueada exige implementação/teste adicional ou re-pareamento autorizado, não remoção da validação.
- Históricos, configurações e mídia não importados permanecem preservados no backup; migração do catálogo de negócios e credenciais da API é etapa independente.
 
## Testes
`node --test test/connect-export-wa-session.test.cjs`: testa envelope de backup real/sintético, checksums, adulteração, recusa do comando completo antes do banco, conversor real, contagens, proteção de arquivos e não sobrescrita. Teste opcional do mesmo comando contra PostgreSQL sintético requer `CONNECT_TEST_POSTGRES_BIN` apontando para binários locais 17.6; não usa dados reais e não abre TCP. Ambiente atual negou criação de socket Unix, portanto esse teste de integração não foi concluído. Redis restaurado, restauração real de dump e homologação com um dispositivo autorizado não foram executados neste ambiente.
