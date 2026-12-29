// Package documento valida CPF e CNPJ.
package documento

import (
	"errors"
	"strings"
)

var ErrInvalido = errors.New("CPF ou CNPJ inválido")

// Normalizar remove a pontuação e confere os dígitos verificadores.
// Aceita apenas CNPJ numérico.
func Normalizar(value string) (string, error) {
	digits := strings.NewReplacer(".", "", "-", "", "/", "", " ", "").Replace(strings.TrimSpace(value))
	for _, r := range digits {
		if r < '0' || r > '9' {
			return "", ErrInvalido
		}
	}
	var base, maxWeight int
	switch len(digits) {
	case 11:
		base, maxWeight = 9, 11
	case 14:
		base, maxWeight = 12, 9
	default:
		return "", ErrInvalido
	}
	if strings.Count(digits, digits[:1]) == len(digits) {
		return "", ErrInvalido
	}
	for size := base; size < len(digits); size++ {
		if digits[size] != checkDigit(digits[:size], maxWeight) {
			return "", ErrInvalido
		}
	}
	return digits, nil
}

func checkDigit(digits string, maxWeight int) byte {
	sum, weight := 0, 2
	for i := len(digits) - 1; i >= 0; i-- {
		sum += int(digits[i]-'0') * weight
		if weight++; weight > maxWeight {
			weight = 2
		}
	}
	if rest := sum % 11; rest >= 2 {
		return byte('0' + 11 - rest)
	}
	return '0'
}
