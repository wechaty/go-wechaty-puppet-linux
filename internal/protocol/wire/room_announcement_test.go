package wire

import (
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

func TestRoomClearAnnouncement(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	request, err := RoomClearAnnouncementRequest(profile, 42, "self", "room@chatroom")
	if err != nil {
		t.Fatal(err)
	}
	var req pb.SetChatRoomAnnouncementRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if string(req.GetChatRoomName()) != "room@chatroom" {
		t.Fatalf("room = %q", req.GetChatRoomName())
	}
	if req.Announcement == nil || len(req.Announcement) != 0 {
		t.Fatalf("field 3 = %q, nil=%t", req.Announcement, req.Announcement == nil)
	}
	if req.AnnouncementXml == nil || len(req.AnnouncementXml) != 0 {
		t.Fatalf("field 5 = %q, nil=%t", req.AnnouncementXml, req.AnnouncementXml == nil)
	}
	if req.GetXmlFlag() != 1 {
		t.Fatalf("field 8 = %d", req.GetXmlFlag())
	}
	if _, err := RoomClearAnnouncementRequest(profile, 42, "self", "alice"); err == nil {
		t.Fatal("ordinary contact accepted")
	}
	if _, err := RoomClearAnnouncementRequest(profile, 42, "bad owner", "room@chatroom"); err == nil {
		t.Fatal("invalid owner accepted")
	}

	accRaw, _ := proto.Marshal(&pb.SetChatRoomAnnouncementResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)}})
	accepted, err := DecodeRoomClearAnnouncement(accRaw)
	if err != nil || !accepted.Accepted || accepted.ServiceCode != 0 || accepted.Uncertain {
		t.Fatalf("accepted = %+v, %v", accepted, err)
	}
	rejRaw, _ := proto.Marshal(&pb.SetChatRoomAnnouncementResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(7)}})
	rejected, err := DecodeRoomClearAnnouncement(rejRaw)
	if err != nil || rejected.Accepted || rejected.ServiceCode != 7 {
		t.Fatalf("rejected = %+v, %v", rejected, err)
	}
	uncRaw, _ := proto.Marshal(&pb.SetChatRoomAnnouncementResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(-433)}})
	uncertain, err := DecodeRoomClearAnnouncement(uncRaw)
	if err != nil || uncertain.Accepted || !uncertain.Uncertain || uncertain.ServiceCode != -433 {
		t.Fatalf("uncertain = %+v, %v", uncertain, err)
	}
}
