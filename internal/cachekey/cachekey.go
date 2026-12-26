// Package cachekey 定义缓存驱动的内部保留命名空间规则，供各缓存驱动共用。
package cachekey

import (
	"strings"

	"github.com/baibanser/risego/v2/errs"
)

// ReservedPrefix 是框架内部保留的缓存/锁命名空间前缀。
// 普通缓存数据键不得以该前缀开头；cache.Key 的合法段规则本身不会生成该前缀。
const ReservedPrefix = "__risego:"

// LockPrefix 是分布式锁在底层存储中的物理键前缀。
const LockPrefix = ReservedPrefix + "lock:"

// ValidateDataKey 拒绝普通缓存数据方法使用框架保留前缀。
func ValidateDataKey(key string) error {
	if strings.HasPrefix(key, ReservedPrefix) {
		return errs.NewError("invalid_argument",
			"cache: key 不得以框架保留前缀 "+ReservedPrefix+" 开头")
	}
	return nil
}

// LockKey 返回锁在底层存储中的物理键；逻辑 key 不得使用保留前缀。
func LockKey(key string) (string, error) {
	if strings.HasPrefix(key, ReservedPrefix) {
		return "", errs.NewError("invalid_argument",
			"cache: 锁 key 不得以框架保留前缀 "+ReservedPrefix+" 开头")
	}
	return LockPrefix + key, nil
}
