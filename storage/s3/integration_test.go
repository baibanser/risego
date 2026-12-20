//go:build integration

package s3_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	s3drv "github.com/baibanser/risego/storage/s3"
	"github.com/baibanser/risego/v2/errs"
	"github.com/baibanser/risego/v2/storage"
)

// 真实 MinIO/AWS S3 兼容端点联调（v1.7.15）：未配置环境变量时自动跳过。
// 所需环境：RISEGO_TEST_S3_ENDPOINT、RISEGO_TEST_S3_BUCKET；凭证经 AWS_ACCESS_KEY_ID /
// AWS_SECRET_ACCESS_KEY；可选 RISEGO_TEST_S3_REGION（默认 us-east-1）。
// cause 输出 errs.Wrap 隐藏的底层错误，便于 CI 定位服务端拒绝原因。
func cause(err error) string {
	if c := errors.Unwrap(err); c != nil {
		return fmt.Sprintf("（底层错误: %v）", c)
	}
	return ""
}

func TestS3RealEndpoint(t *testing.T) {
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	endpoint := os.Getenv("RISEGO_TEST_S3_ENDPOINT")
	bucket := os.Getenv("RISEGO_TEST_S3_BUCKET")
	if endpoint == "" || bucket == "" {
		t.Skip("未设置 RISEGO_TEST_S3_ENDPOINT/RISEGO_TEST_S3_BUCKET，跳过真实 S3 联调")
	}
	region := os.Getenv("RISEGO_TEST_S3_REGION")
	if region == "" {
		region = "us-east-1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// CI/本地真实 MinIO 可能尚未创建 bucket：先幂等尝试创建（已存在/已拥有错误忽略）。
	// 其余错误必须暴露：例如商业构建无 license 时所有 S3 操作被拒绝，健康检查仍会通过。
	awscfg, cerr := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if cerr != nil {
		t.Fatalf("加载 AWS 配置: %v", cerr)
	}
	client := awss3.NewFromConfig(awscfg, func(o *awss3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})
	if _, cerr := client.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String(bucket)}); cerr != nil {
		var apiErr smithy.APIError
		if !errors.As(cerr, &apiErr) ||
			(apiErr.ErrorCode() != "BucketAlreadyOwnedByYou" && apiErr.ErrorCode() != "BucketAlreadyExists") {
			t.Fatalf("CreateBucket: %v", cerr)
		}
	}
	store, err := s3drv.New(ctx, s3drv.Config{
		Bucket: bucket, Region: region, Endpoint: endpoint, PathStyle: true,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	key := fmt.Sprintf("risego-it-%d.txt", time.Now().UnixNano())
	if err := store.Put(ctx, key, strings.NewReader("risego-s3-it"), storage.WithContentType("text/plain"), storage.WithMaxBytes(64)); err != nil {
		t.Fatalf("Put: %v%s", err, cause(err))
	}
	defer func() { _ = store.Delete(ctx, key) }()
	rc, err := store.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v%s", err, cause(err))
	}
	body, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(body) != "risego-s3-it" {
		t.Fatalf("内容不符: %q", body)
	}
	if ok, err := store.Exists(ctx, key); err != nil || !ok {
		t.Fatalf("Exists: ok=%v err=%v%s", ok, err, cause(err))
	}
	url, err := store.URL(ctx, key)
	if err != nil || !strings.HasPrefix(url, "http") {
		t.Fatalf("预签名 URL 异常: %q err=%v%s", url, err, cause(err))
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v%s", err, cause(err))
	}
	if _, err := store.Get(ctx, key); !errors.Is(err, errs.NewError("storage.not_found", "")) {
		t.Fatalf("删除后应 storage.not_found: %v", err)
	}
}
