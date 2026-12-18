package client

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/store"
)

type objectCursor struct{ sealed store.Sealed }

func NewObjectCursorStore(kv store.Store, key func() []byte) SyncCursorStore {
	return objectCursor{store.Sealed{Backend: kv, Key: key}}
}

func cursorObject(account string) string {
	return fmt.Sprintf("cursors/%x.bin", sha256.Sum256([]byte(account)))
}

func (s objectCursor) Load(ctx context.Context, account string) ([]byte, error) {
	data, err := s.sealed.Load(ctx, cursorObject(account), 65536)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func (s objectCursor) Save(ctx context.Context, account string, data []byte) error {
	if len(data) > 65536 {
		return ErrSyncStore
	}
	return s.sealed.Put(ctx, cursorObject(account), data)
}
