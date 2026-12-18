package wire

import (
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

// AppSendResult is one decoded CGI 222 app-message send reply.
type AppSendResult struct {
	Accepted        bool
	ServiceCode     int32
	ServerMessageID *string
	ClientIDMatches bool
}

// AppSendRequest builds CGI 222 sendappmsg for a pre-rendered app message (subtype 5).
func AppSendRequest(profile *DeviceProfile, uin uint32, ownUsername, destination, content, clientID string, createdAt uint32) ([]byte, error) {
	return appSendRequest(profile, uin, ownUsername, destination, content, clientID, createdAt, 5, "", 256, false)
}

// AppSendRequestWithType builds CGI 222 sendappmsg with an explicit AppMsg subtype
// (for example subtype 3 song card or subtype 76 music-video card).
func AppSendRequestWithType(profile *DeviceProfile, uin uint32, ownUsername, destination, content, clientID string, createdAt, appType uint32) ([]byte, error) {
	return appSendRequest(profile, uin, ownUsername, destination, content, clientID, createdAt, appType, "", 512, false)
}

// FileSendRequest builds CGI 222 for one uploaded ordinary file. outerMD5 is
// the plaintext file MD5 and is carried outside the app message.
func FileSendRequest(profile *DeviceProfile, uin uint32, ownUsername, destination, content, clientID, outerMD5 string, createdAt uint32) ([]byte, error) {
	return FileSendRequestWithSize(profile, uin, ownUsername, destination, content, clientID, outerMD5, createdAt, false)
}

// FileSendRequestWithSize builds CGI 222 for one uploaded file, setting outer
// field 6 = 7 when largeFile is true (> 25 MiB) per upstream media_send.rs.
func FileSendRequestWithSize(profile *DeviceProfile, uin uint32, ownUsername, destination, content, clientID, outerMD5 string, createdAt uint32, largeFile bool) ([]byte, error) {
	if len(outerMD5) != 32 {
		return nil, errors.New("invalid file MD5")
	}
	for i := 0; i < len(outerMD5); i++ {
		b := outerMD5[i]
		if (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F') {
			continue
		}
		return nil, errors.New("invalid file MD5")
	}
	return appSendRequest(profile, uin, ownUsername, destination, content, clientID, createdAt, 6, strings.ToLower(outerMD5), 512, largeFile)
}

func appSendRequest(profile *DeviceProfile, uin uint32, ownUsername, destination, content, clientID string, createdAt uint32, appType uint32, outerMD5 string, destinationMax int, largeFile bool) ([]byte, error) {
	if createdAt == 0 {
		return nil, errors.New("invalid app send timestamp")
	}
	own, err := text(ownUsername, 256, false)
	if err != nil {
		return nil, err
	}
	dest, err := text(destination, destinationMax, false)
	if err != nil {
		return nil, err
	}
	body, err := text(content, 256*1024, false)
	if err != nil {
		return nil, err
	}
	id, err := text(clientID, 1024, false)
	if err != nil {
		return nil, err
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	req := &pb.SendAppMsgRequest{
		BaseRequest: base,
		Msg: &pb.AppMsg{
			FromUserName:     pbwire.NonNilBytes(own),
			AppId:            []byte{},
			SdkVersion:       proto.Uint32(0),
			ToUserName:       pbwire.NonNilBytes(dest),
			Type:             proto.Uint32(appType),
			Content:          pbwire.NonNilBytes(body),
			CreateTime:       proto.Uint32(createdAt),
			ClientMsgId:      pbwire.NonNilBytes(id),
			Source:           proto.Int32(1),
			ShareUrlOpen:     []byte{},
			ShareUrlOriginal: []byte{},
			JsApiName:        []byte{},
		},
		Crc32:          proto.Uint32(0),
		MsgForwardType: proto.Uint32(0),
		ForwardType:    proto.Uint32(2),
	}
	if outerMD5 != "" {
		req.Md5 = []byte(outerMD5)
	}
	if largeFile {
		req.FileType = proto.Uint32(7)
	}
	return pbwire.MarshalBounded(req, 0)
}

// DecodeAppSend parses a CGI 222 response. A non-zero service code is a
// verified rejection; an accepted reply must carry a server message ID.
func DecodeAppSend(input []byte, clientID string) (AppSendResult, error) {
	var msg pb.SendAppMsgResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return AppSendResult{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return AppSendResult{}, err
	}
	if code != 0 {
		return AppSendResult{ServiceCode: code}, nil
	}
	if msg.MsgId == nil || msg.CreateTime == nil {
		return AppSendResult{}, errors.New("invalid app send response")
	}
	if msg.NewMsgId == nil || *msg.NewMsgId == 0 {
		return AppSendResult{}, errors.New("accepted app send has no server ID")
	}
	serverID := *msg.NewMsgId
	matches := false
	for _, value := range [][]byte{
		msg.AppId, msg.FromUserName, msg.ToUserName, msg.ClientMsgId,
		msg.AesKey, msg.FileId, msg.Extra_13,
	} {
		if value == nil {
			continue
		}
		if !utf8.Valid(value) {
			return AppSendResult{}, errors.New("invalid app send correlation")
		}
		if string(value) == clientID {
			matches = true
		}
	}
	value := stringifyUint(serverID)
	return AppSendResult{
		Accepted:        true,
		ServerMessageID: &value,
		ClientIDMatches: matches,
	}, nil
}
