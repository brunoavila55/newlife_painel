package mk

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"newlife-painel/internal/config"
)

const tokenTeste = "token-temporario-123"

func novoCliente(t *testing.T, handler http.HandlerFunc) (*Client, *atomic.Int32) {
	t.Helper()
	logins := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mk/WSAutenticacao.rule" {
			logins.Add(1)
			fmt.Fprintf(w, `{"Token":%q}`, tokenTeste)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	base, _ := url.Parse(server.URL)
	return NewClient(config.MK{BaseURL: base, UserToken: "usuario-secreto", Password: "contra-senha",
		Timeout: 200 * time.Millisecond, TokenTTL: time.Minute}), logins
}

func TestGetUsaTokenEmCacheEOcultaSegredos(t *testing.T) {
	client, logins := novoCliente(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("sys") != "MK0" || r.URL.Query().Get("token") != tokenTeste {
			t.Errorf("parâmetros incorretos")
		}
		fmt.Fprintf(w, `{"status":"OK","CodigoPessoa":123,"PassSAC":"abc","eco":"x %s"}`, tokenTeste)
	})
	for range 2 {
		got, err := client.Get(t.Context(), "/mk/X.rule", nil)
		if err != nil {
			t.Fatal(err)
		}
		object := got.JSON.(map[string]any)
		if object["PassSAC"] != oculto || object["eco"] != "x "+oculto {
			t.Fatalf("segredo vazou: %v", object)
		}
		if fmt.Sprint(object["CodigoPessoa"]) != "123" {
			t.Fatalf("código = %v", object["CodigoPessoa"])
		}
	}
	if logins.Load() != 1 {
		t.Fatalf("logins = %d, esperado 1", logins.Load())
	}
}

func TestGetErros(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"status ERRO": func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"status":"ERRO"}`) },
		"HTTP 500":    func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "falha", 500) },
		"HTML":        func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<html>`) },
		"redireciona": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/outro", 302) },
	}
	for name, handler := range cases {
		t.Run(name, func(t *testing.T) {
			client, _ := novoCliente(t, handler)
			if _, err := client.Get(t.Context(), "/mk/X.rule", nil); err == nil {
				t.Fatal("esperava erro")
			}
		})
	}
}

func TestTimeoutNaoVazaToken(t *testing.T) {
	client, _ := novoCliente(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	_, err := client.Get(t.Context(), "/mk/X.rule", nil)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("erro = %v", err)
	}
}

func TestErroDeRedeNaoVazaCredenciais(t *testing.T) {
	base, _ := url.Parse("http://127.0.0.1:1")
	client := NewClient(config.MK{BaseURL: base, UserToken: "usuario-secreto", Password: "contra-senha", Timeout: time.Second})
	_, err := client.Get(t.Context(), "/mk/X.rule", nil)
	if err == nil || strings.Contains(err.Error(), "secreto") || strings.Contains(err.Error(), "contra") {
		t.Fatalf("erro = %v", err)
	}
}

func Test401RenovaToken(t *testing.T) {
	client, logins := novoCliente(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) })
	client.Get(t.Context(), "/mk/X.rule", nil)
	client.Get(t.Context(), "/mk/X.rule", nil)
	if logins.Load() != 2 {
		t.Fatalf("logins = %d, esperado 2", logins.Load())
	}
}
