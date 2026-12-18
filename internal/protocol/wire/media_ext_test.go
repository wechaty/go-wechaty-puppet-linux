package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

func TestDecodeLargeCDNConfig(t *testing.T) {
	const accountUIN uint32 = 123
	safeUIN := uint32(0xf1234567)

	auth := bytes.Repeat([]byte{7}, 73)
	cfgPB := func(id int32, ip [4]byte, authByte byte) *pb.CdnRouteConfig {
		ipVal := binary.LittleEndian.Uint32(ip[:])
		return &pb.CdnRouteConfig{
			ProId:       proto.Int32(id),
			FrontId:     proto.Int32(1000 + id),
			FrontIpList: []int32{int32(ipVal)},
			Ports:       []uint64{443},
			AuthKey:     bytes.Repeat([]byte{authByte}, 73),
		}
	}
	rulePB := func(seq, biz, app, fileType, op, proID int32) *pb.CdnRouteRule {
		return &pb.CdnRouteRule{
			RuleSeq:  proto.Int32(seq),
			BizType:  proto.Int32(biz),
			AppType:  proto.Int32(app),
			FileType: proto.Int32(fileType),
			OpType:   proto.Int32(op),
			ProId:    proto.Int32(proID),
		}
	}
	tableRaw, _ := proto.Marshal(&pb.CdnRouteTable{
		Ver:      proto.Int32(1),
		Uin:      proto.Int32(int32(safeUIN)),
		Province: proto.Int32(1234),
		City:     proto.Int32(56),
		Isp:      proto.Int32(78),
		Configs: []*pb.CdnRouteConfig{
			cfgPB(4, [4]byte{9, 9, 9, 9}, 4),
			cfgPB(1, [4]byte{8, 8, 8, 200}, 1),
		},
		Rules: []*pb.CdnRouteRule{
			rulePB(12, 1, 0, 0, 0, 4),
			rulePB(2, 11, 0, 7, 0, 4),
			rulePB(3, 1, 0, 7, 1, 1),
		},
	})
	reply, _ := proto.Marshal(&pb.GetCDNDnsResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		DnsInfo: &pb.CDNDnsInfo{
			Ver:         proto.Uint32(1),
			Uin:         proto.Uint32(accountUIN),
			FrontIpList: []*pb.CDNServerEntry{{Ip: []byte("8.8.8.8")}},
			AuthKey:     pbwire.MakeBuffer(auth),
		},
		SafeDnsInfo: &pb.SafeCDNDnsInfo{
			Ver:     proto.Int32(1),
			Uin:     proto.Int32(int32(safeUIN)),
			AuthKey: pbwire.MakeBuffer(auth),
		},
		RouteTableBuf: pbwire.MakeBuffer(tableRaw),
	})

	got, err := DecodeLargeCDNConfig(reply, accountUIN, -227271398, "UnifiedPCLinux x86_64", LargeCDNUpload)
	if err != nil {
		t.Fatalf("DecodeLargeCDNConfig(Upload): %v", err)
	}
	if got.UIN != safeUIN || got.FrontID != 1001 || len(got.ServerIPs) != 1 || got.ServerIPs[0] != "8.8.8.200" {
		t.Fatalf("unexpected upload config: %+v", got)
	}
	if got.Location == nil || got.Location.Province != 1234 || got.Location.City != 56 || got.Location.ISP != 78 {
		t.Fatalf("unexpected location: %+v", got.Location)
	}
	dl, err := DecodeLargeCDNConfig(reply, accountUIN, -227271398, "UnifiedPCLinux x86_64", LargeCDNDownload)
	if err != nil {
		t.Fatalf("DecodeLargeCDNConfig(Download): %v", err)
	}
	if dl.FrontID != 1004 || dl.ServerIPs[0] != "9.9.9.9" {
		t.Fatalf("unexpected download config: %+v", dl)
	}
}

func TestVoiceDownloadAndUploadWire(t *testing.T) {
	profile, err := NewDeviceProfile("UnifiedPCLinux")
	if err != nil {
		t.Fatal(err)
	}
	req, err := VoiceDownloadRequest(profile, 42, 777, 10, 4)
	if err != nil {
		t.Fatal(err)
	}
	var dReq pb.DownloadVoiceRequest
	if err := pbwire.UnmarshalBounded(req, 0, &dReq); err != nil {
		t.Fatal(err)
	}
	if dReq.GetOffset() != 4 {
		t.Fatalf("offset = %d", dReq.GetOffset())
	}
	if dReq.GetLength() != 6 {
		t.Fatalf("length = %d", dReq.GetLength())
	}
	if dReq.GetNewMsgId() != 777 {
		t.Fatalf("serverID = %d", dReq.GetNewMsgId())
	}

	reply, _ := proto.Marshal(&pb.DownloadVoiceResponse{
		Offset:       proto.Uint32(4),
		Data:         pbwire.MakeBuffer([]byte("abcdef")),
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		NewMsgId:     proto.Uint64(777),
	})
	chunk, err := DecodeVoiceDownload(reply, 777, 10, 4)
	if err != nil {
		t.Fatal(err)
	}
	if !chunk.Complete || string(chunk.Bytes) != "abcdef" || chunk.NextOffset != 10 {
		t.Fatalf("chunk = %+v", chunk)
	}

	cancelled, _ := proto.Marshal(&pb.DownloadVoiceResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		CancelFlag:   proto.Uint32(1),
	})
	if _, err := DecodeVoiceDownload(cancelled, 777, 10, 0); !errors.Is(err, ErrVoiceCancelled) {
		t.Fatalf("expected ErrVoiceCancelled, got %v", err)
	}

	// Multi-range VoiceUpload
	encoded := append([]byte{2}, []byte("#!SILK_V3")...)
	encoded = append(encoded, bytes.Repeat([]byte{0x44}, VoiceUploadChunkBytes+500)...)
	up, err := NewVoiceUpload("filehelper", "voice-client-id-01", 1700000000, 3000, encoded)
	if err != nil {
		t.Fatal(err)
	}
	if up.IsFinal() {
		t.Fatal("expected multi-chunk upload")
	}
	r1, err := up.Request(profile, 42, "wxid_self")
	if err != nil {
		t.Fatal(err)
	}
	var u1 pb.UploadVoiceRequest
	if err := pbwire.UnmarshalBounded(r1, 0, &u1); err != nil {
		t.Fatal(err)
	}
	if u1.GetEndFlag() != 0 {
		t.Fatalf("chunk1 endflag = %d", u1.GetEndFlag())
	}
	progReply, _ := proto.Marshal(&pb.UploadVoiceResponse{
		Offset:       proto.Uint32(0),
		Length:       proto.Uint32(VoiceUploadChunkBytes),
		ClientMsgId:  []byte("voice-client-id-01"),
		MsgId:        proto.Uint32(77),
		EndFlag:      proto.Uint32(0),
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
	})
	if res, err := up.AcceptReply(progReply); err != nil || res != nil {
		t.Fatalf("chunk1 accept = %v, %v", res, err)
	}
	if !up.IsFinal() {
		t.Fatal("expected final chunk")
	}
	r2, err := up.Request(profile, 42, "wxid_self")
	if err != nil {
		t.Fatal(err)
	}
	var u2 pb.UploadVoiceRequest
	if err := pbwire.UnmarshalBounded(r2, 0, &u2); err != nil {
		t.Fatal(err)
	}
	if u2.GetMsgId() != 77 {
		t.Fatalf("chunk2 serverMsgID = %d", u2.GetMsgId())
	}
	if u2.GetEndFlag() != 1 {
		t.Fatalf("chunk2 endflag = %d", u2.GetEndFlag())
	}
	finalReply, _ := proto.Marshal(&pb.UploadVoiceResponse{
		Offset:       proto.Uint32(0),
		Length:       proto.Uint32(0),
		CreateTime:   proto.Uint32(0),
		ClientMsgId:  []byte("voice-client-id-01"),
		MsgId:        proto.Uint32(0),
		VoiceLength:  proto.Uint32(0),
		EndFlag:      proto.Uint32(1),
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		NewMsgId:     proto.Uint64(9001),
	})
	res, err := up.AcceptReply(finalReply)
	if err != nil || res == nil || !res.Accepted || res.ServerMessageID == nil || *res.ServerMessageID != "9001" {
		t.Fatalf("final voice result = %+v, %v", res, err)
	}
}

func TestVideoSendAndFileReservationWire(t *testing.T) {
	profile, err := NewDeviceProfile("UnifiedPCLinux")
	if err != nil {
		t.Fatal(err)
	}
	req, err := VideoSendRequest(profile, 42, "wxid_self", VideoSendParams{
		Destination: "alice",
		ClientID:    "vid-client-1",
		PlaySeconds: 12,
		VideoFileID: "video-cdn-id",
		VideoAESKey: bytes.Repeat([]byte{1}, 16),
		VideoMD5:    strings.Repeat("a", 32),
		VideoBytes:  1024,
		ThumbFileID: "thumb-cdn-id",
		ThumbAESKey: bytes.Repeat([]byte{2}, 16),
		ThumbBytes:  256,
		ThumbWidth:  160,
		ThumbHeight: 120,
	})
	if err != nil {
		t.Fatal(err)
	}
	var vf pb.UploadVideoRequest
	if err := pbwire.UnmarshalBounded(req, 0, &vf); err != nil {
		t.Fatal(err)
	}
	if vf.GetPlayLength() != 12 {
		t.Fatalf("playSeconds = %d", vf.GetPlayLength())
	}
	vReply, _ := proto.Marshal(&pb.UploadVideoResponse{
		BaseResponse:  &pb.BaseResponse{Ret: proto.Int32(0)},
		ClientMsgId:   []byte("vid-client-1"),
		MsgId:         proto.Uint32(1),
		ThumbStartPos: proto.Uint32(2),
		VideoStartPos: proto.Uint32(3),
		NewMsgId:      proto.Uint64(555666),
	})
	vRes, err := DecodeVideoSend(vReply, "vid-client-1")
	if err != nil || !vRes.Accepted || !vRes.ClientIDMatches || vRes.ServerMessageID == nil || *vRes.ServerMessageID != "555666" {
		t.Fatalf("video result = %+v, %v", vRes, err)
	}

	resReq, err := FileUploadReservationRequest(profile, 42, "alice", "prog-1", "archive.zip", 30<<20, strings.Repeat("b", 32))
	if err != nil {
		t.Fatal(err)
	}
	if len(resReq) == 0 {
		t.Fatal("empty reservation request")
	}
	resReply, _ := proto.Marshal(&pb.SendFileUploadMsgResponse{
		BaseResponse:      &pb.BaseResponse{Ret: proto.Int32(0)},
		FileUploadToken:   []byte("v1_c3ludGhldGlj"),
		OverwriteNewMsgId: proto.Uint64(888999),
	})
	res, err := DecodeFileUploadReservation(resReply)
	if err != nil || res.OverwriteNewMsgID != 888999 || res.FileUploadToken != "v1_c3ludGhldGlj" {
		t.Fatalf("reservation = %+v, %v", res, err)
	}
}
