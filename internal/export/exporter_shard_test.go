package export

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/errors"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// fakeShard is an in-process source for exportShard: one text column, a fixed
// number of rows, and a record of the moment database/sql closes the connection.
// It exists so a test can observe the order in which a shard gives up its
// connection and hands over its tail bytes — the same order that otherwise only
// shows up through SHOW PROCESSLIST on a live server.
type fakeShard struct {
	rows   int
	closed chan struct{}
	once   sync.Once
	// queryErr, when set, makes every query against this fake fail — the shape
	// of a shard SQL the server rejects.
	queryErr error
}

func (f *fakeShard) markClosed() { f.once.Do(func() { close(f.closed) }) }

type fakeShardConnector struct{ f *fakeShard }

func (c fakeShardConnector) Connect(context.Context) (driver.Conn, error) {
	return &fakeShardConn{f: c.f}, nil
}

func (c fakeShardConnector) Driver() driver.Driver { return fakeShardDriver{} }

type fakeShardDriver struct{}

func (fakeShardDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("fake shard driver: dial through the connector")
}

type fakeShardConn struct{ f *fakeShard }

func (c *fakeShardConn) Prepare(string) (driver.Stmt, error) { return &fakeShardStmt{f: c.f}, nil }
func (c *fakeShardConn) Close() error                        { c.f.markClosed(); return nil }
func (c *fakeShardConn) Begin() (driver.Tx, error) {
	return nil, errors.New("fake shard conn: no transactions")
}

type fakeShardStmt struct{ f *fakeShard }

func (s *fakeShardStmt) Close() error  { return nil }
func (s *fakeShardStmt) NumInput() int { return -1 }

func (s *fakeShardStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("fake shard stmt: exec is not supported")
}

func (s *fakeShardStmt) Query([]driver.Value) (driver.Rows, error) {
	if s.f.queryErr != nil {
		return nil, s.f.queryErr
	}
	return &fakeShardRows{n: s.f.rows}, nil
}

type fakeShardRows struct{ n int }

func (r *fakeShardRows) Columns() []string { return []string{"note"} }
func (r *fakeShardRows) Close() error      { return nil }

func (r *fakeShardRows) Next(dest []driver.Value) error {
	if r.n == 0 {
		return io.EOF
	}
	r.n--
	dest[0] = []byte(strings.Repeat("x", 32))
	return nil
}

func newFakeShardExporter(t *testing.T, f *fakeShard) *Exporter {
	t.Helper()

	cfg := config.NewExportConfig()
	cfg.Format = "del"
	cfg.Query = "SELECT note FROM t"
	cfg.DelModifier.ColDel = ","
	cfg.DelModifier.CharDel = `"`
	cfg.DelModifier.RowDel = "\n"

	e := &Exporter{config: cfg, sqlParser: NewSQLParser(), stats: common.NewStats()}
	e.openShard = func() (*sql.DB, error) { return sql.OpenDB(fakeShardConnector{f: f}), nil }
	return e
}

// TestExportShard_ReleasesConnectionBeforePipeDrain pins the cleanup order that
// keeps a finished shard off the server. The stream writer consumes the shard
// pipes in shard order, so a shard sitting behind a slow one waits for its tail
// bytes to be accepted — and while it waits it must no longer hold a connection,
// because that wait is a live read transaction plus an idle socket on the
// server, and a cloud LB/NAT idle reaper that drops the socket fails the whole
// export.
func TestExportShard_WritesIndependentOfConsumerAndReleasesConnection(t *testing.T) {
	f := &fakeShard{rows: 3, closed: make(chan struct{})}
	e := newFakeShardExporter(t, f)

	// With a file (io.Writer) as the sink there is no bounded queue and no
	// consumer to wait for: the shard writes its bytes and returns on its own.
	// This is precisely what removes the head-of-line blocking the pipe caused.
	var out bytes.Buffer
	type outcome struct {
		rows int64
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		n, err := e.exportShard(context.Background(), 0, 0,
			&ShardInfo{
				Columns:   []string{"note"},
				Mins:      []interface{}{int64(1)},
				Maxs:      []interface{}{int64(9)},
				IsNumeric: []bool{true},
			},
			ShardRange{Mins: []interface{}{int64(1)}, Maxs: []interface{}{int64(2)}},
			[]string{"note"}, &out, false)
		done <- outcome{rows: n, err: err}
	}()

	var o outcome
	select {
	case o = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("exportShard blocked waiting on a consumer")
	}
	select {
	case <-f.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("exportShard still held its connection after finishing")
	}

	if o.err != nil {
		t.Fatalf("exportShard failed: %v", o.err)
	}
	if o.rows != 3 {
		t.Fatalf("rows = %d, want 3", o.rows)
	}
	if n := strings.Count(out.String(), "\n"); n != 3 {
		t.Fatalf("wrote %d rows in %d bytes, want 3", n, out.Len())
	}
}

// TestExportShard_EmptyShardReleasesConnectionAndWritesNothing covers the shape
// a skewed parallel export spends most of its time in: a range with no rows at
// all must give its connection straight back and contribute no bytes.
func TestExportShard_EmptyShardReleasesConnectionAndWritesNothing(t *testing.T) {
	f := &fakeShard{rows: 0, closed: make(chan struct{})}
	e := newFakeShardExporter(t, f)

	var out bytes.Buffer
	done := make(chan error, 1)
	go func() {
		_, err := e.exportShard(context.Background(), 0, 0,
			&ShardInfo{
				Columns:   []string{"note"},
				Mins:      []interface{}{int64(1)},
				Maxs:      []interface{}{int64(9)},
				IsNumeric: []bool{true},
			},
			ShardRange{Mins: []interface{}{int64(1)}, Maxs: []interface{}{int64(2)}},
			[]string{"note"}, &out, false)
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("exportShard on an empty range: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("exportShard did not return for an empty range")
	}

	select {
	case <-f.closed:
	default:
		t.Fatal("an empty shard kept its connection open")
	}
	if out.Len() != 0 {
		t.Fatalf("empty shard wrote %d bytes", out.Len())
	}
}

// TestExportShard_SetupFailuresReturnError covers the three ways a shard can die
// before it reads a single row — an unparseable base query, a connection the
// pool refuses, a shard SQL the server rejects. Each must return an error; the
// caller owns (and closes/removes) the temp file, so no shard-side cleanup is
// needed and no consumer can be left waiting for a bytes that never come.
func TestExportShard_SetupFailuresReturnError(t *testing.T) {
	cases := map[string]func(*Exporter, *fakeShard){
		"unparseable base query": func(e *Exporter, _ *fakeShard) { e.config.Query = "THIS IS NOT A SELECT" },
		"connection refused": func(e *Exporter, _ *fakeShard) {
			e.openShard = func() (*sql.DB, error) { return nil, errors.New("shard connect refused") }
		},
		"server rejects the shard SQL": func(_ *Exporter, f *fakeShard) {
			f.queryErr = errors.New("Error 1054 (42S22): Unknown column 'db.tbl.id' in 'WHERE'")
		},
	}

	for name, breakSetup := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeShard{rows: 3, closed: make(chan struct{})}
			e := newFakeShardExporter(t, f)
			breakSetup(e, f)

			var out bytes.Buffer
			done := make(chan error, 1)
			go func() {
				_, err := e.exportShard(context.Background(), 0, 0,
					&ShardInfo{
						Columns:   []string{"id"},
						Mins:      []interface{}{int64(1)},
						Maxs:      []interface{}{int64(9)},
						IsNumeric: []bool{true},
					},
					ShardRange{Mins: []interface{}{int64(1)}, Maxs: []interface{}{int64(4)}},
					[]string{"note"}, &out, false)
				done <- err
			}()

			select {
			case err := <-done:
				if err == nil {
					t.Fatal("exportShard reported success after its setup failed")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("exportShard did not return after its setup failed")
			}
		})
	}
}
