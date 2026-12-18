package wire

import (
	"math"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestRecallRequest(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	request, err := RecallRequest(profile, 42, "synthetic_user", "synthetic_peer",
		"18446744073709551615", math.MaxUint32, 1800000000)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.RevokeMsgRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if req.GetBaseRequest().GetUin() != 42 {
		t.Fatalf("uin = %d", req.GetBaseRequest().GetUin())
	}
	if string(req.GetClientMsgId()) != "synthetic_peer_1800000000_4294967295" {
		t.Fatalf("client ID = %q", req.GetClientMsgId())
	}
	if req.GetNewClientMsgId() != math.MaxUint32 {
		t.Fatalf("local ID = %d", req.GetNewClientMsgId())
	}
	if req.GetCreateTime() != 1800000000 {
		t.Fatalf("created = %d", req.GetCreateTime())
	}
	if req.IndexOfRequest == nil {
		t.Fatal("missing field 5")
	}
	if string(req.GetFromUserName()) != "synthetic_user" {
		t.Fatalf("own = %q", req.GetFromUserName())
	}
	if string(req.GetToUserName()) != "synthetic_peer" {
		t.Fatalf("peer = %q", req.GetToUserName())
	}
	if req.MsgId == nil {
		t.Fatal("missing field 8")
	}
	if req.GetSvrNewMsgId() != math.MaxUint64 {
		t.Fatalf("server = %d", req.GetSvrNewMsgId())
	}

	if _, err := RecallRequest(profile, 42, "synthetic_user", "peer", "0", 1, 1); err == nil {
		t.Fatal("zero server ID accepted")
	}
	for _, server := range []string{"", "01", "-1", "+1", " 1", "18446744073709551616"} {
		if _, err := RecallRequest(profile, 42, "synthetic_user", "peer", server, 1, 1); err == nil {
			t.Fatalf("server ID %q accepted", server)
		}
	}
	for _, source := range []struct {
		local, created uint32
	}{
		{0, 1},
		{1, 0},
	} {
		if _, err := RecallRequest(profile, 42, "synthetic_user", "peer", "1", source.local, source.created); err == nil {
			t.Fatal("zero recall source accepted")
		}
	}
	for _, identity := range []struct {
		own, peer string
	}{
		{"", "peer"},
		{"bad\nuser", "peer"},
		{"user", ""},
		{"user", "bad\npeer"},
	} {
		if _, err := RecallRequest(profile, 42, identity.own, identity.peer, "1", 1, 1); err == nil {
			t.Fatalf("identity %+v accepted", identity)
		}
	}
}

func TestDecodeRecall(t *testing.T) {
	accRaw, _ := proto.Marshal(&pb.RevokeMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		Introduction: []byte("reply"),
		SysWording:   []byte("ignored"),
	})
	accepted, err := DecodeRecall(accRaw)
	if err != nil || !accepted.Accepted || accepted.ServiceCode != 0 {
		t.Fatalf("accepted = %+v, %v", accepted, err)
	}
	rejRaw, _ := proto.Marshal(&pb.RevokeMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(-13)},
	})
	rejected, err := DecodeRecall(rejRaw)
	if err != nil || rejected.Accepted || rejected.ServiceCode != -13 {
		t.Fatalf("rejected = %+v, %v", rejected, err)
	}

	var badText []byte
	badText = protowire.AppendTag(badText, 1, protowire.BytesType)
	badText = protowire.AppendBytes(badText, []byte{0x08, 0x00})
	badText = protowire.AppendTag(badText, 2, protowire.VarintType)
	badText = protowire.AppendVarint(badText, 1)
	if _, err := DecodeRecall(badText); err == nil {
		t.Fatal("invalid optional text accepted")
	}

	var badCode []byte
	var baseOverflow []byte
	baseOverflow = protowire.AppendTag(baseOverflow, 1, protowire.VarintType)
	baseOverflow = protowire.AppendVarint(baseOverflow, uint64(math.MaxUint32)+1)
	badCode = protowire.AppendTag(badCode, 1, protowire.BytesType)
	badCode = protowire.AppendBytes(badCode, baseOverflow)
	if _, err := DecodeRecall(badCode); err == nil {
		t.Fatal("lossy response status accepted")
	}

	var nonBytes []byte
	nonBytes = protowire.AppendTag(nonBytes, 1, protowire.VarintType)
	nonBytes = protowire.AppendVarint(nonBytes, 0)
	if _, err := DecodeRecall(nonBytes); err == nil {
		t.Fatal("non-bytes base response accepted")
	}

	var dupBase []byte
	dupBase = protowire.AppendTag(dupBase, 1, protowire.BytesType)
	dupBase = protowire.AppendBytes(dupBase, []byte{0x08, 0x00})
	dupBase = protowire.AppendTag(dupBase, 1, protowire.BytesType)
	dupBase = protowire.AppendBytes(dupBase, []byte{0x08, 0x00})
	if _, err := DecodeRecall(dupBase); err == nil {
		t.Fatal("duplicate base response accepted")
	}

	emptyBase, _ := proto.Marshal(&pb.RevokeMsgResponse{BaseResponse: &pb.BaseResponse{}})
	if _, err := DecodeRecall(emptyBase); err == nil {
		t.Fatal("missing status accepted")
	}
}
