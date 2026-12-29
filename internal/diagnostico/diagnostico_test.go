package diagnostico

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"newlife-painel/internal/config"
	"newlife-painel/internal/mk"
)

func servico(t *testing.T, rotas map[string]string) *Servico {
	t.Helper()
	rotas["/mk/WSAutenticacao.rule"] = `{"Token":"token-de-teste"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := rotas[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	base, _ := url.Parse(server.URL)
	return New(mk.NewClient(config.MK{BaseURL: base, UserToken: "u", Password: "p", Timeout: time.Second, TokenTTL: time.Minute}))
}

func achar(t *testing.T, r Resultado, rota string) Consulta {
	t.Helper()
	for _, c := range r.Consultas {
		if c.Rota == rota {
			return c
		}
	}
	t.Fatalf("consulta %s não encontrada", rota)
	return Consulta{}
}

func TestPorDocumento(t *testing.T) {
	s := servico(t, map[string]string{
		"/mk/WSMKConsultaDoc.rule":                `{"status":"OK","CodigoPessoa":10,"Nome":"Cliente Teste","Outros":[{"CodigoPessoa":"11","Nome":"Outro"}]}`,
		"/mk/WSMKConexoesPorCliente.rule":         `{"status":"OK","Conexoes":[{"codconexao":77,"username":"teste"}]}`,
		"/mk/WSMKConsultaConexaoAutenticada.rule": `{"status":"OK","Agendas:":[{"framedip":"10.0.0.1/32"}]}`,
		"/pessoas/inventory":                      `[{"idSerial":"ABCD1234"}]`,
		"/mk/WSMKAtendimentos.rule": `[{"codigo_cliente":10,"codigo_status":"E","descricao_status":"Em andamento"},
			{"codigo_cliente":99,"codigo_status":"F","descricao_status":"Finalizado","nome":"segredo-alheio"}]`,
	})
	r := s.PorDocumento(t.Context(), "52998224725")
	if r.CdCliente != "10" || len(r.Cadastros) != 2 {
		t.Fatalf("cliente = %q, cadastros = %v", r.CdCliente, r.Cadastros)
	}
	if c := achar(t, r, "/mk/WSMKConsultaConexaoAutenticada.rule"); c.Erro != "" || c.Parametros["codconexao"] != "77" {
		t.Fatalf("conexão autenticada = %+v", c)
	}
	if c := achar(t, r, "/pessoas/inventory"); c.Erro != "" || achar(t, r, "/core-api/pessoas/inventory").HTTP != 404 {
		t.Fatalf("inventário deveria usar o caminho alternativo: %+v", c)
	}
	if c := achar(t, r, "/mk/WSMKContratosPorClienteV2.rule"); c.HTTP != 404 || c.Erro == "" {
		t.Fatalf("falha parcial deveria aparecer: %+v", c)
	}
	if c := achar(t, r, "/mk/WSMKAtendimentos.rule"); len(c.Resposta.([]any)) != 1 || !strings.Contains(c.Nota, "1 deste cliente, de 2") {
		t.Fatalf("atendimentos = %+v", c)
	}
	saida, _ := json.Marshal(r)
	if strings.Contains(string(saida), "segredo-alheio") {
		t.Fatal("dados de outro cliente vazaram")
	}
}

func TestDocumentoNaoEncontrado(t *testing.T) {
	s := servico(t, map[string]string{"/mk/WSMKConsultaDoc.rule": `{"status":"ERRO"}`})
	r := s.PorDocumento(t.Context(), "52998224725")
	if len(r.Consultas) != 1 || r.Consultas[0].Erro == "" {
		t.Fatalf("resultado = %+v", r)
	}
}
