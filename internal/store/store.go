package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/kgh852/chat/migrations"
)

const (
	poolSize  = 4
	probeSize = 1
)

var ErrNotFound = errors.New("not found")

type Store struct {
	pool  *pgxpool.Pool
	probe *pgxpool.Pool
}

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("postgres: invalid URL")
	}
	pool, err := openPool(ctx, cfg, poolSize)
	if err != nil {
		return nil, err
	}
	probe, err := openPool(ctx, cfg, probeSize)
	if err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool, probe: probe}, nil
}

func openPool(ctx context.Context, cfg *pgxpool.Config, size int32) (*pgxpool.Pool, error) {
	cfg = cfg.Copy()
	cfg.MaxConns, cfg.MinConns = size, size
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: %w", err)
	}
	return pool, nil
}

func (s *Store) Migrate(ctx context.Context) error {
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	db := stdlib.OpenDBFromPool(s.pool)
	defer func() { _ = db.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func (s *Store) Ping(ctx context.Context) error {
	return s.probe.Ping(ctx)
}

func (s *Store) Close() {
	s.pool.Close()
	s.probe.Close()
}
