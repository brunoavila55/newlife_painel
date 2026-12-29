package mk

import "strings"

const oculto = "[oculto]"

// Ocultar mascara senhas e tokens em qualquer nível do JSON. O MK devolve, por
// exemplo, a senha do SAC (PassSAC) junto com o cadastro.
func Ocultar(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			name := strings.ToLower(key)
			if item != nil && (strings.Contains(name, "pass") || strings.Contains(name, "senha") || strings.Contains(name, "token")) {
				typed[key] = oculto
			} else {
				typed[key] = Ocultar(item)
			}
		}
	case []any:
		for i := range typed {
			typed[i] = Ocultar(typed[i])
		}
	}
	return value
}
