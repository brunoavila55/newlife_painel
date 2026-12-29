// Package store cuida do Postgres: conexão, migrações e gravações.
package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

const migrationLock = 727274 // número fixo: evita duas instâncias migrando juntas

type Store struct{ pool *pgxpool.Pool }

// Open conecta usando as variáveis PG* do ambiente e aplica as migrações.
func Open(ctx context.Context) (*Store, error) {
	pool, err := pgxpool.New(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("configurar Postgres: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migrar Postgres: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// RegistrarConsulta grava quem foi consultado; cdCliente pode ser vazio.
func (s *Store) RegistrarConsulta(ctx context.Context, origem, cdCliente string, duracao time.Duration) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO consultas (origem, cd_cliente, duracao_ms) VALUES ($1, NULLIF($2, ''), $3)`,
		origem, cdCliente, duracao.Milliseconds())
	return err
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLock); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS migracoes (
			nome text PRIMARY KEY, aplicada_em timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		for _, name := range names { // fs.Glob já devolve em ordem alfabética
			tag, err := tx.Exec(ctx, `INSERT INTO migracoes (nome) VALUES ($1) ON CONFLICT DO NOTHING`, name)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			sql, err := migrations.ReadFile(name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
		return nil
	})
}
