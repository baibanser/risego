package auth

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"

	"github.com/baibanser/risego/v2/errs"
)

const cryptoSHA256 = crypto.SHA256

// rsaSign RS256 签名（PKCS1v25 + SHA-256）。
func rsaSign(key *rsa.PrivateKey, digest []byte) ([]byte, error) {
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, cryptoSHA256, digest)
	if err != nil {
		return nil, errs.Wrap(err, "internal_error", "auth: RSA 签名失败")
	}
	return sig, nil
}

// rsaVerify RS256 验签。
func rsaVerify(pub *rsa.PublicKey, digest, sig []byte) bool {
	err := rsa.VerifyPKCS1v15(pub, cryptoSHA256, digest, sig)
	return err == nil
}
