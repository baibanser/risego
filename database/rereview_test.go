package database_test

import (
	"errors"
	"testing"

	"github.com/baibanser/risego/v2/database"
	"github.com/baibanser/risego/v2/errs"
)

func TestRereviewUpsertRejectsReadModifiers(t *testing.T) {
	for name, b := range map[string]*database.QueryBuilder{
		"limit":   database.NewQueryBuilder("t").Limit(1),
		"field":   database.NewQueryBuilder("t").Field("id"),
		"orderBy": database.NewQueryBuilder("t").OrderBy("id", database.Asc),
	} {
		_, err := b.Upsert(t.Context(), map[string]any{"id": 1, "v": 2}, []string{"id"}, []string{"v"})
		if !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("Upsert(%s) 应 invalid_argument: %v", name, err)
		}
	}
}
