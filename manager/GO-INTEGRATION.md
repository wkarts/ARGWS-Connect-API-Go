# Manager integrado ao Connect API Go

Frontend original do Connect API preservado em layout, marca e licenciamento (ver LICENSE na raiz).
O provider WhatsMeow é identificado corretamente e a tela de criação só oferece o provider implementado.
O build Vue/TypeScript gera arquivos estáticos em dist; Go serve o bundle em /manager/.
Não há Node, Nginx ou segundo contêiner em runtime. Os arquivos antigos de Docker/nginx do Manager
são referências do projeto de origem; para esta distribuição use o Dockerfile da raiz.

Capabilities e flags são fornecidas por /manager/assets/runtime-config.js. Serviços sem implementação
não são anunciados: VoIP, Find Hub, pagamentos e integrações externas carecem de homologação/adapter.
As rotas REST e JSON ainda exigem homologação de interface com conta WhatsApp de teste.
