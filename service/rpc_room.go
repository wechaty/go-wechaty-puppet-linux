package service

import (
	"context"

	pbwechatypuppet "github.com/wechaty/go-grpc/wechaty/puppet"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *puppetRPCHandler) RoomPayload(_ context.Context, req *pbwechatypuppet.RoomPayloadRequest) (*pbwechatypuppet.RoomPayloadResponse, error) {
	payload, err := s.puppet.RoomRawPayload(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomPayloadResponse{
		Id:        payload.Id,
		Topic:     payload.Topic,
		Avatar:    payload.Avatar,
		OwnerId:   payload.OwnerId,
		AdminIds:  payload.AdminIdList,
		MemberIds: payload.MemberIdList,
	}, nil
}

func (s *puppetRPCHandler) RoomList(context.Context, *pbwechatypuppet.RoomListRequest) (*pbwechatypuppet.RoomListResponse, error) {
	ids, err := s.puppet.RoomList()
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomListResponse{Ids: ids}, nil
}

func (s *puppetRPCHandler) RoomAdd(ctx context.Context, req *pbwechatypuppet.RoomAddRequest) (*pbwechatypuppet.RoomAddResponse, error) {
	if err := s.forRequest(ctx).RoomAdd(req.GetId(), req.GetContactId()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomAddResponse{}, nil
}

func (s *puppetRPCHandler) RoomAvatar(_ context.Context, req *pbwechatypuppet.RoomAvatarRequest) (*pbwechatypuppet.RoomAvatarResponse, error) {
	fb, err := s.puppet.RoomAvatar(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	raw, err := encodeFileBox(fb, s.blobs, s.opts.InlineFileBoxThreshold, s.opts.MaxBlobBytes)
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomAvatarResponse{FileBox: raw}, nil
}

func (s *puppetRPCHandler) RoomCreate(ctx context.Context, req *pbwechatypuppet.RoomCreateRequest) (*pbwechatypuppet.RoomCreateResponse, error) {
	id, err := s.forRequest(ctx).RoomCreate(req.GetContactIds(), req.GetTopic())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomCreateResponse{Id: id}, nil
}

func (s *puppetRPCHandler) RoomDel(ctx context.Context, req *pbwechatypuppet.RoomDelRequest) (*pbwechatypuppet.RoomDelResponse, error) {
	if err := s.forRequest(ctx).RoomDel(req.GetId(), req.GetContactId()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomDelResponse{}, nil
}

func (s *puppetRPCHandler) RoomQuit(ctx context.Context, req *pbwechatypuppet.RoomQuitRequest) (*pbwechatypuppet.RoomQuitResponse, error) {
	if err := s.forRequest(ctx).RoomQuit(req.GetId()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomQuitResponse{}, nil
}

func (s *puppetRPCHandler) RoomTopic(ctx context.Context, req *pbwechatypuppet.RoomTopicRequest) (*pbwechatypuppet.RoomTopicResponse, error) {
	if topic, set := optString(req.Topic, req.GetTopicStringValueDeprecated()); set {
		if err := s.forRequest(ctx).SetRoomTopic(req.GetId(), topic); err != nil {
			return nil, mapError(err)
		}
		return &pbwechatypuppet.RoomTopicResponse{
			Topic:                      topic,
			TopicStringValueDeprecated: wrapString(topic),
		}, nil
	}
	topic, err := s.puppet.RoomTopic(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomTopicResponse{
		Topic:                      topic,
		TopicStringValueDeprecated: wrapString(topic),
	}, nil
}

func (s *puppetRPCHandler) RoomQRCode(ctx context.Context, req *pbwechatypuppet.RoomQRCodeRequest) (*pbwechatypuppet.RoomQRCodeResponse, error) {
	qr, err := s.forRequest(ctx).RoomQRCode(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomQRCodeResponse{Qrcode: qr}, nil
}

func (s *puppetRPCHandler) RoomAnnounce(ctx context.Context, req *pbwechatypuppet.RoomAnnounceRequest) (*pbwechatypuppet.RoomAnnounceResponse, error) {
	if text, set := optString(req.Text, req.GetTextStringValueDeprecated()); set {
		if err := s.forRequest(ctx).SetRoomAnnounce(req.GetId(), text); err != nil {
			return nil, mapError(err)
		}
		return &pbwechatypuppet.RoomAnnounceResponse{
			Text:                      text,
			TextStringValueDeprecated: wrapString(text),
		}, nil
	}
	text, err := s.puppet.RoomAnnounce(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomAnnounceResponse{
		Text:                      text,
		TextStringValueDeprecated: wrapString(text),
	}, nil
}

func (s *puppetRPCHandler) RoomMemberPayload(_ context.Context, req *pbwechatypuppet.RoomMemberPayloadRequest) (*pbwechatypuppet.RoomMemberPayloadResponse, error) {
	payload, err := s.puppet.RoomMemberRawPayload(req.GetId(), req.GetMemberId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomMemberPayloadResponse{
		Id:        payload.Id,
		RoomAlias: payload.RoomAlias,
		InviterId: payload.InviterId,
		Avatar:    payload.Avatar,
		Name:      payload.Name,
	}, nil
}

func (s *puppetRPCHandler) RoomMemberList(_ context.Context, req *pbwechatypuppet.RoomMemberListRequest) (*pbwechatypuppet.RoomMemberListResponse, error) {
	ids, err := s.puppet.RoomMemberList(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomMemberListResponse{MemberIds: ids}, nil
}

func (s *puppetRPCHandler) RoomInvitationPayload(_ context.Context, req *pbwechatypuppet.RoomInvitationPayloadRequest) (*pbwechatypuppet.RoomInvitationPayloadResponse, error) {
	payload, err := s.puppet.RoomInvitationRawPayload(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	resp := &pbwechatypuppet.RoomInvitationPayloadResponse{
		Id:          payload.Id,
		InviterId:   payload.InviterId,
		Topic:       payload.Topic,
		MemberCount: int32(payload.MemberCount),
		MemberIds:   payload.MemberIdList,
		Avatar:      payload.Avatar,
		Invitation:  payload.Invitation,
		ReceiverId:  payload.ReceiverId,
	}
	if !payload.Timestamp.IsZero() {
		resp.ReceiveTime = timestamppb.New(payload.Timestamp)
		resp.TimestampUint64Deprecated = uint64(payload.Timestamp.Unix())
	}
	return resp, nil
}

func (s *puppetRPCHandler) RoomInvitationAccept(_ context.Context, req *pbwechatypuppet.RoomInvitationAcceptRequest) (*pbwechatypuppet.RoomInvitationAcceptResponse, error) {
	if err := s.puppet.RoomInvitationAccept(req.GetId()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.RoomInvitationAcceptResponse{}, nil
}
