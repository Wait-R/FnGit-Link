package release

import (
	"crypto/ed25519"
	_ "embed"
	"sync"
)

// 可信公钥是发布签名锚点；更换它必须重新构建并升级飞牛端与 Windows 客户端。
//
//go:embed trusted_ed25519.pub
var trustedPublicKey string

var (
	defaultOnce sync.Once
	defaultKey  ed25519.PublicKey
	defaultErr  error
)

// DefaultVerifier 返回内置可信公钥构造的校验器。
func DefaultVerifier() Verifier {
	defaultOnce.Do(func() {
		defaultKey, defaultErr = ParsePublicKey(trustedPublicKey)
	})
	if defaultErr != nil {
		return Verifier{}
	}
	return NewVerifier(defaultKey)
}
