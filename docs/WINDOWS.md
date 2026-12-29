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

## Instalador e configurador (escopo obrigatório, ainda pendente)

Instalador gráfico para Windows, além do ZIP portátil, com seleção de diretório e preservação de dados/configurações nos upgrades. Configurador deve mostrar somente recursos realmente habilitáveis e testados: SQLite, PostgreSQL e MySQL; armazenamento local ou S3/MinIO; cache local ou Redis; filas internas ou RabbitMQ; porta, IP de escuta, endereço público e pasta de dados. Cada backend deve permitir validar conexão antes de salvar, proteger as credenciais, identificar claramente indisponibilidades e evitar fallback silencioso.

O modo recomendado é serviço Windows com inicialização automática, gerenciado pelo SCM, inclusive sem sessão de usuário aberta. Área de notificação opcional, um controlador do serviço que abre Manager/configuração, apresenta estado e permite iniciar, parar e reiniciar com as permissões necessárias. Fechar o controlador não finaliza o serviço nem cria outro processo de servidor. Modo portátil manual continua disponível. Validar instalação limpa, atualização preservando banco e sessão, recuperação após reinício, controle de serviço e desinstalação sem exclusão implícita de dados.

### Modo nativo do serviço (implementação em validação)

O executável aceita `--service` quando iniciado exclusivamente pelo Service Control Manager (SCM). A inicialização do servidor é a mesma do modo manual; o SCM recebe estado Running após bind da porta e inicialização local. Stop/Shutdown interrompem o listener e drenam as requisições antes de fechar o armazenamento. Uma trava exclusiva do Windows em `DATA_DIR/.server.lock` impede dois processos que apontem para a mesma base, inclusive em portas distintas.

O comando administrativo `--configure-service` recebe o objeto JSON de configuração pelo **stdin**, sem senhas nos argumentos ou arquivos temporários em texto puro. O programa valida campos permitidos, protege o conteúdo por DPAPI de máquina, grava atomicamente `CONF/service/config.dpapi` e restringe a ACL da pasta dedicada a SYSTEM e Administradores. O instalador precisa garantir ACL apropriada na pasta do programa e nos dados. Arquivos DPAPI não devem ser copiados para outra máquina como se fossem portáveis; exportação/migração de configuração protegida ainda deverá ser implementada separadamente. Não configure a API para ouvir interfaces externas sem autenticação/proxy TLS e escolha consciente do firewall.

O pipeline inclui fixture Windows temporária de instalação do serviço, inicialização sem contas WhatsApp reais, health/Manager na mesma porta, rejeição de segundo processo, parada e reinício. Mantenha a instalação gráfica e o controlador da área de notificação como pendências até haver executáveis e testes efetivos.
