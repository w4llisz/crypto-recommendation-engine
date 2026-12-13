package catalog

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"

	"github.com/w4llisz/crypto-recommendation-engine/internal/ranking"
)

// The connector exercises database/sql's row lifecycle without a network or driver dependency.
type catalogConnector struct {
	query         func(context.Context, string) (driver.Rows, error)
	queryWithArgs func(context.Context, string, []driver.NamedValue) (driver.Rows, error)
}

func (c catalogConnector) Connect(context.Context) (driver.Conn, error) {
	return catalogConn{c}, nil
}
func (c catalogConnector) Driver() driver.Driver { return c }
func (c catalogConnector) Open(string) (driver.Conn, error) {
	return catalogConn{c}, nil
}

type catalogConn struct{ catalogConnector }

func (catalogConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (catalogConn) Begin() (driver.Tx, error)           { return nil, driver.ErrSkip }
func (catalogConn) Close() error                        { return nil }
func (c catalogConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.queryWithArgs != nil {
		return c.queryWithArgs(ctx, query, args)
	}
	if len(args) != 1 || args[0].Value != int64(maxCatalogItems+1) {
		return nil, errors.New("unexpected query arguments")
	}
	return c.query(ctx, query)
}

type catalogRows struct {
	data   [][]driver.Value
	endErr error
	closed bool
}

func (*catalogRows) Columns() []string {
	return []string{"id", "title", "tags", "popularity", "freshness"}
}
func (r *catalogRows) Close() error { r.closed = true; return nil }
func (r *catalogRows) Next(dest []driver.Value) error {
	if len(r.data) == 0 {
		if r.endErr != nil {
			return r.endErr
		}
		return io.EOF
	}
	copy(dest, r.data[0])
	r.data = r.data[1:]
	return nil
}

func testPostgres(t *testing.T, query func(context.Context, string) (driver.Rows, error)) *Postgres {
	t.Helper()
	db := sql.OpenDB(catalogConnector{query: query})
	t.Cleanup(func() { _ = db.Close() })
	repo, err := NewPostgres(db)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestPostgresSnapshot(t *testing.T) {
	rows := &catalogRows{data: [][]driver.Value{
		{"a", "Synthetic A", `["bitcoin","a,b","escaped\"tag","日本語"]`, .9, .6},
		{"b", "Synthetic B", `[]`, .2, .3},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo := testPostgres(t, func(received context.Context, query string) (driver.Rows, error) {
		if received != ctx || query != catalogQuery {
			t.Fatal("unexpected context or query")
		}
		return rows, nil
	})
	want := []ranking.Item{
		{ID: "a", Title: "Synthetic A", Tags: []string{"bitcoin", "a,b", `escaped"tag`, "日本語"}, Popularity: .9, Freshness: .6},
		{ID: "b", Title: "Synthetic B", Tags: []string{}, Popularity: .2, Freshness: .3},
	}
	got, err := repo.List(ctx)
	if err != nil || !reflect.DeepEqual(got, want) || !rows.closed {
		t.Fatalf("snapshot=%v err=%v closed=%v", got, err, rows.closed)
	}
}

func TestPostgresEmptyAndFailures(t *testing.T) {
	backendErr := errors.New("backend failure")
	for _, tc := range []struct {
		name     string
		rows     *catalogRows
		queryErr error
		wantErr  bool
		cause    error
	}{
		{name: "empty", rows: &catalogRows{}},
		{name: "query", queryErr: backendErr, wantErr: true, cause: backendErr},
		{name: "iteration", rows: &catalogRows{data: [][]driver.Value{{"a", "A", `[]`, .1, .2}}, endErr: backendErr}, wantErr: true, cause: backendErr},
		{name: "scan", rows: &catalogRows{data: [][]driver.Value{{"a", "A", `[]`, "invalid", .2}}}, wantErr: true},
		{name: "malformed tags", rows: &catalogRows{data: [][]driver.Value{{"a", "A", `[`, .1, .2}}}, wantErr: true},
		{name: "null array", rows: &catalogRows{data: [][]driver.Value{{"a", "A", `null`, .1, .2}}}, wantErr: true},
		{name: "null element", rows: &catalogRows{data: [][]driver.Value{{"a", "A", `[null]`, .1, .2}}}, wantErr: true},
		{name: "nested array", rows: &catalogRows{data: [][]driver.Value{{"a", "A", `[["x"]]`, .1, .2}}}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := testPostgres(t, func(context.Context, string) (driver.Rows, error) {
				if tc.queryErr != nil {
					return nil, tc.queryErr
				}
				return tc.rows, nil
			})
			got, err := repo.List(context.Background())
			if tc.wantErr {
				if err == nil || got != nil || (tc.cause != nil && !errors.Is(err, tc.cause)) {
					t.Fatalf("snapshot=%v err=%v", got, err)
				}
			} else if err != nil || got == nil || len(got) != 0 {
				t.Fatalf("empty snapshot=%v err=%v", got, err)
			}
			if tc.rows != nil && !tc.rows.closed {
				t.Fatal("rows were not closed")
			}
		})
	}
}

func TestPostgresCanceled(t *testing.T) {
	repo := testPostgres(t, func(context.Context, string) (driver.Rows, error) {
		t.Fatal("canceled request reached driver")
		return nil, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := repo.List(ctx); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("snapshot=%v err=%v", got, err)
	}
}

func TestPostgresNilPool(t *testing.T) {
	if got, err := NewPostgres(nil); got != nil || err == nil {
		t.Fatalf("repository=%v err=%v", got, err)
	}
}

func TestPostgresSnapshotLimit(t *testing.T) {
	for _, count := range []int{maxCatalogItems, maxCatalogItems + 1} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			rows := &catalogRows{}
			for i := 0; i < count; i++ {
				rows.data = append(rows.data, []driver.Value{fmt.Sprint(i), "Synthetic item", `[]`, .1, .2})
			}
			repo := testPostgres(t, func(_ context.Context, query string) (driver.Rows, error) {
				if query != catalogQuery {
					t.Fatal("unexpected catalog query")
				}
				return rows, nil
			})
			got, err := repo.List(context.Background())
			if count > maxCatalogItems {
				if !errors.Is(err, ErrCatalogTooLarge) || got != nil {
					t.Fatalf("oversized snapshot: len=%d err=%v", len(got), err)
				}
			} else if err != nil || len(got) != count {
				t.Fatalf("snapshot at limit: len=%d err=%v", len(got), err)
			}
			if !rows.closed {
				t.Fatal("rows were not closed")
			}
		})
	}
}
