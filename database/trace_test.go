package database_test

import (
	"context"
	"sync"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

type dbSpanSink struct {
	mu    sync.Mutex
	spans []sdktrace.ReadOnlySpan
}

func (s *dbSpanSink) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	s.mu.Lock()
	s.spans = append(s.spans, spans...)
	s.mu.Unlock()
	return nil
}

func (s *dbSpanSink) Shutdown(context.Context) error { return nil }

func (s *dbSpanSink) snapshot() []sdktrace.ReadOnlySpan {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sdktrace.ReadOnlySpan(nil), s.spans...)
}

func captureDBTracer(t *testing.T) *dbSpanSink {
	t.Helper()
	sink := &dbSpanSink{}
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(sink))
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prev)
	})
	return sink
}

func spanAttr(span sdktrace.ReadOnlySpan, key string) string {
	for _, kv := range span.Attributes() {
		if string(kv.Key) == key {
			return kv.Value.AsString()
		}
	}
	return ""
}

// R-13/ADR-044：DB/Tx/QueryBuilder 查询与执行均生成 OTel span，错误记录并置 Error 状态。
func TestDatabaseOTelSpans(t *testing.T) {
	sink := captureDBTracer(t)
	ctx, db := txDBWithOptions(t)

	rows, err := db.QueryObserved(ctx, "user", "SELECT 1")
	if err != nil {
		t.Fatalf("QueryObserved: %v", err)
	}
	rows.Close()
	if _, err := db.ExecObserved(ctx, "user", "SELECT 1"); err != nil {
		t.Fatalf("ExecObserved: %v", err)
	}
	if _, err := db.Raw(ctx, `DROP TABLE IF EXISTS "otel_probe"`); err != nil {
		t.Fatalf("Raw drop: %v", err)
	}
	if _, err := db.Raw(ctx, `CREATE TABLE "otel_probe" (id INT)`); err != nil {
		t.Fatalf("Raw create: %v", err)
	}
	if _, err := db.Raw(ctx, `INSERT INTO "otel_probe" (id) VALUES (1)`); err != nil {
		t.Fatalf("Raw insert: %v", err)
	}
	if _, err := db.Table("otel_probe").Where("id", 1).NoLimit().Get(ctx); err != nil {
		t.Fatalf("QueryBuilder Get: %v", err)
	}
	if _, err := db.Query(ctx, `SELECT * FROM "no_such_otel_table"`); err == nil {
		t.Fatal("缺失表查询应报错")
	}
	// 事务内 QueryObserved/ExecObserved span
	if err := db.Transaction(ctx, func(ctx context.Context, tx *database.Tx) error {
		r, err := tx.QueryObserved(ctx, "user", "SELECT 1")
		if err != nil {
			return err
		}
		r.Close()
		_, err = tx.ExecObserved(ctx, "user", "SELECT 1")
		return err
	}); err != nil {
		t.Fatalf("Transaction: %v", err)
	}

	var foundQuery, foundExec, foundQB, foundErr bool
	for _, sp := range sink.snapshot() {
		name := sp.Name()
		op := spanAttr(sp, "db.operation")
		table := spanAttr(sp, "db.sql.table")
		if spanAttr(sp, "db.system") != "postgresql" || op == "" {
			continue
		}
		if name == "db.query" && table == "user" && foundQuery == false && sp.Status().Code == codes.Unset {
			if spanAttr(sp, "db.statement") == "SELECT 1" {
				foundQuery = true
			}
		}
		if name == "db.exec" && table == "user" && spanAttr(sp, "db.statement") == "SELECT 1" {
			foundExec = true
		}
		if name == "db.query" && table == "otel_probe" && spanAttr(sp, "db.statement") != "" {
			foundQB = true
		}
		if name == "db.query" && sp.Status().Code == codes.Error && len(sp.Events()) > 0 {
			foundErr = true
		}
	}
	if !foundQuery || !foundExec || !foundQB || !foundErr {
		t.Fatalf("span 缺失: query=%v exec=%v builder=%v err=%v", foundQuery, foundExec, foundQB, foundErr)
	}
}
