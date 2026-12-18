package wire

import (
	"encoding/binary"
	"encoding/json"
	"net/netip"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

func TestLANUploadAndReplyFrame(t *testing.T) {
	dev, err := NewDeviceProfile("UnifiedPCLinux x86_64")
	if err != nil {
		t.Fatal(err)
	}
	var rnd [16]byte
	for i := range rnd {
		rnd[i] = byte(i + 1)
	}
	req, err := LANUploadRequest(dev, []byte("uuid-123"), []netip.Addr{netip.MustParseAddr("192.168.1.50")}, 8050, rnd)
	if err != nil {
		t.Fatalf("LANUploadRequest: %v", err)
	}
	var parsedReq pb.LANUploadRequest
	if err := pbwire.UnmarshalBounded(req, 0, &parsedReq); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if string(parsedReq.GetUuid()) != "uuid-123" {
		t.Fatalf("field 3 = %q", parsedReq.GetUuid())
	}

	// Reject IPv6 addresses
	if _, err := LANUploadRequest(dev, []byte("uuid-123"), []netip.Addr{netip.MustParseAddr("::1")}, 8050, rnd); err == nil {
		t.Fatal("expected IPv6 rejection")
	}

	respBytes, _ := proto.Marshal(&pb.LANUploadResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		Token:        []byte("lan-tok-xyz"),
	})
	token, err := DecodeLANUploadResponse(respBytes)
	if err != nil || string(token) != "lan-tok-xyz" {
		t.Fatalf("DecodeLANUploadResponse = %q, err=%v", token, err)
	}

	frame, err := EncodeLANReplyFrame(token)
	if err != nil {
		t.Fatalf("EncodeLANReplyFrame: %v", err)
	}
	if int(binary.BigEndian.Uint32(frame[:4])) != len(frame) {
		t.Fatalf("length prefix %d != len %d", binary.BigEndian.Uint32(frame[:4]), len(frame))
	}
	var parsed map[string]string
	if err := json.Unmarshal(frame[4:], &parsed); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if parsed["scene"] != "xwechat" || parsed["token"] != "lan-tok-xyz" {
		t.Fatalf("parsed frame = %+v", parsed)
	}
}
