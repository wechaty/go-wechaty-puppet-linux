package wire

import (
	"bytes"
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

func TestAppSendRequest(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	request, err := AppSendRequest(profile, 42, "self", "alice", "<appmsg/>", "client-1", 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.SendAppMsgRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if req.GetBaseRequest().GetUin() != 42 {
		t.Fatalf("uin = %d", req.GetBaseRequest().GetUin())
	}
	app := req.GetMsg()
	if string(app.GetFromUserName()) != "self" {
		t.Fatalf("own = %q", app.GetFromUserName())
	}
	if string(app.GetToUserName()) != "alice" {
		t.Fatalf("destination = %q", app.GetToUserName())
	}
	if app.GetType() != 5 {
		t.Fatalf("type = %d", app.GetType())
	}
	if string(app.GetContent()) != "<appmsg/>" {
		t.Fatalf("content = %q", app.GetContent())
	}
	if app.GetCreateTime() != 1700000000 {
		t.Fatalf("created = %d", app.GetCreateTime())
	}
	if string(app.GetClientMsgId()) != "client-1" {
		t.Fatalf("client = %q", app.GetClientMsgId())
	}
	if app.Source == nil || *app.Source != 1 {
		t.Fatalf("app field 10 = %v", app.Source)
	}
	for _, b := range [][]byte{app.AppId, app.ShareUrlOpen, app.ShareUrlOriginal, app.JsApiName} {
		if b == nil || len(b) != 0 {
			t.Fatalf("expected present empty field, got nil=%t len=%d", b == nil, len(b))
		}
	}
	if app.SdkVersion == nil || *app.SdkVersion != 0 {
		t.Fatalf("app field 3 = %v", app.SdkVersion)
	}
	if req.Crc32 == nil || req.MsgForwardType == nil || req.ForwardType == nil {
		t.Fatal("missing required outer fields 9/10/11")
	}
	if _, err := AppSendRequest(profile, 42, "self", "alice", "<appmsg/>", "client-1", 0); err == nil {
		t.Fatal("zero timestamp accepted")
	}
	if _, err := AppSendRequest(profile, 42, "", "alice", "<appmsg/>", "client-1", 1); err == nil {
		t.Fatal("empty own username accepted")
	}
	if _, err := AppSendRequest(profile, 42, "self", "", "<appmsg/>", "client-1", 1); err == nil {
		t.Fatal("empty destination accepted")
	}
	if _, err := AppSendRequest(profile, 42, "self", "alice", "", "client-1", 1); err == nil {
		t.Fatal("empty content accepted")
	}
}

func TestFileSendRequest(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	digest := strings.Repeat("AB", 16)
	request, err := FileSendRequest(profile, 42, "self", "alice", "<appmsg/>", "client-1", digest, 1700000000)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.SendAppMsgRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if string(req.GetMd5()) != strings.ToLower(digest) {
		t.Fatalf("outer MD5 = %q", req.GetMd5())
	}
	if req.GetMsg().GetType() != 6 {
		t.Fatalf("app type = %d", req.GetMsg().GetType())
	}
	if _, err := FileSendRequest(profile, 42, "self", "alice", "<appmsg/>", "client", "not-md5", 1); err == nil {
		t.Fatal("invalid MD5 accepted")
	}
	longDestination := strings.Repeat("a", 512)
	if _, err := FileSendRequest(profile, 42, "self", longDestination, "<appmsg/>", "client", digest, 1); err != nil {
		t.Fatalf("512-byte destination = %v", err)
	}
	if _, err := FileSendRequest(profile, 42, "self", longDestination+"a", "<appmsg/>", "client", digest, 1); err == nil {
		t.Fatal("513-byte destination accepted")
	}
	if _, err := AppSendRequest(profile, 42, "self", longDestination, "<appmsg/>", "client", 1); err == nil {
		t.Fatal("app send accepted a 512-byte destination")
	}
}

func TestDecodeAppSend(t *testing.T) {
	must := func(m *pb.SendAppMsgResponse) []byte {
		b, _ := proto.Marshal(m)
		return b
	}
	accepted, err := DecodeAppSend(must(&pb.SendAppMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MsgId:        proto.Uint32(1),
		CreateTime:   proto.Uint32(2),
		NewMsgId:     proto.Uint64(999),
		ClientMsgId:  []byte("client-1"),
	}), "client-1")
	if err != nil || !accepted.Accepted || accepted.ServerMessageID == nil ||
		*accepted.ServerMessageID != "999" || !accepted.ClientIDMatches {
		t.Fatalf("accepted = %+v, %v", accepted, err)
	}
	rejected, err := DecodeAppSend(must(&pb.SendAppMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(7)},
	}), "client-1")
	if err != nil || rejected.Accepted || rejected.ServiceCode != 7 {
		t.Fatalf("rejected = %+v, %v", rejected, err)
	}
	if _, err := DecodeAppSend(must(&pb.SendAppMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MsgId:        proto.Uint32(1),
		CreateTime:   proto.Uint32(2),
	}), "client-1"); err == nil {
		t.Fatal("accepted response without server ID")
	}
	if _, err := DecodeAppSend(must(&pb.SendAppMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		CreateTime:   proto.Uint32(2),
		NewMsgId:     proto.Uint64(999),
	}), "client-1"); err == nil {
		t.Fatal("missing required status accepted")
	}
	if _, err := DecodeAppSend(must(&pb.SendAppMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MsgId:        proto.Uint32(1),
		CreateTime:   proto.Uint32(2),
		NewMsgId:     proto.Uint64(999),
		AppId:        []byte{0xff},
	}), "client-1"); err == nil {
		t.Fatal("invalid correlation text accepted")
	}
	unmatched, err := DecodeAppSend(must(&pb.SendAppMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MsgId:        proto.Uint32(1),
		CreateTime:   proto.Uint32(2),
		NewMsgId:     proto.Uint64(999),
		AppId:        []byte("other"),
	}), "client-1")
	if err != nil || unmatched.ClientIDMatches {
		t.Fatalf("unmatched = %+v, %v", unmatched, err)
	}
	if !bytes.Equal([]byte(*unmatched.ServerMessageID), []byte("999")) {
		t.Fatalf("server ID = %q", *unmatched.ServerMessageID)
	}
}
