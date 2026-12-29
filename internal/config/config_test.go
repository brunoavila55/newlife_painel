package config

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	cases := []struct {
		name, senha, base, inseguro string
		ok                          bool
	}{
		{"válida", "senha-de-teste", "https://mk.exemplo", "", true},
		{"senha curta", "curta", "https://mk.exemplo", "", false},
		{"url inválida", "senha-de-teste", "mk.exemplo", "", false},
		{"http recusado", "senha-de-teste", "http://mk.exemplo", "", false},
		{"http confirmado", "senha-de-teste", "http://mk.exemplo", "true", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("TELA_SENHA", c.senha)
			t.Setenv("PAINEL_API_KEY", strings.Repeat("k", 32))
			t.Setenv("MK_BASE_URL", c.base)
			t.Setenv("MK_ALLOW_INSECURE_HTTP", c.inseguro)
			t.Setenv("MK_USER_ACCESS_TOKEN", "")
			cfg, err := Load()
			if (err == nil) != c.ok {
				t.Fatalf("erro = %v, esperado ok = %v", err, c.ok)
			}
			if cfg.MK.Configurado() {
				t.Fatal("não deveria estar configurado sem token")
			}
		})
	}
}
