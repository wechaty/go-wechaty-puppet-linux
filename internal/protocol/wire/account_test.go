package wire

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestClientMessageIDVectors(t *testing.T) {
	cases := []struct {
		data []byte
		want uint32
	}{
		{[]byte{}, 0},
		{[]byte("a"), 291415938},
		{[]byte("abc"), 3535673738},
		{[]byte("native_test_0123456789"), 483784200},
		{[]byte{255}, 0},
		{[]byte{1, 2, 255}, 2571803832},
		{func() []byte {
			b := make([]byte, 256)
			for i := range b {
				b[i] = byte(i)
			}
			return b
		}(), 3840866583},
	}
	for _, c := range cases {
		if got := ClientMessageID(c.data); got != c.want {
			t.Fatalf("ClientMessageID(%x) = %d, want %d", c.data, got, c.want)
		}
	}
}

func TestTextSendRequestVector(t *testing.T) {
	request, err := TextSendRequest("r", "x", 1, 2, "<msgsource/>")
	if err != nil {
		t.Fatal(err)
	}
	const want = "0801121c0a030a0172120178180120012802320c3c6d7367736f757263652f3e"
	if hex.EncodeToString(request) != want {
		t.Fatalf("request = %s", hex.EncodeToString(request))
	}
	plain, err := TextSendRequest("r", "x", 1, 2, "")
	if err != nil {
		t.Fatal(err)
	}
	withoutSource, err := TextSendRequest("r", "x", 1, 2, "")
	if err != nil || !bytes.Equal(plain, withoutSource) {
		t.Fatal("empty source changed request")
	}
	if _, err := TextSendRequest("r", "x", 0, 2, ""); err == nil {
		t.Fatal("zero timestamp accepted")
	}
	if _, err := TextSendRequest("r", "x", 1, 0, ""); err == nil {
		t.Fatal("zero client ID accepted")
	}
}

func TestLogoutRequestVector(t *testing.T) {
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: NativeClientVersion,
	}
	request, err := LogoutRequest(profile, 42)
	if err != nil {
		t.Fatal(err)
	}
	const want = "0a3b0a0100102a1a1030313233343536373839616263646566209abad093ffffffffff012a15556e696669656450434c696e7578207838365f36343000"
	if hex.EncodeToString(request) != want {
		t.Fatalf("request = %s", hex.EncodeToString(request))
	}
	if _, err := LogoutRequest(profile, 0); err == nil {
		t.Fatal("zero account accepted")
	}
	if _, err := LogoutRequest(nil, 42); err == nil {
		t.Fatal("nil profile accepted")
	}
}

func TestDecodeLogout(t *testing.T) {
	okRaw, _ := proto.Marshal(&pb.LogoutResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)}})
	accepted, err := DecodeLogout(okRaw)
	if err != nil {
		t.Fatal(err)
	}
	if !accepted.Accepted || accepted.ServiceCode != 0 {
		t.Fatalf("accepted = %+v", accepted)
	}

	rejRaw, _ := proto.Marshal(&pb.LogoutResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(-13)}})
	rejected, err := DecodeLogout(rejRaw)
	if err != nil {
		t.Fatal(err)
	}
	if rejected.Accepted || rejected.ServiceCode != -13 {
		t.Fatalf("rejected = %+v", rejected)
	}

	var dupRaw []byte
	dupRaw = append(dupRaw, okRaw...)
	dupRaw = append(dupRaw, okRaw...)
	var wideBase []byte
	wideBase = protowire.AppendTag(wideBase, 1, protowire.VarintType)
	wideBase = protowire.AppendVarint(wideBase, 1<<32)
	var wideRaw []byte
	wideRaw = protowire.AppendTag(wideRaw, 1, protowire.BytesType)
	wideRaw = protowire.AppendBytes(wideRaw, wideBase)
	var missingBase []byte
	missingBase = protowire.AppendTag(missingBase, 2, protowire.VarintType)
	missingBase = protowire.AppendVarint(missingBase, 1)

	for name, input := range map[string][]byte{
		"empty":        nil,
		"missing base": missingBase,
		"duplicate":    dupRaw,
		"wide status":  wideRaw,
	} {
		if _, err := DecodeLogout(input); err == nil {
			t.Fatalf("%s response accepted", name)
		}
	}
}

func TestDecodeTextSend(t *testing.T) {
	must := func(m *pb.NewSendMsgResponse) []byte {
		b, _ := proto.Marshal(m)
		return b
	}
	response := must(&pb.NewSendMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		Count:        proto.Uint32(1),
		List: []*pb.TextSendRespItem{{
			Ret:         proto.Int32(0),
			ToUserName:  pbwire.MakeSKString("r"),
			MsgId:       proto.Uint32(0),
			ClientMsgId: proto.Uint32(2),
			CreateTime:  proto.Uint32(0),
			Unknown_6:   proto.Uint32(0),
			Type:        proto.Uint32(0),
			NewMsgId:    proto.Uint64(999),
		}},
	})
	result, err := DecodeTextSend(response, "r", 2)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Accepted || result.ItemCode == nil || *result.ItemCode != 0 ||
		result.ServerMessageID == nil || *result.ServerMessageID != "999" ||
		!result.ReturnedDestinationMatches || !result.ReturnedClientIDMatches {
		t.Fatalf("result = %+v", result)
	}

	rejected, err := DecodeTextSend(must(&pb.NewSendMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		Count:        proto.Uint32(1),
		List: []*pb.TextSendRespItem{{
			Ret:         proto.Int32(5),
			ToUserName:  pbwire.MakeSKString("r"),
			MsgId:       proto.Uint32(0),
			ClientMsgId: proto.Uint32(2),
			CreateTime:  proto.Uint32(0),
			Unknown_6:   proto.Uint32(0),
			Type:        proto.Uint32(0),
		}},
	}), "r", 2)
	if err != nil {
		t.Fatal(err)
	}
	if rejected.Accepted || rejected.ItemCode == nil || *rejected.ItemCode != 5 || rejected.ServerMessageID != nil {
		t.Fatalf("rejected = %+v", rejected)
	}

	outer, err := DecodeTextSend(must(&pb.NewSendMsgResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(7)},
	}), "r", 2)
	if err != nil {
		t.Fatal(err)
	}
	if outer.Accepted || outer.OuterCode != 7 || outer.ItemCode != nil {
		t.Fatalf("outer = %+v", outer)
	}
}

func TestSyncRequestShape(t *testing.T) {
	request, err := SyncRequest([]byte{0}, "synthetic-device", 6)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.NewSyncRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if req.GetScene() != 6 {
		t.Fatalf("scene = %d", req.GetScene())
	}
	if string(req.GetDeviceType()) != "synthetic-device" {
		t.Fatalf("device = %q", req.GetDeviceType())
	}
	cursor, err := pbwire.Unbuffer(req.GetKeyBuf())
	if err != nil || !bytes.Equal(cursor, []byte{0}) {
		t.Fatalf("cursor = %x, %v", cursor, err)
	}
	if _, err := SyncRequest(nil, "device", 6); err == nil {
		t.Fatal("empty cursor accepted")
	}
}

func cursorMessage(t *testing.T, key, value uint32) []byte {
	t.Helper()
	b, _ := proto.Marshal(&pb.SyncKeyList{
		Count: proto.Uint32(1),
		List: []*pb.SyncKeyEntry{{
			Key: proto.Uint32(key),
			Val: proto.Uint32(value),
		}},
	})
	return b
}

func TestApplyCursor(t *testing.T) {
	prior := cursorMessage(t, 1, 9)
	incoming := cursorMessage(t, 1, 2)
	merged, err := ApplyCursor(prior, incoming, 0)
	if err != nil {
		t.Fatal(err)
	}
	pairs, err := decodeCursor(merged)
	if err != nil || len(pairs) != 1 || pairs[0].value != 9 {
		t.Fatalf("merged = %+v, %v", pairs, err)
	}
	replaced, err := ApplyCursor(prior, incoming, -2006)
	if err != nil || !bytes.Equal(replaced, incoming) {
		t.Fatalf("replaced = %x, %v", replaced, err)
	}
	if _, err := ApplyCursor(prior, incoming, 3); err == nil {
		t.Fatal("bad sync code accepted")
	}
}

func TestDecodeSync(t *testing.T) {
	payloadA := []byte("command-a")
	payloadB := []byte("command-b")
	incoming := cursorMessage(t, 1, 2)
	prior := cursorMessage(t, 1, 9)
	response, _ := proto.Marshal(&pb.NewSyncResponse{
		Ret: proto.Int32(0),
		CmdList: &pb.CmdList{
			Count: proto.Uint32(2),
			List: []*pb.CmdItem{
				{CmdId: proto.Uint32(5), CmdBuf: pbwire.MakeBuffer(payloadA)},
				{CmdId: proto.Uint32(2), CmdBuf: pbwire.MakeBuffer(payloadB)},
			},
		},
		ContinueFlag: proto.Uint32(1),
		KeyBuf:       pbwire.MakeBuffer(incoming),
	})
	batch, err := DecodeSync(response, prior)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Code != 0 || batch.Flags != 1 || !batch.Continuation || len(batch.Commands) != 2 {
		t.Fatalf("batch = %+v", batch)
	}
	if batch.Commands[0].ID != 5 || !bytes.Equal(batch.Commands[0].Payload, payloadA) {
		t.Fatalf("command A = %+v", batch.Commands[0])
	}
	if batch.Commands[1].ID != 2 || !bytes.Equal(batch.Commands[1].Payload, payloadB) {
		t.Fatalf("command B = %+v", batch.Commands[1])
	}
	pairs, err := decodeCursor(batch.Cursor)
	if err != nil || len(pairs) != 1 || pairs[0].value != 9 {
		t.Fatalf("cursor = %+v, %v", pairs, err)
	}
	rejRaw, _ := proto.Marshal(&pb.NewSyncResponse{Ret: proto.Int32(7)})
	if _, err := DecodeSync(rejRaw, nil); err == nil {
		t.Fatal("rejected sync accepted")
	}
}

func TestDecodeAddMessage(t *testing.T) {
	payload, _ := proto.Marshal(&pb.AddMsg{
		MsgId:        proto.Int32(7),
		FromUserName: pbwire.MakeSKString("room@chatroom"),
		ToUserName:   pbwire.MakeSKString("synthetic-self"),
		MsgType:      proto.Int32(1),
		Content:      pbwire.MakeSKString("synthetic content"),
		Status:       proto.Uint32(123),
		ImgStatus:    proto.Uint32(456),
		ImgBuf:       pbwire.MakeBuffer(nil),
		CreateTime:   proto.Uint32(999),
		MsgSource:    []byte("<msgsource/>"),
		PushContent:  []byte{255, 0},
		NewMsgId:     proto.Uint64(^uint64(0)),
		MsgSeq:       proto.Uint32(789),
	})
	message, err := DecodeAddMessage(payload, "synthetic-self")
	if err != nil {
		t.Fatal(err)
	}
	if message.Peer != "room@chatroom" || message.SenderID != nil || message.Outgoing {
		t.Fatalf("identity = %+v", message)
	}
	if message.ServerMessageID == nil || *message.ServerMessageID != "18446744073709551615" {
		t.Fatalf("server id = %+v", message.ServerMessageID)
	}
	if message.Numbered13 == nil || *message.Numbered13 != 789 || message.MessageType != 1 || message.CreatedAt != 999 {
		t.Fatalf("message = %+v", message)
	}
	if message.ContentText == nil || *message.ContentText != "synthetic content" || !bytes.Equal(message.Opaque11, []byte{255, 0}) {
		t.Fatalf("content = %+v", message)
	}
	if !bytes.Equal(message.Raw, payload) {
		t.Fatal("raw payload changed")
	}
	if _, err := DecodeAddMessage(payload, ""); err == nil {
		t.Fatal("empty own username accepted")
	}
	truncRaw, _ := proto.Marshal(&pb.AddMsg{MsgId: proto.Int32(1)})
	if _, err := DecodeAddMessage(truncRaw, "self"); err == nil {
		t.Fatal("truncated AddMsg accepted")
	}
}
