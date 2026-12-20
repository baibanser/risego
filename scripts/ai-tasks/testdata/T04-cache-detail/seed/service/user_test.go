package service_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/baibanser/risego/v2/errs"

	"example.com/risego-ai-t04/service"
)

type memBackend struct {
	mu    sync.Mutex
	users map[int64]service.User
}

func newMemBackend(users ...service.User) *memBackend {
	m := make(map[int64]service.User, len(users))
	for _, u := range users {
		m[u.ID] = u
	}
	return &memBackend{users: m}
}

func (m *memBackend) Find(_ context.Context, id int64) (service.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return service.User{}, errs.ErrNotFound
	}
	return u, nil
}

func (m *memBackend) Update(_ context.Context, id int64, name string) (service.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[id]; !ok {
		return service.User{}, errs.ErrNotFound
	}
	u := service.User{ID: id, Name: name}
	m.users[id] = u
	return u, nil
}

func (m *memBackend) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[id]; !ok {
		return errors.New("not found")
	}
	delete(m.users, id)
	return nil
}

func TestUserServiceBasic(t *testing.T) {
	ctx := context.Background()
	svc := service.New(newMemBackend(service.User{ID: 1, Name: "alice"}), nil)
	u, err := svc.Get(ctx, 1)
	if err != nil || u.Name != "alice" {
		t.Fatalf("Get: %+v err=%v", u, err)
	}
	u, err = svc.Update(ctx, 1, "alice2")
	if err != nil || u.Name != "alice2" {
		t.Fatalf("Update: %+v err=%v", u, err)
	}
	if err := svc.Delete(ctx, 1); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}
