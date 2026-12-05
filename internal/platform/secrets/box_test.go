package secrets

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestBoxAuthenticatesCiphertextAndBinding(t *testing.T) {
	box, err := New(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	const credential, binding = "fixture-token", "source:1:token:https://git.example"
	ciphertext := box.Seal(credential, binding)
	if bytes.Equal(ciphertext, box.Seal(credential, binding)) {
		t.Fatal("two encryptions reused a nonce")
	}
	plaintext, err := box.Open(ciphertext, binding)
	if err != nil || plaintext != credential {
		t.Fatal("could not decrypt credential with the original binding")
	}
	if _, err := box.Open(ciphertext, "source:2:token:https://git.example"); err == nil {
		t.Fatal("ciphertext was accepted with a mismatched binding")
	}
	ciphertext[len(ciphertext)-1] ^= 1
	if _, err := box.Open(ciphertext, binding); err == nil {
		t.Fatal("modified ciphertext was accepted")
	}
}
