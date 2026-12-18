package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestHeartbeatRequest(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	request, err := HeartbeatRequest(profile, 42, []byte{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	var req pb.HeartbeatRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if req.GetBaseRequest().GetUin() != 42 {
		t.Fatalf("uin = %d", req.GetBaseRequest().GetUin())
	}
	if req.GetTimeStamp() == 0 {
		t.Fatalf("timestamp = %d", req.GetTimeStamp())
	}
	cursor, err := pbwire.Unbuffer(req.GetKeyBuf())
	if err != nil || !bytes.Equal(cursor, []byte{1, 2}) {
		t.Fatalf("cursor = %x, %v", cursor, err)
	}
	if _, err := HeartbeatRequest(profile, 42, make([]byte, 65537)); err == nil {
		t.Fatal("oversized cursor accepted")
	}
}

func TestDecodeHeartbeat(t *testing.T) {
	acceptedRaw, _ := proto.Marshal(&pb.HeartbeatResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		NextTime:     proto.Uint32(30),
		Selector:     proto.Uint32(7),
	})
	accepted, err := DecodeHeartbeat(acceptedRaw)
	if err != nil || accepted.NextInterval != 30 || accepted.Selector != 7 {
		t.Fatalf("heartbeat = %+v, %v", accepted, err)
	}
	var rejected *ServiceRejected
	rejectedRaw, _ := proto.Marshal(&pb.HeartbeatResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(5)},
		NextTime:     proto.Uint32(30),
		Selector:     proto.Uint32(7),
	})
	if _, err := DecodeHeartbeat(rejectedRaw); !errors.As(err, &rejected) || rejected.Service != "heartbeat" || rejected.Code != 5 {
		t.Fatalf("rejection = %v", err)
	}
	var wide []byte
	wide = protowire.AppendTag(wide, 1, protowire.BytesType)
	wide = protowire.AppendBytes(wide, []byte{0x08, 0x00})
	wide = protowire.AppendTag(wide, 2, protowire.VarintType)
	wide = protowire.AppendVarint(wide, 1<<32)
	wide = protowire.AppendTag(wide, 3, protowire.VarintType)
	wide = protowire.AppendVarint(wide, 7)
	if _, err := DecodeHeartbeat(wide); err == nil {
		t.Fatal("wide interval accepted")
	}
}

func TestDecodePushNotificationSelector(t *testing.T) {
	payload := make([]byte, 4)
	binary.BigEndian.PutUint32(payload, 5)
	notification, ok, err := DecodePushNotification(PushCommandSelector, 0, payload)
	if err != nil || !ok || notification.Selector != 5 || notification.Command != PushCommandSelector {
		t.Fatalf("notification = %+v, %t, %v", notification, ok, err)
	}
	binary.BigEndian.PutUint32(payload, 8)
	if _, ok, err := DecodePushNotification(PushCommandSelector, 0, payload); err != nil || ok {
		t.Fatalf("irrelevant selector = %t, %v", ok, err)
	}
	if _, _, err := DecodePushNotification(PushCommandSelector, 0, payload[:3]); err == nil {
		t.Fatal("short selector accepted")
	}
	if _, ok, err := DecodePushNotification(PushCommandSelector, 1, payload); err != nil || ok {
		t.Fatalf("sequenced packet = %t, %v", ok, err)
	}
}

func TestDecodePushNotificationContactHint(t *testing.T) {
	mustMarshal := func(m proto.Message) []byte {
		b, err := proto.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	payload := mustMarshal(&pb.NewNotifyPush{
		Kind: proto.Uint32(11),
		Notice: mustMarshal(&pb.SyncNoticeBody{
			SelectorMask: proto.Uint64(ContactReliableBiz),
			SelectorInfo: mustMarshal(&pb.SyncNoticeSelector{Selector: proto.Uint32(ContactSyncSelector)}),
		}),
	})
	notification, ok, err := DecodePushNotification(PushCommandContactHint, 0, payload)
	if err != nil || !ok || notification.Selector != ContactSyncSelector {
		t.Fatalf("contact hint = %+v, %t, %v", notification, ok, err)
	}

	// Combined bitmask with biz 11 and another biz bit must still trigger and echo notify sequence.
	combined := mustMarshal(&pb.NewNotifyPush{
		Kind: proto.Uint32(11),
		Notice: mustMarshal(&pb.SyncNoticeBody{
			SelectorMask: proto.Uint64(ContactReliableBiz | (1 << 12)),
			SelectorInfo: mustMarshal(&pb.SyncNoticeSelector{Selector: proto.Uint32(42)}),
		}),
	})
	notification, ok, err = DecodePushNotification(PushCommandContactHint, 0, combined)
	if err != nil || !ok || notification.Selector != 42 {
		t.Fatalf("combined contact hint = %+v, %t, %v", notification, ok, err)
	}

	// Missing notify sequence defaults selector to 0 rather than dropping the biz-11 notice.
	noSeq := mustMarshal(&pb.NewNotifyPush{
		Kind: proto.Uint32(11),
		Notice: mustMarshal(&pb.SyncNoticeBody{
			SelectorMask: proto.Uint64(ContactReliableBiz),
		}),
	})
	notification, ok, err = DecodePushNotification(PushCommandContactHint, 0, noSeq)
	if err != nil || !ok || notification.Selector != 0 {
		t.Fatalf("no-seq contact hint = %+v, %t, %v", notification, ok, err)
	}

	// Polymorphic notice bytes with repeated field 1 for kind != 11 must be ignored without error.
	var repeatedField1 []byte
	repeatedField1 = protowire.AppendTag(repeatedField1, 1, protowire.VarintType)
	repeatedField1 = protowire.AppendVarint(repeatedField1, 100)
	repeatedField1 = protowire.AppendTag(repeatedField1, 1, protowire.VarintType)
	repeatedField1 = protowire.AppendVarint(repeatedField1, 200)

	otherKindRepeated := mustMarshal(&pb.NewNotifyPush{
		Kind:   proto.Uint32(10),
		Notice: repeatedField1,
	})
	if _, ok, err := DecodePushNotification(PushCommandContactHint, 0, otherKindRepeated); err != nil || ok {
		t.Fatalf("other kind with repeated field 1 = %t, %v, want false, nil", ok, err)
	}

	// Non-biz-11 SelectorInfo bytes with repeated field 1 must be ignored without error.
	otherBizRepeated := mustMarshal(&pb.NewNotifyPush{
		Kind: proto.Uint32(11),
		Notice: mustMarshal(&pb.SyncNoticeBody{
			SelectorMask: proto.Uint64(1 << 12),
			SelectorInfo: repeatedField1,
		}),
	})
	if _, ok, err := DecodePushNotification(PushCommandContactHint, 0, otherBizRepeated); err != nil || ok {
		t.Fatalf("non-biz-11 with repeated field 1 = %t, %v, want false, nil", ok, err)
	}

	if _, _, err := DecodePushNotification(PushCommandContactHint, 0, []byte{0xff}); err == nil {
		t.Fatal("malformed contact hint accepted")
	}
	if _, ok, err := DecodePushNotification(999, 0, nil); err != nil || ok {
		t.Fatalf("unknown command = %t, %v", ok, err)
	}
}
