package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	nomeCookie   = "painel_sessao"
	duracaoLogin = 12 * time.Hour
	maxFalhas    = 5
	espera       = time.Minute
)

// sessoes guarda os logins em memória: reiniciar o servidor exige entrar de novo.
type sessoes struct {
	senha [32]byte

	mu           sync.Mutex
	ativas       map[string]time.Time
	falhas       int
	bloqueadoAte time.Time
}

func novasSessoes(senha string) *sessoes {
	return &sessoes{senha: sha256.Sum256([]byte(senha)), ativas: map[string]time.Time{}}
}

// entrar devolve o identificador da sessão, ou uma mensagem de recusa.
func (s *sessoes) entrar(senha string) (id, recusa string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	agora := time.Now()
	if agora.Before(s.bloqueadoAte) {
		return "", "Muitas tentativas. Aguarde um minuto."
	}
	enviada := sha256.Sum256([]byte(senha))
	if subtle.ConstantTimeCompare(enviada[:], s.senha[:]) != 1 {
		if s.falhas++; s.falhas >= maxFalhas {
			s.falhas, s.bloqueadoAte = 0, agora.Add(espera)
		}
		return "", "Senha incorreta."
	}
	s.falhas = 0
	for antiga, expira := range s.ativas {
		if agora.After(expira) {
			delete(s.ativas, antiga)
		}
	}
	id = rand.Text()
	s.ativas[id] = agora.Add(duracaoLogin)
	return id, ""
}

func (s *sessoes) valida(r *http.Request) bool {
	cookie, err := r.Cookie(nomeCookie)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.ativas[cookie.Value])
}

func (s *servidor) entrar(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	id, recusa := s.sessoes.entrar(r.PostFormValue("senha"))
	if recusa != "" {
		s.pagina(w, http.StatusUnauthorized, "entrar.html", recusa)
		return
	}
	http.SetCookie(w, cookieSessao(r, id, int(duracaoLogin.Seconds())))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *servidor) sair(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(nomeCookie); err == nil {
		s.sessoes.mu.Lock()
		delete(s.sessoes.ativas, cookie.Value)
		s.sessoes.mu.Unlock()
	}
	http.SetCookie(w, cookieSessao(r, "", -1))
	http.Redirect(w, r, "/entrar", http.StatusSeeOther)
}

func cookieSessao(r *http.Request, valor string, idade int) *http.Cookie {
	return &http.Cookie{Name: nomeCookie, Value: valor, Path: "/", MaxAge: idade, HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"}
}

func (s *servidor) comSessao(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.sessoes.valida(r) {
			next(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/teste/") {
			erro(w, http.StatusUnauthorized, "sessao_expirada", "Sua sessão terminou. Entre de novo.")
			return
		}
		http.Redirect(w, r, "/entrar", http.StatusSeeOther)
	}
}
