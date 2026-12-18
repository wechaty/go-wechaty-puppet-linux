package service

import (
	"context"

	pbwechatypuppet "github.com/wechaty/go-grpc/wechaty/puppet"
)

func (s *puppetRPCHandler) FriendshipPayload(_ context.Context, req *pbwechatypuppet.FriendshipPayloadRequest) (*pbwechatypuppet.FriendshipPayloadResponse, error) {
	payload, err := s.puppet.FriendshipRawPayload(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.FriendshipPayloadResponse{
		Id:        payload.Id,
		ContactId: payload.ContactId,
		Hello:     payload.Hello,
		Type:      pbwechatypuppet.FriendshipType(payload.Type),
		Stranger:  payload.Stranger,
		Ticket:    payload.Ticket,
		Scene:     pbwechatypuppet.FriendshipSceneType(payload.Scene),
	}, nil
}

func (s *puppetRPCHandler) FriendshipSearchPhone(_ context.Context, req *pbwechatypuppet.FriendshipSearchPhoneRequest) (*pbwechatypuppet.FriendshipSearchPhoneResponse, error) {
	id, err := s.puppet.FriendshipSearchPhone(req.GetPhone())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.FriendshipSearchPhoneResponse{
		ContactId:                      id,
		ContactIdStringValueDeprecated: wrapString(id),
	}, nil
}

func (s *puppetRPCHandler) FriendshipSearchWeixin(_ context.Context, req *pbwechatypuppet.FriendshipSearchHandleRequest) (*pbwechatypuppet.FriendshipSearchHandleResponse, error) {
	return s.FriendshipSearchHandle(context.Background(), req)
}

func (s *puppetRPCHandler) FriendshipSearchHandle(ctx context.Context, req *pbwechatypuppet.FriendshipSearchHandleRequest) (*pbwechatypuppet.FriendshipSearchHandleResponse, error) {
	id, err := s.forRequest(ctx).FriendshipSearchWeixin(req.GetWeixin())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.FriendshipSearchHandleResponse{
		ContactId:                      id,
		ContactIdStringValueDeprecated: wrapString(id),
	}, nil
}

func (s *puppetRPCHandler) FriendshipAdd(ctx context.Context, req *pbwechatypuppet.FriendshipAddRequest) (*pbwechatypuppet.FriendshipAddResponse, error) {
	if err := s.forRequest(ctx).FriendshipAdd(req.GetContactId(), req.GetHello()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.FriendshipAddResponse{}, nil
}

func (s *puppetRPCHandler) FriendshipAccept(ctx context.Context, req *pbwechatypuppet.FriendshipAcceptRequest) (*pbwechatypuppet.FriendshipAcceptResponse, error) {
	if err := s.forRequest(ctx).FriendshipAccept(req.GetId()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.FriendshipAcceptResponse{}, nil
}

func (s *puppetRPCHandler) TagContactAdd(ctx context.Context, req *pbwechatypuppet.TagContactAddRequest) (*pbwechatypuppet.TagContactAddResponse, error) {
	if err := s.forRequest(ctx).TagContactAdd(req.GetId(), req.GetContactId()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.TagContactAddResponse{}, nil
}

func (s *puppetRPCHandler) TagContactRemove(ctx context.Context, req *pbwechatypuppet.TagContactRemoveRequest) (*pbwechatypuppet.TagContactRemoveResponse, error) {
	if err := s.forRequest(ctx).TagContactRemove(req.GetId(), req.GetContactId()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.TagContactRemoveResponse{}, nil
}

func (s *puppetRPCHandler) TagContactDelete(ctx context.Context, req *pbwechatypuppet.TagContactDeleteRequest) (*pbwechatypuppet.TagContactDeleteResponse, error) {
	if err := s.forRequest(ctx).TagContactDelete(req.GetId()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.TagContactDeleteResponse{}, nil
}

func (s *puppetRPCHandler) TagContactList(ctx context.Context, req *pbwechatypuppet.TagContactListRequest) (*pbwechatypuppet.TagContactListResponse, error) {
	contactID := req.GetContactId()
	if contactID == "" {
		if dep := req.GetContactIdStringValueDeprecated(); dep != nil {
			contactID = dep.Value
		}
	}
	ids, err := s.forRequest(ctx).TagContactList(contactID)
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.TagContactListResponse{Ids: ids}, nil
}
