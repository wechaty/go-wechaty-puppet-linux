package wire

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/nativecrypto"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

func pngBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := 0; x < width; x++ {
		for y := 0; y < height; y++ {
			img.Set(x, y, color.RGBA{R: 0, G: 0, B: 0, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDeviceProfile(t *testing.T) {
	profile, err := NewDeviceProfile("UnifiedPCLinux x86_64")
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.DeviceID) != 16 || profile.DeviceID[0] != 'l' {
		t.Fatalf("device id = %q", profile.DeviceID)
	}
	if profile.ClientVersion != NativeClientVersion {
		t.Fatalf("client version = %d", profile.ClientVersion)
	}
	if err := profile.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []*DeviceProfile{
		{DeviceID: []byte{1}, DeviceType: "x", ClientVersion: NativeClientVersion},
		{DeviceID: bytes.Repeat([]byte{1}, 16), DeviceType: "", ClientVersion: NativeClientVersion},
		{DeviceID: bytes.Repeat([]byte{1}, 16), DeviceType: "x", ClientVersion: 0},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("invalid profile accepted: %+v", bad)
		}
	}
}

func TestQRRequestShape(t *testing.T) {
	profile, err := NewDeviceProfile("UnifiedPCLinux x86_64")
	if err != nil {
		t.Fatal(err)
	}
	request, err := QRRequest(profile, "synthetic computer")
	if err != nil {
		t.Fatal(err)
	}
	var req pb.GetLoginQRCodeRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if req.GetBaseRequest().GetClientVersion() != NativeClientVersion {
		t.Fatalf("client version = %d", req.GetBaseRequest().GetClientVersion())
	}
	random, err := pbwire.Unbuffer(req.GetRandomEncryKey())
	if err != nil {
		t.Fatal(err)
	}
	if len(random) != 16 {
		t.Fatalf("random = %d bytes", len(random))
	}
	if string(req.GetDeviceName()) != "synthetic computer" {
		t.Fatalf("name = %q", req.GetDeviceName())
	}
}

func TestPollRequestShape(t *testing.T) {
	profile, err := NewDeviceProfile("UnifiedPCLinux x86_64")
	if err != nil {
		t.Fatal(err)
	}
	identifier := []byte("synthetic identifier")
	request, err := PollRequest(profile, identifier)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.CheckLoginQRCodeRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(req.GetUuid(), identifier) {
		t.Fatalf("identifier = %q", req.GetUuid())
	}
	if req.GetTimeStamp() == 0 {
		t.Fatalf("timestamp = %d", req.GetTimeStamp())
	}
}

func TestDecodeQR(t *testing.T) {
	imageBytes := pngBytes(t, 21, 21)
	identifier := []byte("synthetic identifier")
	notifyKey := bytes.Repeat([]byte{0x42}, 32)
	response, _ := proto.Marshal(&pb.GetLoginQRCodeResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		QrCode:       pbwire.MakeBuffer(imageBytes),
		Uuid:         identifier,
		CheckTime:    proto.Uint32(7),
		NotifyKey:    pbwire.MakeBuffer(notifyKey),
	})
	qr, err := DecodeQR(response)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(qr.Image, imageBytes) || !bytes.Equal(qr.Identifier, identifier) || !bytes.Equal(qr.NotifyKey, notifyKey) {
		t.Fatal("QR fields mismatch")
	}
	if qr.Width != 21 || qr.Height != 21 {
		t.Fatalf("dimensions = %dx%d", qr.Width, qr.Height)
	}

	rejected, _ := proto.Marshal(&pb.GetLoginQRCodeResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(5)},
		QrCode:       pbwire.MakeBuffer(imageBytes),
		Uuid:         identifier,
		CheckTime:    proto.Uint32(7),
		NotifyKey:    pbwire.MakeBuffer(notifyKey),
	})
	var service *ServiceRejected
	if _, err := DecodeQR(rejected); !errors.As(err, &service) || service.Code != 5 {
		t.Fatalf("rejected error = %v", err)
	}

	badImage, _ := proto.Marshal(&pb.GetLoginQRCodeResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		QrCode:       pbwire.MakeBuffer([]byte("not a png")),
		Uuid:         identifier,
		CheckTime:    proto.Uint32(7),
		NotifyKey:    pbwire.MakeBuffer(notifyKey),
	})
	if _, err := DecodeQR(badImage); err == nil {
		t.Fatal("bad image accepted")
	}

	small := pngBytes(t, 10, 10)
	smallResponse, _ := proto.Marshal(&pb.GetLoginQRCodeResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		QrCode:       pbwire.MakeBuffer(small),
		Uuid:         identifier,
		CheckTime:    proto.Uint32(7),
		NotifyKey:    pbwire.MakeBuffer(notifyKey),
	})
	if _, err := DecodeQR(smallResponse); err == nil {
		t.Fatal("small image accepted")
	}
}

func encodePollNotify(t *testing.T, msg *pb.LoginQRCodeNotify, notifyKey []byte) []byte {
	t.Helper()
	notify, err := proto.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := nativecrypto.CBCEncrypt(notify, notifyKey)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := proto.Marshal(&pb.CheckLoginQRCodeResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		NotifyPkg: &pb.CheckLoginQRCodePkg{
			NotifyData: pbwire.MakeBuffer(ciphertext),
			Unknown_2:  proto.Uint32(0),
		},
	})
	return out
}

func TestDecodePoll(t *testing.T) {
	notifyKey := bytes.Repeat([]byte{0x24}, 16)
	credential3 := []byte("credential three")
	credential4 := []byte("credential four")
	for _, status := range []uint32{0, 1, 2} {
		msg := &pb.LoginQRCodeNotify{Status: proto.Uint32(status)}
		if status == 2 {
			msg.Username = credential3
			msg.Password = credential4
		}
		response, err := DecodePoll(encodePollNotify(t, msg, notifyKey), notifyKey)
		if err != nil {
			t.Fatal(err)
		}
		if !response.HasStatus || response.Status != status {
			t.Fatalf("status = %+v", response)
		}
		if status == 2 {
			if !bytes.Equal(response.Credential3, credential3) || !bytes.Equal(response.Credential4, credential4) {
				t.Fatal("credentials mismatch")
			}
		}
	}
}

func TestDecodePollApprovalRequiresCredentials(t *testing.T) {
	notifyKey := bytes.Repeat([]byte{0x24}, 16)
	if _, err := DecodePoll(encodePollNotify(t, &pb.LoginQRCodeNotify{Status: proto.Uint32(2)}, notifyKey), notifyKey); err == nil {
		t.Fatal("approval without credentials accepted")
	}
}

func TestDecodePollLANChallenge(t *testing.T) {
	notifyKey := bytes.Repeat([]byte{0x24}, 16)
	extRaw, _ := proto.Marshal(&pb.LoginQRCodeRiskExtension{RiskState: proto.Uint32(11)})
	response, err := DecodePoll(encodePollNotify(t, &pb.LoginQRCodeNotify{
		Status:        proto.Uint32(2),
		RiskExtension: pbwire.MakeBuffer(extRaw),
	}, notifyKey), notifyKey)
	if err != nil {
		t.Fatal(err)
	}
	if !response.LANChallenge {
		t.Fatal("LAN challenge not detected")
	}
	if response.HasStatus != true || response.Status != 2 {
		t.Fatalf("response = %+v", response)
	}
}

func TestDecodePollWithEmptyOmittedRiskExtensionBuffer(t *testing.T) {
	notifyKey := bytes.Repeat([]byte{0x24}, 16)
	response, err := DecodePoll(encodePollNotify(t, &pb.LoginQRCodeNotify{
		Status:        proto.Uint32(0),
		RiskExtension: &pb.SKBuiltinBuffer{ILen: proto.Uint32(0)},
	}, notifyKey), notifyKey)
	if err != nil {
		t.Fatalf("DecodePoll failed: %v", err)
	}
	if !response.HasStatus || response.Status != 0 || response.LANChallenge {
		t.Fatalf("response = %+v", response)
	}
}

func TestDecodePollWithoutStatus(t *testing.T) {
	outer, _ := proto.Marshal(&pb.CheckLoginQRCodeResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
	})
	response, err := DecodePoll(outer, []byte{1})
	if err != nil {
		t.Fatal(err)
	}
	if response.HasStatus {
		t.Fatalf("unexpected status: %+v", response)
	}
}

func TestManualAuthShape(t *testing.T) {
	profile, err := NewDeviceProfile("UnifiedPCLinux x86_64")
	if err != nil {
		t.Fatal(err)
	}
	inner, err := nativecrypto.GenerateP224()
	if err != nil {
		t.Fatal(err)
	}
	c3 := []byte("credential three")
	c4 := []byte("credential four")
	keyInfo := []byte("synthetic key info")
	request, err := ManualAuth(profile, "synthetic computer", c3, c4, inner.Public(), keyInfo)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.ManualAuthRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	rsa := req.GetRsaReqData()
	ecdh := rsa.GetCliPubEcdhKey()
	if ecdh.GetNid() != 713 {
		t.Fatalf("curve = %d", ecdh.GetNid())
	}
	point, err := pbwire.Unbuffer(ecdh.GetKey())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(point, inner.Public()) {
		t.Fatal("point mismatch")
	}
	if !bytes.Equal(rsa.GetUserName(), c3) || !bytes.Equal(rsa.GetPwd(), c4) {
		t.Fatal("credentials mismatch")
	}
	aes := req.GetAesReqData()
	if aes.GetBaseRequest().GetScene() != 1 {
		t.Fatalf("task = %d", aes.GetBaseRequest().GetScene())
	}
	restored, err := pbwire.Unbuffer(aes.GetBaseReqInfo().GetCliDbEncryptKey())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored, keyInfo) {
		t.Fatal("key info mismatch")
	}
	if string(aes.GetDeviceName()) != "synthetic computer" {
		t.Fatalf("name = %q", aes.GetDeviceName())
	}
	if string(aes.GetExtSpamInfo()) != "0" {
		t.Fatalf("language = %q", aes.GetExtSpamInfo())
	}
}

func TestDecodeRedirect(t *testing.T) {
	networkRaw, err := proto.Marshal(&pb.NetworkSectResp{
		NewHostList: &pb.BuiltinIPList{
			HostList: []*pb.NetworkHostItem{
				{Origin: []byte("long.weixin.qq.com"), Substitute: []byte("long2.weixin.qq.com")},
				{Origin: []byte("short.weixin.qq.com"), Substitute: []byte("short2.weixin.qq.com")},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	longHost, shortHost, err := DecodeRedirect(&pb.UnifyAuthResponse{
		NetworkSectRespRaw: networkRaw,
	})
	if err != nil {
		t.Fatal(err)
	}
	if longHost != "long2.weixin.qq.com" || shortHost != "short2.weixin.qq.com" {
		t.Fatalf("redirect = %s/%s", longHost, shortHost)
	}

	badNetworkRaw, _ := proto.Marshal(&pb.NetworkSectResp{
		NewHostList: &pb.BuiltinIPList{
			HostList: []*pb.NetworkHostItem{
				{Origin: []byte("long.weixin.qq.com"), Substitute: []byte("evil.test")},
				{Origin: []byte("short.weixin.qq.com"), Substitute: []byte("short2.weixin.qq.com")},
			},
		},
	})
	if _, _, err := DecodeRedirect(&pb.UnifyAuthResponse{NetworkSectRespRaw: badNetworkRaw}); err == nil {
		t.Fatal("invalid redirect host accepted")
	}
}

func TestPushLoginShape(t *testing.T) {
	profile, err := NewDeviceProfile("UnifiedPCLinux x86_64")
	if err != nil {
		t.Fatal(err)
	}
	token := bytes.Repeat([]byte{0x11}, 64)
	publicKey := []byte("-----BEGIN PUBLIC KEY-----\nsynthetic\n-----END PUBLIC KEY-----\n")
	request, err := PushLogin(profile, "wxid_synthetic", token, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.PushLoginURLRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if string(req.GetUsername()) != "wxid_synthetic" {
		t.Fatalf("username = %q", req.GetUsername())
	}
	if len(req.GetAutoAuthTicket()) != 32 {
		t.Fatalf("random = %d", len(req.GetAutoAuthTicket()))
	}
	random16, err := pbwire.Unbuffer(req.GetRandomEncryKey())
	if err != nil || len(random16) != 16 {
		t.Fatalf("random16 = %d, %v", len(random16), err)
	}
	if req.GetOpCode() != 3 {
		t.Fatalf("mode = %d", req.GetOpCode())
	}
	sentToken, err := pbwire.Unbuffer(req.GetAutoAuthKey())
	if err != nil || !bytes.Equal(sentToken, token) {
		t.Fatalf("token mismatch, %v", err)
	}
	sentKey, err := pbwire.Unbuffer(req.GetPubKey())
	if err != nil || !bytes.Equal(sentKey, publicKey) {
		t.Fatalf("public key mismatch, %v", err)
	}
	if req.GetUnknown_12() != 1 {
		t.Fatalf("field 12 = %d", req.GetUnknown_12())
	}
}

func TestDecodePush(t *testing.T) {
	identifier := bytes.Repeat([]byte{0x21}, 20)
	notifyKey := bytes.Repeat([]byte{0x22}, 16)
	response, _ := proto.Marshal(&pb.PushLoginURLResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		Uuid:         identifier,
		NotifyKey:    pbwire.MakeBuffer(notifyKey),
	})
	push, err := DecodePush(response)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(push.Identifier, identifier) || !bytes.Equal(push.NotifyKey, notifyKey) {
		t.Fatalf("push = %+v", push)
	}
	rejected, _ := proto.Marshal(&pb.PushLoginURLResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(7)},
		Uuid:         identifier,
		NotifyKey:    pbwire.MakeBuffer(notifyKey),
	})
	var service *ServiceRejected
	if _, err := DecodePush(rejected); !errors.As(err, &service) || service.Code != 7 {
		t.Fatalf("rejected error = %v", err)
	}
	shortID, _ := proto.Marshal(&pb.PushLoginURLResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		Uuid:         []byte{1},
		NotifyKey:    pbwire.MakeBuffer(notifyKey),
	})
	if _, err := DecodePush(shortID); err == nil {
		t.Fatal("short identifier accepted")
	}
}

func TestAutoAuthRequestShape(t *testing.T) {
	profile, err := NewDeviceProfile("UnifiedPCLinux x86_64")
	if err != nil {
		t.Fatal(err)
	}
	part1 := bytes.Repeat([]byte{0x31}, 32)
	part2 := bytes.Repeat([]byte{0x32}, 16)
	token, _ := proto.Marshal(&pb.AutoAuthKeyToken{
		Part1: pbwire.MakeBuffer(part1),
		Part2: pbwire.MakeBuffer(part2),
	})
	keyInfo := []byte("key-info")
	point := bytes.Repeat([]byte{0x41}, 57)
	point[0] = 4
	request, err := AutoAuthRequest(profile, 12345, token, keyInfo, "go-wechaty", point)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.AutoAuthRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	rsa := req.GetRsaReqData()
	gotPart1, err := pbwire.Unbuffer(rsa.GetAesEncryptKey())
	if err != nil || !bytes.Equal(gotPart1, part1) {
		t.Fatalf("part1 mismatch, %v", err)
	}
	ecdh := rsa.GetCliPubEcdhKey()
	if ecdh.GetNid() != 713 {
		t.Fatalf("curve = %d", ecdh.GetNid())
	}
	gotPoint, err := pbwire.Unbuffer(ecdh.GetKey())
	if err != nil || !bytes.Equal(gotPoint, point) {
		t.Fatalf("point mismatch, %v", err)
	}
	aes := req.GetAesReqData()
	if aes.GetBaseRequest().GetUin() != 12345 {
		t.Fatalf("uin = %d", aes.GetBaseRequest().GetUin())
	}
	if aes.GetBaseRequest().GetScene() != 12 {
		t.Fatalf("task = %d", aes.GetBaseRequest().GetScene())
	}
	gotToken, err := pbwire.Unbuffer(aes.GetAutoAuthKey())
	if err != nil || !bytes.Equal(gotToken, token) {
		t.Fatalf("token mismatch, %v", err)
	}
	gotKeyInfo, err := pbwire.Unbuffer(aes.GetBaseReqInfo().GetCliDbEncryptKey())
	if err != nil || !bytes.Equal(gotKeyInfo, keyInfo) {
		t.Fatalf("key info mismatch, %v", err)
	}
	if string(aes.GetDeviceName()) != "go-wechaty" {
		t.Fatalf("computer = %q", aes.GetDeviceName())
	}
}
