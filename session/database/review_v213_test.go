package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/errs"
	sessiondatabase "github.com/baibanser/risego/v2/session/database"
)

// S-03：session/database 取消上下文保留 client_closed/499；LoadVersion 正常读写。
func TestReviewV213SessionCanceledContextPreserved(t *testing.T) {
	ctx, db := openSessionTestDB(t)
	s := sessiondatabase.New(db, time.Hour)
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, _, err := s.LoadVersion(cctx, "v213-missing")
	var ee *errs.Error
	if !errors.As(err, &ee) || ee.Code != "client_closed" || ee.Status != 499 {
		t.Fatalf("LoadVersion 取消应保留 client_closed/499，实际 %v", err)
	}
}
