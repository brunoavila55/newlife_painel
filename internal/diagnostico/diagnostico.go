// Package diagnostico faz as consultas da tela de teste e devolve a resposta
// original de cada API do MK, para descobrirmos o que cada campo traz.
package diagnostico

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"newlife-painel/internal/mk"
)

const (
	maxConexoes      = 10
	diasAtendimentos = 30
	formatoData      = "2006-01-02"
)

type Servico struct{ mk *mk.Client }

func New(client *mk.Client) *Servico { return &Servico{mk: client} }

// Consulta é o resultado de uma API do MK, como aparece na tela.
type Consulta struct {
	Titulo     string            `json:"titulo"`
	Rota       string            `json:"rota"`
	Parametros map[string]string `json:"parametros"`
	HTTP       int               `json:"http,omitempty"`
	DuracaoMS  int64             `json:"duracao_ms"`
	Erro       string            `json:"erro,omitempty"`
	Nota       string            `json:"nota,omitempty"`
	Resposta   any               `json:"resposta"`
}

type Cadastro struct {
	Codigo   string `json:"codigo"`
	Nome     string `json:"nome"`
	Situacao string `json:"situacao,omitempty"`
}

type Resultado struct {
	CdCliente string     `json:"cd_cliente"`
	Cadastros []Cadastro `json:"cadastros"`
	Consultas []Consulta `json:"consultas"`
}

// PorDocumento localiza o cadastro pelo CPF/CNPJ (já validado) e consulta tudo dele.
func (s *Servico) PorDocumento(ctx context.Context, documento string) Resultado {
	busca := s.consultar(ctx, "Cadastro pelo CPF/CNPJ", "/mk/WSMKConsultaDoc.rule", map[string]string{"doc": documento})
	cadastros := lerCadastros(busca.Resposta)
	if busca.Erro != "" || len(cadastros) == 0 {
		return Resultado{Cadastros: cadastros, Consultas: []Consulta{busca}}
	}
	resultado := s.PorCliente(ctx, cadastros[0].Codigo)
	resultado.Cadastros = cadastros
	resultado.Consultas = append([]Consulta{busca}, resultado.Consultas...)
	return resultado
}

// PorCliente consulta, em paralelo, todas as APIs candidatas para um código de cliente.
func (s *Servico) PorCliente(ctx context.Context, cdCliente string) Resultado {
	cliente := map[string]string{"cd_cliente": cdCliente}
	tarefas := []func() []Consulta{
		func() []Consulta { return s.inventario(ctx, cdCliente) },
		func() []Consulta { return s.conexoes(ctx, cliente) },
		func() []Consulta {
			return []Consulta{s.consultar(ctx, "Contratos (V2, com status)", "/mk/WSMKContratosPorClienteV2.rule", cliente)}
		},
		func() []Consulta {
			return []Consulta{s.consultar(ctx, "Contratos ativos (V1)", "/mk/WSMKContratosPorCliente.rule", cliente)}
		},
		func() []Consulta {
			return []Consulta{s.consultar(ctx, "Ordens de serviço", "/core-api/os/pessoa", map[string]string{"pessoa": cdCliente})}
		},
		func() []Consulta { return []Consulta{s.atendimentos(ctx, cdCliente)} },
	}
	partes := make([][]Consulta, len(tarefas))
	var wg sync.WaitGroup
	for i, tarefa := range tarefas {
		wg.Go(func() { partes[i] = tarefa() })
	}
	wg.Wait()

	resultado := Resultado{CdCliente: cdCliente, Cadastros: []Cadastro{}}
	for _, parte := range partes {
		resultado.Consultas = append(resultado.Consultas, parte...)
	}
	return resultado
}

// inventario tenta o caminho com /core-api e, se vier 404, também o da
// documentação. Devolve as duas tentativas: o 404 pode ser "rota inexistente"
// ou "cliente sem inventário", e só o corpo da resposta diz qual.
func (s *Servico) inventario(ctx context.Context, cdCliente string) []Consulta {
	const titulo = "Inventário (serial da ONU)"
	params := map[string]string{"id": cdCliente}
	tentativas := []Consulta{s.consultar(ctx, titulo, "/core-api/pessoas/inventory", params)}
	if tentativas[0].HTTP == http.StatusNotFound {
		tentativas = append(tentativas, s.consultar(ctx, titulo+", sem /core-api", "/pessoas/inventory", params))
	}
	return tentativas
}

func (s *Servico) conexoes(ctx context.Context, cliente map[string]string) []Consulta {
	lista := s.consultar(ctx, "Conexões (PPPoE e bloqueio)", "/mk/WSMKConexoesPorCliente.rule", cliente)
	var codigos []string
	if object, ok := lista.Resposta.(map[string]any); ok {
		for _, item := range mk.Objetos(object["Conexoes"]) {
			if codigo := mk.Texto(item["codconexao"]); codigo != "" {
				codigos = append(codigos, codigo)
			}
		}
	}
	if len(codigos) > maxConexoes {
		lista.Nota = fmt.Sprintf("O cliente tem %d conexões; o online/IP foi consultado só nas %d primeiras.", len(codigos), maxConexoes)
		codigos = codigos[:maxConexoes]
	}
	resultado := make([]Consulta, len(codigos)+1)
	resultado[0] = lista
	var wg sync.WaitGroup
	for i, codigo := range codigos {
		wg.Go(func() {
			resultado[i+1] = s.consultar(ctx, "Online e IP da conexão "+codigo, "/mk/WSMKConsultaConexaoAutenticada.rule",
				map[string]string{"codconexao": codigo})
		})
	}
	wg.Wait()
	return resultado
}

// atendimentos mostra só os do cliente: a API devolve os de todos.
func (s *Servico) atendimentos(ctx context.Context, cdCliente string) Consulta {
	hoje := time.Now().In(mk.Fuso)
	consulta := s.consultar(ctx, "Atendimentos (últimos 30 dias)", "/mk/WSMKAtendimentos.rule", map[string]string{
		"data_inicio":  hoje.AddDate(0, 0, -diasAtendimentos).Format(formatoData),
		"data_termino": hoje.Format(formatoData),
	})
	lista, ok := consulta.Resposta.([]any)
	if !ok {
		if consulta.Erro == "" {
			consulta.Resposta = nil
			consulta.Erro = "o MK devolveu um formato inesperado; a resposta foi ocultada porque pode ter dados de outros clientes"
		}
		return consulta
	}
	doCliente := []any{}
	status := map[string]bool{}
	for _, item := range mk.Objetos(lista) {
		status[mk.Texto(item["codigo_status"])+" = "+mk.Texto(item["descricao_status"])] = true
		if mk.Texto(item["codigo_cliente"]) == cdCliente {
			doCliente = append(doCliente, item)
		}
	}
	nomes := make([]string, 0, len(status))
	for nome := range status {
		nomes = append(nomes, nome)
	}
	sort.Strings(nomes)
	consulta.Resposta = doCliente
	consulta.Nota = fmt.Sprintf("%d deste cliente, de %d atendimentos no período.", len(doCliente), len(lista))
	if len(nomes) > 0 {
		consulta.Nota += " Status encontrados: " + strings.Join(nomes, "; ") + "."
	}
	return consulta
}

func (s *Servico) consultar(ctx context.Context, titulo, rota string, params map[string]string) Consulta {
	query := url.Values{}
	for name, value := range params {
		query.Set(name, value)
	}
	inicio := time.Now()
	resposta, err := s.mk.Get(ctx, rota, query)
	consulta := Consulta{Titulo: titulo, Rota: rota, Parametros: params, HTTP: resposta.HTTP,
		DuracaoMS: time.Since(inicio).Milliseconds(), Resposta: resposta.JSON}
	if resposta.JSON == nil && resposta.Texto != "" {
		consulta.Resposta = resposta.Texto
	}
	if err != nil {
		consulta.Erro = err.Error()
	}
	return consulta
}

func lerCadastros(resposta any) []Cadastro {
	cadastros := []Cadastro{}
	object, ok := resposta.(map[string]any)
	if !ok {
		return cadastros
	}
	vistos := map[string]bool{}
	for _, item := range append([]map[string]any{object}, mk.Objetos(object["Outros"])...) {
		codigo := mk.Texto(item["CodigoPessoa"])
		if codigo == "" || vistos[codigo] {
			continue
		}
		vistos[codigo] = true
		cadastros = append(cadastros, Cadastro{Codigo: codigo, Nome: mk.Texto(item["Nome"]), Situacao: mk.Texto(item["Situacao"])})
	}
	return cadastros
}
