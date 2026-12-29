package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"newlife-painel/internal/config"
	"newlife-painel/internal/diagnostico"
	"newlife-painel/internal/mk"
	"newlife-painel/internal/painel"
)

type bancoFalso struct{}

func (bancoFalso) Ping(context.Context) error { return nil }
func (bancoFalso) RegistrarConsulta(context.Context, string, string, time.Duration) error {
	return nil
}

const (
	senhaTeste = "senha-de-teste-123"
	chaveTeste = "chave-de-teste-com-mais-de-32-caracteres"
)

func novo(t *testing.T) (http.Handler, *bytes.Buffer) {
	t.Helper()
	logs := &bytes.Buffer{}
	base, _ := url.Parse("http://127.0.0.1:1")
	client := mk.NewClient(config.MK{BaseURL: base, UserToken: "u", Password: "p", Timeout: time.Second})
	logger := slog.New(slog.NewTextHandler(logs, nil))
	return New(Opcoes{Diagnostico: diagnostico.New(client), Painel: painel.New(client, logger), Banco: bancoFalso{},
		Senha: senhaTeste, APIKey: chaveTeste, Logger: logger}), logs
}

func pedir(h http.Handler, method, path, tipo, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", tipo)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func login(h http.Handler, senha string) *httptest.ResponseRecorder {
	return pedir(h, "POST", "/entrar", "application/x-www-form-urlencoded", url.Values{"senha": {senha}}.Encode(), nil)
}

func TestSemSessao(t *testing.T) {
	h, _ := novo(t)
	if w := pedir(h, "GET", "/", "", "", nil); w.Code != 303 {
		t.Fatalf("início = %d", w.Code)
	}
	falso := &http.Cookie{Name: nomeCookie, Value: "inventado"}
	if w := pedir(h, "POST", "/teste/consultar", "application/json", `{}`, falso); w.Code != 401 {
		t.Fatalf("consulta = %d", w.Code)
	}
}

func TestLoginBloqueiaDepoisDeFalhas(t *testing.T) {
	h, _ := novo(t)
	for range maxFalhas {
		if w := login(h, "errada"); w.Code != 401 {
			t.Fatalf("código = %d", w.Code)
		}
	}
	if w := login(h, senhaTeste); w.Code != 401 || !strings.Contains(w.Body.String(), "Aguarde") {
		t.Fatalf("deveria estar bloqueado: %d", w.Code)
	}
}

func TestConsultar(t *testing.T) {
	h, logs := novo(t)
	cookie := login(h, senhaTeste).Result().Cookies()[0]
	if w := pedir(h, "GET", "/", "", "", cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "MK_USER_ACCESS_TOKEN") {
		t.Fatalf("a página deveria avisar que faltam credenciais: %d", w.Code)
	}
	cases := map[string]int{
		`{"tipo":"documento","valor":"529.982.247-25"}`: 200,
		`{"tipo":"documento","valor":"123"}`:            400,
		`{"tipo":"codigo","valor":"12a"}`:               400,
		`{"tipo":"outro","valor":"12"}`:                 400,
		`não é json`:                                    400,
	}
	for body, want := range cases {
		if w := pedir(h, "POST", "/teste/consultar", "application/json", body, cookie); w.Code != want {
			t.Errorf("%s = %d, esperado %d", body, w.Code, want)
		}
	}
	if strings.Contains(logs.String(), "52998224725") || strings.Contains(logs.String(), "529.982") {
		t.Fatal("CPF apareceu no log")
	}
	pedir(h, "POST", "/sair", "", "", cookie)
	if w := pedir(h, "GET", "/", "", "", cookie); w.Code != 303 {
		t.Fatalf("a sessão deveria ter terminado: %d", w.Code)
	}
}

func TestOrigem(t *testing.T) {
	h, _ := novo(t)
	if got := pedir(h, "GET", "/entrar", "", "", nil).Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("Referrer-Policy = %q", got)
	}
	r := httptest.NewRequest("POST", "/entrar", nil)
	r.Header.Set("Origin", "https://outro-site.exemplo")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("envio de outro site = %d, esperado 403", w.Code)
	}
}

func TestAPIPainel(t *testing.T) {
	h, logs := novo(t) // o MK deste teste está fora do ar
	cases := []struct {
		chave, documento string
		want             int
	}{
		{"", "52998224725", 401},
		{"errada", "52998224725", 401},
		{chaveTeste, "123", 400},
		{chaveTeste, "", 400},
		{chaveTeste, "529.982.247-25", 502},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/v1/painel?documento="+c.documento, nil)
		r.Header.Set("X-API-Key", c.chave)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want || !strings.Contains(w.Body.String(), `"status":"erro"`) {
			t.Errorf("%q = %d %s, esperado %d", c.documento, w.Code, w.Body, c.want)
		}
	}
	if strings.Contains(logs.String(), "52998224725") || strings.Contains(logs.String(), chaveTeste) {
		t.Fatal("CPF ou chave apareceu no log")
	}
}
