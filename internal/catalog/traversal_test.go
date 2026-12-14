package catalog

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

type traversalConnector struct {
	catalogConnector
	begin func(driver.TxOptions) (driver.Tx, error)
}

func (c traversalConnector) Connect(context.Context) (driver.Conn, error) {
	return traversalConn{catalogConn{c.catalogConnector}, c.begin}, nil
}

type traversalConn struct {
	catalogConn
	begin func(driver.TxOptions) (driver.Tx, error)
}

func (c traversalConn) BeginTx(_ context.Context, opts driver.TxOptions) (driver.Tx, error) {
	return c.begin(opts)
}

type traversalTx struct {
	commits, rollbacks int
	commitErr          error
}

func (tx *traversalTx) Commit() error {
	tx.commits++
	return tx.commitErr
}

func (tx *traversalTx) Rollback() error {
	tx.rollbacks++
	return nil
}

func TestVisitPages(t *testing.T) {
	failure := errors.New("synthetic failure")
	for _, scenario := range []string{"success", "empty", "begin", "query", "visitor", "commit", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tx := &traversalTx{}
			if scenario == "commit" {
				tx.commitErr = failure
			}
			queries := 0
			var lastRows *catalogRows
			db := sql.OpenDB(traversalConnector{
				catalogConnector: catalogConnector{queryWithArgs: func(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
					queries++
					switch queries {
					case 1:
						if query != catalogQuery || !reflect.DeepEqual(args, []driver.NamedValue{{Ordinal: 1, Value: int64(2)}}) {
							t.Fatal("unexpected first query")
						}
						lastRows = &catalogRows{data: [][]driver.Value{pageRow("a"), pageRow("b")}}
						if scenario == "empty" {
							lastRows.data = nil
						}
					case 2:
						if query != catalogAfterQuery || !reflect.DeepEqual(args, []driver.NamedValue{{Ordinal: 1, Value: "a"}, {Ordinal: 2, Value: int64(2)}}) {
							t.Fatal("unexpected continuation query")
						}
						if scenario == "query" {
							return nil, failure
						}
						lastRows = &catalogRows{data: [][]driver.Value{pageRow("b")}}
					default:
						t.Fatal("unexpected additional query")
					}
					return lastRows, nil
				}},
				begin: func(opts driver.TxOptions) (driver.Tx, error) {
					if opts.Isolation != driver.IsolationLevel(sql.LevelRepeatableRead) || !opts.ReadOnly {
						t.Fatal("traversal must use a read-only repeatable-read transaction")
					}
					if scenario == "begin" {
						return nil, failure
					}
					return tx, nil
				},
			})
			defer db.Close()
			p, err := NewPostgres(db)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			err = p.VisitPages(ctx, 1, func(items []ranking.Item) error {
				if !lastRows.closed || len(items) != 1 {
					t.Fatal("visitor received an unclosed or oversized page")
				}
				ids = append(ids, items[0].ID)
				if scenario == "visitor" {
					return failure
				}
				if scenario == "cancel" {
					cancel()
				}
				return nil
			})
			switch scenario {
			case "success":
				if err != nil || !reflect.DeepEqual(ids, []string{"a", "b"}) || tx.commits != 1 || tx.rollbacks != 0 {
					t.Fatalf("ids=%v err=%v tx=%+v", ids, err, tx)
				}
			case "empty":
				if err != nil || len(ids) != 0 || tx.commits != 1 || tx.rollbacks != 0 || queries != 1 {
					t.Fatalf("ids=%v err=%v tx=%+v", ids, err, tx)
				}
			case "begin":
				if !errors.Is(err, failure) || queries != 0 || len(ids) != 0 {
					t.Fatalf("ids=%v err=%v queries=%d", ids, err, queries)
				}
			case "commit":
				if !errors.Is(err, failure) || tx.commits != 1 || !reflect.DeepEqual(ids, []string{"a", "b"}) {
					t.Fatalf("ids=%v err=%v tx=%+v", ids, err, tx)
				}
			case "cancel":
				// database/sql may roll back asynchronously after cancellation.
				if !errors.Is(err, context.Canceled) || queries != 1 || !reflect.DeepEqual(ids, []string{"a"}) {
					t.Fatalf("ids=%v err=%v queries=%d", ids, err, queries)
				}
			default:
				if !errors.Is(err, failure) || tx.commits != 0 || tx.rollbacks != 1 || !reflect.DeepEqual(ids, []string{"a"}) {
					t.Fatalf("ids=%v err=%v tx=%+v", ids, err, tx)
				}
			}
		})
	}
}

func TestVisitPagesValidation(t *testing.T) {
	p := &Postgres{}
	visitor := func([]ranking.Item) error { return nil }
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, limit := range []int{0, MaxPageSize + 1} {
		if err := p.VisitPages(ctx, limit, visitor); !errors.Is(err, ErrInvalidPage) {
			t.Fatalf("invalid limit: %v", err)
		}
	}
	if err := p.VisitPages(ctx, 1, nil); !errors.Is(err, ErrInvalidPage) {
		t.Fatalf("nil visitor: %v", err)
	}
	if err := p.VisitPages(context.Background(), 1, visitor); err == nil {
		t.Fatal("missing deadline accepted")
	}
	cancel()
	if err := p.VisitPages(ctx, 1, visitor); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled traversal: %v", err)
	}
}
