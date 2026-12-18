package service

import (
	"context"

	pbwechatypuppet "github.com/wechaty/go-grpc/wechaty/puppet"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func optString(ptr *string, dep *wrapperspb.StringValue) (string, bool) {
	if ptr != nil {
		return *ptr, true
	}
	if dep != nil {
		return dep.Value, true
	}
	return "", false
}

func wrapString(v string) *wrapperspb.StringValue {
	return wrapperspb.String(v)
}

func (s *puppetRPCHandler) ContactSelfQRCode(context.Context, *pbwechatypuppet.ContactSelfQRCodeRequest) (*pbwechatypuppet.ContactSelfQRCodeResponse, error) {
	qr, err := s.puppet.ContactSelfQRCode()
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.ContactSelfQRCodeResponse{Qrcode: qr}, nil
}

func (s *puppetRPCHandler) ContactSelfName(_ context.Context, req *pbwechatypuppet.ContactSelfNameRequest) (*pbwechatypuppet.ContactSelfNameResponse, error) {
	if err := s.puppet.SetContactSelfName(req.GetName()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.ContactSelfNameResponse{}, nil
}

func (s *puppetRPCHandler) ContactSelfSignature(_ context.Context, req *pbwechatypuppet.ContactSelfSignatureRequest) (*pbwechatypuppet.ContactSelfSignatureResponse, error) {
	if err := s.puppet.SetContactSelfSignature(req.GetSignature()); err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.ContactSelfSignatureResponse{}, nil
}

func (s *puppetRPCHandler) ContactPayload(_ context.Context, req *pbwechatypuppet.ContactPayloadRequest) (*pbwechatypuppet.ContactPayloadResponse, error) {
	payload, err := s.puppet.ContactRawPayload(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.ContactPayloadResponse{
		Id:        payload.Id,
		Gender:    pbwechatypuppet.ContactGender(payload.Gender),
		Type:      pbwechatypuppet.ContactType(payload.Type),
		Name:      payload.Name,
		Avatar:    payload.Avatar,
		Address:   payload.Address,
		Alias:     payload.Alias,
		City:      payload.City,
		Friend:    payload.Friend,
		Province:  payload.Province,
		Signature: payload.Signature,
		Star:      payload.Star,
		Weixin:    payload.WeiXin,
	}, nil
}

func (s *puppetRPCHandler) ContactAlias(ctx context.Context, req *pbwechatypuppet.ContactAliasRequest) (*pbwechatypuppet.ContactAliasResponse, error) {
	if alias, set := optString(req.Alias, req.GetAliasStringValueDeprecated()); set {
		if err := s.forRequest(ctx).SetContactAlias(req.GetId(), alias); err != nil {
			return nil, mapError(err)
		}
		return &pbwechatypuppet.ContactAliasResponse{
			Alias:                      alias,
			AliasStringValueDeprecated: wrapString(alias),
		}, nil
	}
	alias, err := s.puppet.ContactAlias(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.ContactAliasResponse{
		Alias:                      alias,
		AliasStringValueDeprecated: wrapString(alias),
	}, nil
}

func (s *puppetRPCHandler) ContactAvatar(_ context.Context, req *pbwechatypuppet.ContactAvatarRequest) (*pbwechatypuppet.ContactAvatarResponse, error) {
	if rawBox, set := optString(req.FileBox, req.GetFileboxStringValueDeprecated()); set {
		fb, err := decodeFileBox(rawBox, s.blobs, s.opts.MaxBlobBytes)
		if err != nil {
			return nil, err
		}
		if err := s.puppet.SetContactAvatar(req.GetId(), fb); err != nil {
			return nil, mapError(err)
		}
		return &pbwechatypuppet.ContactAvatarResponse{}, nil
	}
	fb, err := s.puppet.ContactAvatar(req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	raw, err := encodeFileBox(fb, s.blobs, s.opts.InlineFileBoxThreshold, s.opts.MaxBlobBytes)
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.ContactAvatarResponse{
		FileBox:                      raw,
		FileboxStringValueDeprecated: wrapString(raw),
	}, nil
}

func (s *puppetRPCHandler) ContactPhone(context.Context, *pbwechatypuppet.ContactPhoneRequest) (*pbwechatypuppet.ContactPhoneResponse, error) {
	return nil, status.Error(codes.Unimplemented, "ContactPhone not supported")
}

func (s *puppetRPCHandler) ContactCorporationRemark(context.Context, *pbwechatypuppet.ContactCorporationRemarkRequest) (*pbwechatypuppet.ContactCorporationRemarkResponse, error) {
	return nil, status.Error(codes.Unimplemented, "ContactCorporationRemark not supported")
}

func (s *puppetRPCHandler) ContactDescription(context.Context, *pbwechatypuppet.ContactDescriptionRequest) (*pbwechatypuppet.ContactDescriptionResponse, error) {
	return nil, status.Error(codes.Unimplemented, "ContactDescription not supported")
}

func (s *puppetRPCHandler) ContactList(context.Context, *pbwechatypuppet.ContactListRequest) (*pbwechatypuppet.ContactListResponse, error) {
	ids, err := s.puppet.ContactList()
	if err != nil {
		return nil, mapError(err)
	}
	return &pbwechatypuppet.ContactListResponse{Ids: ids}, nil
}
