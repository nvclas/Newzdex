// Package store manages the PostgreSQL database: settings, index and accounts.
package store

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "github.com/lib/pq"
)

//go:embed schema.sql
var schema string

const day = 86400 // seconds

var ErrNotFound = errors.New("not found")

type Store struct {
	pool     *sql.DB
	db       conn
	mu       sync.Mutex // see index
	files    fileCache
	settings atomic.Pointer[Settings]
	measures bool // the database can measure its free space, see limit.go

	shrinking sync.Mutex
}

const (
	connections  = 16
	patience     = time.Minute // this is how long the database may take to start
	schemaLock   = 7_301
	accountsLock = 7_302
)

// Open connects and creates missing tables. Without address, the usual variables
// PGHOST, PGUSER, PGPASSWORD and PGDATABASE apply.
func Open(address string) (*Store, error) {
	// With this a query needs one trip to the database instead of two
	const option = "binary_parameters=yes"
	if address == "" {
		address = option
	} else if u, err := url.Parse(address); err != nil || u.Host == "" {
		return nil, errors.New("DATABASE_URL must start with postgres://") // without the address, it contains the password
	} else {
		u.RawQuery = strings.TrimPrefix(u.RawQuery+"&"+option, "&")
		address = u.String()
	}
	pool, err := sql.Open("postgres", address)
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(connections)
	pool.SetMaxIdleConns(connections)
	pool.SetConnMaxIdleTime(5 * time.Minute)
	s := &Store{pool: pool, db: conn{pool}, files: fileCache{refs: map[string][]*fileRef{}, mixed: map[string]bool{}}}
	if err := s.prepare(); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) prepare() error {
	for start := time.Now(); ; time.Sleep(time.Second) {
		err := s.pool.Ping()
		if err == nil {
			break
		}
		if time.Since(start) > patience {
			return fmt.Errorf("database cannot be reached: %w", err)
		}
	}
	if err := s.tx(func(tx conn) error {
		if _, err := tx.exec("SELECT pg_advisory_xact_lock(?)", schemaLock); err != nil {
			return err
		}
		_, err := tx.raw.Exec(schema)
		return err
	}); err != nil {
		return fmt.Errorf("database could not be set up: %w", err)
	}
	if _, err := s.db.exec("CREATE EXTENSION IF NOT EXISTS pg_freespacemap"); err != nil {
		log.Printf("The database cannot measure its free space, a maximum size will only stop reading: %v", err)
	} else {
		s.measures = true
	}
	if err := s.loadSettings(); err != nil {
		return err
	}
	return s.startWithCurrentRules()
}

func (s *Store) Close() { s.pool.Close() }

// conn is the database or a transaction. Placeholders in queries are written as ?
// or, if used several times, as ?1.
type conn struct {
	raw interface {
		Exec(string, ...any) (sql.Result, error)
		Query(string, ...any) (*sql.Rows, error)
		QueryRow(string, ...any) *sql.Row
	}
}

func (c conn) exec(query string, args ...any) (sql.Result, error) {
	return c.raw.Exec(numbered(query), clean(args)...)
}

func (c conn) row(query string, args ...any) *sql.Row {
	return c.raw.QueryRow(numbered(query), clean(args)...)
}

// each calls read for every row of a query.
func (c conn) each(read func(scan func(...any) error) error, query string, args ...any) error {
	rows, err := c.raw.Query(numbered(query), clean(args)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := read(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ids collects a query that returns nothing but IDs.
func (c conn) ids(query string, args ...any) (list []int64, err error) {
	err = c.each(func(scan func(...any) error) error {
		var id int64
		err := scan(&id)
		list = append(list, id)
		return err
	}, query, args...)
	return list, err
}

var numberedQueries sync.Map

// numbered turns ? into the notation of PostgreSQL ($1, $2, …).
func numbered(query string) string {
	if known, ok := numberedQueries.Load(query); ok {
		return known.(string)
	}
	var b strings.Builder
	next := 1
	for i := 0; i < len(query); i++ {
		switch {
		case query[i] != '?':
			b.WriteByte(query[i])
		case i+1 < len(query) && query[i+1] >= '1' && query[i+1] <= '9':
			b.WriteByte('$')
		default:
			fmt.Fprintf(&b, "$%d", next)
			next++
		}
	}
	numberedQueries.Store(query, b.String())
	return b.String()
}

// clean removes from texts what PostgreSQL cannot store. Names from archives and
// articles contain all sorts of things.
func clean(args []any) []any {
	for i, arg := range args {
		if text, ok := arg.(string); ok {
			args[i] = storable(text)
		}
	}
	return args
}

func storable(text string) string {
	return strings.ToValidUTF8(strings.ReplaceAll(text, "\x00", ""), "\uFFFD")
}

func (s *Store) tx(action func(conn) error) error {
	tx, err := s.pool.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := action(conn{tx}); err != nil {
		return err
	}
	return tx.Commit()
}

// index is a change to the index. They run one after the other: reading, checking
// and cleaning up touch the same rows and would get in each other's way otherwise.
// forget empties the cache, which is necessary once files disappear or move.
func (s *Store) index(forget bool, action func(conn) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if forget {
		s.files.clear()
	}
	err := s.tx(action)
	if err != nil {
		s.files.clear() // may point to rows that were rolled back
	}
	return err
}

// lookups is a change that finds everything through an index. PostgreSQL has to use it
// even if its statistics are off: reading millions of files for every batch instead
// would take seconds each time.
func (s *Store) lookups(action func(conn) error) error {
	return s.index(false, func(tx conn) error {
		if _, err := tx.exec("SET LOCAL enable_seqscan = off"); err != nil {
			return err
		}
		return action(tx)
	})
}

// accounts is a change to accounts. These run one after the other as well, otherwise
// two simultaneous setups would create two first administrators.
func (s *Store) accounts(action func(conn) error) error {
	return s.tx(func(tx conn) error {
		if _, err := tx.exec("SELECT pg_advisory_xact_lock(?)", accountsLock); err != nil {
			return err
		}
		return action(tx)
	})
}

// hit returns ErrNotFound if a change did not affect any row.
func hit(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
