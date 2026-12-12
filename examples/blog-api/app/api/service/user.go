// Package service 业务逻辑层：签名只接受 context.Context 与业务参数
// （文档 03 §11）；数据访问经 orm.Repository（软删除过滤自动生效）。
package service

import (
	"context"
	"errors"

	"github.com/baibanser/risego/errs"
	"github.com/baibanser/risego/examples/blog-api/app/api/model"
	"github.com/baibanser/risego/examples/blog-api/app/api/validate"
	"github.com/baibanser/risego/orm"
	"github.com/baibanser/risego/paginate"
)

// UserService 用户模块。
type UserService struct {
	repo *orm.Repository[model.User]
}

func NewUserService(repo *orm.Repository[model.User]) *UserService {
	return &UserService{repo: repo}
}

// Paginate 分页列表（count + data 两条 SQL，不保证快照强一致——文档 04 §6）。
func (s *UserService) Paginate(ctx context.Context, page, perPage int) (*paginate.Result[model.User], error) {
	return s.repo.Query(ctx).OrderBy("id", orm.Desc).Paginate(ctx, page, perPage)
}

// Find 未命中 → errs.ErrNotFound（404 包络）。
func (s *UserService) Find(ctx context.Context, id int64) (*model.User, error) {
	return s.repo.Find(ctx, id)
}

// Create 唯一约束冲突 → errs.ErrUniqueViolation（409 包络）。
func (s *UserService) Create(ctx context.Context, in validate.CreateUserRequest) (int64, error) {
	u := model.User{Username: in.Username, Email: in.Email}
	if err := s.repo.Create(ctx, &u); err != nil {
		return 0, err
	}
	return u.ID, nil
}

// FirstOrCreateByUsername 供 Seeder 使用（幂等）。
func (s *UserService) FirstOrCreateByUsername(ctx context.Context, username, email string) (*model.User, error) {
	u, err := s.repo.Query(ctx).Where("username", username).First(ctx)
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, errs.ErrNotFound) {
		return nil, err
	}
	created := model.User{Username: username, Email: email}
	if err := s.repo.Create(ctx, &created); err != nil {
		return nil, err
	}
	return &created, nil
}
