package events

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"reflect"
	"testing"
)

var demoEvent = Event{ID: "00000000-0000-4000-8000-000000000001", ItemID: "btc-basics", Type: Impression}

// The scripted connector verifies SQL arguments and transaction lifecycle.
// It does not emulate PostgreSQL isolation or constraints.
type script struct {
	t         *testing.T
	calls     []string
	count     int64
	row       []driver.Value
	beginErr  error
	insertErr error
	queryErr  error
	commitErr error
}

func (s *script) Connect(context.Context) (driver.Conn, error) { return s, nil }
func (s *script) Driver() driver.Driver                        { return s }
func (s *script) Open(string) (driver.Conn, error)             { return s, nil }
func (*script) Prepare(string) (driver.Stmt, error)            { return nil, driver.ErrSkip }
func (*script) Begin() (driver.Tx, error)                      { return nil, driver.ErrSkip }
func (*script) Close() error                                   { return nil }
func (s *script) BeginTx(_ context.Context, opts driver.TxOptions) (driver.Tx, error) {
	s.calls = append(s.calls, "begin")
	if opts.Isolation != driver.IsolationLevel(sql.LevelReadCommitted) || opts.ReadOnly {
		s.t.Fatalf("unexpected transaction options: %+v", opts)
	}
	if s.beginErr != nil {
		return nil, s.beginErr
	}
	return s, nil
}
func (s *script) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	s.calls = append(s.calls, "insert")
	want := []driver.NamedValue{{Ordinal: 1, Value: demoEvent.ID}, {Ordinal: 2, Value: demoEvent.ItemID}, {Ordinal: 3, Value: demoEvent.Type}}
	if query != insertEvent || !reflect.DeepEqual(args, want) {
		s.t.Fatalf("unexpected insert: %q %v", query, args)
	}
	if s.insertErr != nil {
		return nil, s.insertErr
	}
	return driver.RowsAffected(s.count), nil
}
func (s *script) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	s.calls = append(s.calls, "select")
	if query != selectEvent || !reflect.DeepEqual(args, []driver.NamedValue{{Ordinal: 1, Value: demoEvent.ID}}) {
		s.t.Fatalf("unexpected select: %q %v", query, args)
	}
	if s.queryErr != nil {
		return nil, s.queryErr
	}
	return &eventRows{row: s.row}, nil
}
func (s *script) Commit() error {
	s.calls = append(s.calls, "commit")
	return s.commitErr
}
func (s *script) Rollback() error {
	s.calls = append(s.calls, "rollback")
	return nil
}

type eventRows struct{ row []driver.Value }

func (*eventRows) Columns() []string { return []string{"item_id", "event_type"} }
func (*eventRows) Close() error      { return nil }
func (r *eventRows) Next(dest []driver.Value) error {
	if r.row == nil {
		return io.EOF
	}
	copy(dest, r.row)
	r.row = nil
	return nil
}

func testRepo(t *testing.T, s *script) *Postgres {
	t.Helper()
	s.t = t
	db := sql.OpenDB(s)
	t.Cleanup(func() { _ = db.Close() })
	p, err := NewPostgres(db)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRecord(t *testing.T) {
	backendErr := errors.New("backend failure")
	for _, tc := range []struct {
		name  string
		s     script
		want  Outcome
		err   error
		calls []string
	}{
		{"created", script{count: 1}, Created, nil, []string{"begin", "insert", "commit"}},
		{"retry", script{row: []driver.Value{demoEvent.ItemID, Impression}}, Duplicate, nil, []string{"begin", "insert", "select", "commit"}},
		{"type conflict", script{row: []driver.Value{demoEvent.ItemID, Click}}, "", ErrConflict, []string{"begin", "insert", "select", "rollback"}},
		{"item conflict", script{row: []driver.Value{"other-item", Impression}}, "", ErrConflict, []string{"begin", "insert", "select", "rollback"}},
		{"missing winner", script{}, "", sql.ErrNoRows, []string{"begin", "insert", "select", "rollback"}},
		{"begin failure", script{beginErr: backendErr}, "", backendErr, []string{"begin"}},
		{"insert failure", script{insertErr: backendErr}, "", backendErr, []string{"begin", "insert", "rollback"}},
		{"read failure", script{queryErr: backendErr}, "", backendErr, []string{"begin", "insert", "select", "rollback"}},
		{"commit failure", script{count: 1, commitErr: backendErr}, "", backendErr, []string{"begin", "insert", "commit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testRepo(t, &tc.s)
			got, err := p.Record(context.Background(), demoEvent)
			if got != tc.want || !errors.Is(err, tc.err) || !reflect.DeepEqual(tc.s.calls, tc.calls) {
				t.Fatalf("outcome=%q err=%v calls=%v", got, err, tc.s.calls)
			}
		})
	}
}

func TestInvalidAndCanceled(t *testing.T) {
	s := &script{}
	p := testRepo(t, s)
	for _, e := range []Event{
		{},
		{ID: "not-a-uuid", ItemID: demoEvent.ItemID, Type: Click},
		{ID: "AAAAAAAA-0000-4000-8000-000000000001", ItemID: demoEvent.ItemID, Type: Click},
		{ID: demoEvent.ID, ItemID: " item", Type: Click},
		{ID: demoEvent.ID, ItemID: "", Type: Click},
		{ID: demoEvent.ID, ItemID: "item\x00", Type: Click},
		{ID: demoEvent.ID, ItemID: "item\xff", Type: Click},
		{ID: demoEvent.ID, ItemID: demoEvent.ItemID, Type: "purchase"},
	} {
		if got, err := p.Record(context.Background(), e); got != "" || !errors.Is(err, ErrInvalidEvent) {
			t.Fatalf("invalid event: outcome=%q err=%v", got, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := p.Record(ctx, demoEvent); got != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled event: outcome=%q err=%v", got, err)
	}
	if len(s.calls) != 0 {
		t.Fatalf("unexpected database calls: %v", s.calls)
	}
	if got, err := NewPostgres(nil); got != nil || err == nil {
		t.Fatalf("nil pool: repository=%v err=%v", got, err)
	}
}
