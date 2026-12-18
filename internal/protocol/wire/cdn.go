package wire

import (
	"encoding/binary"
	"errors"
	"net"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
)

// CDNLocation holds the routing location fields returned by CGI 379 safe CDN tables.
type CDNLocation struct {
	Province uint32
	City     uint32
	ISP      uint32
}

// CDNConfig is one validated native CDN bootstrap reply. AuthKey is secret.
type CDNConfig struct {
	Version       uint32
	UIN           uint32
	ClientVersion uint32
	ClientOSType  string
	AuthKey       []byte
	ServerIPs     []string
	FrontID       uint32
	Location      *CDNLocation
}

// LargeCDNRoute selects which safe C2C routing predicate to match in CGI 379.
type LargeCDNRoute uint8

const (
	// LargeCDNUpload matches large-file upload routing (biz=1, app=1, filetype=7, op=1).
	LargeCDNUpload LargeCDNRoute = iota + 1
	// LargeCDNDownload matches large-file download routing (biz=1, app=1, filetype=7, op=2).
	LargeCDNDownload
	// LargeCDNVideoDownload matches large-video download routing (biz=1, app=1, filetype=4, op=2).
	LargeCDNVideoDownload
)

// CDNConfigRequest builds the CGI 379 getcdndns request.
func CDNConfigRequest(profile *DeviceProfile, uin uint32) ([]byte, error) {
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.GetCDNDnsRequest{BaseRequest: base}, 0)
}

// DecodeCDNConfig validates one CGI 379 reply against the account identity.
func DecodeCDNConfig(input []byte, accountUIN uint32, clientVersion int32, clientOSType string) (CDNConfig, error) {
	if len(input) > 512*1024 {
		return CDNConfig{}, errors.New("CDN bootstrap too large")
	}
	var msg pb.GetCDNDnsResponse
	if err := pbwire.UnmarshalBounded(input, 512*1024, &msg); err != nil {
		return CDNConfig{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return CDNConfig{}, err
	}
	if err := checkCode("cdn_bootstrap", code); err != nil {
		return CDNConfig{}, err
	}
	group := msg.GetDnsInfo()
	if group == nil {
		return CDNConfig{}, errors.New("missing CDN dns info")
	}
	if group.Ver == nil {
		return CDNConfig{}, errors.New("invalid CDN number")
	}
	version := *group.Ver
	if group.Uin == nil || *group.Uin != accountUIN {
		return CDNConfig{}, errors.New("CDN account identity mismatch")
	}
	authKey, err := pbwire.Unbuffer(group.GetAuthKey())
	if err != nil || len(authKey) == 0 || len(authKey) > 65536 {
		return CDNConfig{}, errors.New("invalid CDN auth key")
	}
	var serverIPs []string
	for _, record := range group.GetFrontIpList() {
		if record.Ip == nil {
			return CDNConfig{}, errors.New("invalid CDN endpoint")
		}
		ip := net.ParseIP(string(record.Ip))
		if ip == nil || ip.To4() == nil || !cdnPublicIPv4(ip.To4()) {
			return CDNConfig{}, errors.New("CDN endpoint is not public IPv4")
		}
		serverIPs = append(serverIPs, ip.String())
	}
	if len(serverIPs) == 0 || len(serverIPs) > 32 ||
		clientOSType == "" || len(clientOSType) > 1024 {
		return CDNConfig{}, errors.New("invalid CDN config")
	}
	return CDNConfig{
		Version:       version,
		UIN:           accountUIN,
		ClientVersion: uint32(clientVersion),
		ClientOSType:  clientOSType,
		AuthKey:       append([]byte(nil), authKey...),
		ServerIPs:     serverIPs,
	}, nil
}

// DecodeLargeCDNConfig decodes the safe C2C routing table (field 6 + field 7)
// from an authenticated CGI 379 reply, matching upstream large_cdn_config.rs.
func DecodeLargeCDNConfig(input []byte, accountUIN uint32, clientVersion int32, clientOSType string, route LargeCDNRoute) (CDNConfig, error) {
	normal, err := DecodeCDNConfig(input, accountUIN, clientVersion, clientOSType)
	if err != nil {
		return CDNConfig{}, err
	}
	var response pb.GetCDNDnsResponse
	if err := pbwire.UnmarshalBounded(input, 512*1024, &response); err != nil {
		return CDNConfig{}, err
	}
	safe := response.GetSafeDnsInfo()
	if safe == nil || safe.Ver == nil || safe.Uin == nil {
		return CDNConfig{}, errors.New("invalid safe CDN identity")
	}
	version := uint32(*safe.Ver)
	safeUIN := uint32(*safe.Uin)
	if safeUIN == 0 || version != normal.Version {
		return CDNConfig{}, errors.New("invalid safe CDN identity")
	}
	safeAuth, err := pbwire.Unbuffer(safe.GetAuthKey())
	if err != nil || len(safeAuth) == 0 || len(safeAuth) > 65536 {
		return CDNConfig{}, errors.New("invalid safe CDN auth key")
	}

	var wantFileType, wantOp uint32
	switch route {
	case LargeCDNUpload:
		wantFileType, wantOp = 7, 1
	case LargeCDNDownload:
		wantFileType, wantOp = 7, 2
	case LargeCDNVideoDownload:
		wantFileType, wantOp = 4, 2
	default:
		return CDNConfig{}, errors.New("invalid large CDN route")
	}

	tableRaw, err := pbwire.Unbuffer(response.GetRouteTableBuf())
	if err != nil || len(tableRaw) > 256*1024 {
		return CDNConfig{}, errors.New("CDN routing table too large")
	}
	var table pb.CdnRouteTable
	if err := pbwire.UnmarshalBounded(tableRaw, 256*1024, &table); err != nil {
		return CDNConfig{}, err
	}
	if table.Ver == nil || table.Uin == nil || uint32(*table.Ver) != version || uint32(*table.Uin) != safeUIN {
		return CDNConfig{}, errors.New("CDN routing identity mismatch")
	}
	var hasSelected bool
	var bestSeq int32
	var bestProID uint32
	var ambiguous bool
	rules := table.GetRules()
	if len(rules) > 512 {
		return CDNConfig{}, errors.New("invalid CDN routing rule")
	}
	for _, rule := range rules {
		if len(rule.ProtoReflect().GetUnknown()) != 0 {
			return CDNConfig{}, errors.New("unsupported CDN routing predicate")
		}
		if rule.RuleSeq == nil || rule.BizType == nil || rule.AppType == nil ||
			rule.FileType == nil || rule.OpType == nil || rule.ProId == nil || *rule.ProId == 0 {
			return CDNConfig{}, errors.New("invalid CDN routing target")
		}
		biz := uint32(*rule.BizType)
		app := uint32(*rule.AppType)
		fileType := uint32(*rule.FileType)
		op := uint32(*rule.OpType)
		proID := uint32(*rule.ProId)
		if (biz != 0 && biz != 1) || (app != 0 && app != 1) ||
			(fileType != 0 && fileType != wantFileType) || (op != 0 && op != wantOp) {
			continue
		}
		seq := *rule.RuleSeq
		if !hasSelected || seq < bestSeq {
			hasSelected = true
			bestSeq = seq
			bestProID = proID
			ambiguous = false
		} else if seq == bestSeq {
			ambiguous = true
		}
	}
	if !hasSelected {
		return CDNConfig{}, errors.New("no large-file CDN route")
	}
	if ambiguous {
		return CDNConfig{}, errors.New("ambiguous CDN routing priority")
	}

	loc := CDNLocation{
		Province: uint32(table.GetProvince()),
		City:     uint32(table.GetCity()),
		ISP:      uint32(table.GetIsp()),
	}

	seenIDs := make(map[uint32]bool)
	configs := table.GetConfigs()
	if len(configs) > 64 {
		return CDNConfig{}, errors.New("invalid CDN config entry")
	}
	for _, cfg := range configs {
		if cfg.ProId == nil {
			return CDNConfig{}, errors.New("invalid CDN number")
		}
		id := uint32(*cfg.ProId)
		if id == 0 || seenIDs[id] {
			return CDNConfig{}, errors.New("ambiguous CDN config ID")
		}
		seenIDs[id] = true
		if id != bestProID {
			continue
		}
		if cfg.FrontId == nil || uint32(*cfg.FrontId) == 0 {
			return CDNConfig{}, errors.New("missing CDN front ID")
		}
		frontID := uint32(*cfg.FrontId)
		authKey := cfg.AuthKey
		if len(authKey) == 0 || len(authKey) > 65536 {
			return CDNConfig{}, errors.New("invalid CDN route auth key")
		}
		rawIPs := cfg.GetFrontIpList()
		if len(rawIPs) > 32 {
			return CDNConfig{}, errors.New("invalid CDN endpoint")
		}
		var ips []string
		seenIP := make(map[string]bool)
		for _, rawIP := range rawIPs {
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], uint32(rawIP))
			ip := net.IPv4(b[0], b[1], b[2], b[3])
			if !cdnPublicIPv4(ip) {
				return CDNConfig{}, errors.New("CDN endpoint is not public IPv4")
			}
			s := ip.String()
			if seenIP[s] {
				return CDNConfig{}, errors.New("duplicate CDN endpoint")
			}
			seenIP[s] = true
			ips = append(ips, s)
		}
		if len(ips) == 0 {
			return CDNConfig{}, errors.New("missing CDN endpoints")
		}
		ports := cfg.GetPorts()
		if len(ports) > 16 {
			return CDNConfig{}, errors.New("invalid CDN ports")
		}
		has443 := false
		for _, p := range ports {
			if p < 1 || p > 65535 {
				return CDNConfig{}, errors.New("invalid CDN port")
			}
			if p == 443 {
				has443 = true
			}
		}
		if !has443 {
			return CDNConfig{}, errors.New("CDN route does not advertise port 443")
		}
		return CDNConfig{
			Version:       version,
			UIN:           safeUIN,
			ClientVersion: uint32(clientVersion),
			ClientOSType:  clientOSType,
			AuthKey:       append([]byte(nil), authKey...),
			ServerIPs:     ips,
			FrontID:       frontID,
			Location:      &loc,
		}, nil
	}
	return CDNConfig{}, errors.New("CDN routing target is missing")
}

func cdnPublicIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	a, b, c := v4[0], v4[1], v4[2]
	nonPublic := a == 0 ||
		a == 10 ||
		a == 127 ||
		a >= 224 ||
		(a == 100 && b >= 64 && b <= 127) ||
		(a == 169 && b == 254) ||
		(a == 172 && b >= 16 && b <= 31) ||
		(a == 192 && (b == 0 || b == 168 || (b == 2 && c == 0) || (b == 88 && c == 99))) ||
		(a == 198 && (b == 18 || b == 19 || (b == 51 && c == 100))) ||
		(a == 203 && b == 0 && c == 113)
	return !nonPublic
}
