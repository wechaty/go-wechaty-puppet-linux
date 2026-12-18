package wire

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func contactTestRaw(t *testing.T, remark string, controlID uint32) []byte {
	t.Helper()
	raw, _ := proto.Marshal(&pb.ModContact{
		UserName:        pbwire.MakeSKString("peer"),
		NickName:        pbwire.MakeSKString("Peer"),
		PyInitial:       pbwire.MakeSKString("P"),
		QuanPin:         pbwire.MakeSKString("peer"),
		Sex:             proto.Uint32(0),
		ImgBuf:          pbwire.MakeBuffer(nil),
		BitMask:         proto.Uint32(math.MaxUint32),
		BitVal:          proto.Uint32(0x803),
		ImgFlag:         proto.Uint32(0),
		Remark:          pbwire.MakeSKString(remark),
		RemarkPyInitial: pbwire.MakeSKString("old"),
		RemarkQuanPin:   pbwire.MakeSKString("old"),
		ContactType:     proto.Uint32(0),
		ChatroomNotify:  proto.Uint32(0),
		ControlList: &pb.ContactControlList{
			Count: proto.Uint32(1),
			List: []*pb.ContactControlInfo{{
				Flags_1:    proto.Uint32(1),
				Flags_2:    proto.Uint64(12),
				EntryCount: proto.Uint32(1),
				EntryList:  []*pb.ContactControlEntry{{Id: proto.Uint32(controlID)}},
			}},
		},
	})
	raw = protowire.AppendTag(raw, 123, protowire.BytesType)
	raw = protowire.AppendBytes(raw, []byte("preserve unknown"))
	return raw
}

func TestContactLookup(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	request, err := ContactLookupRequest(profile, 42, "peer")
	if err != nil {
		t.Fatal(err)
	}
	var req pb.BatchGetContactBriefInfoReq
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if len(req.GetUserNameList()) != 1 || string(req.GetUserNameList()[0].GetValue()) != "peer" {
		t.Fatalf("username = %q", req.GetUserNameList())
	}
	if req.GetUserCount() != 1 {
		t.Fatalf("count = %d", req.GetUserCount())
	}
	if req.Scene == nil || *req.Scene != 0 {
		t.Fatalf("field 4 = %v", req.Scene)
	}

	recordRaw := contactTestRaw(t, "Old name", 10)
	lookupOK, _ := proto.Marshal(&pb.GetContactResponse{
		BaseResponse:   &pb.BaseResponse{Ret: proto.Int32(0)},
		ContactCount:   proto.Uint32(1),
		ContactRawList: [][]byte{recordRaw},
		Ret:            []int32{0},
	})
	record, err := DecodeContactLookup(lookupOK, "peer")
	if err != nil || record.Username != "peer" || record.Remark != "Old name" || len(record.Raw) == 0 {
		t.Fatalf("record = %+v, %v", record, err)
	}
	unavailableSlot, _ := proto.Marshal(&pb.ModContact{UserName: &pb.SKBuiltinString{}})
	lookupUnavail, _ := proto.Marshal(&pb.GetContactResponse{
		BaseResponse:   &pb.BaseResponse{Ret: proto.Int32(0)},
		ContactCount:   proto.Uint32(1),
		ContactRawList: [][]byte{unavailableSlot},
		Ret:            []int32{1},
	})
	if _, err := DecodeContactLookup(lookupUnavail, "peer"); !errors.Is(err, ErrContactUnavailable) {
		t.Fatalf("unavailable = %v", err)
	}
	lookupOther, _ := proto.Marshal(&pb.GetContactResponse{
		BaseResponse:   &pb.BaseResponse{Ret: proto.Int32(0)},
		ContactCount:   proto.Uint32(1),
		ContactRawList: [][]byte{recordRaw},
	})
	if _, err := DecodeContactLookup(lookupOther, "other"); err == nil {
		t.Fatal("unexpected identity accepted")
	}
	lookupCountMismatch, _ := proto.Marshal(&pb.GetContactResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		ContactCount: proto.Uint32(2),
	})
	if _, err := DecodeContactLookup(lookupCountMismatch, "peer"); err == nil {
		t.Fatal("count mismatch accepted")
	}
	rej, _ := proto.Marshal(&pb.GetContactResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(7)}})
	_, err = DecodeContactLookup(rej, "peer")
	var rejected *ServiceRejected
	if !errors.As(err, &rejected) || rejected.Code != 7 {
		t.Fatalf("rejection = %v", err)
	}
}

func TestContactRemarkRequest(t *testing.T) {
	record := ContactRecord{Username: "peer", Raw: contactTestRaw(t, "Old name", 10)}
	request, err := ContactRemarkRequest(record, "新名字")
	if err != nil {
		t.Fatal(err)
	}
	opcode, payload := roomOplogPayload(t, request)
	if opcode != 2 {
		t.Fatalf("opcode = %d", opcode)
	}
	var mod pb.ModContact
	if err := pbwire.UnmarshalBounded(payload, 0, &mod); err != nil {
		t.Fatal(err)
	}
	if remark := string(mod.GetRemark().GetValue()); remark != "新名字" {
		t.Fatalf("remark = %q", remark)
	}
	if remark := string(mod.GetRemarkPyInitial().GetValue()); remark != "" {
		t.Fatalf("field 11 = %q", remark)
	}
	if remark := string(mod.GetRemarkQuanPin().GetValue()); remark != "" {
		t.Fatalf("field 12 = %q", remark)
	}
	if string(mod.ProtoReflect().GetUnknown()) == "" {
		t.Fatal("unknown field 123 lost")
	}
	if mod.GetBitVal() != 0x803 {
		t.Fatalf("flag = %d", mod.GetBitVal())
	}
	fieldNumbers := func(raw []byte) []protowire.Number {
		var nums []protowire.Number
		for len(raw) > 0 {
			num, wtype, tLen := protowire.ConsumeTag(raw)
			vLen := protowire.ConsumeFieldValue(num, wtype, raw[tLen:])
			nums = append(nums, num)
			raw = raw[tLen+vLen:]
		}
		return nums
	}
	beforeNums := fieldNumbers(record.Raw)
	afterNums := fieldNumbers(payload)
	if len(afterNums) != len(beforeNums) {
		t.Fatalf("field count = %d, want %d", len(afterNums), len(beforeNums))
	}
	for i := range beforeNums {
		if afterNums[i] != beforeNums[i] {
			t.Fatalf("field order changed at %d: %d != %d", i, afterNums[i], beforeNums[i])
		}
	}
	empty, err := ContactRemarkRequest(record, "")
	if err != nil {
		t.Fatal(err)
	}
	opcode, payload = roomOplogPayload(t, empty)
	if opcode != 2 {
		t.Fatalf("empty opcode = %d", opcode)
	}
	mod.Reset()
	if err := pbwire.UnmarshalBounded(payload, 0, &mod); err != nil {
		t.Fatal(err)
	}
	if remark := string(mod.GetRemark().GetValue()); remark != "" {
		t.Fatalf("empty remark = %q", remark)
	}

	for _, bad := range []string{" padded", "line\nbreak", strings.Repeat("x", maxContactRemarkBytes+1)} {
		if _, err := ContactRemarkRequest(record, bad); err == nil {
			t.Fatalf("remark %q accepted", bad)
		}
	}
	group := record
	group.Username = "room@chatroom"
	if _, err := ContactRemarkRequest(group, "x"); err == nil {
		t.Fatal("group remark accepted")
	}
	missingRaw, _ := proto.Marshal(&pb.ModContact{
		UserName: pbwire.MakeSKString("peer"),
		BitMask:  proto.Uint32(math.MaxUint32),
	})
	missing := ContactRecord{Username: "peer", Raw: missingRaw}
	if _, err := ContactRemarkRequest(missing, "x"); err == nil {
		t.Fatal("partial contact accepted")
	}
	controlled := ContactRecord{Username: "peer", Raw: contactTestRaw(t, "Old", 8)}
	if _, err := ContactRemarkRequest(controlled, "x"); err == nil {
		t.Fatal("controlled contact flags accepted")
	}
}
