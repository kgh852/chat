package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"

	gossh "golang.org/x/crypto/ssh"
)

func NewHostKey() (string, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", fmt.Errorf("generate host key: %w", err)
	}
	block, err := gossh.MarshalPrivateKey(key, "")
	if err != nil {
		return "", fmt.Errorf("encode host key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(block)), nil
}

func decodeHostKey(raw string) ([]byte, error) {
	if raw == "" {
		return nil, errors.New("required, create one with: chat keygen")
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, errors.New("must be base64")
	}
	key, err := gossh.ParseRawPrivateKey(decoded)
	if err != nil {
		return nil, errors.New("must hold an unencrypted private key")
	}
	if _, ok := key.(*ed25519.PrivateKey); !ok {
		return nil, errors.New("must be an Ed25519 key")
	}
	return decoded, nil
}
