package gitcatalog

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"

	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
)

// VerifyWebhook authenticates the original request body without returning the
// credential to the caller or accepting signatures for an inactive source.
func (s *Catalog) VerifyWebhook(source dbsql.GitSource, signature string, body []byte) (bool, error) {
	if !source.IsActive || signature == "" {
		return false, nil
	}
	secret, err := s.secrets.Open(source.WebhookSecret, binding(source, "webhook_secret"))
	if err != nil {
		return false, errors.New("Git webhook secret could not be decrypted")
	}
	if secret == "" {
		return false, nil
	}
	if source.SourceType == "github" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		return subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) == 1, nil
	}
	if source.SourceType == "gitlab" {
		// Compare fixed-width digests even when the supplied token has a different length.
		expected, provided := sha256.Sum256([]byte(secret)), sha256.Sum256([]byte(signature))
		return subtle.ConstantTimeCompare(expected[:], provided[:]) == 1, nil
	}
	return false, nil
}
