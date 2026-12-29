// Package painel junta as consultas ao MK no formato entregue ao Upchat.
package painel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"newlife-painel/internal/mk"
)

const (
	maxCadastros     = 5
	maxSimultaneas   = 8 // chamadas ao MK ao mesmo tempo, somando todas as pesquisas
	diasAtendimentos = 30
	validadeAtend    = time.Minute
)

// ErrNaoEncontrado indica que o MK não tem cadastro para o documento.
var ErrNaoEncontrado = errors.New("nenhum cadastro para o documento")

// Os ponteiros são os campos que podem faltar: null significa "sem informação".
type (
	Painel struct {
		ConsultadoEm time.Time `json:"consultado_em"`
		Clientes     []Cliente `json:"clientes"`
		Avisos       []string  `json:"avisos"`
	}
	Cliente struct {
		Codigo              string     `json:"codigo"`
		Nome                string     `json:"nome"`
		Situacao            *string    `json:"situacao"`
		Conexoes            []Conexao  `json:"conexoes"`
		ContratosSemConexao []Contrato `json:"contratos_sem_conexao"`
		Atendimentos        *Lista     `json:"atendimentos_abertos"`
		OrdensServico       *Lista     `json:"os_abertas"`
	}
	Conexao struct {
		Codigo         string    `json:"codigo"`
		PPPoE          *string   `json:"pppoe"`
		Status         *string   `json:"status"` // liberada ou bloqueada
		MotivoBloqueio *string   `json:"motivo_bloqueio"`
		Online         *bool     `json:"online"`
		IP             *string   `json:"ip"`
		TempoConectado *string   `json:"tempo_conectado"`
		Endereco       *string   `json:"endereco"`
		Contrato       *Contrato `json:"contrato"`
		SerialONU      *string   `json:"onu_serial"` // versão 2.0, como os três abaixo
		Placa          *string   `json:"placa"`
		PON            *string   `json:"pon"`
		CTO            *string   `json:"cto"`
	}
	Contrato struct {
		Codigo          string  `json:"codigo"`
		Plano           *string `json:"plano"`
		Status          *string `json:"status"`
		MotivoSuspensao *string `json:"motivo_suspensao"`
		Vencimento      *string `json:"vencimento"` // AAAA-MM-DD
	}
	Lista struct {
		Quantidade int    `json:"quantidade"`
		Itens      []Item `json:"itens"`
	}
	Item struct {
		Codigo    string  `json:"codigo"`
		Protocolo *string `json:"protocolo"`
		Contrato  *string `json:"contrato"`
		Status    *string `json:"status"`
		Descricao *string `json:"descricao"`
		AbertoEm  *string `json:"aberto_em"`
	}
)

type Servico struct {
	mk     *mk.Client
	logger *slog.Logger
	vagas  chan struct{}

	muAtend    sync.Mutex
	atend      map[string][]Item // abertos, por código de cliente
	atendAteAs time.Time
}

func New(client *mk.Client, logger *slog.Logger) *Servico {
	return &Servico{mk: client, logger: logger, vagas: make(chan struct{}, maxSimultaneas)}
}

// PorDocumento monta o painel de um CPF/CNPJ já validado. Só devolve erro se o
// cadastro não puder ser lido; as demais falhas viram null e um aviso.
func (s *Servico) PorDocumento(ctx context.Context, documento string) (Painel, error) {
	resposta, err := s.get(ctx, "/mk/WSMKConsultaDoc.rule", "doc", documento)
	if errors.Is(err, mk.ErrNaoEncontrado) {
		return Painel{}, ErrNaoEncontrado
	}
	if err != nil {
		return Painel{}, err
	}
	raiz, _ := resposta.(map[string]any)
	avisos := &avisos{logger: s.logger}
	clientes := []Cliente{}
	vistos := map[string]bool{}
	for _, item := range append([]map[string]any{raiz}, mk.Objetos(raiz["Outros"])...) {
		codigo := mk.Texto(item["CodigoPessoa"])
		if codigo == "" || vistos[codigo] {
			continue
		}
		vistos[codigo] = true
		clientes = append(clientes, Cliente{Codigo: codigo, Nome: mk.Texto(item["Nome"]), Situacao: opcional(item["Situacao"])})
	}
	if len(clientes) == 0 {
		return Painel{}, ErrNaoEncontrado
	}
	if len(clientes) > maxCadastros {
		avisos.texto(fmt.Sprintf("O documento tem %d cadastros; só os %d primeiros foram consultados.", len(clientes), maxCadastros))
		clientes = clientes[:maxCadastros]
	}

	var wg sync.WaitGroup
	for i := range clientes {
		wg.Go(func() { s.completar(ctx, &clientes[i], avisos) })
	}
	wg.Wait()
	return Painel{ConsultadoEm: time.Now().UTC().Truncate(time.Second), Clientes: clientes, Avisos: avisos.lista()}, nil
}

func (s *Servico) completar(ctx context.Context, cliente *Cliente, avisos *avisos) {
	contratos := map[string]Contrato{}
	inativos := map[string]bool{}
	var ordem []string
	var wg sync.WaitGroup
	wg.Go(func() {
		lista, err := s.contratos(ctx, cliente.Codigo)
		avisos.erro("contratos", err)
		for _, c := range lista {
			// O painel só mostra contratos ativos; sem status informado, mostra.
			if c.Status != nil && !strings.EqualFold(*c.Status, "Ativo") {
				inativos[c.Codigo] = true
				continue
			}
			contratos[c.Codigo] = c
			ordem = append(ordem, c.Codigo)
		}
	})
	wg.Go(func() {
		var err error
		cliente.Conexoes, err = s.conexoes(ctx, cliente.Codigo, avisos)
		avisos.erro("conexoes", err)
	})
	wg.Go(func() {
		var err error
		cliente.OrdensServico, err = s.ordensServico(ctx, cliente.Codigo)
		avisos.erro("ordens de serviço", err)
	})
	wg.Go(func() {
		var err error
		cliente.Atendimentos, err = s.atendimentos(ctx, cliente.Codigo)
		avisos.erro("atendimentos", err)
	})
	wg.Wait()

	usados := map[string]bool{}
	for i := range cliente.Conexoes {
		ligacao := cliente.Conexoes[i].Contrato
		if ligacao == nil {
			continue
		}
		if inativos[ligacao.Codigo] {
			cliente.Conexoes[i].Contrato = nil
			continue
		}
		if contrato, ok := contratos[ligacao.Codigo]; ok {
			cliente.Conexoes[i].Contrato = &contrato
			usados[contrato.Codigo] = true
		}
	}
	cliente.ContratosSemConexao = []Contrato{}
	for _, codigo := range ordem {
		if !usados[codigo] {
			cliente.ContratosSemConexao = append(cliente.ContratosSemConexao, contratos[codigo])
		}
	}
}

// contratos usa a V2, que traz o status. Se ela falhar, usa a V1, que só lista os ativos.
func (s *Servico) contratos(ctx context.Context, cdCliente string) ([]Contrato, error) {
	resposta, err := s.get(ctx, "/mk/WSMKContratosPorClienteV2.rule", "cd_cliente", cdCliente)
	chave, statusPadrao := "Contratos", (*string)(nil)
	if err != nil && !errors.Is(err, mk.ErrNaoEncontrado) {
		resposta, err = s.get(ctx, "/mk/WSMKContratosPorCliente.rule", "cd_cliente", cdCliente)
		ativo := "Ativo"
		chave, statusPadrao = "ContratosAtivos", &ativo
	}
	if err != nil {
		return nil, ignorarVazio(err)
	}
	raiz, _ := resposta.(map[string]any)
	var lista []Contrato
	for _, item := range mk.Objetos(raiz[chave]) {
		contrato := Contrato{Codigo: mk.Texto(item["codcontrato"]), Plano: opcional(item["plano_acesso"]),
			Status: opcional(item["status_contrato"]), MotivoSuspensao: opcional(item["motivo_suspensao"]),
			Vencimento: opcional(item["previsao_vencimento"])}
		if contrato.Status == nil {
			contrato.Status = statusPadrao
		}
		lista = append(lista, contrato)
	}
	return lista, nil
}

func (s *Servico) conexoes(ctx context.Context, cdCliente string, avisos *avisos) ([]Conexao, error) {
	resposta, err := s.get(ctx, "/mk/WSMKConexoesPorCliente.rule", "cd_cliente", cdCliente)
	lista := []Conexao{}
	if err != nil {
		return lista, ignorarVazio(err)
	}
	raiz, _ := resposta.(map[string]any)
	for _, item := range mk.Objetos(raiz["Conexoes"]) {
		conexao := Conexao{Codigo: mk.Texto(item["codconexao"]), PPPoE: opcional(item["username"]),
			Endereco: opcional(item["endereco"]), MotivoBloqueio: opcional(item["motivo_bloqueio"])}
		switch strings.ToLower(mk.Texto(item["bloqueada"])) {
		case "sim", "s":
			conexao.Status = ponteiro("bloqueada")
		case "não", "nao", "n":
			conexao.Status = ponteiro("liberada")
		}
		if contrato := mk.Texto(item["contrato"]); contrato != "" {
			conexao.Contrato = &Contrato{Codigo: contrato}
		}
		lista = append(lista, conexao)
	}
	var wg sync.WaitGroup
	for i := range lista {
		wg.Go(func() { avisos.erro("online e IP", s.sessao(ctx, &lista[i])) })
	}
	wg.Wait()
	return lista, nil
}

// sessao preenche online e IP. Em caso de falha os campos ficam null: nunca
// dizer "offline" sem ter certeza.
func (s *Servico) sessao(ctx context.Context, conexao *Conexao) error {
	resposta, err := s.get(ctx, "/mk/WSMKConsultaConexaoAutenticada.rule", "codconexao", conexao.Codigo)
	if errors.Is(err, mk.ErrNaoEncontrado) {
		conexao.Online = ponteiro(false)
		return nil
	}
	if err != nil {
		return err
	}
	raiz, _ := resposta.(map[string]any)
	sessoes, conhecido := []map[string]any{}, false
	// O nosso MK responde em "conexao"; a documentação mostra "Agendas:".
	for _, chave := range []string{"conexao", "Agendas:"} {
		valor, existe := raiz[chave]
		if !existe {
			continue
		}
		conhecido = true
		if objeto, ok := valor.(map[string]any); ok {
			sessoes = append(sessoes, objeto)
		}
		sessoes = append(sessoes, mk.Objetos(valor)...)
	}
	if !conhecido {
		return errors.New("formato de resposta desconhecido")
	}
	conexao.Online = ponteiro(false)
	for _, sessao := range sessoes {
		if codigo := mk.Texto(sessao["codconexao"]); codigo != "" && codigo != conexao.Codigo {
			continue
		}
		ip := strings.TrimSuffix(mk.Texto(sessao["framedip"]), "/32")
		if !caiu(sessao) && (ip != "" || mk.Texto(sessao["acctstart"]) != "") {
			conexao.Online, conexao.IP, conexao.TempoConectado = ponteiro(true), opcional(ip), opcional(sessao["tempo"])
			return nil
		}
	}
	return nil
}

// caiu diz se a sessão terminou. dt_hr_parada é a última queda registrada, que
// pode ser de meses atrás: só vale se for depois do início da sessão atual e
// sem retorno. As datas vêm como "AAAA-MM-DD HH:MM:SS", então comparam como texto.
func caiu(sessao map[string]any) bool {
	if mk.Texto(sessao["acctstop"]) != "" {
		return true
	}
	parada := mk.Texto(sessao["dt_hr_parada"])
	voltou := strings.HasPrefix(strings.ToUpper(mk.Texto(sessao["retornou"])), "S")
	return parada != "" && !voltou && parada > mk.Texto(sessao["acctstart"])
}

func (s *Servico) ordensServico(ctx context.Context, cdCliente string) (*Lista, error) {
	resposta, err := s.get(ctx, "/core-api/os/pessoa", "pessoa", cdCliente)
	if err != nil {
		if errors.Is(err, mk.ErrNaoEncontrado) {
			return novaLista(nil), nil
		}
		return nil, err
	}
	registros, ok := acharLista(resposta)
	if !ok {
		return nil, errors.New("formato de resposta desconhecido")
	}
	var itens []Item
	for _, os := range registros {
		if strings.HasPrefix(strings.ToUpper(mk.Texto(os["encerrado"])), "S") {
			continue
		}
		if dono := mk.Texto(os["pessoaId"]); dono != "" && dono != cdCliente {
			continue
		}
		tipo := os["tipo"]
		if objeto, ok := tipo.(map[string]any); ok {
			tipo = objeto["descricao"]
		}
		descricao := opcional(os["defeitoReclamado"])
		if descricao == nil {
			descricao = opcional(tipo)
		}
		itens = append(itens, Item{Codigo: mk.Texto(os["id"]), Protocolo: opcional(os["protocolo"]), Contrato: opcional(os["contratoId"]),
			Status: ponteiro("Aberta"), Descricao: descricao, AbertoEm: opcional(os["dataAbertura"])})
	}
	return novaLista(itens), nil
}

// atendimentos vêm do MK numa lista única, de todos os clientes do período.
// Ela fica em memória por um minuto, já agrupada, para servir várias pesquisas.
func (s *Servico) atendimentos(ctx context.Context, cdCliente string) (*Lista, error) {
	s.muAtend.Lock()
	defer s.muAtend.Unlock()
	if s.atend == nil || time.Now().After(s.atendAteAs) {
		hoje := time.Now().In(mk.Fuso)
		resposta, err := s.get(ctx, "/mk/WSMKAtendimentos.rule",
			"data_inicio", hoje.AddDate(0, 0, -diasAtendimentos).Format(time.DateOnly), "data_termino", hoje.Format(time.DateOnly))
		if err != nil && !errors.Is(err, mk.ErrNaoEncontrado) {
			return nil, err
		}
		registros, ok := resposta.([]any)
		if !ok && err == nil {
			return nil, errors.New("formato de resposta desconhecido")
		}
		s.atend = map[string][]Item{}
		for _, item := range mk.Objetos(registros) {
			if strings.EqualFold(mk.Texto(item["codigo_status"]), "F") {
				continue
			}
			cliente := mk.Texto(item["codigo_cliente"])
			s.atend[cliente] = append(s.atend[cliente], Item{Codigo: mk.Texto(item["codigo_atendimento"]), Contrato: opcional(item["contratoid"]),
				Status:   opcional(item["descricao_status"]),
				AbertoEm: opcional(mk.Texto(item["data_abertura"]) + " " + mk.Texto(item["hr_abertura"]))})
		}
		s.atendAteAs = time.Now().Add(validadeAtend)
	}
	return novaLista(s.atend[cdCliente]), nil
}

// get chama o MK respeitando o limite de chamadas simultâneas.
func (s *Servico) get(ctx context.Context, rota string, params ...string) (any, error) {
	select {
	case s.vagas <- struct{}{}:
		defer func() { <-s.vagas }()
	case <-ctx.Done():
		return nil, mk.ErrTimeout
	}
	query := url.Values{}
	for i := 0; i+1 < len(params); i += 2 {
		query.Set(params[i], params[i+1])
	}
	resposta, err := s.mk.Get(ctx, rota, query)
	if err != nil {
		return nil, err
	}
	return resposta.JSON, nil
}

func acharLista(resposta any) ([]map[string]any, bool) {
	if lista, ok := resposta.([]any); ok {
		return mk.Objetos(lista), true
	}
	raiz, _ := resposta.(map[string]any)
	chaves := make([]string, 0, len(raiz))
	for chave := range raiz {
		chaves = append(chaves, chave)
	}
	sort.Strings(chaves)
	for _, chave := range chaves {
		if lista, ok := raiz[chave].([]any); ok {
			return mk.Objetos(lista), true
		}
	}
	return nil, false
}

func novaLista(itens []Item) *Lista {
	if itens == nil {
		itens = []Item{}
	}
	return &Lista{Quantidade: len(itens), Itens: itens}
}

func ignorarVazio(err error) error {
	if errors.Is(err, mk.ErrNaoEncontrado) {
		return nil
	}
	return err
}

func opcional(value any) *string {
	if text := mk.Texto(value); text != "" {
		return &text
	}
	return nil
}

func ponteiro[T any](value T) *T { return &value }

// avisos junta, sem repetir, o que não pôde ser consultado.
type avisos struct {
	logger *slog.Logger
	mu     sync.Mutex
	vistos map[string]bool
}

func (a *avisos) erro(fonte string, err error) {
	if err == nil {
		return
	}
	// O texto do erro pode repetir dados enviados ao MK; no log vai só o tipo.
	a.logger.Warn("fonte do painel indisponível", "fonte", fonte, "timeout", errors.Is(err, mk.ErrTimeout))
	a.texto("Não foi possível consultar: " + fonte + ".")
}

func (a *avisos) texto(text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vistos == nil {
		a.vistos = map[string]bool{}
	}
	a.vistos[text] = true
}

func (a *avisos) lista() []string {
	lista := make([]string, 0, len(a.vistos))
	for text := range a.vistos {
		lista = append(lista, text)
	}
	sort.Strings(lista)
	return lista
}
