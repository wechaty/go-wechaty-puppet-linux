package store

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
)

// Sealed binds encrypted objects to their logical names. Key must return a fresh copy.
type Sealed struct {
	Backend Store
	Key     func() []byte
}

func (s Sealed) aead() (cipher.AEAD, error) {
	key := s.Key()
	defer clear(key)
	if len(key) != 32 {
		return nil, errors.New("invalid storage key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

const header = "WXS1"

func (s Sealed) Put(ctx context.Context, name string, plain []byte) error {
	a, err := s.aead()
	if err != nil {
		return err
	}
	nonce := make([]byte, a.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	data := a.Seal(append([]byte(header), nonce...), nonce, plain, []byte(header+name))
	return s.Backend.Put(ctx, name, bytes.NewReader(data), int64(len(data)))
}

func (s Sealed) Load(ctx context.Context, name string, limit int) ([]byte, error) {
	f, err := s.Backend.OpenContext(ctx, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	a, err := s.aead()
	if err != nil {
		return nil, err
	}
	n := len(header) + a.NonceSize()
	max := limit + n + a.Overhead()
	data, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > max || len(data) < n || string(data[:len(header)]) != header {
		return nil, errors.New("invalid encrypted object")
	}
	return a.Open(nil, data[len(header):n], data[n:], []byte(header+name))
}
