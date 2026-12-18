package service

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"
)

func TestConcurrentEventClose(t *testing.T) {
	p := newStubPuppet(t)
	h := newEventHub(p, 2, nil)
	done := make(chan struct{})
	go func() { defer close(done); p.Ding("test") }()
	h.Close()
	<-done
}

func TestSlowSubscriberDisconnectAndReplay(t *testing.T) {
	p := newStubPuppet(t)
	p.setSelfID("self")
	h := newEventHub(p, 1, nil)
	defer h.Close()
	ch, _, unsub := h.subscribe()
	defer unsub()
	p.Ding("test")
	p.Emit(schemas.PuppetEventNameMessage, &schemas.EventMessagePayload{MessageId: "id"})
	<-ch
	if _, ok := <-ch; ok || h.overflow.Load() != 1 {
		t.Fatal("slow subscriber not disconnected")
	}
	_, initial, stop := h.subscribe()
	defer stop()
	if len(initial) != 3 || initial[2].Payload != "{\"messageId\":\"id\"}" {
		t.Fatalf("missing replay: %v", initial)
	}
}

func TestUploadSpool(t *testing.T) {
	var b fileSpool
	defer b.close()
	chunk := bytes.Repeat([]byte("x"), 1<<20)
	if err := b.append(chunk); err != nil {
		t.Fatal(err)
	}
	if b.file != nil {
		t.Fatal("small upload on disk")
	}
	if err := b.append([]byte("extra")); err != nil {
		t.Fatal(err)
	}
	if b.file == nil {
		t.Fatal("large upload retained")
	}
	name := b.file.Name()
	data, err := io.ReadAll(b.reader())
	if err != nil || !bytes.Equal(data, append(chunk, []byte("extra")...)) {
		t.Fatal("spool mismatch", err)
	}
	b.close()
	if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("temporary upload not removed")
	}
}
