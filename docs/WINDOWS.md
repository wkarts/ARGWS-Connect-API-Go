# Connect API Go — distribuição portátil Windows x64

Pacote independente de Docker. Extraia o ZIP em uma pasta gravável, com acesso restrito ao usuário que executa a API. Não é necessário instalar Node.js, PostgreSQL, Redis, RabbitMQ ou MinIO para o perfil local SQLite. Os recursos opcionais e a portabilidade integral continuam sujeitos à matriz de homologação.

- `ConnectApiGo.exe`: API e servidor da interface web.
- `manager/`: arquivos estáticos do Manager.
- `bin/ffmpeg.exe`: FFmpeg separado, obtido de fonte fixada e redistribuído acompanhado de fontes e licenças.
- `data/`: criada no primeiro uso, com banco, chaves e sessões. Não mover nem apagar durante a execução. Faça backup integral com o serviço parado, incluindo a chave local.
- `Start-ConnectApi.ps1`: inicia o executável e solicita chave de administração se ela não estiver configurada no ambiente.

Em PowerShell:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File .\Start-ConnectApi.ps1
```

Defina `AUTHENTICATION_API_KEY` no ambiente do processo com uma chave longa e aleatória (mínimo de 16 caracteres); mantenha a mesma nas reinicializações. A URL local é `http://127.0.0.1:8080/manager/`. Para acesso externo, configure explicitamente `LISTEN_ADDR` e o proxy TLS, sem expor os serviços auxiliares.

É possível configurar `DATA_DIR`, `MANAGER_DIR`, `FFMPEG_PATH`, `LISTEN_ADDR` e demais variáveis documentadas. Por padrão, os dados, Manager e FFmpeg são relativos ao executável, não ao diretório corrente nem ao AppData. Linux/Docker preserva `/data` e o Compose original com uma única porta HTTP exposta.

FFmpeg é um executável independente, distribuído segundo LGPL; consulte `third-party/ffmpeg/` para fonte, licenças e linha de configuração. Consulte também os avisos de terceiros. Nenhuma dependência é baixada no primeiro uso.

Estado: pacote em validação na PR de migração; a presença desta documentação não comprova publicação ou homologação no Windows.

## Requisitos de instalação e configuração

Instalador gráfico para Windows, além do ZIP portátil, com seleção de diretório e preservação de dados/configurações nos upgrades. Configurador deve mostrar somente recursos realmente habilitáveis e testados: SQLite, PostgreSQL e MySQL; armazenamento local ou S3/MinIO; cache local ou Redis; filas internas ou RabbitMQ; porta, IP de escuta, endereço público e pasta de dados. Cada backend deve permitir validar conexão antes de salvar, proteger as credenciais, identificar claramente indisponibilidades e evitar fallback silencioso.

O modo recomendado é serviço Windows com inicialização automática, gerenciado pelo SCM, inclusive sem sessão de usuário aberta. Área de notificação opcional, um controlador do serviço que abre Manager/configuração, apresenta estado e permite iniciar, parar e reiniciar com as permissões necessárias. Fechar o controlador não finaliza o serviço nem cria outro processo de servidor. Modo portátil manual continua disponível. Validar instalação limpa, atualização preservando banco e sessão, recuperação após reinício, controle de serviço e desinstalação sem exclusão implícita de dados.

### Modo nativo do serviço (implementação em validação)

O executável aceita `--service` quando iniciado exclusivamente pelo Service Control Manager (SCM). A inicialização do servidor é a mesma do modo manual; o SCM recebe estado Running após bind da porta e inicialização local. Stop/Shutdown interrompem o listener e drenam as requisições antes de fechar o armazenamento. Uma trava exclusiva do Windows em `DATA_DIR/.server.lock` impede dois processos que apontem para a mesma base, inclusive em portas distintas.

O comando administrativo `--configure-service` recebe o objeto JSON de configuração pelo **stdin**, sem senhas nos argumentos ou arquivos temporários em texto puro. O programa valida campos permitidos, protege o conteúdo por DPAPI de máquina, grava atomicamente `CONF/service/config.dpapi` e restringe a ACL da pasta dedicada a SYSTEM e Administradores. O instalador precisa garantir ACL apropriada na pasta do programa e nos dados. Arquivos DPAPI não devem ser copiados para outra máquina como se fossem portáveis; exportação/migração de configuração protegida ainda deverá ser implementada separadamente. Não configure a API para ouvir interfaces externas sem autenticação/proxy TLS e escolha consciente do firewall.

O pipeline inclui fixture Windows temporária de instalação do serviço, inicialização sem contas WhatsApp reais, health/Manager na mesma porta, rejeição de segundo processo, parada e reinício. A validação nativa do novo instalador e do controlador será comprovada separadamente pelo job Windows.

## Instalador gráfico e controlador (candidato em validação)

O pacote portátil de Windows continuará independente; a instalação completa será um segundo artefato `ConnectApiGo-Setup-Windows-x64.exe`. O instalador Inno Setup usa a pasta dedicada `Program Files\Connect API Go` (não AppData), apresenta o configurador Windows em português e oferece início opcional do controlador na área de notificação. O configurador é um executável WinForms x64 compilado pelo .NET Framework presente nas versões Windows suportadas, usa o ícone de produto e solicita elevação apenas para configuração/controle do serviço. O servidor permanece um executável Go, SQLite e Manager estático, sem Node.js ou .NET no runtime do servidor.

Na primeira configuração, escolha IP/porta (loopback por padrão), pasta de dados dedicada, URL pública opcional e chave administrativa longa (geração criptográfica e cópia explícita). Configure armazenamento local ou S3/MinIO e, se necessário, RabbitMQ. O SQLite permanece padrão integrado; PostgreSQL externo para metadados foi validado com banco real em CI, e MySQL 8.4 foi acrescentado à seleção como opção em validação de CI. As sessões continuam locais. Redis não é obrigatório e não é afirmado como homologado. A opção de testar recursos realiza ping do banco externo selecionado sem criar schema, consulta o bucket existente (HEAD autenticado) e abre/fecha conexão e canal RabbitMQ; não cria objetos ou filas, não envia mensagens, não grava metadados, não cria schema e não restaura sessões. Sucesso da conexão não comprova permissão de upload/publicação. Hosts privados S3 exigem autorização explícita na lista de hosts. Defina TLS para exposição externa; nenhuma regra de firewall é criada automaticamente.

A pasta de dados personalizada precisa ser local, dedicada, inicialmente vazia e com hierarquia protegida para o serviço. O instalador padrão cria dados ao lado do executável; pastas externas diretamente sob disco local são admitidas apenas se a ACL da raiz for apropriada, ou sob ancestrais já reservados a SYSTEM/Administradores. O serviço verificará a ACL e o marcador próprio antes de iniciar. Alterar o caminho após configurar exige migração/backup explícito; não é um campo que possa mover o banco silenciosamente. A configuração DPAPI fica em `CONF/service/config.dpapi`; campos omitidos na atualização são preservados, informações de configuração não devolvem chaves e URIs com credenciais, e nenhum segredo trafega nos argumentos. O usuário deve guardar a chave gerada antes da primeira gravação.

O configurador registra o serviço com inicialização automática e o inicia após a primeira configuração; pode iniciar, parar, reiniciar e abrir o Manager. Na instalação silenciosa, o operador deve configurar e iniciar explicitamente; não há uma chave universal pré-configurada. A área de notificação apenas consulta/abre o Manager e o configurador elevado, não executa outra instância do servidor. Fechá-la não para o serviço. A atualização para binários mais novos para exclusivamente o serviço da mesma instalação e restaura-o se estava em execução; a desinstalação remove o serviço e arquivos instalados, nunca a pasta de dados nem a configuração. Uma nova instalação na mesma máquina pode recuperar essas informações, mantendo a ACL e o marcador. O backup em outra máquina exige migração explícita também para a configuração DPAPI.

O pipeline possui um job separado para o ZIP portátil e outro para o instalador: verifica SHA-256, compila o controlador e o instalador, testa instalação silenciosa de fixture, criação do serviço, atualização preservando dados/configuração, desinstalação e reinstalação. A release completa só anexa os dois artefatos após esses jobs e o container multi-arquitetura passarem. O teste visual interativo de cada controle e a homologação dos backends externos em contas reais permanecem pendentes. A existência dos fontes não é confirmação de build/assinatura/publicação do instalador.
