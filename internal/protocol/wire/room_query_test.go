package wire

import (
	"bytes"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestInitContactsAndBatchLookupAndDelete(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	req, err := InitContactsRequest("wxid_self", 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(req) == 0 {
		t.Fatal("empty initcontact request")
	}
	reply, _ := proto.Marshal(&pb.InitContactResp{
		BaseResponse:              &pb.BaseResponse{Ret: proto.Int32(0)},
		CurrentWxContactSeq:       proto.Uint32(11),
		CurrentChatRoomContactSeq: proto.Uint32(22),
		ContinueFlag:              proto.Uint32(1),
		ContactUsernameList:       [][]byte{[]byte("alice"), []byte("room@chatroom")},
	})
	page, err := DecodeInitContacts(reply)
	if err != nil {
		t.Fatal(err)
	}
	if page.ContactSequence != 11 || page.RoomSequence != 22 || !page.More || len(page.Usernames) != 2 {
		t.Fatalf("page = %+v", page)
	}

	batchReq, err := ContactsLookupRequest(profile, 42, []string{"alice", "bob"})
	if err != nil || len(batchReq) == 0 {
		t.Fatalf("batch request = %d, %v", len(batchReq), err)
	}
	const (
		flagContactSaved   uint32 = 0x01
		flagContactStarred uint32 = 0x40
	)
	aliceRaw, _ := proto.Marshal(&pb.ModContact{
		UserName:        pbwire.MakeSKString("alice"),
		NickName:        pbwire.MakeSKString("Alice"),
		Sex:             proto.Uint32(2),
		BitMask:         proto.Uint32(0xffffffff),
		BitVal:          proto.Uint32(flagContactSaved | flagContactStarred),
		Remark:          pbwire.MakeSKString("Bestie"),
		Province:        []byte("Guangdong"),
		City:            []byte("Shenzhen"),
		Signature:       []byte("hello"),
		Alias:           []byte("alice_wx"),
		BigHeadImgUrl:   []byte("https://wx.qlogo.cn/big"),
		SmallHeadImgUrl: []byte("https://wx.qlogo.cn/small"),
	})
	aliceRaw = protowire.AppendTag(aliceRaw, 17, protowire.VarintType)
	aliceRaw = protowire.AppendVarint(aliceRaw, 1)
	aliceRaw = protowire.AppendTag(aliceRaw, 18, protowire.VarintType)
	aliceRaw = protowire.AppendVarint(aliceRaw, 3)

	unavailableSlot, _ := proto.Marshal(&pb.ModContact{UserName: &pb.SKBuiltinString{}})
	batchReply, _ := proto.Marshal(&pb.GetContactResponse{
		BaseResponse:   &pb.BaseResponse{Ret: proto.Int32(0)},
		ContactCount:   proto.Uint32(2),
		ContactRawList: [][]byte{aliceRaw, unavailableSlot},
		Ret:            []int32{0, 1},
	})
	lookup, err := DecodeContactsLookup(batchReply, []string{"alice", "bob"})
	if err != nil {
		t.Fatal(err)
	}
	if len(lookup.Contacts) != 1 || lookup.Contacts[0].Username != "alice" ||
		lookup.Contacts[0].Nickname != "Alice" || lookup.Contacts[0].Remark != "Bestie" ||
		lookup.Contacts[0].Alias != "alice_wx" || lookup.Contacts[0].LargeAvatarURL != "https://wx.qlogo.cn/big" ||
		lookup.Contacts[0].Sex != 2 || lookup.Contacts[0].Province != "Guangdong" ||
		lookup.Contacts[0].City != "Shenzhen" || lookup.Contacts[0].Signature != "hello" ||
		lookup.Contacts[0].BitMask != 0xffffffff ||
		lookup.Contacts[0].BitVal != flagContactSaved|flagContactStarred {
		t.Fatalf("lookup = %+v", lookup)
	}

	roomRaw, _ := proto.Marshal(&pb.ModContact{
		UserName:      pbwire.MakeSKString("12345@chatroom"),
		NickName:      pbwire.MakeSKString("Engineering"),
		BitMask:       proto.Uint32(0xffffffff),
		BitVal:        proto.Uint32(2),
		ChatRoomOwner: []byte("alice"),
	})
	roomRaw = protowire.AppendTag(roomRaw, 17, protowire.VarintType)
	roomRaw = protowire.AppendVarint(roomRaw, 1)
	roomRec, err := DecodeContactRecord(roomRaw)
	if err != nil {
		t.Fatalf("DecodeContactRecord(roomRaw): %v", err)
	}
	if roomRec.Username != "12345@chatroom" || roomRec.Nickname != "Engineering" || roomRec.ChatRoomOwner != "alice" {
		t.Fatalf("roomRec = %+v", roomRec)
	}

	delPayload, _ := proto.Marshal(&pb.DelContact{
		UserName:  pbwire.MakeSKString("alice"),
		Unknown_2: proto.Uint32(1),
	})
	deleted, err := DecodeDeletedContact(delPayload)
	if err != nil || deleted != "alice" {
		t.Fatalf("deleted = %q, %v", deleted, err)
	}
}

func TestRoomRosterGroupDetailAndAvatars(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	if _, err := RoomRosterRequest(profile, 42, "room@chatroom", 3); err != nil {
		t.Fatal(err)
	}
	member, _ := proto.Marshal(&pb.ChatRoomMemberEntry{
		UserName:           []byte("alice"),
		NickName:           []byte("Alice"),
		DisplayName:        []byte("AliceInRoom"),
		ChatroomMemberFlag: proto.Uint32(1),
	})
	rosterReply, _ := proto.Marshal(&pb.GetChatRoomMemberDetailResponse{
		BaseResponse:     &pb.BaseResponse{Ret: proto.Int32(0)},
		ChatroomUserName: []byte("room@chatroom"),
		ServerVersion:    proto.Uint32(7),
		NewChatroomData: &pb.ChatRoomMemberData{
			MemberCount:   proto.Uint32(1),
			MemberRawList: [][]byte{member},
		},
		ChatRoomOwner:   []byte("alice"),
		FullMemberCount: proto.Uint32(2),
		FullMemberList:  []*pb.SKBuiltinString{pbwire.MakeSKString("alice"), pbwire.MakeSKString("bob")},
		AdminControl:    proto.Uint32(1),
		AdminList:       []*pb.SKBuiltinString{pbwire.MakeSKString("bob"), {}},
	})
	roster, err := DecodeRoomRoster(rosterReply, "room@chatroom")
	if err != nil {
		t.Fatal(err)
	}
	if roster.Version != 7 || roster.Owner != "alice" || len(roster.Members) != 1 ||
		roster.Members[0].RoomDisplayName != "AliceInRoom" ||
		!roster.HasFullMemberIDs || len(roster.FullMemberIDs) != 2 ||
		!roster.HasAdminIDs || len(roster.AdminIDs) != 1 || roster.AdminIDs[0] != "bob" {
		t.Fatalf("roster = %+v", roster)
	}

	if _, err := GroupDetailRequest(profile, 42, "room@chatroom"); err != nil {
		t.Fatal(err)
	}
	detailReply, _ := proto.Marshal(&pb.GetChatRoomInfoDetailResponse{
		BaseResponse:            &pb.BaseResponse{Ret: proto.Int32(0)},
		Announcement:            []byte("Welcome!"),
		ChatroomInfoVersion:     proto.Uint32(5),
		AnnouncementEditor:      []byte("alice"),
		AnnouncementPublishTime: proto.Uint32(1700000000),
	})
	detail, err := DecodeGroupDetail(detailReply, "room@chatroom")
	if err != nil || detail.Announcement != "Welcome!" || detail.Editor != "alice" || detail.Version != 5 {
		t.Fatalf("detail = %+v, %v", detail, err)
	}

	if _, err := AvatarBatchRequest(profile, 42, []string{"alice"}); err != nil {
		t.Fatal(err)
	}
	avatarReply, _ := proto.Marshal(&pb.BatchGetHeadImgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		Count:        proto.Uint32(1),
		ImgList: []*pb.HeadImgPair{{
			ImgBuf:   pbwire.MakeBuffer([]byte("img-bytes")),
			UserName: pbwire.MakeSKString("alice"),
		}},
	})
	avatars, err := DecodeAvatars(avatarReply, []string{"alice"})
	if err != nil || len(avatars) != 1 || avatars[0].Username != "alice" || !bytes.Equal(avatars[0].Bytes, []byte("img-bytes")) {
		t.Fatalf("avatars = %+v, %v", avatars, err)
	}

	if _, err := ValidateAvatarURL("https://wx.qlogo.cn/mmhead/ver_1/abc"); err != nil {
		t.Fatalf("valid avatar URL rejected: %v", err)
	}
	for _, bad := range []string{
		"http://127.0.0.1/a",
		"https://wx.qlogo.cn:8443/a",
		"https://evil.example/a",
		"https://user@wx.qlogo.cn/a",
		"file:///etc/passwd",
	} {
		if _, err := ValidateAvatarURL(bad); err == nil {
			t.Fatalf("bad avatar URL accepted: %q", bad)
		}
	}
}
