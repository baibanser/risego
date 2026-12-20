package validate

import (
	"testing"

	rvalidate "github.com/baibanser/risego/v2/validate"
)

func TestCreateUserRequestRules(t *testing.T) {
	if err := rvalidate.Struct(&CreateUserRequest{Username: "alice", Email: "alice@example.com"}); err != nil {
		t.Fatalf("合法输入不应报错: %v", err)
	}
	if err := rvalidate.Struct(&CreateUserRequest{Username: "x", Email: "bad"}); err == nil {
		t.Fatal("非法输入应报错")
	}
}
