package painel

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"newlife-painel/internal/config"
	"newlife-painel/internal/mk"
)

func servico(t *testing.T, rotas map[string]string) (*Servico, *atomic.Int32) {
	t.Helper()
	listas := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mk/WSAutenticacao.rule" {
			fmt.Fprint(w, `{"Token":"token-de-teste"}`)
			return
		}
		if r.URL.Path == "/mk/WSMKAtendimentos.rule" {
			listas.Add(1)
		}
		body, ok := rotas[r.URL.Path+"?"+r.URL.Query().Get("codconexao")]
		if !ok {
			body, ok = rotas[r.URL.Path]
		}
		if !ok {
			http.Error(w, "falha", 500)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	base, _ := url.Parse(server.URL)
	client := mk.NewClient(config.MK{BaseURL: base, UserToken: "u", Password: "p", Timeout: time.Second, TokenTTL: time.Minute})
	return New(client, slog.New(slog.NewTextHandler(io.Discard, nil))), listas
}

func completo() map[string]string {
	return map[string]string{
		"/mk/WSMKConsultaDoc.rule": `{"status":"OK","CodigoPessoa":10,"Nome":"Cliente Teste","Situacao":"Ativo","PassSAC":"nao-pode-sair","Outros":[]}`,
		"/mk/WSMKContratosPorClienteV2.rule": `{"status":"OK","Contratos":[
			{"codcontrato":5,"plano_acesso":"500MB","status_contrato":"Ativo","previsao_vencimento":"2027-05-10","motivo_suspensao":null},
			{"codcontrato":6,"plano_acesso":"TV","status_contrato":"Cancelado","previsao_vencimento":"2025-01-10"},
			{"codcontrato":7,"plano_acesso":"Fixo","status_contrato":"Ativo"},
			{"codcontrato":8,"plano_acesso":"300MB","status_contrato":"Suspenso"}]}`,
		"/mk/WSMKConexoesPorCliente.rule": `{"status":"OK","Conexoes":[
			{"codconexao":77,"contrato":"5","username":"cliente.a","bloqueada":"Não"},
			{"codconexao":78,"contrato":8,"username":"cliente.b","bloqueada":"Sim","motivo_bloqueio":"Falta Pagamento"},
			{"codconexao":79,"contrato":null,"username":"cliente.c","bloqueada":"Não"}]}`,
		"/mk/WSMKConsultaConexaoAutenticada.rule?77": `{"status":"OK","conexao":{"codconexao":77,"framedip":"10.0.0.9/32","tempo":"4 dias"}}`,
		"/mk/WSMKConsultaConexaoAutenticada.rule?78": `{"status":"OK","conexao":{}}`,
		"/mk/WSMKConsultaConexaoAutenticada.rule?79": `{"status":"OK","outra_coisa":1}`,
		"/core-api/os/pessoa":                        `[{"id":1,"protocolo":"2612.1","encerrado":"N","tipo":{"descricao":"Reparo"}},{"id":2,"encerrado":"S"}]`,
		"/mk/WSMKAtendimentos.rule": `[{"codigo_atendimento":1,"codigo_cliente":10,"codigo_status":"E","data_abertura":"2026-12-01","hr_abertura":"10:00:00"},
			{"codigo_atendimento":2,"codigo_cliente":10,"codigo_status":"F"},{"codigo_atendimento":3,"codigo_cliente":99,"codigo_status":"A"}]`,
	}
}

func TestPainelCompleto(t *testing.T) {
	s, listas := servico(t, completo())
	p, err := s.PorDocumento(t.Context(), "52998224725")
	if err != nil {
		t.Fatal(err)
	}
	c := p.Clientes[0]
	online, bloqueada, incerta := c.Conexoes[0], c.Conexoes[1], c.Conexoes[2]
	if !*online.Online || *online.IP != "10.0.0.9" || *online.Contrato.Plano != "500MB" || *online.Contrato.Vencimento != "2027-05-10" || *online.Status != "liberada" {
		t.Errorf("conexão online = %+v", online)
	}
	if *bloqueada.Online || bloqueada.IP != nil || *bloqueada.Status != "bloqueada" || *bloqueada.MotivoBloqueio != "Falta Pagamento" {
		t.Errorf("conexão bloqueada = %+v", bloqueada)
	}
	if bloqueada.Contrato != nil {
		t.Errorf("contrato suspenso não deveria aparecer: %+v", bloqueada.Contrato)
	}
	if incerta.Online != nil {
		t.Error("formato desconhecido não pode virar offline")
	}
	if len(p.Avisos) != 1 || !strings.Contains(p.Avisos[0], "online") {
		t.Errorf("avisos = %v", p.Avisos)
	}
	if len(c.ContratosSemConexao) != 1 || c.ContratosSemConexao[0].Codigo != "7" {
		t.Errorf("contratos sem conexão = %v", c.ContratosSemConexao)
	}
	if c.Atendimentos.Quantidade != 1 || c.OrdensServico.Quantidade != 1 || *c.OrdensServico.Itens[0].Descricao != "Reparo" {
		t.Errorf("abertos = %+v %+v", c.Atendimentos, c.OrdensServico)
	}
	saida, _ := json.Marshal(p)
	if !strings.Contains(string(saida), `"onu_serial":null`) || strings.Contains(string(saida), "nao-pode-sair") {
		t.Errorf("saída = %s", saida)
	}
	s.PorDocumento(t.Context(), "52998224725")
	if listas.Load() != 1 {
		t.Errorf("a lista de atendimentos deveria vir da memória: %d chamadas", listas.Load())
	}
}

func TestFalhaParcialNaoDerruba(t *testing.T) {
	rotas := completo()
	for _, rota := range []string{"/core-api/os/pessoa", "/mk/WSMKAtendimentos.rule", "/mk/WSMKContratosPorClienteV2.rule"} {
		delete(rotas, rota)
	}
	rotas["/mk/WSMKContratosPorCliente.rule"] = `{"status":"OK","ContratosAtivos":[{"codcontrato":5,"plano_acesso":"500MB"}]}`
	s, _ := servico(t, rotas)
	p, err := s.PorDocumento(t.Context(), "52998224725")
	if err != nil {
		t.Fatal(err)
	}
	c := p.Clientes[0]
	if c.OrdensServico != nil || c.Atendimentos != nil || len(p.Avisos) != 3 {
		t.Errorf("O.S. = %v, atendimentos = %v, avisos = %v", c.OrdensServico, c.Atendimentos, p.Avisos)
	}
	if *c.Conexoes[0].Contrato.Status != "Ativo" || *c.Conexoes[0].Contrato.Plano != "500MB" {
		t.Errorf("deveria usar a V1: %+v", c.Conexoes[0].Contrato)
	}
}

func TestErrosDoCadastro(t *testing.T) {
	s, _ := servico(t, map[string]string{"/mk/WSMKConsultaDoc.rule": `{"status":"ERRO","Num. ERRO":"003","Mensagem":"Documento não localizado."}`})
	if _, err := s.PorDocumento(t.Context(), "52998224725"); !errors.Is(err, ErrNaoEncontrado) {
		t.Errorf("erro = %v", err)
	}
	s, _ = servico(t, map[string]string{})
	if _, err := s.PorDocumento(t.Context(), "52998224725"); err == nil || errors.Is(err, ErrNaoEncontrado) {
		t.Errorf("falha do MK não pode virar 'não encontrado': %v", err)
	}
}

func TestQuedaAntigaNaoEOffline(t *testing.T) {
	cases := map[string]struct {
		sessao string
		online bool
	}{
		"queda antiga com retorno": {`"acctstart":"2026-12-26 08:00:00.0","dt_hr_parada":"2026-09-14 15:00:00.0","retornou":"S"`, true},
		"queda antiga sem retorno": {`"acctstart":"2026-12-26 08:00:00.0","dt_hr_parada":"2026-09-14 15:00:00.0","retornou":"N"`, true},
		"caiu e voltou":            {`"acctstart":"2026-12-26 08:00:00.0","dt_hr_parada":"2026-12-27 15:00:00.0","retornou":"S"`, true},
		"caiu e não voltou":        {`"acctstart":"2026-12-26 08:00:00.0","dt_hr_parada":"2026-12-27 15:00:00.0","retornou":"N"`, false},
		"sessão encerrada":         {`"acctstart":"2026-12-26 08:00:00.0","acctstop":"2026-12-27 15:00:00.0"`, false},
	}
	for nome, c := range cases {
		t.Run(nome, func(t *testing.T) {
			rotas := completo()
			rotas["/mk/WSMKConsultaConexaoAutenticada.rule?77"] = `{"status":"OK","conexao":{"codconexao":77,"framedip":"10.0.0.9/32",` + c.sessao + `}}`
			s, _ := servico(t, rotas)
			p, err := s.PorDocumento(t.Context(), "52998224725")
			if err != nil {
				t.Fatal(err)
			}
			conexao := p.Clientes[0].Conexoes[0]
			if *conexao.Online != c.online || (conexao.IP != nil) != c.online {
				t.Errorf("online = %v, ip = %v", *conexao.Online, conexao.IP)
			}
		})
	}
}
