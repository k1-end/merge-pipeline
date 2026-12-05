package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
)

// Box encrypts write-only credentials with a deployment key. Callers bind each
// ciphertext to its record, destination, and purpose via additional data.
type Box struct{ aead cipher.AEAD }

func New(encodedKey string) (*Box, error) {
	key, err := base64.StdEncoding.DecodeString(encodedKey)
	if err != nil || len(key) != 32 {
		return nil, errors.New("MERGE_PIPELINE_ENCRYPTION_KEY must contain 32 base64-encoded bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func (b *Box) Seal(credential, binding string) []byte {
	if credential == "" {
		return nil
	}
	return b.aead.Seal(nil, nil, []byte(credential), []byte(binding))
}

func (b *Box) Open(ciphertext []byte, binding string) (string, error) {
	if len(ciphertext) == 0 {
		return "", nil
	}
	plaintext, err := b.aead.Open(nil, nil, ciphertext, []byte(binding))
	return string(plaintext), err
}
