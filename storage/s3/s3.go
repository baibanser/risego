// Package s3 是兼容 S3 协议的对象存储驱动（v1.5.0，ADR-021 首个插件模块）。
//
// 独立 module：AWS SDK 等重依赖不影响核心 require（文档 02 §2.2 第 6 条）。
// 实现 storage.Store；错误语义与 storage/local 一致：未命中统一
// storage.not_found，故障报错而非静默降级。S12：不接受用户可控的
// Endpoint/URL（Endpoint 仅来自启动配置）。
package s3

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/storage"
)

// 默认预签名有效期。
const defaultURLExpiry = 15 * time.Minute

// Config S3 驱动配置。
type Config struct {
	Bucket        string        // 必填
	Region        string        // 可选；空则按 SDK 默认链解析
	Endpoint      string        // 可选：MinIO/R2 等兼容端点（仅启动配置来源）
	PathStyle     bool          // MinIO 等兼容服务通常需要 true
	Prefix        string        // 对象键前缀（可选）
	PublicBaseURL string        // 非空时 URL 直接拼接，不做预签名
	URLExpiry     time.Duration // 预签名有效期（默认 15m）
}

// Store S3 存储驱动。
type Store struct {
	client        *awss3.Client
	bucket        string
	prefix        string
	publicBaseURL string
	urlExpiry     time.Duration
}

// New 构造驱动（凭证经 AWS 默认链：环境变量 / IRSA / 实例角色）。
func New(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.Bucket == "" {
		return nil, errs.NewError("invalid_argument", "storage/s3: Bucket 不能为空")
	}
	var loadOpts []func(*awsconfig.LoadOptions) error
	if cfg.Region != "" {
		loadOpts = append(loadOpts, awsconfig.WithRegion(cfg.Region))
	}
	awscfg, err := awsconfig.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "storage/s3: 加载 AWS 配置失败")
	}
	client := awss3.NewFromConfig(awscfg, func(o *awss3.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
		}
		o.UsePathStyle = cfg.PathStyle
	})
	return newWithClient(cfg, client), nil
}

// newWithClient 供测试注入（不导出：外部应经 New 使用默认凭证链）。
func newWithClient(cfg Config, client *awss3.Client) *Store {
	expiry := cfg.URLExpiry
	if expiry <= 0 {
		expiry = defaultURLExpiry
	}
	return &Store{
		client:        client,
		bucket:        cfg.Bucket,
		prefix:        strings.Trim(cfg.Prefix, "/"),
		publicBaseURL: strings.TrimSuffix(cfg.PublicBaseURL, "/"),
		urlExpiry:     expiry,
	}
}

// objectKey 拼接前缀（Prefix 为空时原样返回）。
func (s *Store) objectKey(key string) string {
	if s.prefix == "" {
		return key
	}
	return s.prefix + "/" + key
}

// notFound 判定 S3 兼容服务的未命中错误码。
func notFound(err error) bool {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound", "NoSuchBucket", "404":
			return true
		}
	}
	return false
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader, opts ...storage.PutOption) error {
	if err := storage.ValidateKey(key); err != nil {
		return err
	}
	in := &awss3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.objectKey(key)),
		Body:   r,
	}
	if ct := storage.ContentType(opts); ct != "" {
		in.ContentType = aws.String(ct)
	}
	if maxBytes := storage.MaxBytes(opts); maxBytes > 0 {
		limit := maxBytes
		if limit < math.MaxInt64 {
			limit++
		}
		if cerr := ctx.Err(); cerr != nil {
			return errs.Wrap(cerr, "internal_error", "storage/s3: 读取上传内容被取消")
		}
		data, rerr := io.ReadAll(io.LimitReader(r, limit))
		if rerr != nil {
			return errs.Wrap(rerr, "internal_error", "storage/s3: 读取上传内容失败")
		}
		if int64(len(data)) > maxBytes {
			return errs.NewError("invalid_argument", "storage/s3: 对象大小超过上限")
		}
		in.Body = bytes.NewReader(data)
	}
	if _, err := s.client.PutObject(ctx, in); err != nil {
		return errs.Wrap(err, "internal_error", "storage/s3: 写入失败")
	}
	return nil
}

func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := storage.ValidateKey(key); err != nil {
		return nil, err
	}
	out, err := s.client.GetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.objectKey(key)),
	})
	if err != nil {
		if notFound(err) {
			return nil, errs.NewError("storage.not_found", "对象不存在")
		}
		return nil, errs.Wrap(err, "internal_error", "storage/s3: 读取失败")
	}
	return out.Body, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := storage.ValidateKey(key); err != nil {
		return err
	}
	if _, err := s.client.DeleteObject(ctx, &awss3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.objectKey(key)),
	}); err != nil && !notFound(err) {
		return errs.Wrap(err, "internal_error", "storage/s3: 删除失败")
	}
	return nil
}

func (s *Store) Exists(ctx context.Context, key string) (bool, error) {
	if err := storage.ValidateKey(key); err != nil {
		return false, err
	}
	if _, err := s.client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.objectKey(key)),
	}); err != nil {
		if notFound(err) {
			return false, nil
		}
		return false, errs.Wrap(err, "internal_error", "storage/s3: 存在性检查失败")
	}
	return true, nil
}

// URL 生成访问地址：显式 BaseURL / PublicBaseURL 优先，否则预签名 GET。
func (s *Store) URL(ctx context.Context, key string, opts ...storage.URLOption) (string, error) {
	if err := storage.ValidateKey(key); err != nil {
		return "", err
	}
	o := storage.URLOpts{}
	for _, f := range opts {
		f(&o)
	}
	if o.BaseURL != "" {
		return strings.TrimSuffix(o.BaseURL, "/") + "/" + key, nil
	}
	if s.publicBaseURL != "" {
		return s.publicBaseURL + "/" + key, nil
	}
	presign := awss3.NewPresignClient(s.client)
	req, err := presign.PresignGetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.objectKey(key)),
	}, awss3.WithPresignExpires(s.urlExpiry))
	if err != nil {
		return "", errs.Wrap(err, "internal_error", "storage/s3: 预签名失败")
	}
	return req.URL, nil
}
