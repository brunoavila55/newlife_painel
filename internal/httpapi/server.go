// Package httpapi expõe as rotas HTTP e a tela de teste.
package httpapi

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"html/template"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"newlife-painel/internal/diagnostico"
	"newlife-painel/internal/documento"
	"newlife-painel/internal/painel"
)

// TempoMaximoConsulta limita uma pesquisa completa na tela.
const TempoMaximoConsulta = 60 * time.Second

//go:embed web
var web embed.FS

var paginas = template.Must(template.ParseFS(web, "web/*.html"))

type Banco interface {
	Ping(context.Context) error
	RegistrarConsulta(ctx context.Context, origem, cdCliente string, duracao time.Duration) error
}

type Opcoes struct {
	Diagnostico   *diagnostico.Servico
	Painel        *painel.Servico
	Banco         Banco
	Senha         string
	APIKey        string
	MKConfigurado bool
	Logger        *slog.Logger
}

type servidor struct {
	diagnostico   *diagnostico.Servico
	painel        *painel.Servico
	banco         Banco
	sessoes       *sessoes
	chave         [32]byte
	mkConfigurado bool
	logger        *slog.Logger
}

func New(o Opcoes) http.Handler {
	s := &servidor{diagnostico: o.Diagnostico, painel: o.Painel, banco: o.Banco, sessoes: novasSessoes(o.Senha),
		chave: sha256.Sum256([]byte(o.APIKey)), mkConfigurado: o.MKConfigurado, logger: o.Logger}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /v1/painel", s.apiPainel)
	mux.HandleFunc("GET /entrar", func(w http.ResponseWriter, r *http.Request) { s.pagina(w, 200, "entrar.html", "") })
	mux.HandleFunc("POST /entrar", s.entrar)
	mux.HandleFunc("POST /sair", s.sair)
	mux.HandleFunc("GET /app.css", arquivo("web/app.css"))
	mux.HandleFunc("GET /app.js", arquivo("web/app.js"))
	mux.HandleFunc("GET /{$}", s.comSessao(s.inicio))
	mux.HandleFunc("POST /teste/consultar", s.comSessao(s.consultar))
	return cabecalhos(s.log(http.NewCrossOriginProtection().Handler(mux)))
}

func (s *servidor) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.banco.Ping(ctx); err != nil {
		erro(w, http.StatusServiceUnavailable, "banco_indisponivel", "O banco de dados não respondeu.")
		return
	}
	escrever(w, 200, map[string]string{"status": "ok"})
}

func (s *servidor) inicio(w http.ResponseWriter, _ *http.Request) {
	s.pagina(w, 200, "inicio.html", map[string]any{
		"MKConfigurado": s.mkConfigurado,
	})
}

func (s *servidor) consultar(w http.ResponseWriter, r *http.Request) {
	var entrada struct {
		Tipo  string `json:"tipo"`
		Valor string `json:"valor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&entrada); err != nil {
		erro(w, 400, "corpo_invalido", "Não foi possível ler os dados enviados.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), TempoMaximoConsulta)
	defer cancel()
	comeco := time.Now()
	var resultado diagnostico.Resultado
	var montado any // o que o Upchat recebe; só na busca por documento
	switch entrada.Tipo {
	case "documento":
		doc, err := documento.Normalizar(entrada.Valor)
		if err != nil {
			erro(w, 400, "documento_invalido", "Informe um CPF ou CNPJ válido.")
			return
		}
		var wg sync.WaitGroup
		wg.Go(func() { _, montado = s.montarPainel(ctx, doc) })
		resultado = s.diagnostico.PorDocumento(ctx, doc)
		wg.Wait()
	case "codigo":
		codigo := strings.TrimSpace(entrada.Valor)
		if !soDigitos(codigo) || len(codigo) > 12 {
			erro(w, 400, "codigo_invalido", "O código do cliente deve ter só números.")
			return
		}
		resultado = s.diagnostico.PorCliente(ctx, codigo)
	default:
		erro(w, 400, "tipo_invalido", "Escolha CPF/CNPJ ou código do cliente.")
		return
	}

	for _, c := range resultado.Consultas {
		if c.Erro != "" { // sem o texto do erro nem os parâmetros: podem conter o CPF
			s.logger.Warn("consulta ao MK falhou", "rota", c.Rota, "http", c.HTTP)
		}
	}
	if err := s.banco.RegistrarConsulta(ctx, "tela", resultado.CdCliente, time.Since(comeco)); err != nil {
		s.logger.Error("não foi possível registrar a consulta", "erro", err)
	}
	escrever(w, 200, map[string]any{"status": "ok", "dados": resultado, "painel": montado})
}

func (s *servidor) pagina(w http.ResponseWriter, status int, nome string, dados any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := paginas.ExecuteTemplate(w, nome, dados); err != nil {
		s.logger.Error("não foi possível montar a página", "pagina", nome, "erro", err)
	}
}

func arquivo(nome string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, web, nome) }
}

func soDigitos(value string) bool {
	return value != "" && strings.Trim(value, "0123456789") == ""
}

func escrever(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func erro(w http.ResponseWriter, status int, codigo, mensagem string) {
	escrever(w, status, corpoErro(codigo, mensagem))
}

func corpoErro(codigo, mensagem string) map[string]any {
	return map[string]any{"status": "erro", "erro": map[string]string{"codigo": codigo, "mensagem": mensagem}}
}

func cabecalhos(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		// Com "no-referrer" o navegador manda "Origin: null" e o login é recusado.
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

type gravador struct {
	http.ResponseWriter
	status int
}

func (g *gravador) WriteHeader(status int) {
	g.status = status
	g.ResponseWriter.WriteHeader(status)
}

// log registra só método, caminho e status; nunca a query string.
func (s *servidor) log(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			next.ServeHTTP(w, r)
			return
		}
		comeco, g := time.Now(), &gravador{ResponseWriter: w, status: 200}
		next.ServeHTTP(g, r)
		s.logger.Info("requisição", "metodo", r.Method, "caminho", r.URL.Path, "status", g.status, "ms", time.Since(comeco).Milliseconds())
	})
}
