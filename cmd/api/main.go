// Comando api inicia o servidor HTTP do newlife_painel.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // a imagem final não tem o banco de fusos do sistema

	"newlife-painel/internal/config"
	"newlife-painel/internal/diagnostico"
	"newlife-painel/internal/httpapi"
	"newlife-painel/internal/mk"
	"newlife-painel/internal/painel"
	"newlife-painel/internal/store"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("encerrando com erro", "erro", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx)
	if err != nil {
		return err
	}
	defer db.Close()

	if !cfg.MK.Configurado() {
		logger.Warn("credenciais do MK não preenchidas no .env; as consultas vão falhar")
	}
	client := mk.NewClient(cfg.MK)
	server := &http.Server{
		Addr: ":8080",
		Handler: httpapi.New(httpapi.Opcoes{
			Diagnostico: diagnostico.New(client), Painel: painel.New(client, logger), Banco: db,
			Senha: cfg.TelaSenha, APIKey: cfg.APIKey, MKConfigurado: cfg.MK.Configurado(), Logger: logger,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      httpapi.TempoMaximoConsulta + 10*time.Second,
		IdleTimeout:       60 * time.Second,
	}

	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	logger.Info("servidor iniciado", "endereco", server.Addr)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func healthcheck() int {
	client := http.Client{Timeout: 2 * time.Second}
	response, err := client.Get("http://127.0.0.1:8080/health")
	if err != nil {
		return 1
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
