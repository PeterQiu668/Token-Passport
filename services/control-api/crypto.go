package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
)

type secretBox struct {
	key     []byte
	version int
}

func newSecretBox(key []byte, version int) (*secretBox, error) {
	if len(key) != 32 {
		return nil, errors.New("master key must be exactly 32 bytes")
	}
	if version < 1 {
		return nil, errors.New("key version must be positive")
	}
	keyCopy := append([]byte(nil), key...)
	return &secretBox{key: keyCopy, version: version}, nil
}

func (b *secretBox) encrypt(plaintext []byte, aad []byte) (ciphertext, nonce []byte, err error) {
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, aad), nonce, nil
}

func (b *secretBox) decrypt(ciphertext, nonce, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ciphertext, aad)
}

func credentialAAD(tenantID, userID, connectionID string, keyVersion int) []byte {
	return []byte(fmt.Sprintf("tenant=%d:%s|user=%d:%s|connection=%d:%s|key_version=%d",
		len(tenantID), tenantID, len(userID), userID, len(connectionID), connectionID, keyVersion))
}

func randomToken(prefix string, bytes int) (string, error) {
	b := make([]byte, bytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b), nil
}

func randomID(prefix string) (string, error) {
	return randomToken(prefix, 16)
}

func domainDigest(pepper []byte, domain, value string) []byte {
	h := hmac.New(sha256.New, pepper)
	h.Write([]byte(domain))
	h.Write([]byte{0})
	h.Write([]byte(value))
	return h.Sum(nil)
}

func digestKey(digest []byte) string {
	return hex.EncodeToString(digest)
}

func fingerprint(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:16])
}
