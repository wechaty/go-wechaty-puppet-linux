package wire

import (
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func roomOplogPayload(t *testing.T, body []byte) (uint32, []byte) {
	t.Helper()
	var outer pb.RoomOplogRequest
	if err := pbwire.UnmarshalBounded(body, 0, &outer); err != nil {
		t.Fatal(err)
	}
	list := outer.GetOplog()
	if list.GetCount() != 1 || len(list.GetList()) != 1 {
		t.Fatalf("list count = %d, len=%d", list.GetCount(), len(list.GetList()))
	}
	item := list.GetList()[0]
	payload, err := pbwire.Unbuffer(item.GetCmdBuf())
	if err != nil {
		t.Fatal(err)
	}
	return item.GetCmdId(), payload
}

func TestRoomOplogRequests(t *testing.T) {
	rename, err := RoomRenameRequest("self", "room@chatroom", "New name")
	if err != nil {
		t.Fatal(err)
	}
	opcode, payload := roomOplogPayload(t, rename)
	if opcode != 27 {
		t.Fatalf("rename opcode = %d", opcode)
	}
	var mod pb.ModChatRoomTopic
	if err := pbwire.UnmarshalBounded(payload, 0, &mod); err != nil {
		t.Fatal(err)
	}
	if room := string(mod.GetChatRoomName().GetValue()); room != "room@chatroom" {
		t.Fatalf("rename room = %q", room)
	}
	if name := string(mod.GetChatRoomTopic().GetValue()); name != "New name" {
		t.Fatalf("rename name = %q", name)
	}

	leave, err := RoomLeaveRequests("self", "room@chatroom")
	if err != nil {
		t.Fatal(err)
	}
	if len(leave) != 3 {
		t.Fatalf("leave steps = %d", len(leave))
	}
	for index, want := range []uint32{4, 7, 16} {
		opcode, payload = roomOplogPayload(t, leave[index])
		if opcode != want {
			t.Fatalf("leave step %d opcode = %d", index, opcode)
		}
		if index < 2 {
			var del pb.DelContactMsg
			if err := pbwire.UnmarshalBounded(payload, 0, &del); err != nil {
				t.Fatal(err)
			}
			if room := string(del.GetUserName().GetValue()); room != "room@chatroom" {
				t.Fatalf("leave step %d room = %q", index, room)
			}
		} else {
			var quit pb.QuitChatRoom
			if err := pbwire.UnmarshalBounded(payload, 0, &quit); err != nil {
				t.Fatal(err)
			}
			if room := string(quit.GetChatRoomName().GetValue()); room != "room@chatroom" {
				t.Fatalf("leave step %d room = %q", index, room)
			}
			if own := string(quit.GetUserName().GetValue()); own != "self" {
				t.Fatalf("leave own = %q", own)
			}
		}
	}

	for _, name := range []string{"", " ", "\t", "bad\x01name", strings.Repeat("a", maxRoomTitleBytes+1)} {
		if _, err := RoomRenameRequest("self", "room@chatroom", name); err == nil {
			t.Fatalf("rename %q accepted", name)
		}
	}
	if _, err := RoomRenameRequest("self", "alice", "Name"); err == nil {
		t.Fatal("ordinary rename target accepted")
	}
	if _, err := RoomLeaveRequests("bad owner", "room@chatroom"); err == nil {
		t.Fatal("invalid owner accepted")
	}
	if _, err := RoomLeaveRequests("self", "alice"); err == nil {
		t.Fatal("ordinary leave target accepted")
	}
}

func TestDecodeRoomOplog(t *testing.T) {
	must := func(m *pb.RoomOplogResponse) []byte {
		b, _ := proto.Marshal(m)
		return b
	}
	accepted, err := DecodeRoomOplog(must(&pb.RoomOplogResponse{
		Ret:      proto.Int32(0),
		OplogRet: &pb.RoomOplogRet{Count: proto.Uint32(1), Ret: []int32{0}},
	}))
	if err != nil || !accepted.Accepted || accepted.ServiceCode != 0 || accepted.Uncertain {
		t.Fatalf("accepted = %+v, %v", accepted, err)
	}

	var retPacked []byte
	retPacked = protowire.AppendTag(retPacked, 1, protowire.VarintType)
	retPacked = protowire.AppendVarint(retPacked, 1)
	retPacked = protowire.AppendTag(retPacked, 2, protowire.BytesType)
	retPacked = protowire.AppendBytes(retPacked, []byte{0x00})
	var packedMsg []byte
	packedMsg = protowire.AppendTag(packedMsg, 1, protowire.VarintType)
	packedMsg = protowire.AppendVarint(packedMsg, 0)
	packedMsg = protowire.AppendTag(packedMsg, 2, protowire.BytesType)
	packedMsg = protowire.AppendBytes(packedMsg, retPacked)
	buffered, err := DecodeRoomOplog(packedMsg)
	if err != nil || !buffered.Accepted {
		t.Fatalf("buffered = %+v, %v", buffered, err)
	}

	rejected, err := DecodeRoomOplog(must(&pb.RoomOplogResponse{
		Ret:      proto.Int32(0),
		OplogRet: &pb.RoomOplogRet{Count: proto.Uint32(1), Ret: []int32{7}},
	}))
	if err != nil || rejected.Accepted || rejected.ServiceCode != 7 {
		t.Fatalf("rejected = %+v, %v", rejected, err)
	}

	var retUncPacked []byte
	retUncPacked = protowire.AppendTag(retUncPacked, 1, protowire.VarintType)
	retUncPacked = protowire.AppendVarint(retUncPacked, 1)
	retUncPacked = protowire.AppendTag(retUncPacked, 2, protowire.BytesType)
	retUncPacked = protowire.AppendBytes(retUncPacked, protowire.AppendVarint(nil, ^uint64(432)))
	var uncPackedMsg []byte
	uncPackedMsg = protowire.AppendTag(uncPackedMsg, 1, protowire.VarintType)
	uncPackedMsg = protowire.AppendVarint(uncPackedMsg, 0)
	uncPackedMsg = protowire.AppendTag(uncPackedMsg, 2, protowire.BytesType)
	uncPackedMsg = protowire.AppendBytes(uncPackedMsg, retUncPacked)
	uncertain, err := DecodeRoomOplog(uncPackedMsg)
	if err != nil || uncertain.Accepted || !uncertain.Uncertain || uncertain.ServiceCode != -433 {
		t.Fatalf("command uncertain = %+v, %v", uncertain, err)
	}

	outerUncertain, err := DecodeRoomOplog(must(&pb.RoomOplogResponse{Ret: proto.Int32(-433)}))
	if err != nil || outerUncertain.Accepted || !outerUncertain.Uncertain || outerUncertain.ServiceCode != -433 {
		t.Fatalf("outer uncertain = %+v, %v", outerUncertain, err)
	}
	if _, err := DecodeRoomOplog(must(&pb.RoomOplogResponse{
		Ret:      proto.Int32(0),
		OplogRet: &pb.RoomOplogRet{Count: proto.Uint32(2), Ret: []int32{0}},
	})); err == nil {
		t.Fatal("wrong command count accepted")
	}
	var badPacked []byte
	badPacked = protowire.AppendTag(badPacked, 1, protowire.VarintType)
	badPacked = protowire.AppendVarint(badPacked, 0)
	badPacked = protowire.AppendTag(badPacked, 2, protowire.BytesType)
	var badRet []byte
	badRet = protowire.AppendTag(badRet, 1, protowire.VarintType)
	badRet = protowire.AppendVarint(badRet, 1)
	badRet = protowire.AppendTag(badRet, 2, protowire.BytesType)
	badRet = protowire.AppendBytes(badRet, []byte{0x80})
	badPacked = protowire.AppendBytes(badPacked, badRet)
	if _, err := DecodeRoomOplog(badPacked); err == nil {
		t.Fatal("malformed command varint accepted")
	}
	var nonBytes []byte
	nonBytes = protowire.AppendTag(nonBytes, 1, protowire.VarintType)
	nonBytes = protowire.AppendVarint(nonBytes, 0)
	nonBytes = protowire.AppendTag(nonBytes, 2, protowire.VarintType)
	nonBytes = protowire.AppendVarint(nonBytes, 0)
	if _, err := DecodeRoomOplog(nonBytes); err == nil {
		t.Fatal("non-bytes command wrapper accepted")
	}
}
