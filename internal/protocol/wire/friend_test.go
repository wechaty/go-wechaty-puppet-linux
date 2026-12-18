package wire

import (
	"errors"
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestFriendSearchRequest(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	request, err := FriendSearchRequest(profile, 42, "alice_wx")
	if err != nil {
		t.Fatal(err)
	}
	var req pb.SearchContactRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if string(req.GetUserName().GetValue()) != "alice_wx" {
		t.Fatalf("query = %q", req.GetUserName().GetValue())
	}
	if req.GetOpCode() != 1 {
		t.Fatalf("scene = %d", req.GetOpCode())
	}
	if _, err := FriendSearchRequest(profile, 42, ""); err == nil {
		t.Fatal("empty query accepted")
	}
	if _, err := FriendSearchRequest(profile, 42, "bad\x01query"); err == nil {
		t.Fatal("control query accepted")
	}
}

func TestDecodeFriendSearch(t *testing.T) {
	must := func(m *pb.SearchContactResponse) []byte {
		b, _ := proto.Marshal(m)
		return b
	}
	result, err := DecodeFriendSearch(must(&pb.SearchContactResponse{
		BaseResponse:   &pb.BaseResponse{Ret: proto.Int32(0)},
		UserName:       pbwire.MakeSKString("alice"),
		AntispamTicket: []byte("ticket"),
	}))
	if err != nil || result.Username != "alice" || result.Ticket != "ticket" || result.Scene != 3 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	withoutTicket, err := DecodeFriendSearch(must(&pb.SearchContactResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		UserName:     pbwire.MakeSKString("alice"),
	}))
	if err != nil || withoutTicket.Ticket != "" {
		t.Fatalf("without ticket = %+v, %v", withoutTicket, err)
	}
	_, err = DecodeFriendSearch(must(&pb.SearchContactResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(5)},
	}))
	var rejected *ServiceRejected
	if !errors.As(err, &rejected) || rejected.Code != 5 {
		t.Fatalf("rejection = %v", err)
	}
	if _, err := DecodeFriendSearch(must(&pb.SearchContactResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		UserName:     &pb.SKBuiltinString{},
	})); err == nil {
		t.Fatal("empty username accepted")
	}
	var badTicket []byte
	badTicket = protowire.AppendTag(badTicket, 1, protowire.BytesType)
	badTicket = protowire.AppendBytes(badTicket, []byte{0x08, 0x00})
	badTicket = protowire.AppendTag(badTicket, 2, protowire.BytesType)
	badTicket = protowire.AppendBytes(badTicket, []byte{0x0a, 0x05, 'a', 'l', 'i', 'c', 'e'})
	badTicket = protowire.AppendTag(badTicket, 30, protowire.VarintType)
	badTicket = protowire.AppendVarint(badTicket, 1)
	if _, err := DecodeFriendSearch(badTicket); err == nil {
		t.Fatal("invalid ticket type accepted")
	}
}

func TestFriendAddRequest(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	request, err := FriendAddRequest(profile, 42, "alice@stranger", "ticket", "hello", 3)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.VerifyUserRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if req.GetOpCode() != 2 {
		t.Fatalf("operation = %d", req.GetOpCode())
	}
	if req.GetVerifyUserListSize() != 1 || len(req.GetVerifyUserList()) != 1 {
		t.Fatalf("count = %d", req.GetVerifyUserListSize())
	}
	user := req.GetVerifyUserList()[0]
	if string(user.GetValue()) != "alice@stranger" {
		t.Fatalf("username = %q", user.GetValue())
	}
	if string(user.GetVerifyUserTicket()) != "ticket" {
		t.Fatalf("ticket = %q", user.GetVerifyUserTicket())
	}
	if string(req.GetVerifyContent()) != "hello" {
		t.Fatalf("message = %q", req.GetVerifyContent())
	}
	if req.GetSceneListCount() != 1 {
		t.Fatalf("field 6 = %d", req.GetSceneListCount())
	}
	if len(req.GetSceneList()) != 1 || req.GetSceneList()[0] != 3 {
		t.Fatalf("scene = %v", req.GetSceneList())
	}

	for _, c := range []struct {
		name, username, ticket, message string
		scene                           uint32
	}{
		{"empty username", "", "ticket", "", 3},
		{"ordinary username", "bad@name", "ticket", "", 3},
		{"empty ticket", "alice", "", "", 3},
		{"control ticket", "alice", "bad\x01ticket", "", 3},
		{"long message", "alice", "ticket", strings.Repeat("a", maxFriendMessageBytes+1), 3},
		{"zero scene", "alice", "ticket", "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := FriendAddRequest(profile, 42, c.username, c.ticket, c.message, c.scene); err == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
}

func TestAcceptFriendRequest(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	request, err := AcceptFriendRequest(profile, 42, "alice", "ticket", 3)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.VerifyUserRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if req.GetOpCode() != 3 {
		t.Fatalf("operation = %d", req.GetOpCode())
	}
	if len(req.GetVerifyUserList()) != 1 {
		t.Fatalf("user count = %d", len(req.GetVerifyUserList()))
	}
	user := req.GetVerifyUserList()[0]
	if string(user.GetValue()) != "alice" {
		t.Fatalf("username = %q", user.GetValue())
	}
	if string(user.GetAntispamTicket()) != "ticket" {
		t.Fatalf("ticket = %q", user.GetAntispamTicket())
	}
	if user.VerifyUserTicket != nil {
		t.Fatal("accept request carried send-ticket field")
	}
	if req.VerifyContent == nil || len(req.VerifyContent) != 0 {
		t.Fatalf("message = %q, nil=%t", req.VerifyContent, req.VerifyContent == nil)
	}
	if _, err := AcceptFriendRequest(profile, 42, "alice", "", 3); err == nil {
		t.Fatal("empty ticket accepted")
	}
	if _, err := AcceptFriendRequest(profile, 42, "alice", "ticket", 0); err == nil {
		t.Fatal("zero scene accepted")
	}
}

func TestDecodeFriendAdd(t *testing.T) {
	okRaw, _ := proto.Marshal(&pb.VerifyUserResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)}})
	if err := DecodeFriendAdd(okRaw); err != nil {
		t.Fatal(err)
	}
	rejRaw, _ := proto.Marshal(&pb.VerifyUserResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(7)}})
	err := DecodeFriendAdd(rejRaw)
	var rejected *ServiceRejected
	if !errors.As(err, &rejected) || rejected.Code != 7 {
		t.Fatalf("rejection = %v", err)
	}
	var bad []byte
	bad = protowire.AppendTag(bad, 1, protowire.VarintType)
	bad = protowire.AppendVarint(bad, 0)
	if err := DecodeFriendAdd(bad); err == nil {
		t.Fatal("malformed reply accepted")
	}
}
