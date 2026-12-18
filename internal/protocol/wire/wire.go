// Package wire implements the numbered protobuf messages used by the native
// login exchange.
package wire

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/mmtls"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/nativecrypto"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

// NativeClientVersion is the supported native client build.
const NativeClientVersion int32 = -227271398

// DeviceProfile is the native device identity used for login.
type DeviceProfile struct {
	DeviceID      []byte
	DeviceType    string
	ClientVersion int32
}

// NewDeviceProfile generates a device ID and validates the profile.
func NewDeviceProfile(deviceType string) (*DeviceProfile, error) {
	raw, err := nativecrypto.RandomBytes(16)
	if err != nil {
		return nil, err
	}
	id := []byte("l" + hex.EncodeToString(raw))[:16]
	p := &DeviceProfile{
		DeviceID:      append([]byte(nil), id...),
		DeviceType:    deviceType,
		ClientVersion: NativeClientVersion,
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return p, nil
}

// Validate checks the device profile bounds.
func (p *DeviceProfile) Validate() error {
	if p == nil || len(p.DeviceID) != 16 || p.DeviceType == "" || len(p.DeviceType) > 1024 || containsNUL(p.DeviceType) {
		return errors.New("invalid native device profile")
	}
	if p.ClientVersion != NativeClientVersion {
		return errors.New("unsupported native client version")
	}
	return nil
}

func containsNUL(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return true
		}
	}
	return false
}

func text(value string, max int, empty bool) ([]byte, error) {
	if (!empty && value == "") || containsNUL(value) || len(value) > max {
		return nil, errors.New("invalid text input")
	}
	return []byte(value), nil
}

func baseRequestPB(profile *DeviceProfile, uin, task uint32) (*pb.BaseRequest, error) {
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	deviceType, err := text(profile.DeviceType, 1024, false)
	if err != nil {
		return nil, err
	}
	return &pb.BaseRequest{
		SessionKey:    []byte{0},
		Uin:           proto.Uint32(uin),
		DeviceId:      pbwire.NonNilBytes(profile.DeviceID),
		ClientVersion: proto.Int32(profile.ClientVersion),
		DeviceType:    pbwire.NonNilBytes(deviceType),
		Scene:         proto.Uint32(task),
	}, nil
}

// BaseRequest builds the common native request prefix.
func BaseRequest(profile *DeviceProfile, uin uint32, task uint32) ([]byte, error) {
	req, err := baseRequestPB(profile, uin, task)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(req, 0)
}

// QRRequest builds CGI 502 getloginqrcode.
func QRRequest(profile *DeviceProfile, computerName string) ([]byte, error) {
	base, err := baseRequestPB(profile, 0, 0)
	if err != nil {
		return nil, err
	}
	random16, err := nativecrypto.RandomBytes(16)
	if err != nil {
		return nil, err
	}
	name, err := text(computerName, 255, false)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.GetLoginQRCodeRequest{
		BaseRequest:    base,
		RandomEncryKey: pbwire.MakeBuffer(random16),
		OpCode:         proto.Uint32(0),
		DeviceName:     pbwire.NonNilBytes(name),
	}, 0)
}

// PollRequest builds CGI 503 checkloginqrcode.
func PollRequest(profile *DeviceProfile, identifier []byte) ([]byte, error) {
	if len(identifier) == 0 || len(identifier) > 4096 {
		return nil, errors.New("invalid login identifier")
	}
	base, err := baseRequestPB(profile, 0, 0)
	if err != nil {
		return nil, err
	}
	random16, err := nativecrypto.RandomBytes(16)
	if err != nil {
		return nil, err
	}
	timestamp := uint32((uint64(time.Now().UnixMilli()) & 0xffffffff) / 1000)
	return pbwire.MarshalBounded(&pb.CheckLoginQRCodeRequest{
		BaseRequest:    base,
		RandomEncryKey: pbwire.MakeBuffer(random16),
		Uuid:           pbwire.NonNilBytes(identifier),
		TimeStamp:      proto.Uint32(timestamp),
		OpCode:         proto.Uint32(0),
	}, 0)
}

// QRResponse is a decoded CGI 502 response.
type QRResponse struct {
	Image      []byte
	Identifier []byte
	NotifyKey  []byte
	Width      uint32
	Height     uint32
}

// ServiceRejected is a verified non-zero native service code.
type ServiceRejected struct {
	Service string
	Code    int32
}

func (e *ServiceRejected) Error() string {
	return fmt.Sprintf("native service %s rejected with code %d", e.Service, e.Code)
}

func checkCode(service string, code int32) error {
	if code != 0 {
		return &ServiceRejected{Service: service, Code: code}
	}
	return nil
}

// DecodeQR parses and validates a CGI 502 response.
func DecodeQR(input []byte) (QRResponse, error) {
	var msg pb.GetLoginQRCodeResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return QRResponse{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return QRResponse{}, err
	}
	if err := checkCode("qr_login", code); err != nil {
		return QRResponse{}, err
	}
	image, err := pbwire.Unbuffer(msg.GetQrCode())
	if err != nil {
		return QRResponse{}, err
	}
	if msg.Uuid == nil {
		return QRResponse{}, errors.New("missing QR identifier")
	}
	if msg.CheckTime == nil {
		return QRResponse{}, errors.New("missing QR check time")
	}
	notifyKey, err := pbwire.Unbuffer(msg.GetNotifyKey())
	if err != nil {
		return QRResponse{}, err
	}
	identifier := msg.Uuid
	if len(identifier) == 0 || len(identifier) > 4096 || len(notifyKey) == 0 || len(notifyKey) > 1024 {
		return QRResponse{}, errors.New("invalid QR state")
	}
	if len(image) < 33 || string(image[:8]) != "\x89PNG\r\n\x1a\n" || string(image[12:16]) != "IHDR" {
		return QRResponse{}, errors.New("invalid QR image")
	}
	width := binary.BigEndian.Uint32(image[16:20])
	height := binary.BigEndian.Uint32(image[20:24])
	if width < 21 || width > 4096 || height < 21 || height > 4096 {
		return QRResponse{}, errors.New("QR image dimensions invalid")
	}
	return QRResponse{
		Image:      image,
		Identifier: append([]byte(nil), identifier...),
		NotifyKey:  notifyKey,
		Width:      width,
		Height:     height,
	}, nil
}

// PollResponse is a decoded CGI 503 notification.
type PollResponse struct {
	HasStatus    bool
	Status       uint32
	Credential3  []byte
	Credential4  []byte
	LANChallenge bool
}

// DecodePoll parses and decrypts a CGI 503 response.
func DecodePoll(input, notifyKey []byte) (PollResponse, error) {
	var msg pb.CheckLoginQRCodeResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return PollResponse{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return PollResponse{}, err
	}
	if err := checkCode("login_poll", code); err != nil {
		return PollResponse{}, err
	}
	pkg := msg.GetNotifyPkg()
	if pkg == nil {
		return PollResponse{}, nil
	}
	ciphertext, err := pbwire.Unbuffer(pkg.GetNotifyData())
	if err != nil {
		return PollResponse{}, err
	}
	if pkg.Unknown_2 == nil {
		return PollResponse{}, errors.New("missing login poll tag")
	}
	plain, err := nativecrypto.CBCDecrypt(ciphertext, notifyKey)
	if err != nil {
		return PollResponse{}, err
	}
	var notify pb.LoginQRCodeNotify
	if err := pbwire.UnmarshalBounded(plain, 0, &notify); err != nil {
		return PollResponse{}, err
	}
	lan := false
	if riskBuf := notify.GetRiskExtension(); riskBuf != nil {
		riskRaw, err := pbwire.MarshalBounded(riskBuf, 0)
		if err != nil || len(riskRaw) > 4096 {
			return PollResponse{}, errors.New("login risk extension too large")
		}
		extensionRaw, err := pbwire.Unbuffer(riskBuf)
		if err != nil {
			return PollResponse{}, err
		}
		var extension pb.LoginQRCodeRiskExtension
		if err := pbwire.UnmarshalBounded(extensionRaw, 0, &extension); err != nil {
			return PollResponse{}, err
		}
		if extension.RiskState != nil {
			lan = *extension.RiskState == 11
		}
	}
	if notify.Status == nil {
		return PollResponse{}, errors.New("missing login poll status")
	}
	status := *notify.Status
	credential3 := append([]byte(nil), notify.GetUsername()...)
	credential4 := append([]byte(nil), notify.GetPassword()...)
	if status == 2 && !lan {
		if len(credential3) == 0 || len(credential3) > 65536 || len(credential4) == 0 || len(credential4) > 65536 {
			return PollResponse{}, errors.New("approved login lacks credentials")
		}
	}
	return PollResponse{
		HasStatus:    true,
		Status:       uint32(status),
		Credential3:  append([]byte(nil), credential3...),
		Credential4:  append([]byte(nil), credential4...),
		LANChallenge: lan,
	}, nil
}

// PushResponse is a decoded CGI 654 saved-device login response.
type PushResponse struct {
	Identifier []byte
	NotifyKey  []byte
}

// PushLogin builds CGI 654 pushloginurl for a saved device.
func PushLogin(profile *DeviceProfile, username string, token, publicKey []byte) ([]byte, error) {
	if len(token) == 0 || len(token) > 1024*1024 || len(publicKey) == 0 || len(publicKey) > 1024*1024 {
		return nil, errors.New("invalid saved-device credentials")
	}
	base, err := baseRequestPB(profile, 0, 0)
	if err != nil {
		return nil, err
	}
	name, err := text(username, 128, false)
	if err != nil {
		return nil, err
	}
	random32, err := nativecrypto.RandomBytes(32)
	if err != nil {
		return nil, err
	}
	random16, err := nativecrypto.RandomBytes(16)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.PushLoginURLRequest{
		BaseRequest:    base,
		Username:       pbwire.NonNilBytes(name),
		AutoAuthTicket: pbwire.NonNilBytes(random32),
		RandomEncryKey: pbwire.MakeBuffer(random16),
		OpCode:         proto.Uint32(3),
		AutoAuthKey:    pbwire.MakeBuffer(token),
		PubKey:         pbwire.MakeBuffer(publicKey),
		Unknown_12:     proto.Uint32(1),
		Language:       []byte("en"),
		Unknown_14:     proto.Uint32(0),
		Unknown_15:     proto.Uint32(0),
	}, 0)
}

// DecodePush parses and validates a CGI 654 response.
func DecodePush(input []byte) (PushResponse, error) {
	var msg pb.PushLoginURLResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return PushResponse{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return PushResponse{}, err
	}
	if err := checkCode("saved_device_login", code); err != nil {
		return PushResponse{}, err
	}
	if msg.Uuid == nil {
		return PushResponse{}, errors.New("missing push identifier")
	}
	identifier := msg.Uuid
	notifyKey, err := pbwire.Unbuffer(msg.GetNotifyKey())
	if err != nil {
		return PushResponse{}, err
	}
	if len(identifier) != 20 || len(notifyKey) != 16 {
		return PushResponse{}, errors.New("unsupported saved-device login state")
	}
	return PushResponse{
		Identifier: append([]byte(nil), identifier...),
		NotifyKey:  append([]byte(nil), notifyKey...),
	}, nil
}

// AutoAuthRequest builds CGI 763 secautoauth for saved credentials.
func AutoAuthRequest(profile *DeviceProfile, uin uint32, autoAuthKey, keyInfo []byte, computerName string, point []byte) ([]byte, error) {
	if len(point) != 57 || point[0] != 4 {
		return nil, errors.New("invalid P224 point")
	}
	var token pb.AutoAuthKeyToken
	if err := pbwire.UnmarshalBounded(autoAuthKey, 0, &token); err != nil {
		return nil, err
	}
	part1, err := pbwire.Unbuffer(token.GetPart1())
	if err != nil {
		return nil, err
	}
	part2, err := pbwire.Unbuffer(token.GetPart2())
	if err != nil {
		return nil, err
	}
	if len(part1) != 32 || len(part2) == 0 {
		return nil, errors.New("unsupported saved auto-auth token")
	}
	baseAuth := &pb.BaseAuthReqInfo{
		WtLoginReqBuff: &pb.WTLoginImgReqInfo{
			ImgSid: pbwire.MakeBuffer([]byte{0}),
		},
	}
	if len(keyInfo) != 0 {
		baseAuth.CliDbEncryptKey = pbwire.MakeBuffer(keyInfo)
	}
	base, err := baseRequestPB(profile, uin, 12)
	if err != nil {
		return nil, err
	}
	name, err := text(computerName, 255, true)
	if err != nil {
		return nil, err
	}
	deviceType, err := text(profile.DeviceType, 1024, false)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.AutoAuthRequest{
		RsaReqData: &pb.AutoAuthRsaReqData{
			AesEncryptKey: pbwire.MakeBuffer(part1),
			CliPubEcdhKey: &pb.AuthECDHKey{
				Nid: proto.Int32(713),
				Key: pbwire.MakeBuffer(point),
			},
		},
		AesReqData: &pb.AutoAuthAesReqData{
			BaseRequest: base,
			BaseReqInfo: baseAuth,
			AutoAuthKey: pbwire.MakeBuffer(autoAuthKey),
			SeqId:       proto.Uint32(0),
			DeviceName:  pbwire.NonNilBytes(name),
			DeviceType:  pbwire.NonNilBytes(deviceType),
			Language:    []byte("en"),
			TimeZone:    []byte{},
			Ostype:      pbwire.NonNilBytes(deviceType),
		},
	}, 0)
}

// ManualAuth builds CGI 252 secmanualauth.
func ManualAuth(profile *DeviceProfile, computerName string, c3, c4, point, keyInfo []byte) ([]byte, error) {
	if len(c3) == 0 || len(c4) == 0 || len(c3) > 65536 || len(c4) > 65536 ||
		len(point) != 57 || point[0] != 4 || len(keyInfo) > 1024*1024 {
		return nil, errors.New("invalid manual auth inputs")
	}
	random16, err := nativecrypto.RandomBytes(16)
	if err != nil {
		return nil, err
	}
	baseAuth := &pb.BaseAuthReqInfo{
		WtLoginReqBuff: &pb.WTLoginImgReqInfo{
			Ksid:   []byte{},
			ImgSid: pbwire.MakeBuffer([]byte{0}),
		},
	}
	if len(keyInfo) != 0 {
		baseAuth.CliDbEncryptKey = pbwire.MakeBuffer(keyInfo)
	}
	baseRequest, err := baseRequestPB(profile, 0, 1)
	if err != nil {
		return nil, err
	}
	name, err := text(computerName, 255, false)
	if err != nil {
		return nil, err
	}
	deviceType, err := text(profile.DeviceType, 1024, false)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.ManualAuthRequest{
		RsaReqData: &pb.ManualAuthRsaReqData{
			RandomEncryKey: pbwire.MakeBuffer(random16),
			CliPubEcdhKey: &pb.AuthECDHKey{
				Nid: proto.Int32(713),
				Key: pbwire.MakeBuffer(point),
			},
			UserName: pbwire.NonNilBytes(c3),
			Pwd:      pbwire.NonNilBytes(c4),
			Pwd2:     []byte{},
		},
		AesReqData: &pb.ManualAuthAesReqData{
			BaseRequest:  baseRequest,
			BaseReqInfo:  baseAuth,
			InputType:    proto.Uint32(0),
			DeviceName:   pbwire.NonNilBytes(name),
			DeviceType:   pbwire.NonNilBytes(deviceType),
			ChannelId:    []byte{},
			TimeStamp:    proto.Int32(1000),
			ExtSpamInfo:  []byte("0"),
			BuiltinIpSeq: proto.Uint32(2),
		},
	}, 0)
}

// DecodeRedirect extracts the long and short host mapping from a -301 auth response.
func DecodeRedirect(resp *pb.UnifyAuthResponse) (longHost, shortHost string, err error) {
	if resp == nil || resp.NetworkSectRespRaw == nil {
		return "", "", errors.New("missing redirect network section")
	}
	var network pb.NetworkSectResp
	if err := pbwire.UnmarshalBounded(resp.NetworkSectRespRaw, 0, &network); err != nil {
		return "", "", err
	}
	if network.NewHostList == nil {
		return "", "", errors.New("missing redirect host list")
	}
	hosts := network.NewHostList.GetHostList()
	target := func(source []byte) (string, error) {
		var out string
		for _, item := range hosts {
			if item.Origin == nil {
				return "", errors.New("missing redirect source")
			}
			if string(item.Origin) != string(source) {
				continue
			}
			if out != "" {
				return "", errors.New("ambiguous redirect")
			}
			if item.Substitute == nil {
				return "", errors.New("missing redirect substitute")
			}
			name := string(item.Substitute)
			if err := mmtls.ValidateHost(name); err != nil {
				return "", err
			}
			out = name
		}
		if out == "" {
			return "", errors.New("missing redirect mapping")
		}
		return out, nil
	}
	longHost, err = target([]byte("long.weixin.qq.com"))
	if err != nil {
		return "", "", err
	}
	shortHost, err = target([]byte("short.weixin.qq.com"))
	if err != nil {
		return "", "", err
	}
	return longHost, shortHost, nil
}

// UnixTime returns the current Unix time as the native u32 timestamp.
func UnixTime() uint32 {
	return uint32(time.Now().Unix())
}
