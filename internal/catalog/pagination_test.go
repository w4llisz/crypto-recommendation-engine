package catalog

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"reflect"
	"testing"
)

func pageReader(t *testing.T, query func(context.Context, string, []driver.NamedValue) (driver.Rows, error)) *Postgres {
	t.Helper()
	db := sql.OpenDB(catalogConnector{queryWithArgs: query})
	t.Cleanup(func() { _ = db.Close() })
	p, err := NewPostgres(db)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func pageRow(id string) []driver.Value {
	return []driver.Value{id, "Synthetic item", `["test"]`, .1, .2}
}

func TestPostgresPage(t *testing.T) {
	for _, tc := range []struct {
		name, after, query, next string
		args                     []driver.NamedValue
		data                     [][]driver.Value
		want                     []string
	}{
		{"first", "", catalogQuery, "b", []driver.NamedValue{{Ordinal: 1, Value: int64(3)}}, [][]driver.Value{pageRow("a"), pageRow("b"), pageRow("c")}, []string{"a", "b"}},
		{"exact final page", "b", catalogAfterQuery, "", []driver.NamedValue{{Ordinal: 1, Value: "b"}, {Ordinal: 2, Value: int64(3)}}, [][]driver.Value{pageRow("c"), pageRow("d")}, []string{"c", "d"}},
		{"empty", "d", catalogAfterQuery, "", []driver.NamedValue{{Ordinal: 1, Value: "d"}, {Ordinal: 2, Value: int64(3)}}, nil, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := &catalogRows{data: tc.data}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := pageReader(t, func(received context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
				if received != ctx || query != tc.query || !reflect.DeepEqual(args, tc.args) {
					t.Fatalf("unexpected page query or arguments: %q %v", query, args)
				}
				return rows, nil
			})
			items, next, err := p.Page(ctx, tc.after, 2)
			ids := make([]string, 0, len(items))
			for _, item := range items {
				ids = append(ids, item.ID)
				if !reflect.DeepEqual(item.Tags, []string{"test"}) {
					t.Fatal("unexpected decoded tags")
				}
			}
			if err != nil || next != tc.next || items == nil || !reflect.DeepEqual(ids, tc.want) || !rows.closed {
				t.Fatalf("items=%v next=%q err=%v closed=%v", items, next, err, rows.closed)
			}
		})
	}
}

func TestPostgresPageErrors(t *testing.T) {
	backendErr := errors.New("backend error")
	for _, tc := range []struct {
		name string
		rows *catalogRows
		err  error
	}{
		{"query", nil, backendErr},
		{"iteration after lookahead", &catalogRows{data: [][]driver.Value{pageRow("a"), pageRow("b")}, endErr: backendErr}, nil},
		{"invalid tags", &catalogRows{data: [][]driver.Value{pageRow("a"), {"b", "B", `[null]`, .1, .2}}}, nil},
		{"driver exceeds limit", &catalogRows{data: [][]driver.Value{pageRow("a"), pageRow("b"), pageRow("c")}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := pageReader(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
				if tc.err != nil {
					return nil, tc.err
				}
				return tc.rows, nil
			})
			items, next, err := p.Page(context.Background(), "", 1)
			if err == nil || items != nil || next != "" || (tc.rows != nil && !tc.rows.closed) {
				t.Fatalf("items=%v next=%q err=%v", items, next, err)
			}
		})
	}
}

func TestPostgresPageValidation(t *testing.T) {
	p := pageReader(t, func(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
		t.Fatal("invalid or canceled page reached driver")
		return nil, nil
	})
	for _, tc := range []struct {
		after string
		limit int
	}{{"", 0}, {"", MaxPageSize + 1}, {"a\x00b", 1}, {"\xff", 1}} {
		items, next, err := p.Page(context.Background(), tc.after, tc.limit)
		if items != nil || next != "" || !errors.Is(err, ErrInvalidPage) {
			t.Fatalf("items=%v next=%q err=%v", items, next, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if items, next, err := p.Page(ctx, "", 1); items != nil || next != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("items=%v next=%q err=%v", items, next, err)
	}
}
