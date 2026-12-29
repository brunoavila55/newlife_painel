// Package mk é a única porta de saída para o ERP MK Solutions.
// Só deve conter endpoints de consulta.
package mk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"newlife-painel/internal/config"
)

// A lista de atendimentos cobre todos os clientes do período, daí o limite alto.
const maxBody = 32 << 20

var (
	ErrNaoConfigurado = errors.New("credenciais do MK não preenchidas no .env")
	ErrTimeout        = errors.New("o MK demorou demais para responder")
	// ErrNaoEncontrado: o MK respondeu bem, mas não tem o registro pedido.
	ErrNaoEncontrado = errors.New("registro não encontrado no MK")
)

type Client struct {
	cfg  config.MK
	http *http.Client

	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

func NewClient(cfg config.MK) *Client {
	return &Client{cfg: cfg, http: &http.Client{
		Timeout: cfg.Timeout,
		// Um redirecionamento poderia levar o token para outro servidor.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Resposta é o retorno do MK, já sem senhas e tokens.
type Resposta struct {
	HTTP  int
	JSON  any    // conteúdo decodificado; nil se não for JSON
	Texto string // início do corpo, quando não é JSON
}

// Get consulta uma rota do MK. O token (e sys=MK0 nas rotas .rule) é incluído aqui.
func (c *Client) Get(ctx context.Context, path string, params url.Values) (Resposta, error) {
	token, err := c.getToken(ctx)
	if err != nil {
		return Resposta{}, fmt.Errorf("autenticação: %w", err)
	}
	query := url.Values{"token": {token}}
	for name, values := range params {
		query[name] = values
	}
	status, body, err := c.do(ctx, path, query)
	if err != nil {
		return Resposta{}, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		c.descartarToken(token)
	}

	resposta := Resposta{HTTP: status}
	for _, segredo := range []string{token, c.cfg.UserToken, c.cfg.Password} {
		if len(segredo) >= 6 {
			body = bytes.ReplaceAll(body, []byte(segredo), []byte(oculto))
		}
	}
	if value, ok := decode(body); ok {
		resposta.JSON = Ocultar(value)
	} else {
		resposta.Texto = inicio(string(body), 500)
	}
	object, _ := resposta.JSON.(map[string]any)
	if naoEncontrado(object) {
		return resposta, fmt.Errorf("%w: %s", ErrNaoEncontrado, inicio(mensagemDe(object), 200))
	}
	if status < 200 || status > 299 {
		return resposta, fmt.Errorf("o MK respondeu HTTP %d", status)
	}
	if resposta.JSON == nil {
		return resposta, errors.New("o MK não devolveu JSON")
	}
	if strings.EqualFold(Texto(object["status"]), "ERRO") {
		return resposta, fmt.Errorf("o MK respondeu status \"ERRO\": %s", inicio(mensagemDe(object), 200))
	}
	return resposta, nil
}

func mensagemDe(object map[string]any) string {
	if mensagem := Texto(object["Mensagem"]); mensagem != "" {
		return mensagem
	}
	return Texto(object["message"])
}

// naoEncontrado reconhece as duas formas vistas no nosso MK: "Cliente não
// localizado." nas rotas .rule e "Pessoa não encontrada." no core-api.
func naoEncontrado(object map[string]any) bool {
	status := strings.ToLower(Texto(object["status"]))
	if status != "erro" && status != "error" {
		return false
	}
	mensagem := strings.ToLower(mensagemDe(object))
	return strings.Contains(mensagem, "não localizad") || strings.Contains(mensagem, "não encontrad")
}

func (c *Client) getToken(ctx context.Context) (string, error) {
	if !c.cfg.Configurado() {
		return "", ErrNaoConfigurado
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Now().Before(c.expiresAt) {
		return c.token, nil
	}
	status, body, err := c.do(ctx, "/mk/WSAutenticacao.rule", url.Values{
		"token":      {c.cfg.UserToken},
		"password":   {c.cfg.Password},
		"cd_servico": {c.cfg.ServiceCode},
	})
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("o MK respondeu HTTP %d", status)
	}
	var parsed struct{ Token string }
	if err := json.Unmarshal(body, &parsed); err != nil || strings.TrimSpace(parsed.Token) == "" {
		return "", errors.New("o MK não devolveu um token; confira as credenciais e o IP liberado")
	}
	c.token, c.expiresAt = strings.TrimSpace(parsed.Token), time.Now().Add(c.cfg.TokenTTL)
	return c.token, nil
}

func (c *Client) descartarToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token == token {
		c.token = ""
	}
}

func (c *Client) do(ctx context.Context, path string, query url.Values) (int, []byte, error) {
	if strings.HasSuffix(path, ".rule") {
		query.Set("sys", "MK0")
	}
	target := c.cfg.BaseURL.ResolveReference(&url.URL{Path: path, RawQuery: query.Encode()})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return 0, nil, errors.New("não foi possível montar a requisição ao MK")
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return 0, nil, erroSemURL(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return 0, nil, erroSemURL(err)
	}
	if len(body) > maxBody {
		return 0, nil, errors.New("a resposta do MK passou do tamanho máximo")
	}
	return response.StatusCode, body, nil
}

// erroSemURL descarta a URL que o *url.Error carrega, pois ela contém o token.
func erroSemURL(err error) error {
	var timeout interface{ Timeout() bool }
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return ErrTimeout
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return fmt.Errorf("não foi possível falar com o MK: %w", err)
}

func decode(body []byte) (any, bool) {
	if !utf8.Valid(body) { // algumas instalações respondem em ISO-8859-1
		runes := make([]rune, len(body))
		for i, b := range body {
			runes[i] = rune(b)
		}
		body = []byte(string(runes))
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) != nil || value == nil {
		return nil, false
	}
	return value, true
}

func inicio(text string, limit int) string {
	runes := []rune(strings.ToValidUTF8(strings.TrimSpace(text), "?"))
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return string(runes)
}
