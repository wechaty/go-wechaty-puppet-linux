package service

import (
	"context"
	"encoding/json"

	pbwechaty "github.com/wechaty/go-grpc/wechaty"
	pbwechatypuppet "github.com/wechaty/go-grpc/wechaty/puppet"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *puppetRPCHandler) MessagePayload(_ context.Context, req *pbwechatypuppet.MessagePayloadRequest) (*pbwechatypuppet.MessagePayloadResponse, error) {
	payload, err := s.puppet.MessageRawPayload(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	resp := &pbwechatypuppet.MessagePayloadResponse{
		Id:         payload.Id,
		Filename:   payload.FileName,
		Text:       payload.Text,
		Type:       pbwechatypuppet.MessageType(payload.Type),
		TalkerId:   payload.TalkerId,
		RoomId:     payload.RoomId,
		ListenerId: payload.ListenerId,
		MentionIds: payload.MentionIdList,
	}
	if !payload.Timestamp.IsZero() {
		resp.ReceiveTime = timestamppb.New(payload.Timestamp)
		resp.TimestampDeprecated = uint64(payload.Timestamp.Unix())
	}
	return resp, nil
}

func (s *puppetRPCHandler) MessageFile(ctx context.Context, req *pbwechatypuppet.MessageFileRequest) (*pbwechatypuppet.MessageFileResponse, error) {
	fb, err := s.forRequest(ctx).MessageFile(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	raw, err := encodeFileBox(fb, s.blobs, s.opts.InlineFileBoxThreshold, s.opts.MaxBlobBytes)
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageFileResponse{FileBox: raw}, nil
}

func (s *puppetRPCHandler) MessageFileStream(req *pbwechatypuppet.MessageFileStreamRequest, stream pbwechaty.Puppet_MessageFileStreamServer) error {
	fb, err := s.forRequest(stream.Context()).MessageFile(req.GetId())
	if err != nil {
		return mapError(err)
	}
	return streamFileBoxChunks(fb, s.opts.MaxBlobBytes, func(chunk *pbwechatypuppet.FileBoxChunk) error {
		return stream.Send(&pbwechatypuppet.MessageFileStreamResponse{FileBoxChunk: chunk})
	})
}

func (s *puppetRPCHandler) MessageImage(ctx context.Context, req *pbwechatypuppet.MessageImageRequest) (*pbwechatypuppet.MessageImageResponse, error) {
	fb, err := s.forRequest(ctx).MessageImage(req.GetId(), schemas.ImageType(req.GetType()))
	if err != nil {
		return nil, mapError(err)
	}
	raw, err := encodeFileBox(fb, s.blobs, s.opts.InlineFileBoxThreshold, s.opts.MaxBlobBytes)
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageImageResponse{FileBox: raw}, nil
}

func (s *puppetRPCHandler) MessageImageStream(req *pbwechatypuppet.MessageImageStreamRequest, stream pbwechaty.Puppet_MessageImageStreamServer) error {
	fb, err := s.forRequest(stream.Context()).MessageImage(req.GetId(), schemas.ImageType(req.GetType()))
	if err != nil {
		return mapError(err)
	}
	return streamFileBoxChunks(fb, s.opts.MaxBlobBytes, func(chunk *pbwechatypuppet.FileBoxChunk) error {
		return stream.Send(&pbwechatypuppet.MessageImageStreamResponse{FileBoxChunk: chunk})
	})
}

func (s *puppetRPCHandler) MessageContact(_ context.Context, req *pbwechatypuppet.MessageContactRequest) (*pbwechatypuppet.MessageContactResponse, error) {
	id, err := s.puppet.MessageContact(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageContactResponse{Id: id}, nil
}

func (s *puppetRPCHandler) MessageMiniProgram(_ context.Context, req *pbwechatypuppet.MessageMiniProgramRequest) (*pbwechatypuppet.MessageMiniProgramResponse, error) {
	mp, err := s.puppet.MessageRawMiniProgramPayload(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	pbMP := &pbwechatypuppet.MiniProgramPayload{
		Appid:       mp.Appid,
		Description: mp.Description,
		PagePath:    mp.PagePath,
		IconUrl:     mp.IconUrl,
		ShareId:     mp.ShareId,
		ThumbUrl:    mp.ThumbUrl,
		Title:       mp.Title,
		Username:    mp.Username,
		ThumbKey:    mp.ThumbKey,
	}
	return &pbwechatypuppet.MessageMiniProgramResponse{
		MiniProgram:           pbMP,
		MiniProgramDeprecated: mp.ToJson(),
	}, nil
}

func (s *puppetRPCHandler) MessageUrl(_ context.Context, req *pbwechatypuppet.MessageUrlRequest) (*pbwechatypuppet.MessageUrlResponse, error) {
	link, err := s.puppet.MessageURL(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageUrlResponse{
		UrlLink: &pbwechatypuppet.UrlLinkPayload{
			Description:  link.Description,
			ThumbnailUrl: link.ThumbnailUrl,
			Title:        link.Title,
			Url:          link.Url,
		},
		UrlLinkDeprecated: link.ToJson(),
	}, nil
}

func (s *puppetRPCHandler) MessageLocation(_ context.Context, req *pbwechatypuppet.MessageLocationRequest) (*pbwechatypuppet.MessageLocationResponse, error) {
	loc, err := s.puppet.MessageLocation(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageLocationResponse{
		Location: &pbwechatypuppet.LocationPayload{
			Accuracy:  loc.Accuracy,
			Address:   loc.Address,
			Latitude:  loc.Latitude,
			Longitude: loc.Longitude,
			Name:      loc.Name,
		},
	}, nil
}

func (s *puppetRPCHandler) MessageRecall(ctx context.Context, req *pbwechatypuppet.MessageRecallRequest) (*pbwechatypuppet.MessageRecallResponse, error) {
	ok, err := s.forRequest(ctx).MessageRecall(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageRecallResponse{Success: ok}, nil
}

func (s *puppetRPCHandler) MessageForward(ctx context.Context, req *pbwechatypuppet.MessageForwardRequest) (*pbwechatypuppet.MessageForwardResponse, error) {
	id, err := s.forRequest(ctx).MessageForward(req.GetConversationId(), req.GetMessageId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageForwardResponse{
		Id:                      id,
		IdStringValueDeprecated: wrapString(id),
	}, nil
}

func (s *puppetRPCHandler) MessageSendText(ctx context.Context, req *pbwechatypuppet.MessageSendTextRequest) (*pbwechatypuppet.MessageSendTextResponse, error) {
	id, err := s.forRequest(ctx).MessageSendText(req.GetConversationId(), req.GetText(), req.GetMentionalIds()...)
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageSendTextResponse{
		Id:                      id,
		IdStringValueDeprecated: wrapString(id),
	}, nil
}

func (s *puppetRPCHandler) MessageSendFile(ctx context.Context, req *pbwechatypuppet.MessageSendFileRequest) (*pbwechatypuppet.MessageSendFileResponse, error) {
	fb, err := decodeFileBox(req.GetFileBox(), s.blobs, s.opts.MaxBlobBytes)
	if err != nil {
		return nil, err
	}
	id, err := s.forRequest(ctx).MessageSendFile(req.GetConversationId(), fb)
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageSendFileResponse{
		Id:                      id,
		IdStringValueDeprecated: wrapString(id),
	}, nil
}

func (s *puppetRPCHandler) MessageSendFileStream(stream pbwechaty.Puppet_MessageSendFileStreamServer) error {
	var spool fileSpool
	defer spool.close()
	conversationID, fb, err := readSendFileStream(stream, s.opts.MaxBlobBytes, &spool)
	if err != nil {
		return err
	}
	id, err := s.forRequest(stream.Context()).MessageSendFile(conversationID, fb)
	if err != nil {
		return mapError(err)
	}
	return stream.SendAndClose(&pbwechatypuppet.MessageSendFileStreamResponse{
		Id:                      id,
		IdStringValueDeprecated: wrapString(id),
	})
}

func (s *puppetRPCHandler) MessageSendContact(ctx context.Context, req *pbwechatypuppet.MessageSendContactRequest) (*pbwechatypuppet.MessageSendContactResponse, error) {
	id, err := s.forRequest(ctx).MessageSendContact(req.GetConversationId(), req.GetContactId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageSendContactResponse{
		Id:                      id,
		IdStringValueDeprecated: wrapString(id),
	}, nil
}

func (s *puppetRPCHandler) MessageSendMiniProgram(_ context.Context, req *pbwechatypuppet.MessageSendMiniProgramRequest) (*pbwechatypuppet.MessageSendMiniProgramResponse, error) {
	payload := &schemas.MiniProgramPayload{}
	if mp := req.GetMiniProgram(); mp != nil {
		payload = &schemas.MiniProgramPayload{
			Appid:       mp.Appid,
			Description: mp.Description,
			PagePath:    mp.PagePath,
			IconUrl:     mp.IconUrl,
			ShareId:     mp.ShareId,
			ThumbUrl:    mp.ThumbUrl,
			Title:       mp.Title,
			Username:    mp.Username,
			ThumbKey:    mp.ThumbKey,
		}
	} else if dep := req.GetMiniProgramDeprecated(); dep != "" {
		if err := json.Unmarshal([]byte(dep), payload); err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid mini-program JSON: %v", err)
		}
	}
	id, err := s.puppet.MessageSendMiniProgram(req.GetConversationId(), payload)
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageSendMiniProgramResponse{
		Id:                      id,
		IdStringValueDeprecated: wrapString(id),
	}, nil
}

func (s *puppetRPCHandler) MessageSendUrl(ctx context.Context, req *pbwechatypuppet.MessageSendUrlRequest) (*pbwechatypuppet.MessageSendUrlResponse, error) {
	payload := &schemas.UrlLinkPayload{}
	if link := req.GetUrlLink(); link != nil {
		payload = &schemas.UrlLinkPayload{
			Description:  link.Description,
			ThumbnailUrl: link.ThumbnailUrl,
			Title:        link.Title,
			Url:          link.Url,
		}
	} else if dep := req.GetUrlLinkDeprecated(); dep != "" {
		if err := json.Unmarshal([]byte(dep), payload); err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid url-link JSON: %v", err)
		}
	}
	id, err := s.forRequest(ctx).MessageSendURL(req.GetConversationId(), payload)
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageSendUrlResponse{
		Id:                      id,
		IdStringValueDeprecated: wrapString(id),
	}, nil
}

func (s *puppetRPCHandler) MessageSendLocation(ctx context.Context, req *pbwechatypuppet.MessageSendLocationRequest) (*pbwechatypuppet.MessageSendLocationResponse, error) {
	loc := req.GetLocation()
	if loc == nil {
		return nil, status.Error(codes.InvalidArgument, "missing location payload")
	}
	id, err := s.forRequest(ctx).MessageSendLocation(req.GetConversationId(), &schemas.LocationPayload{
		Accuracy:  loc.Accuracy,
		Address:   loc.Address,
		Latitude:  loc.Latitude,
		Longitude: loc.Longitude,
		Name:      loc.Name,
	})
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.MessageSendLocationResponse{Id: id}, nil
}
