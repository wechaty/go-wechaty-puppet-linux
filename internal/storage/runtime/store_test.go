package runtime

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/driver"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/store"
)

func TestRuntimeStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	mem := store.NewMemoryStore()
	rs, err := New(mem)
	if err != nil {
		t.Fatal(err)
	}
	got, err := rs.LoadRuntimeState(ctx, "wxid_self")
	if err != nil || got != nil {
		t.Fatalf("empty load = %+v, %v", got, err)
	}
	want := &driver.RuntimeState{
		ContactSequence: 12,
		RoomSequence:    34,
		Contacts: map[string]driver.RuntimeContact{
			"alice": {Username: "alice", Nickname: "Alice", Remark: "Bestie", Alias: "alice_wx", Friend: true},
		},
		Rooms: map[string]driver.RuntimeRoom{
			"room@chatroom": {
				ID:           "room@chatroom",
				Topic:        "Team",
				Owner:        "alice",
				MemberIDs:    []string{"alice", "wxid_self"},
				Announcement: "Rules",
			},
		},
	}
	if err := rs.SaveRuntimeState(ctx, "wxid_self", want); err != nil {
		t.Fatal(err)
	}
	loaded, err := rs.LoadRuntimeState(ctx, "wxid_self")
	if err != nil || loaded == nil {
		t.Fatalf("loaded = %+v, %v", loaded, err)
	}
	if loaded.ContactSequence != 12 || loaded.RoomSequence != 34 ||
		loaded.Contacts["alice"].Nickname != "Alice" ||
		loaded.Rooms["room@chatroom"].Topic != "Team" ||
		loaded.Rooms["room@chatroom"].Announcement != "Rules" {
		t.Fatalf("roundtrip mismatch: %+v", loaded)
	}
}

func TestEncryptedMigrationAndTampering(t *testing.T) {
	ctx := context.Background()
	mem := store.NewMemoryStore()
	old, err := New(mem)
	if err != nil {
		t.Fatal(err)
	}
	const account = "self"
	if err := old.SaveRuntimeState(ctx, account, &driver.RuntimeState{Contacts: map[string]driver.RuntimeContact{"private": {Username: "private"}}}); err != nil {
		t.Fatal(err)
	}
	sealed, err := NewEncrypted(mem, func() []byte { return make([]byte, 32) })
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, e := sealed.LoadRuntimeState(ctx, account)
		if e != nil || got.Contacts["private"].Username != "private" {
			t.Fatal("migration failed", e)
		}
	}
	key, _ := old.keyFor(account)
	if _, e := mem.Stat(key); !errors.Is(e, fs.ErrNotExist) {
		t.Fatal("plaintext remains")
	}
	raw, e := fs.ReadFile(mem, key+".enc")
	if e != nil || bytes.Contains(raw, []byte("private")) {
		t.Fatal("plaintext in blob", e)
	}
	raw[len(raw)-1] ^= 1
	if e = mem.Put(ctx, key+".enc", bytes.NewReader(raw), int64(len(raw))); e != nil {
		t.Fatal(e)
	}
	if _, e = sealed.LoadRuntimeState(ctx, account); e == nil {
		t.Fatal("tampering accepted")
	}
}
