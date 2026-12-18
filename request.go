package puppetlinux

import (
	"context"

	wechaty "github.com/wechaty/go-wechaty/wechaty-puppet"
	"github.com/wechaty/go-wechaty/wechaty-puppet/filebox"
)

// ForRequest binds a single RPC to a context without copying the live session,
// its mutexes or its caches. Never install this view as the shared puppet.
func (p *PuppetLinux) ForRequest(ctx context.Context) wechaty.IPuppetAbstract {
	return &requestPuppet{PuppetLinux: p, ctx: ctx}
}

type requestPuppet struct {
	*PuppetLinux
	ctx context.Context
}

func (p *requestPuppet) MessageSendText(id, text string, mentions ...string) (string, error) {
	return p.MessageSendTextContext(p.ctx, id, text, mentions...)
}

func (p *requestPuppet) MessageSendFile(id string, box *filebox.FileBox) (string, error) {
	return p.MessageSendFileContext(p.ctx, id, box)
}
