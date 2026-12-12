// Package repository stores domain models in SQLite. It is the only package that
// knows the schema and the generated sqlc code; everything it takes and returns is a
// domain type, with amounts converted between decimals and minor units.
package repository

//go:generate go tool sqlc generate -f ../../.sqlc.yaml

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/ysomad/gigafin/internal/errors"
	"github.com/ysomad/gigafin/internal/gen/sqlc"
	"github.com/ysomad/gigafin/migrations"
)

const _pragmas = "_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)" +
	"&_pragma=synchronous(NORMAL)"

// Repos are all repositories over one connection or transaction.
type Repos struct {
	Users      *Users
	Settings   *Settings
	Sessions   *Sessions
	APIKeys    *APIKeys
	Recovery   *RecoveryCodes
	Challenges *LoginChallenges
	Accounts   *Accounts
	Categories *Categories
	Operations *Operations
	Plans      *Plans
	Imports    *Imports
	Rates      *Rates
	Rules      *Rules
	Banks      *Banks
}

// Store holds one write connection and a pool of read connections, since SQLite allows
// a single writer at a time.
type Store struct {
	w   *sql.DB
	r   *sql.DB
	log *slog.Logger
}

// Open opens the database at path, creating it if missing, and applies pending
// migrations. Queries are logged to log at debug level.
func Open(ctx context.Context, path string, log *slog.Logger) (*Store, error) {
	m, err := open(ctx, path, "" /* extra */, 1 /* conns */)
	if err != nil {
		return nil, err
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, m, migrations.FS)
	if err == nil {
		_, err = p.Up(ctx)
	}
	if err := errors.Join(err, m.Close()); err != nil {
		return nil, fmt.Errorf("migrate: %w", err)
	}

	w, err := open(ctx, path, "&_txlock=immediate", 1 /* conns */)
	if err != nil {
		return nil, err
	}
	r, err := open(ctx, path, "" /* extra */, 4 /* conns */)
	if err != nil {
		return nil, errors.Join(err, w.Close())
	}
	return &Store{w: w, r: r, log: log}, nil
}

func (s *Store) Close() error {
	return errors.Join(s.w.Close(), s.r.Close())
}

func (s *Store) Read() Repos {
	return newRepos(sqlc.New(loggedDB{db: s.r, log: s.log, conn: "read"}))
}

// Write returns repositories over the write connection, outside a transaction.
func (s *Store) Write() Repos {
	return newRepos(sqlc.New(loggedDB{db: s.w, log: s.log, conn: "write"}))
}

func (s *Store) InTx(ctx context.Context, fn func(r Repos) error) (err error) {
	tx, err := s.w.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	// rolls back when fn fails or panics; after a commit, or when a canceled context
	// already rolled back, Rollback returns sql.ErrTxDone
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, rbErr)
		}
	}()
	if err := fn(newRepos(sqlc.New(loggedDB{db: tx, log: s.log, conn: "tx"}))); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// Backup writes a consistent copy of the whole database to path, which must not exist.
func (s *Store) Backup(ctx context.Context, path string) error {
	if _, err := s.r.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	return nil
}

func newRepos(q *sqlc.Queries) Repos {
	return Repos{
		Users:      &Users{q: q},
		Settings:   &Settings{q: q},
		Sessions:   &Sessions{q: q},
		APIKeys:    &APIKeys{q: q},
		Recovery:   &RecoveryCodes{q: q},
		Challenges: &LoginChallenges{q: q},
		Accounts:   &Accounts{q: q},
		Categories: &Categories{q: q},
		Operations: &Operations{q: q},
		Plans:      &Plans{q: q},
		Imports:    &Imports{q: q},
		Rates:      &Rates{q: q},
		Rules:      &Rules{q: q},
		Banks:      &Banks{q: q},
	}
}

func open(ctx context.Context, path, extra string, conns int) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?"+_pragmas+extra)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(conns)
	db.SetMaxIdleConns(conns)
	if err := db.PingContext(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("ping sqlite: %w", err), db.Close())
	}
	return db, nil
}

// loggedDB logs each query at debug level by its sqlc name, with how long it took to
// run, up to its first row for a query that returns rows. Arguments are not logged:
// they hold password and token hashes and secrets.
type loggedDB struct {
	db   sqlc.DBTX
	log  *slog.Logger
	conn string // read, write or tx
}

var _ sqlc.DBTX = loggedDB{}

func (d loggedDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	start := time.Now()
	res, err := d.db.ExecContext(ctx, query, args...)
	d.logQuery(ctx, query, start, err)
	return res, err
}

func (d loggedDB) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return d.db.PrepareContext(ctx, query)
}

func (d loggedDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	start := time.Now()
	rows, err := d.db.QueryContext(ctx, query, args...)
	d.logQuery(ctx, query, start, err)
	return rows, err
}

// QueryRowContext logs no error, as sql.Row holds it until Scan.
func (d loggedDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	start := time.Now()
	row := d.db.QueryRowContext(ctx, query, args...)
	d.logQuery(ctx, query, start, nil)
	return row
}

func (d loggedDB) logQuery(ctx context.Context, query string, start time.Time, err error) {
	if !d.log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	// sqlc starts every query with "-- name: Name :kind"
	name, _, _ := strings.Cut(strings.TrimPrefix(query, "-- name: "), " ")
	attrs := []slog.Attr{
		slog.String("query", name),
		slog.String("conn", d.conn),
		slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
	}
	if err != nil {
		attrs = append(attrs, slog.Any("error", err))
	}
	d.log.LogAttrs(ctx, slog.LevelDebug, "sql", attrs...)
}
