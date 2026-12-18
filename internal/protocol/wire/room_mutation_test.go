package wire

import (
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func roomTestMemberResp(username string) *pb.RoomMemberResp {
	return &pb.RoomMemberResp{
		MemberName:      pbwire.MakeSKString(username),
		MemberStatus:    proto.Uint32(0),
		NickName:        pbwire.MakeSKString("Nick"),
		PyInitial:       pbwire.MakeSKString(""),
		QuanPin:         pbwire.MakeSKString(""),
		Sex:             proto.Int32(1),
		Remark:          pbwire.MakeSKString(""),
		RemarkPyInitial: pbwire.MakeSKString(""),
		RemarkQuanPin:   pbwire.MakeSKString(""),
		ContactType:     proto.Uint32(1),
	}
}

func roomCreateResponse(t *testing.T, username string) []byte {
	t.Helper()
	b, _ := proto.Marshal(&pb.CreateChatRoomResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		Topic:        pbwire.MakeSKString("Room"),
		PyInitial:    pbwire.MakeSKString(""),
		QuanPin:      pbwire.MakeSKString(""),
		MemberCount:  proto.Uint32(2),
		MemberList:   []*pb.RoomMemberResp{roomTestMemberResp(username)},
		ChatRoomName: pbwire.MakeSKString("room@chatroom"),
		ImgBuf:       pbwire.MakeBuffer(nil),
	})
	return b
}

func TestRoomMutationRequest(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	create, err := RoomMutationRequest(profile, 42, "self", RoomCreate, "", "Room",
		[]string{"alice", "bob"})
	if err != nil {
		t.Fatal(err)
	}
	var createReq pb.CreateChatRoomRequest
	if err := pbwire.UnmarshalBounded(create, 0, &createReq); err != nil {
		t.Fatal(err)
	}
	if createReq.GetMemberCount() != 2 {
		t.Fatalf("create count = %d", createReq.GetMemberCount())
	}
	if name := string(createReq.GetTopic().GetValue()); name != "Room" {
		t.Fatalf("create name = %q", name)
	}
	if member := string(createReq.GetMemberList()[0].GetMemberName().GetValue()); member != "alice" {
		t.Fatalf("create member = %q", member)
	}

	add, err := RoomMutationRequest(profile, 42, "self", RoomAddMembers, "room@chatroom", "",
		[]string{"alice"})
	if err != nil {
		t.Fatal(err)
	}
	var addReq pb.AddChatRoomMemberRequest
	if err := pbwire.UnmarshalBounded(add, 0, &addReq); err != nil {
		t.Fatal(err)
	}
	if addReq.GetMemberCount() != 1 {
		t.Fatalf("add count = %d", addReq.GetMemberCount())
	}
	if target := string(addReq.GetChatRoomName().GetValue()); target != "room@chatroom" {
		t.Fatalf("add target = %q", target)
	}
	if member := string(addReq.GetMemberList()[0].GetMemberName().GetValue()); member != "alice" {
		t.Fatalf("add member = %q", member)
	}

	remove, err := RoomMutationRequest(profile, 42, "self", RoomRemoveMembers, "room@chatroom", "",
		[]string{"alice"})
	if err != nil {
		t.Fatal(err)
	}
	var remReq pb.DelChatRoomMemberRequest
	if err := pbwire.UnmarshalBounded(remove, 0, &remReq); err != nil {
		t.Fatal(err)
	}
	if string(remReq.GetChatRoomName()) != "room@chatroom" {
		t.Fatalf("remove target = %q", remReq.GetChatRoomName())
	}
	if remReq.Scene == nil || *remReq.Scene != 0 {
		t.Fatalf("remove field 5 = %v", remReq.Scene)
	}
	if member := string(remReq.GetMemberList()[0].GetMemberName().GetValue()); member != "alice" {
		t.Fatalf("remove member = %q", member)
	}

	invalid := []struct {
		name    string
		kind    RoomMutationKind
		room    string
		title   string
		members []string
	}{
		{"invalid kind", 0, "", "", []string{"alice", "bob"}},
		{"too few create members", RoomCreate, "", "", []string{"alice"}},
		{"own member", RoomCreate, "", "", []string{"alice", "self"}},
		{"duplicate member", RoomCreate, "", "", []string{"alice", "alice"}},
		{"group member", RoomCreate, "", "", []string{"alice", "room@chatroom"}},
		{"empty add members", RoomAddMembers, "room@chatroom", "", nil},
		{"ordinary add target", RoomAddMembers, "alice", "", []string{"bob"}},
		{"control title", RoomCreate, "", "bad\x01title", []string{"alice", "bob"}},
		{"long title", RoomCreate, "", strings.Repeat("a", maxRoomTitleBytes+1), []string{"alice", "bob"}},
		{"too many members", RoomAddMembers, "room@chatroom", "", make([]string, maxRoomMembers+1)},
	}
	for _, c := range invalid {
		t.Run(c.name, func(t *testing.T) {
			members := c.members
			if c.name == "too many members" {
				for i := range members {
					members[i] = "member" + string(rune('a'+i%26))
				}
			}
			if _, err := RoomMutationRequest(profile, 42, "self", c.kind, c.room, c.title, members); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
}

func TestDecodeRoomMutation(t *testing.T) {
	mustMut := func(m *pb.RoomMemberMutationResponse) []byte {
		b, _ := proto.Marshal(m)
		return b
	}
	mustCreate := func(m *pb.CreateChatRoomResponse) []byte {
		b, _ := proto.Marshal(m)
		return b
	}
	created, err := DecodeRoomMutation(roomCreateResponse(t, "alice"), RoomCreate, []string{"alice", "bob"})
	if err != nil || !created.Accepted || created.RoomID != "room@chatroom" {
		t.Fatalf("created = %+v, %v", created, err)
	}
	added, err := DecodeRoomMutation(mustMut(&pb.RoomMemberMutationResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MemberCount:  proto.Uint32(1),
		MemberList:   []*pb.RoomMemberResp{roomTestMemberResp("alice")},
	}), RoomAddMembers, []string{"alice"})
	if err != nil || !added.Accepted {
		t.Fatalf("added = %+v, %v", added, err)
	}
	removed, err := DecodeRoomMutation(mustMut(&pb.RoomMemberMutationResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MemberCount:  proto.Uint32(1),
		MemberList:   []*pb.RoomMemberResp{{MemberName: pbwire.MakeSKString("alice")}},
	}), RoomRemoveMembers, []string{"alice"})
	if err != nil || !removed.Accepted {
		t.Fatalf("removed = %+v, %v", removed, err)
	}
	uncertain, err := DecodeRoomMutation(mustMut(&pb.RoomMemberMutationResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(-433)},
	}), RoomAddMembers, []string{"alice"})
	if err != nil || uncertain.Accepted || !uncertain.Uncertain || uncertain.ServiceCode != -433 {
		t.Fatalf("uncertain = %+v, %v", uncertain, err)
	}
	if _, err := DecodeRoomMutation(mustCreate(&pb.CreateChatRoomResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		Topic:        pbwire.MakeSKString("Room"),
		PyInitial:    pbwire.MakeSKString(""),
		QuanPin:      pbwire.MakeSKString(""),
		MemberCount:  proto.Uint32(1),
		ChatRoomName: pbwire.MakeSKString(""),
		ImgBuf:       pbwire.MakeBuffer(nil),
	}), RoomCreate, []string{"alice"}); err == nil {
		t.Fatal("missing created group accepted")
	}
	if _, err := DecodeRoomMutation(mustMut(&pb.RoomMemberMutationResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		MemberCount:  proto.Uint32(1),
		MemberList:   []*pb.RoomMemberResp{roomTestMemberResp("mallory")},
	}), RoomAddMembers, []string{"alice"}); err == nil {
		t.Fatal("foreign member reply accepted")
	}
	var badMember []byte
	badMember = protowire.AppendTag(badMember, 1, protowire.BytesType)
	badMember = protowire.AppendBytes(badMember, []byte{0x08, 0x00})
	badMember = protowire.AppendTag(badMember, 2, protowire.VarintType)
	badMember = protowire.AppendVarint(badMember, 1)
	badMember = protowire.AppendTag(badMember, 3, protowire.BytesType)
	badMember = protowire.AppendBytes(badMember, []byte{0x08, 0x00})
	if _, err := DecodeRoomMutation(badMember, RoomAddMembers, []string{"alice"}); err == nil {
		t.Fatal("invalid member reply accepted")
	}
}
