package wire

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

const (
	maxGroupQRImageBytes  = 2 * 1024 * 1024
	maxLabelEntries       = 4096
	maxLabelNameBytes     = 1024
	maxLabelNameUTF16     = 36
	maxLabelIDListBytes   = 64 * 1024
	newContactLabelID     = math.MaxUint32
	maxForwardAppMsgBytes = 512 * 1024
)

// RoomQRCode is one decoded CGI 168 getqrcode reply (image bytes and/or URL).
type RoomQRCode struct {
	Image []byte
	URL   string
}

// RoomQRCodeRequest builds CGI 168 /cgi-bin/micromsg-bin/getqrcode matching
// upstream group_detail.rs:group_qr_code_request.
func RoomQRCodeRequest(profile *DeviceProfile, uin uint32, roomID string) ([]byte, error) {
	if err := validGroupIdentity(roomID); err != nil {
		return nil, err
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.RoomQRCodeRequest{
		BaseRequest: base,
		UserName:    pbwire.MakeSKString(roomID),
		Style:       proto.Uint32(994),
		OpCode:      proto.Uint32(0),
	}, 0)
}

// DecodeRoomQRCode decodes a CGI 168 getqrcode reply (field 2 image, field 9 URL).
func DecodeRoomQRCode(input []byte) (RoomQRCode, error) {
	var msg pb.RoomQRCodeResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return RoomQRCode{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return RoomQRCode{}, err
	}
	if err := checkCode("group_qr_code", code); err != nil {
		return RoomQRCode{}, err
	}
	var img []byte
	if msg.Qrcode != nil {
		img, err = pbwire.Unbuffer(msg.Qrcode)
		if err != nil {
			return RoomQRCode{}, err
		}
	}
	if len(img) > maxGroupQRImageBytes {
		return RoomQRCode{}, errors.New("group_qr_code_unavailable")
	}
	urlStr := ""
	if msg.RevokeQrcodeUrl != nil {
		if !utf8.Valid(msg.RevokeQrcodeUrl) {
			return RoomQRCode{}, errors.New("invalid group qr url")
		}
		urlStr = string(msg.RevokeQrcodeUrl)
	}
	if len(img) == 0 && urlStr == "" {
		return RoomQRCode{}, errors.New("group_qr_code_unavailable")
	}
	return RoomQRCode{Image: img, URL: urlStr}, nil
}

// ContactCardProfile holds contact card metadata extracted from a ModContact record.
type ContactCardProfile struct {
	Username             string
	Nickname             string
	BigHeadURL           string
	SmallHeadURL         string
	Sex                  uint32
	AntispamTicket       string
	FullPY               string
	ShortPY              string
	Alias                string
	ImageStatus          uint32
	Scene                uint32
	Province             string
	City                 string
	Signature            string
	CertFlag             uint32
	CertInfo             string
	BrandIconURL         string
	BrandHomeURL         string
	BrandSubscriptConfig string
	BrandFlags           string
	RegionCode           string
	BizNameCardInfo      string
}

// DecodeContactCardProfile extracts contact-card fields from a raw ModContact
// protobuf message matching upstream contact_card.rs.
func DecodeContactCardProfile(rawModContact []byte) (ContactCardProfile, error) {
	if len(rawModContact) == 0 || len(rawModContact) > 16<<20 {
		return ContactCardProfile{}, errors.New("invalid ModContact size")
	}
	var mod pb.ModContact
	if err := pbwire.UnmarshalBounded(rawModContact, 0, &mod); err != nil {
		return ContactCardProfile{}, err
	}
	username, err := skStringField(mod.GetUserName())
	if err != nil || username == "" || len(username) > 256 || hasControlOrSpace(username) {
		return ContactCardProfile{}, errors.New("invalid contact card username")
	}
	nickname, _ := skStringField(mod.GetNickName())
	shortPY, _ := skStringField(mod.GetPyInitial())
	fullPY, _ := skStringField(mod.GetQuanPin())
	sex := mod.GetSex()
	imgFlag := mod.GetImgFlag()
	province := cleanCardText(optBytesStr(mod.Province), 256, false)
	city := cleanCardText(optBytesStr(mod.City), 256, false)
	sig := cleanCardText(optBytesStr(mod.Signature), 4096, true)
	hasHD := mod.GetHasHdHeadImg()
	certFlag := mod.GetVerifyFlag()
	certInfo := cleanCardText(optBytesStr(mod.VerifyInfo), 4096, true)
	alias := cleanCardText(optBytesStr(mod.Alias), 256, false)
	country := cleanCardText(optBytesStr(mod.Country), 128, false)
	bigHead := cleanCardText(optBytesStr(mod.BigHeadImgUrl), 4096, false)
	smallHead := cleanCardText(optBytesStr(mod.SmallHeadImgUrl), 4096, false)

	brandFlags := ""
	brandIcon := ""
	if custom := mod.GetCustomizedInfo(); custom != nil {
		if fl := custom.GetBrandFlag(); fl > 0 {
			brandFlags = strconv.FormatUint(uint64(fl), 10)
		}
		brandIcon = cleanCardText(optBytesStr(custom.BrandIconUrl), 4096, false)
	}
	imageStatus := imgFlag
	if imageStatus == 0 && (hasHD > 0 || bigHead != "" || smallHead != "") {
		imageStatus = 3
	}
	var regionParts []string
	for _, p := range []string{country, province, city} {
		if p != "" {
			regionParts = append(regionParts, p)
		}
	}
	return ContactCardProfile{
		Username:     username,
		Nickname:     cleanCardText(nickname, 4096, false),
		BigHeadURL:   bigHead,
		SmallHeadURL: smallHead,
		Sex:          sex,
		FullPY:       cleanCardText(fullPY, 512, false),
		ShortPY:      cleanCardText(shortPY, 512, false),
		Alias:        alias,
		ImageStatus:  imageStatus,
		Scene:        17,
		Province:     province,
		City:         city,
		Signature:    sig,
		CertFlag:     certFlag,
		CertInfo:     certInfo,
		BrandIconURL: brandIcon,
		BrandFlags:   brandFlags,
		RegionCode:   strings.Join(regionParts, "_"),
	}, nil
}

// ContactCardXML serializes a ContactCardProfile into the type-42 <msg .../> XML.
func ContactCardXML(p ContactCardProfile) (string, error) {
	if p.Username == "" || len(p.Username) > 256 || hasControlOrSpace(p.Username) {
		return "", errors.New("invalid contact card username")
	}
	if strings.HasSuffix(p.Username, "@openim") || strings.HasSuffix(p.Username, "@kefu.openim") {
		return "", errors.New("OpenIM contact cards are not supported")
	}
	scene := p.Scene
	if scene == 0 {
		scene = 17
	}
	attrs := [][2]string{
		{"bigheadimgurl", p.BigHeadURL},
		{"smallheadimgurl", p.SmallHeadURL},
		{"username", p.Username},
		{"nickname", p.Nickname},
		{"sex", strconv.FormatUint(uint64(p.Sex), 10)},
		{"antispamticket", p.AntispamTicket},
		{"fullpy", p.FullPY},
		{"shortpy", p.ShortPY},
		{"alias", p.Alias},
		{"imagestatus", strconv.FormatUint(uint64(p.ImageStatus), 10)},
		{"scene", strconv.FormatUint(uint64(scene), 10)},
		{"province", p.Province},
		{"city", p.City},
		{"sign", p.Signature},
		{"certflag", strconv.FormatUint(uint64(p.CertFlag), 10)},
		{"certinfo", p.CertInfo},
		{"brandIconUrl", p.BrandIconURL},
		{"brandHomeUrl", p.BrandHomeURL},
		{"brandSubscriptConfigUrl", p.BrandSubscriptConfig},
		{"brandFlags", p.BrandFlags},
		{"regionCode", p.RegionCode},
		{"biznamecardinfo", p.BizNameCardInfo},
	}
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\"?>\n<msg")
	for _, kv := range attrs {
		b.WriteByte(' ')
		b.WriteString(kv[0])
		b.WriteString(`="`)
		b.WriteString(announcementXMLReplacer.Replace(kv[1]))
		b.WriteByte('"')
	}
	b.WriteString(" />")
	out := b.String()
	if len(out) > 64*1024 {
		return "", errors.New("contact card XML exceeds bound")
	}
	return out, nil
}

// LocationXML renders a validated static location pin XML for type-48 CGI 522.
func LocationXML(lat, lng float64, name, address string, scale int32) (string, error) {
	if math.IsNaN(lat) || math.IsInf(lat, 0) || lat < -90 || lat > 90 ||
		math.IsNaN(lng) || math.IsInf(lng, 0) || lng < -180 || lng > 180 {
		return "", errors.New("invalid location coordinates")
	}
	for _, s := range []string{name, address} {
		if len(s) > 4096 || !utf8.ValidString(s) {
			return "", errors.New("invalid location text")
		}
		for _, r := range s {
			if unicode.IsControl(r) {
				return "", errors.New("invalid location text")
			}
		}
	}
	if scale == 0 {
		scale = 15
	}
	var b strings.Builder
	b.WriteString(`<msg><location x="`)
	b.WriteString(strconv.FormatFloat(lat, 'f', 6, 64))
	b.WriteString(`" y="`)
	b.WriteString(strconv.FormatFloat(lng, 'f', 6, 64))
	b.WriteString(`" scale="`)
	b.WriteString(strconv.FormatInt(int64(scale), 10))
	b.WriteString(`" label="`)
	b.WriteString(announcementXMLReplacer.Replace(address))
	b.WriteString(`" maptype="0" poiname="`)
	b.WriteString(announcementXMLReplacer.Replace(name))
	b.WriteString(`" /></msg>`)
	return b.String(), nil
}

// TypedSendRequest builds CGI 522 /cgi-bin/micromsg-bin/newsendmsg for a given
// message type (e.g. 42 contact card, 48 location) matching upstream wire.rs.
func TypedSendRequest(destination, content string, msgType, createdAt, clientID uint32, source string) ([]byte, error) {
	if createdAt == 0 || clientID == 0 || msgType == 0 {
		return nil, errors.New("invalid typed send parameters")
	}
	dest, err := text(destination, 256, false)
	if err != nil {
		return nil, err
	}
	body, err := text(content, 64*1024, false)
	if err != nil {
		return nil, err
	}
	item := &pb.TextSendItem{
		ToUserName:  &pb.SKBuiltinString{Value: pbwire.NonNilBytes(dest)},
		Content:     pbwire.NonNilBytes(body),
		Type:        proto.Uint32(msgType),
		CreateTime:  proto.Uint32(createdAt),
		ClientMsgId: proto.Uint32(clientID),
	}
	if source != "" {
		src, err := text(source, 256*1024, false)
		if err != nil {
			return nil, err
		}
		item.MsgSource = pbwire.NonNilBytes(src)
	}
	return pbwire.MarshalBounded(&pb.NewSendMsgRequest{
		Count: proto.Uint32(1),
		List:  []*pb.TextSendItem{item},
	}, 0)
}

// AppMsgForwardRequest builds CGI 222 /cgi-bin/micromsg-bin/sendappmsg for any
// verified app-message subtype matching upstream forward.rs:app_msg_send_request.
func AppMsgForwardRequest(profile *DeviceProfile, uin uint32, ownUsername, destination, contentXML, clientID string, createdAt, subtype uint32, md5Hex string, fileType *uint32, forwardType uint32) ([]byte, error) {
	if createdAt == 0 || subtype == 0 || contentXML == "" || len(contentXML) > maxForwardAppMsgBytes ||
		strings.IndexByte(contentXML, 0) >= 0 {
		return nil, errors.New("invalid_app_msg_send_request")
	}
	own, err := text(ownUsername, 256, false)
	if err != nil {
		return nil, err
	}
	dest, err := text(destination, 256, false)
	if err != nil {
		return nil, err
	}
	cid, err := text(clientID, 1024, false)
	if err != nil {
		return nil, err
	}
	if md5Hex != "" && !validHex32(md5Hex) {
		return nil, errors.New("invalid app msg MD5")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	req := &pb.SendAppMsgRequest{
		BaseRequest: base,
		Msg: &pb.AppMsg{
			FromUserName:     pbwire.NonNilBytes(own),
			AppId:            []byte{},
			SdkVersion:       proto.Uint32(0),
			ToUserName:       pbwire.NonNilBytes(dest),
			Type:             proto.Uint32(subtype),
			Content:          []byte(contentXML),
			CreateTime:       proto.Uint32(createdAt),
			ClientMsgId:      pbwire.NonNilBytes(cid),
			Source:           proto.Int32(1),
			ShareUrlOpen:     []byte{},
			ShareUrlOriginal: []byte{},
			JsApiName:        []byte{},
		},
		Md5:            pbwire.NonNilBytes([]byte(strings.ToLower(md5Hex))),
		Crc32:          proto.Uint32(0),
		MsgForwardType: proto.Uint32(0),
		ForwardType:    proto.Uint32(forwardType),
	}
	if fileType != nil {
		req.FileType = proto.Uint32(*fileType)
	}
	return pbwire.MarshalBounded(req, 0)
}

// ContactLabel is one account contact tag/label (CGIs 635–639).
type ContactLabel struct {
	ID   uint32
	Name string
}

// ContactLabelAssignment replaces one contact's label ID set in CGI 638.
type ContactLabelAssignment struct {
	Username string
	LabelIDs []uint32
}

// ValidateContactLabelName enforces the official Contacts Manager label rules
// matching upstream contact_labels.rs:validate_label_name.
func ValidateContactLabelName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("contact_label_name_empty")
	}
	if !utf8.ValidString(name) || len(name) > maxLabelNameBytes {
		return errors.New("contact_label_name_too_long")
	}
	if len(utf16.Encode([]rune(name))) > maxLabelNameUTF16 {
		return errors.New("contact_label_name_too_long")
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == '、' || r == '，' || r == '；' || r == ',' || r == ';' {
			return errors.New("contact_label_name_invalid_character")
		}
	}
	return nil
}

// JoinContactLabelIDs formats label IDs as comma-separated decimal values.
func JoinContactLabelIDs(ids []uint32) (string, error) {
	seen := make(map[uint32]bool, len(ids))
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == 0 || id == newContactLabelID {
			return "", errors.New("contact_label_id_invalid")
		}
		if seen[id] {
			return "", errors.New("contact_label_id_repeated")
		}
		seen[id] = true
		parts = append(parts, strconv.FormatUint(uint64(id), 10))
	}
	return strings.Join(parts, ","), nil
}

// ParseContactLabelIDs parses a ModContact field 61 comma-separated label list.
func ParseContactLabelIDs(list string) ([]uint32, error) {
	if len(list) > maxLabelIDListBytes {
		return nil, errors.New("contact_label_list_too_long")
	}
	var out []uint32
	seen := make(map[uint32]bool)
	for _, raw := range strings.Split(list, ",") {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			continue
		}
		for i := 0; i < len(tok); i++ {
			if tok[i] < '0' || tok[i] > '9' {
				return nil, errors.New("contact_label_id_invalid")
			}
		}
		v, err := strconv.ParseUint(tok, 10, 32)
		if err != nil || v == 0 {
			return nil, errors.New("contact_label_id_invalid")
		}
		id := uint32(v)
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// ContactLabelIDsFromModContact reads ModContact field 61 label IDs.
func ContactLabelIDsFromModContact(rawModContact []byte) ([]uint32, error) {
	var mod pb.ModContact
	if err := pbwire.UnmarshalBounded(rawModContact, 0, &mod); err != nil {
		return nil, err
	}
	raw := mod.GetLabelIdList()
	if raw == nil {
		return nil, nil
	}
	if len(raw) > maxLabelIDListBytes || !utf8.Valid(raw) {
		return nil, errors.New("contact_label_list_too_long")
	}
	return ParseContactLabelIDs(string(raw))
}

// ContactLabelListRequest builds CGI 639 /cgi-bin/micromsg-bin/getcontactlabellist.
func ContactLabelListRequest(profile *DeviceProfile, uin uint32) ([]byte, error) {
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.GetContactLabelListRequest{BaseRequest: base}, 0)
}

// AddContactLabelsRequest builds CGI 635 /cgi-bin/micromsg-bin/addcontactlabel.
func AddContactLabelsRequest(profile *DeviceProfile, uin uint32, names []string) ([]byte, error) {
	if len(names) == 0 || len(names) > maxLabelEntries {
		return nil, errors.New("contact_label_count_invalid")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	pairs := make([]*pb.ContactLabelPair, 0, len(names))
	for _, name := range names {
		if err := ValidateContactLabelName(name); err != nil {
			return nil, err
		}
		pairs = append(pairs, &pb.ContactLabelPair{
			LabelName: []byte(name),
			LabelId:   proto.Uint32(newContactLabelID),
		})
	}
	return pbwire.MarshalBounded(&pb.AddContactLabelRequest{
		BaseRequest:   base,
		LabelCount:    proto.Uint32(uint32(len(names))),
		LabelPairList: pairs,
	}, 0)
}

// DeleteContactLabelsRequest builds CGI 636 /cgi-bin/micromsg-bin/delcontactlabel.
func DeleteContactLabelsRequest(profile *DeviceProfile, uin uint32, ids []uint32) ([]byte, error) {
	if len(ids) == 0 {
		return nil, errors.New("contact_label_count_invalid")
	}
	joined, err := JoinContactLabelIDs(ids)
	if err != nil {
		return nil, err
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.DelContactLabelRequest{
		BaseRequest: base,
		LabelIdList: []byte(joined),
	}, 0)
}

// ModifyContactLabelsRequest builds CGI 638 /cgi-bin/micromsg-bin/modifycontactlabellist.
func ModifyContactLabelsRequest(profile *DeviceProfile, uin uint32, assignments []ContactLabelAssignment) ([]byte, error) {
	if len(assignments) == 0 || len(assignments) > maxLabelEntries {
		return nil, errors.New("contact_label_count_invalid")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	entries := make([]*pb.UserLabelInfo, 0, len(assignments))
	seen := make(map[string]bool, len(assignments))
	for _, a := range assignments {
		if a.Username == "" || len(a.Username) > 256 || hasControlOrSpace(a.Username) {
			return nil, errors.New("invalid contact label username")
		}
		if seen[a.Username] {
			return nil, errors.New("contact_label_user_repeated")
		}
		seen[a.Username] = true
		joined, err := JoinContactLabelIDs(a.LabelIDs)
		if err != nil {
			return nil, err
		}
		entries = append(entries, &pb.UserLabelInfo{
			UserName:    []byte(a.Username),
			LabelIdList: pbwire.NonNilBytes([]byte(joined)),
		})
	}
	return pbwire.MarshalBounded(&pb.ModifyContactLabelListRequest{
		BaseRequest:       base,
		UserCount:         proto.Uint32(uint32(len(assignments))),
		UserLabelInfoList: entries,
	}, 0)
}

// DecodeContactLabelList decodes CGI 639 getcontactlabellist and CGI 635 addcontactlabel replies.
func DecodeContactLabelList(input []byte) ([]ContactLabel, error) {
	if len(input) > 16<<20 {
		return nil, errors.New("contact label response exceeds bound")
	}
	var msg pb.GetContactLabelListResponse
	if err := pbwire.UnmarshalBounded(input, 16<<20, &msg); err != nil {
		return nil, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return nil, err
	}
	if err := checkCode("contact", code); err != nil {
		return nil, err
	}
	if msg.LabelCount == nil {
		return nil, errors.New("missing contact label count")
	}
	pairs := msg.GetLabelPairList()
	if len(pairs) > maxLabelEntries {
		return nil, errors.New("invalid contact label entry")
	}
	out := make([]ContactLabel, 0, len(pairs))
	seen := make(map[uint32]bool, len(pairs))
	for _, pair := range pairs {
		nameBytes := pair.GetLabelName()
		if len(nameBytes) > maxLabelNameBytes || !utf8.Valid(nameBytes) {
			return nil, errors.New("invalid contact label name")
		}
		if pair.LabelId == nil || *pair.LabelId == 0 || *pair.LabelId >= newContactLabelID {
			return nil, errors.New("invalid contact label identity")
		}
		id := *pair.LabelId
		if seen[id] {
			return nil, errors.New("repeated contact label identity")
		}
		seen[id] = true
		out = append(out, ContactLabel{ID: id, Name: string(nameBytes)})
	}
	if uint64(len(out)) != uint64(*msg.LabelCount) {
		return nil, errors.New("contact label count mismatch")
	}
	return out, nil
}

// DecodeContactLabelAck decodes CGIs 636, 637, and 638 replies carrying only BaseResponse.
func DecodeContactLabelAck(input []byte) error {
	if len(input) > 16<<20 {
		return errors.New("contact label response exceeds bound")
	}
	var msg pb.ContactLabelAckResponse
	if err := pbwire.UnmarshalBounded(input, 16<<20, &msg); err != nil {
		return err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return err
	}
	return checkCode("contact", code)
}

func skStringField(sk *pb.SKBuiltinString) (string, error) {
	if sk == nil || sk.Value == nil {
		return "", nil
	}
	if !utf8.Valid(sk.Value) {
		return "", errors.New("invalid utf8")
	}
	return string(sk.Value), nil
}

func optBytesStr(b []byte) string {
	if len(b) == 0 || !utf8.Valid(b) {
		return ""
	}
	return string(b)
}

func cleanCardText(raw string, maxBytes int, allowMultiline bool) string {
	if len(raw) > maxBytes {
		return ""
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			if allowMultiline && (r == '\n' || r == '\r' || r == '\t') {
				continue
			}
			return ""
		}
	}
	return raw
}

func hasControlOrSpace(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return true
		}
	}
	return false
}
