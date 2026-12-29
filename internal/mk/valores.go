package mk

import (
	"fmt"
	"strings"
	"time"
)

// Objetos devolve os objetos de uma lista JSON; vazio se não for uma lista.
func Objetos(value any) []map[string]any {
	lista, _ := value.([]any)
	var resultado []map[string]any
	for _, item := range lista {
		if object, ok := item.(map[string]any); ok {
			resultado = append(resultado, object)
		}
	}
	return resultado
}

// Texto aceita os códigos do MK, que vêm ora como número, ora como texto.
func Texto(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

// Fuso usado nas datas enviadas ao MK.
var Fuso = carregarFuso()

func carregarFuso() *time.Location {
	local, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		return time.FixedZone("BRT", -3*60*60)
	}
	return local
}
