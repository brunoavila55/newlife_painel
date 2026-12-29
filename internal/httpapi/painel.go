package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"newlife-painel/internal/documento"
	"newlife-painel/internal/mk"
	"newlife-painel/internal/painel"
)

const tempoMaximoPainel = 25 * time.Second

// apiPainel atende o Upchat: um CPF/CNPJ entra, tudo do cliente sai.
func (s *servidor) apiPainel(w http.ResponseWriter, r *http.Request) {
	chave := sha256.Sum256([]byte(strings.TrimSpace(r.Header.Get("X-API-Key"))))
	if subtle.ConstantTimeCompare(chave[:], s.chave[:]) != 1 {
		erro(w, http.StatusUnauthorized, "nao_autorizado", "Chave de acesso ausente ou inválida.")
		return
	}
	doc, err := documento.Normalizar(r.URL.Query().Get("documento"))
	if err != nil {
		erro(w, http.StatusBadRequest, "documento_invalido", "Informe um CPF ou CNPJ válido.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), tempoMaximoPainel)
	defer cancel()
	comeco := time.Now()
	status, corpo := s.montarPainel(ctx, doc)
	codigo := ""
	if p, ok := corpo["dados"].(painel.Painel); ok {
		codigo = p.Clientes[0].Codigo
	}
	escrever(w, status, corpo)

	// Fora do contexto da requisição, para registrar mesmo se o Upchat desligar.
	ctx, cancel = context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
	defer cancel()
	if err := s.banco.RegistrarConsulta(ctx, "upchat", codigo, time.Since(comeco)); err != nil {
		s.logger.Error("não foi possível registrar a consulta", "erro", err)
	}
}

func (s *servidor) montarPainel(ctx context.Context, doc string) (int, map[string]any) {
	resultado, err := s.painel.PorDocumento(ctx, doc)
	switch {
	case err == nil:
		return http.StatusOK, map[string]any{"status": "ok", "dados": resultado}
	case errors.Is(err, painel.ErrNaoEncontrado):
		return http.StatusNotFound, corpoErro("nao_encontrado", "Nenhum cliente com este documento no MK.")
	case errors.Is(err, mk.ErrTimeout):
		s.logger.Error("painel: o MK demorou demais")
		return http.StatusGatewayTimeout, corpoErro("mk_timeout", "O MK demorou demais para responder.")
	default:
		s.logger.Error("painel: o MK falhou ao consultar o cadastro")
		return http.StatusBadGateway, corpoErro("mk_indisponivel", "Não foi possível consultar o MK.")
	}
}
