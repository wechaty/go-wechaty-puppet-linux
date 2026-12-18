package wire

import (
	"errors"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

func cdnTestReply(t *testing.T, uin uint32, ip string) []byte {
	t.Helper()
	raw, _ := proto.Marshal(&pb.GetCDNDnsResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		DnsInfo: &pb.CDNDnsInfo{
			Ver:         proto.Uint32(7),
			Uin:         proto.Uint32(uin),
			AuthKey:     pbwire.MakeBuffer([]byte("auth-key")),
			FrontIpList: []*pb.CDNServerEntry{{Ip: []byte(ip)}},
		},
	})
	return raw
}

func TestCDNConfig(t *testing.T) {
	version := NativeClientVersion
	profile := &DeviceProfile{
		DeviceID:      []byte("0123456789abcdef"),
		DeviceType:    "UnifiedPCLinux x86_64",
		ClientVersion: version,
	}
	request, err := CDNConfigRequest(profile, 42)
	if err != nil {
		t.Fatal(err)
	}
	var req pb.GetCDNDnsRequest
	if err := pbwire.UnmarshalBounded(request, 0, &req); err != nil {
		t.Fatal(err)
	}
	if req.GetBaseRequest() == nil {
		t.Fatal("missing base request")
	}
	config, err := DecodeCDNConfig(cdnTestReply(t, 42, "1.2.3.4"), 42, NativeClientVersion, profile.DeviceType)
	if err != nil {
		t.Fatal(err)
	}
	if config.Version != 7 || config.UIN != 42 || string(config.AuthKey) != "auth-key" ||
		len(config.ServerIPs) != 1 || config.ServerIPs[0] != "1.2.3.4" ||
		config.ClientVersion != uint32(version) ||
		config.ClientOSType != profile.DeviceType {
		t.Fatalf("config = %+v", config)
	}

	if _, err := DecodeCDNConfig(cdnTestReply(t, 43, "1.2.3.4"), 42, NativeClientVersion, profile.DeviceType); err == nil {
		t.Fatal("account mismatch accepted")
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "0.0.0.0"} {
		if _, err := DecodeCDNConfig(cdnTestReply(t, 42, ip), 42, NativeClientVersion, profile.DeviceType); err == nil {
			t.Fatalf("private endpoint %s accepted", ip)
		}
	}
	rejRaw, _ := proto.Marshal(&pb.GetCDNDnsResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(5)},
		DnsInfo:      &pb.CDNDnsInfo{},
	})
	_, err = DecodeCDNConfig(rejRaw, 42, NativeClientVersion, profile.DeviceType)
	var rejected *ServiceRejected
	if !errors.As(err, &rejected) || rejected.Code != 5 {
		t.Fatalf("rejection = %v", err)
	}
	emptyAuthRaw, _ := proto.Marshal(&pb.GetCDNDnsResponse{
		BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
		DnsInfo: &pb.CDNDnsInfo{
			Ver:         proto.Uint32(7),
			Uin:         proto.Uint32(42),
			AuthKey:     pbwire.MakeBuffer(nil),
			FrontIpList: []*pb.CDNServerEntry{{Ip: []byte("1.2.3.4")}},
		},
	})
	if _, err := DecodeCDNConfig(emptyAuthRaw, 42, NativeClientVersion, profile.DeviceType); err == nil {
		t.Fatal("empty auth key accepted")
	}
}
