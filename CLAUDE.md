# newlife_painel

API em Go que consulta o ERP MK Solutions, junta os dados de um cliente e os
entrega prontos para o painel lateral do **Upchat**, que envia o **CPF/CNPJ**.
Tem também uma tela simples, com senha, para testar as consultas ao MK.

Escreva código, comentários, mensagens e documentação em português.

## Situação atual

1. [x] Base: Docker, Postgres, cliente MK e tela de teste
2. [x] `GET /v1/painel` para o Upchat, com o painel montado visível na tela
3. [ ] Testar com clientes reais (online e offline) e preencher "A confirmar no MK"
4. [ ] Publicar na VM (`compose.producao.yaml`) e o Upchat trocar o card para a nossa API
5. [ ] Versão 2.0: serial da ONU, placa, PON e CTO. **Não construir** até o dono
   do projeto definir a fonte (inventário do MK ou comando da OLT)

## Comandos

Não há Go instalado na máquina; tudo roda pelo Docker.

```bash
docker compose up -d --build          # sobe API + Postgres; o build roda vet e testes
docker compose logs --tail=100 painel
docker compose up -d --force-recreate painel   # depois de mudar o .env
# testes e formatação durante o desenvolvimento
docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD":/src -w /src golang:1.27.5 \
  sh -c 'gofmt -l cmd internal && go vet ./... && go test -race ./...'
```

Produção: VM `api.newlifefibra.com.br`, pasta `/root/newlife_painel` (clone do GitHub, com `.env` próprio).
A mesma VM tem o Traefik e o `api-mk-octadesk`: não mexer neles.

```bash
git pull && docker compose -f compose.yaml -f compose.producao.yaml up -d --build
```

Tela: http://127.0.0.1:8090 (porta em `PORTA_LOCAL`, senha em `TELA_SENHA`).

## Estrutura

- `cmd/api`: inicialização; `api healthcheck` é usado pelo Docker
- `internal/config`: variáveis de ambiente e validação
- `internal/documento`: validação de CPF/CNPJ
- `internal/mk`: única porta de saída para o MK (token, HTTP, ocultação de segredos)
- `internal/diagnostico`: consultas da tela de teste, com a resposta original do MK
- `internal/store`: Postgres e migrações SQL (`migrations/NNN_nome.sql`, nunca editar uma já aplicada)
- `internal/httpapi`: rotas, login e a página (`web/`, HTML/CSS/JS puro, sem framework)
- `internal/painel`: agrupamento dos dados para o Upchat

Handler não chama o MK direto, e regra de agrupamento não fica em `mk`.

## Campos do painel e de onde vêm

| Campo | API do MK | Campo do MK |
|---|---|---|
| Plano | `WSMKContratosPorClienteV2` | `plano_acesso` |
| Status do contrato | `WSMKContratosPorClienteV2` | `status_contrato`, `motivo_suspensao` |
| Vencimento (**do contrato**, não da fatura) | `WSMKContratosPorClienteV2` | `previsao_vencimento` |
| Status da conexão (liberada/bloqueada) | `WSMKConexoesPorCliente` | `bloqueada` ("Sim"/"Não"), `motivo_bloqueio` |
| PPPoE | `WSMKConexoesPorCliente` | `username` |
| Conexão (online/offline + IP) | `WSMKConsultaConexaoAutenticada` | `framedip`, sem o `/32` |
| Serial da ONU | versão 2.0 | sempre `null` por enquanto |
| Atendimentos abertos | `WSMKAtendimentos` | `codigo_status` diferente de `F` |
| O.S. abertas | `/core-api/os/pessoa` | `encerrado` diferente de `S` |
| Placa, PON, CTO | versão 2.0 (OLT) | sempre `null` por enquanto |

- `WSMKContratosPorCliente` (V1) é a reserva da V2: só lista contratos ativos e não traz o status.
- **Só contratos com status `Ativo` são enviados** (decisão do dono). Conexão ligada a um contrato suspenso ou
  cancelado sai com `contrato: null`.
- Conexão e contrato se ligam por `contrato` = `codcontrato`; `contrato` pode ser `null`.
- `WSMKAtendimentos` não filtra por cliente: a lista de **30 dias** (0,2 s) fica 1 min em memória, já
  agrupada. Por isso não é copiada para o Postgres, que guarda só o registro de quem foi consultado.

## Contrato da API do Upchat

`GET /v1/painel?documento=<CPF ou CNPJ>`, header `X-API-Key`.

- Sucesso: `{"status":"ok","dados":{...}}`. Erro: `{"status":"erro","erro":{"codigo":"...","mensagem":"..."}}`.
- `dados`: `consultado_em`, `avisos[]` e `clientes[]` (um CPF pode ter vários cadastros; até 5). Cada cliente
  tem `conexoes[]` (com o `contrato` dentro), `contratos_sem_conexao[]`, `atendimentos_abertos` e `os_abertas`
  (`quantidade` e `itens`). Os tipos em `internal/painel/painel.go` são a referência.
- O Upchat depende destes nomes: campo novo pode entrar; renomear ou remover, só em `/v2`.
- Falha parcial não derruba o painel: o campo vem `null` e a fonte entra em `avisos`.
- Falha ao consultar a conexão é `null`, **nunca** "offline".
- HTTP: 400 documento inválido, 401 chave, 404 não encontrado, 502 MK com erro, 504 timeout.

## Card lateral do Upchat

- Card lateral = extensão com contribuição `chatPanel`: um `manifest.json` público (HTTPS, com CORS) que
  aponta para um HTML; o SDK `omni.*` dá o atendimento aberto e o contato (`contact.document` = CPF).
- **Já existe um card do MK** na instância, feito pelo Upchat: `upchat.mksolution-cliente`, ativo para todos.
  Mostra plano, vencimento, PPPoE, bloqueio, online/IP, faturas, atendimentos e O.S. Não mostra ONU, placa, PON
  nem CTO, e usa contratos V1 (só os ativos).
- Ele aceita blocos extras pelo canal da extensão: `POST /api/extensions/{installId}/channel`, tópico `mk`,
  com `cpf_cnpj`, `chatId` ou `telefone`, e `info: [{titulo, campos: [{rotulo, valor, cor}]}]` (até 4 KB).
- **Decidido:** as chamadas ao MK ficam centralizadas aqui. O card do Upchat faz uma única chamada a
  `/v1/painel` com o CPF. O card atual também envia boleto/PIX e desbloqueia conexão, o que a nossa API não faz.
- A wiki (https://wiki.upchat.com.br) exige login.

## Regras do MK

- Token: `/mk/WSAutenticacao.rule` com `cd_servico=9999`; fica em cache por alguns minutos.
- Rotas `/mk/*.rule` exigem `sys=MK0`; as `/core-api/*` só o `token`.
- HTTP 200 pode trazer `"status":"ERRO"`: sempre conferir.
- O.S. do cliente: `/core-api/os/pessoa?pessoa=<código>` (`protocolo`, `dataAbertura`, `defeitoReclamado`,
  `encerrado` S/N). A rota existe no nosso MK e dispensa a data; preferir a `WSMKConsultaOrdemAgendamento`.
- Códigos vêm ora como número, ora como texto: aceitar os dois.
- `WSMKConsultaConexaoAutenticada`: o nosso MK responde em `"conexao"` (`{}` se não há sessão); a documentação
  mostra uma lista em `"Agendas:"`, com dois-pontos. O código aceita os dois.
- `dt_hr_parada` é a **última queda**, não o fim da sessão: pode ser de meses atrás com o cliente online. Só
  indica offline se for depois de `acctstart` e `retornou` não for `S`.
- "Não localizado" (rotas `.rule`) e "Pessoa não encontrada" (core-api, HTTP 400) viram `mk.ErrNaoEncontrado`.
- **Somente endpoints de consulta.** Nada que crie, altere, bloqueie ou desbloqueie.
- Documentação: https://mkloud.atlassian.net/wiki/spaces/MK30/pages/48699908/APIs+gerais
  (os exemplos de resposta são imagens). Projeto de referência: `brunoavila55/api-mk-octadesk`.

## Segurança

- O token do MK vai na query string: nunca logar URL. Erros de rede passam por `erroSemURL`.
- Nunca logar nem gravar CPF/CNPJ, nome, token ou corpo de resposta.
- `WSMKConsultaDoc` pode devolver a senha do SAC: `mk.Ocultar` mascara antes de sair do pacote.
- Segredos só no `.env`, que não vai para o Git. Atualizar o `.env.example` junto.
- Os testes usam `httptest` e dados inventados, nunca o MK real.
- Produção: só com HTTPS, atrás do Traefik (rede `proxy`), sem publicar porta no host.

## A confirmar no MK

- [ ] Inventário: qual campo é o serial real da ONU (`idSerial`, `serialFabricante` ou `macSerial`)
- [ ] Inventário: como separar a ONU do roteador, e se `cdContrato` vem preenchido
- [ ] **Bloqueio (2026-12-29):** o MK de produção não tem a rota do inventário. `/core-api/pessoas/inventory`
  responde 404 `Cannot GET /api/pessoas/inventory`, embora `/core-api/pessoas/id` exista; sem `/core-api` dá 403.
  A documentação exige release 74+. Falta confirmar a versão do MK e do `core-api` com o suporte.
  Depois que o MK avisou que ativou, o 404 continuou. Tudo em `/api/pessoas/*` pede um JWT e recusa o token
  do webservice, então não dá para saber se a rota existe ali. Aguardando o suporte
- [ ] Conexão autenticada: conferir com um cliente real online e um offline
- [x] Token, `WSMKConsultaDoc`, conexões, contratos V1/V2, O.S. e atendimentos respondem com as credenciais atuais
- [x] Atendimentos: `A` = Aguardando, `E` = Em andamento, `F` = Finalizado (cerca de 3.600 em 30 dias, 0,2 s)
- [ ] O.S.: conferir os campos com um cliente que tenha O.S. aberta
- [ ] Contratos V2: valores possíveis de `status_contrato`
