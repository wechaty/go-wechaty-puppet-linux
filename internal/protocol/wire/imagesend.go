package wire

import (
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

// ImageSendRequest builds CGI 110 uploadmsgimg for one uploaded image. The
// standard and thumbnail copies reference the same CDN file identifier and AES
// key as the primary upload; no separate original is advertised.
func ImageSendRequest(profile *DeviceProfile, uin uint32, ownUsername, destination, clientID string,
	aesKey []byte, standardMD5 string, standardBytes, thumbnailBytes, thumbnailWidth, thumbnailHeight uint32,
	fileID string) ([]byte, error) {
	if len(aesKey) != 16 {
		return nil, errors.New("invalid image AES key")
	}
	if !hex32Digits(standardMD5) {
		return nil, errors.New("invalid image MD5")
	}
	if standardBytes == 0 || thumbnailBytes == 0 ||
		thumbnailWidth == 0 || thumbnailHeight == 0 ||
		thumbnailWidth > 8192 || thumbnailHeight > 8192 ||
		standardBytes > math.MaxInt32 || thumbnailBytes > math.MaxInt32 {
		return nil, errors.New("invalid image dimensions")
	}
	own, err := text(ownUsername, 1024, false)
	if err != nil {
		return nil, err
	}
	dest, err := text(destination, 512, false)
	if err != nil {
		return nil, err
	}
	client, err := text(clientID, 4096, false)
	if err != nil {
		return nil, err
	}
	id, err := text(fileID, 8192, false)
	if err != nil {
		return nil, err
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	key := hex.EncodeToString(aesKey)
	digest := strings.ToLower(standardMD5)
	return pbwire.MarshalBounded(&pb.UploadMsgImgRequest{
		BaseRequest:       base,
		ClientImgId:       &pb.SKBuiltinString{Value: pbwire.NonNilBytes(client)},
		FromUserName:      &pb.SKBuiltinString{Value: pbwire.NonNilBytes(own)},
		ToUserName:        &pb.SKBuiltinString{Value: pbwire.NonNilBytes(dest)},
		TotalLen:          proto.Uint32(thumbnailBytes),
		StartPos:          proto.Uint32(0),
		DataLen:           proto.Uint32(thumbnailBytes),
		Data:              pbwire.MakeBuffer(nil),
		MsgType:           proto.Uint32(3),
		CompressType:      proto.Uint32(0),
		NetType:           proto.Int32(2),
		PhotoFrom:         proto.Int32(0),
		MediaId:           []byte{},
		CdnBigImgUrl:      pbwire.NonNilBytes(id),
		CdnMidImgUrl:      []byte(key),
		EncryVer:          proto.Int32(1),
		CdnBigImgSize:     proto.Int32(0),
		CdnMidImgSize:     proto.Int32(int32(standardBytes)),
		CdnThumbImgUrl:    pbwire.NonNilBytes(id),
		CdnThumbImgSize:   proto.Int32(int32(thumbnailBytes)),
		CdnThumbImgHeight: proto.Int32(int32(thumbnailHeight)),
		CdnThumbImgWidth:  proto.Int32(int32(thumbnailWidth)),
		CdnThumbAesKey:    []byte(key),
		Md5:               []byte(digest),
		Crc32:             proto.Uint32(0),
		MsgForwardType:    proto.Uint32(0),
		HitMd5:            proto.Uint32(0),
		SendMsgType:       proto.Uint32(0),
	}, 0)
}

// DecodeImageSend parses a CGI 110 image-send reply. An accepted reply must
// correlate the client ID, sender and destination and carry a server ID.
func DecodeImageSend(input []byte, clientID, sender, destination string) (AppSendResult, error) {
	var msg pb.UploadMsgImgResponse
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
	if msg.MsgId == nil || msg.TotalLen == nil || msg.StartPos == nil || msg.DataLen == nil || msg.CreateTime == nil {
		return AppSendResult{}, errors.New("invalid image send response")
	}
	correlated := true
	for _, check := range []struct {
		sk       *pb.SKBuiltinString
		expected string
	}{
		{msg.GetClientImgId(), clientID},
		{msg.GetFromUserName(), sender},
		{msg.GetToUserName(), destination},
	} {
		raw, present := pbwire.SKStringBytes(check.sk)
		if !present {
			return AppSendResult{}, errors.New("missing image send correlation")
		}
		if !utf8.Valid(raw) {
			return AppSendResult{}, errors.New("invalid image send correlation")
		}
		if string(raw) != check.expected {
			correlated = false
		}
	}
	if msg.NewMsgId == nil || *msg.NewMsgId == 0 {
		return AppSendResult{}, errors.New("accepted image send has no server ID")
	}
	serverID := *msg.NewMsgId
	for _, value := range [][]byte{msg.AesKey, msg.FileId, msg.Extra_13} {
		if value != nil && !utf8.Valid(value) {
			return AppSendResult{}, errors.New("invalid image send response")
		}
	}
	id := stringifyUint(serverID)
	return AppSendResult{
		Accepted:        true,
		ServiceCode:     code,
		ServerMessageID: &id,
		ClientIDMatches: correlated,
	}, nil
}

func hex32Digits(value string) bool {
	if len(value) != 32 {
		return false
	}
	for i := 0; i < len(value); i++ {
		b := value[i]
		if (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F') {
			continue
		}
		return false
	}
	return true
}
