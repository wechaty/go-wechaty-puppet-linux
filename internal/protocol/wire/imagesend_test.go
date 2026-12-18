package wire

import (
	"bytes"
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

func TestImageSendRequest(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	key := bytes.Repeat([]byte{0x11}, 16)
	digest := strings.Repeat("AB", 16)
	request, err := ImageSendRequest(profile, 42, "self", "alice", "client", key,
		digest, 500, 80, 160, 90, "file-id")
	if err != nil {
		t.Fatal(err)
	}
	var req pb.UploadMsgImgRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if req.GetBaseRequest().GetUin() != 42 {
		t.Fatalf("uin = %d", req.GetBaseRequest().GetUin())
	}
	if string(req.GetClientImgId().GetValue()) != "client" ||
		string(req.GetFromUserName().GetValue()) != "self" ||
		string(req.GetToUserName().GetValue()) != "alice" {
		t.Fatal("unexpected SK identities in UploadMsgImgRequest")
	}
	if req.GetTotalLen() != 80 || req.StartPos == nil || *req.StartPos != 0 ||
		req.GetDataLen() != 80 || req.GetMsgType() != 3 ||
		req.CompressType == nil || *req.CompressType != 0 || req.GetNetType() != 2 ||
		req.PhotoFrom == nil || *req.PhotoFrom != 0 || req.GetEncryVer() != 1 ||
		req.CdnBigImgSize == nil || *req.CdnBigImgSize != 0 ||
		req.GetCdnMidImgSize() != 500 || req.GetCdnThumbImgSize() != 80 ||
		req.GetCdnThumbImgHeight() != 90 || req.GetCdnThumbImgWidth() != 160 ||
		req.Crc32 == nil || req.MsgForwardType == nil || req.HitMd5 == nil || req.SendMsgType == nil {
		t.Fatal("unexpected scalar fields in UploadMsgImgRequest")
	}
	buf, err := pbwire.Unbuffer(req.GetData())
	if err != nil || len(buf) != 0 {
		t.Fatalf("buffer data = %q, %v", buf, err)
	}
	if string(req.GetCdnBigImgUrl()) != "file-id" ||
		string(req.GetCdnMidImgUrl()) != strings.Repeat("11", 16) ||
		string(req.GetCdnThumbImgUrl()) != "file-id" ||
		string(req.GetCdnThumbAesKey()) != strings.Repeat("11", 16) ||
		string(req.GetMd5()) != strings.ToLower(digest) {
		t.Fatal("unexpected string fields in UploadMsgImgRequest")
	}
	if req.MediaId == nil || len(req.MediaId) != 0 {
		t.Fatalf("field 15 = %q, nil=%t", req.MediaId, req.MediaId == nil)
	}

	bad := []struct {
		name     string
		key      []byte
		digest   string
		standard uint32
		thumb    uint32
		width    uint32
		height   uint32
		fileID   string
	}{
		{"short key", key[:15], digest, 500, 80, 160, 90, "file-id"},
		{"bad MD5", key, "not-md5", 500, 80, 160, 90, "file-id"},
		{"zero standard", key, digest, 0, 80, 160, 90, "file-id"},
		{"zero thumbnail", key, digest, 500, 0, 160, 90, "file-id"},
		{"zero width", key, digest, 500, 80, 0, 90, "file-id"},
		{"wide thumbnail", key, digest, 500, 80, 8193, 90, "file-id"},
		{"empty file id", key, digest, 500, 80, 160, 90, ""},
	}
	for _, c := range bad {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ImageSendRequest(profile, 42, "self", "alice", "client", c.key,
				c.digest, c.standard, c.thumb, c.width, c.height, c.fileID); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
	if _, err := ImageSendRequest(profile, 42, "self", strings.Repeat("a", 513), "client", key,
		digest, 500, 80, 160, 90, "file-id"); err == nil {
		t.Fatal("long destination accepted")
	}
	if _, err := ImageSendRequest(profile, 42, "self", "alice", strings.Repeat("a", 4097), key,
		digest, 500, 80, 160, 90, "file-id"); err == nil {
		t.Fatal("long client ID accepted")
	}
}

func imageSendResponse(t *testing.T, clientID, sender, destination string, serverID uint64) []byte {
	t.Helper()
	b, _ := proto.Marshal(&pb.UploadMsgImgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MsgId:        proto.Uint32(0),
		TotalLen:     proto.Uint32(0),
		StartPos:     proto.Uint32(0),
		DataLen:      proto.Uint32(0),
		CreateTime:   proto.Uint32(0),
		ClientImgId:  pbwire.MakeSKString(clientID),
		FromUserName: pbwire.MakeSKString(sender),
		ToUserName:   pbwire.MakeSKString(destination),
		NewMsgId:     proto.Uint64(serverID),
		AesKey:       []byte("extra"),
	})
	return b
}

func TestDecodeImageSend(t *testing.T) {
	must := func(m *pb.UploadMsgImgResponse) []byte {
		b, _ := proto.Marshal(m)
		return b
	}
	accepted, err := DecodeImageSend(imageSendResponse(t, "client", "self", "alice", 999), "client", "self", "alice")
	if err != nil || !accepted.Accepted || accepted.ServerMessageID == nil ||
		*accepted.ServerMessageID != "999" || !accepted.ClientIDMatches {
		t.Fatalf("accepted = %+v, %v", accepted, err)
	}
	unmatched, err := DecodeImageSend(imageSendResponse(t, "client", "self", "other", 999), "client", "self", "alice")
	if err != nil || !unmatched.Accepted || unmatched.ClientIDMatches {
		t.Fatalf("unmatched = %+v, %v", unmatched, err)
	}
	rejected, err := DecodeImageSend(must(&pb.UploadMsgImgResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(7)}}), "client", "self", "alice")
	if err != nil || rejected.Accepted || rejected.ServiceCode != 7 {
		t.Fatalf("rejected = %+v, %v", rejected, err)
	}
	if _, err := DecodeImageSend(must(&pb.UploadMsgImgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MsgId:        proto.Uint32(0), TotalLen: proto.Uint32(0), StartPos: proto.Uint32(0), DataLen: proto.Uint32(0), CreateTime: proto.Uint32(0),
		ClientImgId:  pbwire.MakeSKString("client"),
		FromUserName: pbwire.MakeSKString("self"),
		ToUserName:   pbwire.MakeSKString("alice"),
	}), "client", "self", "alice"); err == nil {
		t.Fatal("missing server ID accepted")
	}
	if _, err := DecodeImageSend(must(&pb.UploadMsgImgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		TotalLen:     proto.Uint32(0), StartPos: proto.Uint32(0), DataLen: proto.Uint32(0), CreateTime: proto.Uint32(0),
		ClientImgId:  pbwire.MakeSKString("client"),
		FromUserName: pbwire.MakeSKString("self"),
		ToUserName:   pbwire.MakeSKString("alice"),
		NewMsgId:     proto.Uint64(999),
	}), "client", "self", "alice"); err == nil {
		t.Fatal("missing scalar accepted")
	}
	if _, err := DecodeImageSend(must(&pb.UploadMsgImgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MsgId:        proto.Uint32(0), TotalLen: proto.Uint32(0), StartPos: proto.Uint32(0), DataLen: proto.Uint32(0), CreateTime: proto.Uint32(0),
		ClientImgId:  &pb.SKBuiltinString{Value: []byte{0xff}},
		FromUserName: pbwire.MakeSKString("self"),
		ToUserName:   pbwire.MakeSKString("alice"),
		NewMsgId:     proto.Uint64(999),
	}), "client", "self", "alice"); err == nil {
		t.Fatal("invalid correlation accepted")
	}
	if _, err := DecodeImageSend(must(&pb.UploadMsgImgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MsgId:        proto.Uint32(0), TotalLen: proto.Uint32(0), StartPos: proto.Uint32(0), DataLen: proto.Uint32(0), CreateTime: proto.Uint32(0),
		ClientImgId:  pbwire.MakeSKString("client"),
		FromUserName: pbwire.MakeSKString("self"),
		ToUserName:   pbwire.MakeSKString("alice"),
		NewMsgId:     proto.Uint64(999),
		AesKey:       []byte{0xff},
	}), "client", "self", "alice"); err == nil {
		t.Fatal("invalid optional text accepted")
	}
}
