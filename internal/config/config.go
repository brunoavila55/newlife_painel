// Package config lê e valida as variáveis de ambiente.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

type Config struct {
	TelaSenha string
	APIKey    string // chave que o Upchat envia em X-API-Key
	MK        MK
}

type MK struct {
	BaseURL     *url.URL
	ServiceCode string
	UserToken   string
	Password    string
	Timeout     time.Duration
	TokenTTL    time.Duration
}

// Configurado indica se há credenciais. Sem elas o servidor sobe mesmo assim,
// e a tela avisa o que falta.
func (m MK) Configurado() bool { return m.UserToken != "" && m.Password != "" }

func Load() (Config, error) {
	cfg := Config{
		TelaSenha: env("TELA_SENHA", ""),
		APIKey:    env("PAINEL_API_KEY", ""),
		MK: MK{
			ServiceCode: env("MK_SERVICE_CODE", "9999"),
			UserToken:   env("MK_USER_ACCESS_TOKEN", ""),
			Password:    env("MK_WEBSERVICE_COUNTER_PASSWORD", ""),
		},
	}
	if utf8.RuneCountInString(cfg.TelaSenha) < 12 {
		return Config{}, errors.New("TELA_SENHA deve ter pelo menos 12 caracteres")
	}
	if len(cfg.APIKey) < 32 {
		return Config{}, errors.New("PAINEL_API_KEY deve ter pelo menos 32 caracteres")
	}
	base, err := url.Parse(env("MK_BASE_URL", ""))
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return Config{}, errors.New("MK_BASE_URL deve ser uma URL http(s) completa")
	}
	if base.Scheme == "http" && env("MK_ALLOW_INSECURE_HTTP", "") != "true" {
		return Config{}, errors.New("MK_BASE_URL usa HTTP sem criptografia; confirme com MK_ALLOW_INSECURE_HTTP=true")
	}
	cfg.MK.BaseURL = base
	if cfg.MK.Timeout, err = duration("MK_HTTP_TIMEOUT", 20*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.MK.TokenTTL, err = duration("MK_TOKEN_TTL", 5*time.Minute); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func env(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func duration(name string, fallback time.Duration) (time.Duration, error) {
	raw := env(name, "")
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s deve ser uma duração positiva, como 20s", name)
	}
	return value, nil
}
