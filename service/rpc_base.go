package service

import (
	"bytes"
	"context"
	"errors"
	"io"

	pbwechaty "github.com/wechaty/go-grpc/wechaty"
	pbwechatypuppet "github.com/wechaty/go-grpc/wechaty/puppet"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *puppetRPCHandler) Start(context.Context, *pbwechatypuppet.StartRequest) (*pbwechatypuppet.StartResponse, error) {
	return &pbwechatypuppet.StartResponse{}, nil
}

func (s *puppetRPCHandler) Stop(context.Context, *pbwechatypuppet.StopRequest) (*pbwechatypuppet.StopResponse, error) {
	if s.opts.AllowRemoteStop {
		s.puppet.Stop()
	}
	return &pbwechatypuppet.StopResponse{}, nil
}

func (s *puppetRPCHandler) Logout(context.Context, *pbwechatypuppet.LogoutRequest) (*pbwechatypuppet.LogoutResponse, error) {
	if err := s.puppet.Logout(); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.LogoutResponse{}, nil
}

func (s *puppetRPCHandler) Ding(_ context.Context, req *pbwechatypuppet.DingRequest) (*pbwechatypuppet.DingResponse, error) {
	s.puppet.Ding(req.GetData())
	return &pbwechatypuppet.DingResponse{}, nil
}

func (s *puppetRPCHandler) Version(context.Context, *pbwechatypuppet.VersionRequest) (*pbwechatypuppet.VersionResponse, error) {
	return &pbwechatypuppet.VersionResponse{
		Version: s.opts.Version,
	}, nil
}

func (s *puppetRPCHandler) Event(_ *pbwechatypuppet.EventRequest, stream pbwechaty.Puppet_EventServer) error {
	ch, initial, unsubscribe := s.events.subscribe()
	defer unsubscribe()

	for _, ev := range initial {
		if err := stream.Send(ev); err != nil {
			return err
		}
	}

	ctx := stream.Context()
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-ch:
			if !ok {
				s.events.mu.Lock()
				closed := s.events.closed
				s.events.mu.Unlock()
				if !closed {
					return status.Error(codes.ResourceExhausted, "event backlog exceeded; reconnect and resynchronize")
				}
				return nil
			}
			if err := stream.Send(ev); err != nil {
				return err
			}
		}
	}
}

func (s *puppetRPCHandler) DirtyPayload(_ context.Context, req *pbwechatypuppet.DirtyPayloadRequest) (*pbwechatypuppet.DirtyPayloadResponse, error) {
	if err := s.puppet.DirtyPayload(schemas.PayloadType(req.GetType()), req.GetId()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.DirtyPayloadResponse{}, nil
}

func (s *puppetRPCHandler) Upload(stream pbwechaty.Puppet_UploadServer) error {
	var buf bytes.Buffer
	for {
		req, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		chunk := req.GetChunk()
		if len(chunk) == 0 {
			continue
		}
		if buf.Len()+len(chunk) > s.opts.MaxBlobBytes {
			return status.Errorf(codes.ResourceExhausted, "upload exceeds max size %d bytes", s.opts.MaxBlobBytes)
		}
		buf.Write(chunk)
	}
	if buf.Len() == 0 {
		return status.Error(codes.InvalidArgument, "empty upload stream")
	}
	id, err := s.blobs.Put(buf.Bytes())
	if err != nil {
		return status.Errorf(codes.ResourceExhausted, "store uploaded blob: %v", err)
	}
	return stream.SendAndClose(&pbwechatypuppet.UploadResponse{Id: id})
}

func (s *puppetRPCHandler) Download(req *pbwechatypuppet.DownloadRequest, stream pbwechaty.Puppet_DownloadServer) error {
	data, ok := s.blobs.Get(req.GetId())
	if !ok {
		return status.Errorf(codes.NotFound, "blob %q not found or expired", req.GetId())
	}
	for offset := 0; offset < len(data); offset += streamChunkSize {
		end := offset + streamChunkSize
		if end > len(data) {
			end = len(data)
		}
		if err := stream.Send(&pbwechatypuppet.DownloadResponse{Chunk: data[offset:end]}); err != nil {
			return err
		}
	}
	return nil
}
