# Migração de sessão Node.js para Connect|API Go (offline)

Esta ferramenta opt-in importa o estado criptográfico de uma sessão própria e autorizada, somente de um backup desligado que o conversor de origem comprovou ser representável. Não é um fluxo de login, nem exportador de credenciais de uma sessão ativa. Não inicia WhatsApp, não consulta a rede e não comprova reconexão real. Nunca use a origem e o destino ao mesmo tempo.

## Pré-requisitos

- Desligue o serviço Node.js, a restauração automática e o serviço Go. Mantenha a origem desligada; o comando confirma a declaração do operador, não verifica remotamente o serviço.
- Guarde uma cópia protegida e consistente dos dados antes de qualquer migração. O destino Go deve ter metadados de instância já migrados, mesma identidade, mesmo ID e provedor de origem, ainda sem diretório de sessão WhatsMeow.
- Somente SQLite local, em Linux ou Windows. Instalações PostgreSQL ou outras plataformas são recusadas nesta etapa.
- Utilize o arquivo de transporte criptografado CONNECT-WA-SESSION-1 gerado pelo conversor offline compatível e seu arquivo de chave de 32 bytes. Separe a chave do backup durante transporte; nunca cole a chave ou o conteúdo em chat, argumentos, logs ou variáveis. Proteja os arquivos e diretórios (Linux proprietário e 0700/0600; Windows ACL restrita ao operador, Administradores e SYSTEM). Use volume local criptografado: a sessão SQLite privada e a área de validação temporária contêm material de autenticação; apagar arquivos não garante eliminação física em SSD.
- Baileys não é migrado se o conversor 0.1.1 perder sessões Signal, sender keys ou privacy tokens. Zapo também é recusado diante de domínio não reconhecido, contadores de prekeys incompatíveis, distribuição pendente não representável ou assinatura incompatível. Só uma cache de listas de dispositivos explicitamente inventariada pode ser descartada e regenerada. Não há opção de forçar migração parcial.

## Execução por operador local

Defina DATA_DIR como o caminho absoluto da instalação Go já preparado. Execute o binário no mesmo host e com o mesmo usuário autorizado do serviço; o ambiente deve continuar desligado.

```sh
DATA_DIR=/caminho/privado/data ./connect-api --migrate-node-session \
  --envelope /caminho/privado/sessao.cwa \
  --key-file /caminho/privado/chave.bin
```

Primeiro comando é a pré-validação: verifica o envelope autenticado, metadados e inventário, material de chaves, registros e a gravação/releitura nativa WhatsMeow em banco privado temporário. Fornece somente contagens e SHA-256 do plano. Não importa a sessão.

Após revisar o resultado, manter ambos os serviços desligados e aprovar o SHA-256 do plano:

```sh
DATA_DIR=/caminho/privado/data ./connect-api --migrate-node-session \
  --envelope /caminho/privado/sessao.cwa \
  --key-file /caminho/privado/chave.bin \
  --apply SHA256_DO_PLANO --confirm-source-stopped
```

Em PowerShell, defina `$env:DATA_DIR = 'C:\caminho\privado\data'` e execute o mesmo comando com `connect-api.exe` e caminhos absolutos locais.

O comando toma o lock da instalação Go e publica o diretório de sessão através de renomeação atômica sem sobrescrever dados. Não altera uma sessão existente. Em caso de falha, a publicação não ocorre. Após sucesso, iniciar somente o destino e homologar a sessão sob controle do proprietário. A possibilidade de manter a sessão sem QR depende da compatibilidade real aceita pelo WhatsApp; não é garantida por testes offline. Se for necessário voltar à origem, desligue o destino antes, preserve os dados de ambas as instalações e restaure o backup original de forma controlada; não tente sincronizar duas cópias de uma mesma sessão.

## Formato do transporte

Prefixo ASCII `CONNECT-WA-SESSION-1\n`, nonce AES-GCM de 12 bytes, ciphertext e tag de 16 bytes. AAD é exatamente o prefixo. AES-256-GCM utiliza chave aleatória protegida de 32 bytes (não senha). O JSON autenticado contém versão `connect-wa-session/v1`, conversor fixo `wa-store-migrate@0.1.1`, provedor e ID da instância de origem, digest SHA-256 do backup, confirmação de desligamento, inventário independente de todos os domínios críticos, perdas explícitas e snapshot nativo. Nenhum dado secreto deve ser exibido em logs.
