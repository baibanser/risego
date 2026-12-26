package session_test

import (
	"context"
	"testing"
	"time"

	"github.com/baibanser/risego/v2/session"
)

type nilValuesStore struct{ d *session.Data }

func (s *nilValuesStore) Load(context.Context, string) (*session.Data, bool, error) {
	return s.d, true, nil
}
func (s *nilValuesStore) Save(context.Context, string, *session.Data) error { return nil }
func (s *nilValuesStore) Destroy(context.Context, string) error             { return nil }

// COR-06：外部 Store 返回 Values==nil 时 Set/CSRFToken 不得 panic（ADR-103）。
func TestReviewCSPSessionSetNilValuesMap(t *testing.T) {
	now := time.Now().UTC()
	store := &nilValuesStore{d: &session.Data{Values: nil, CreatedAt: now, LastSeen: now}}
	cfg := session.Config{}.WithDefaults()
	s, err := session.Load(context.Background(), store, cfg, "sid-nil", now)
	if err != nil {
		t.Fatal(err)
	}
	s.Set("k", "v")
	if v, ok := s.Get("k"); !ok || v != "v" {
		t.Fatalf("Set 后读取失败: %v %v", v, ok)
	}
	if tok := s.CSRFToken(); tok == "" {
		t.Fatal("CSRFToken 应生成非空令牌")
	}
}
