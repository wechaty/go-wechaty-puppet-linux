package wire

import (
	"errors"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const (
	maxContactIdentityBytes = 256
	maxContactRemarkBytes   = 256
)

// ErrContactUnavailable reports a lookup slot the service marked unavailable.
var ErrContactUnavailable = errors.New("contact unavailable")

// ContactRecord is one raw ModContact plus its readable identity and metadata
// fields. Raw is retained so remark writes can preserve unknown fields.
type ContactRecord struct {
	Username       string
	Nickname       string
	Remark         string
	Alias          string
	LargeAvatarURL string
	SmallAvatarURL string
	Sex            uint32
	BitMask        uint32
	BitVal         uint32
	Province       string
	City           string
	Signature      string
	ChatRoomOwner  string
	Raw            []byte
}

// ContactLookup is one decoded CGI 182 batch contact lookup reply.
type ContactLookup struct {
	Contacts []ContactRecord
	Results  []int32
}

// InitContactPage is one decoded CGI 851 initcontact pagination reply.
type InitContactPage struct {
	ContactSequence uint32
	RoomSequence    uint32
	More            bool
	Usernames       []string
}

// ContactLookupRequest builds one CGI 182 getcontact request for a single user.
func ContactLookupRequest(profile *DeviceProfile, uin uint32, username string) ([]byte, error) {
	return ContactsLookupRequest(profile, uin, []string{username})
}

// ContactsLookupRequest builds one CGI 182 getcontact request for 1 or 2
// distinct identities, matching upstream Linux 4.1.13.26 batch bounds.
func ContactsLookupRequest(profile *DeviceProfile, uin uint32, usernames []string) ([]byte, error) {
	if len(usernames) == 0 || len(usernames) > 2 {
		return nil, errors.New("supported contact batch is 1 or 2 identities")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(usernames))
	list := make([]*pb.SKBuiltinString, 0, len(usernames))
	for _, username := range usernames {
		user, err := text(username, maxContactIdentityBytes, false)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[username]; dup {
			return nil, errors.New("duplicate requested contact")
		}
		seen[username] = struct{}{}
		list = append(list, &pb.SKBuiltinString{Value: pbwire.NonNilBytes(user)})
	}
	return pbwire.MarshalBounded(&pb.BatchGetContactBriefInfoReq{
		BaseRequest:  base,
		UserCount:    proto.Uint32(uint32(len(usernames))),
		UserNameList: list,
		Scene:        proto.Uint32(0),
		RoomCount:    proto.Uint32(0),
	}, 0)
}

// DecodeContactLookup parses one CGI 182 reply for a single requested contact.
func DecodeContactLookup(input []byte, requested string) (ContactRecord, error) {
	lookup, err := DecodeContactsLookup(input, []string{requested})
	if err != nil {
		return ContactRecord{}, err
	}
	if len(lookup.Contacts) == 0 {
		return ContactRecord{}, ErrContactUnavailable
	}
	return lookup.Contacts[0], nil
}

// DecodeContactsLookup parses one CGI 182 reply for 1 or 2 requested contacts.
func DecodeContactsLookup(input []byte, requested []string) (ContactLookup, error) {
	if len(requested) == 0 || len(requested) > 2 {
		return ContactLookup{}, errors.New("supported contact batch is 1 or 2 identities")
	}
	if len(input) > 16<<20 {
		return ContactLookup{}, errors.New("contact response exceeds bound")
	}
	var msg pb.GetContactResponse
	if err := pbwire.UnmarshalBounded(input, 16<<20, &msg); err != nil {
		return ContactLookup{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return ContactLookup{}, err
	}
	if err := checkCode("contact", code); err != nil {
		return ContactLookup{}, err
	}
	if msg.ContactCount == nil {
		return ContactLookup{}, errors.New("missing contact count")
	}
	slots := msg.GetContactRawList()
	results := msg.GetRet()
	if uint64(*msg.ContactCount) != uint64(len(slots)) || len(slots) > len(requested) {
		return ContactLookup{}, errors.New("contact count mismatch")
	}
	if len(results) != 0 && len(results) != len(requested) {
		return ContactLookup{}, errors.New("contact result count mismatch")
	}
	want := make(map[string]struct{}, len(requested))
	for _, u := range requested {
		want[u] = struct{}{}
	}
	aligned := len(slots) == len(requested) && len(results) == len(requested)
	seen := make(map[string]struct{}, len(slots))
	type indexedRecord struct {
		index  int
		record ContactRecord
	}
	var entries []indexedRecord
	omittedUnavailable := false
	for index, raw := range slots {
		var mod pb.ModContact
		if err := pbwire.UnmarshalBounded(raw, 0, &mod); err != nil {
			return ContactLookup{}, err
		}
		if mod.UserName != nil && mod.UserName.Value == nil &&
			len(mod.UserName.ProtoReflect().GetUnknown()) == 0 && aligned && results[index] == 1 {
			omittedUnavailable = true
			continue
		}
		record, err := decodeContactRecord(raw, &mod)
		if err != nil {
			return ContactLookup{}, err
		}
		if _, ok := want[record.Username]; !ok {
			return ContactLookup{}, errors.New("unexpected contact identity")
		}
		if _, dup := seen[record.Username]; dup {
			return ContactLookup{}, errors.New("duplicate contact identity")
		}
		seen[record.Username] = struct{}{}
		entries = append(entries, indexedRecord{index: index, record: record})
	}
	if omittedUnavailable {
		for _, entry := range entries {
			if entry.index >= len(requested) || requested[entry.index] != entry.record.Username {
				return ContactLookup{}, errors.New("unavailable contact slot alignment mismatch")
			}
		}
	}
	contacts := make([]ContactRecord, 0, len(entries))
	for _, entry := range entries {
		contacts = append(contacts, entry.record)
	}
	return ContactLookup{Contacts: contacts, Results: results}, nil
}

// DecodeContactRecord parses one raw ModContact payload (from CGI 182 or
// NewSync commands 2 and 17).
func DecodeContactRecord(raw []byte) (ContactRecord, error) {
	var mod pb.ModContact
	if err := pbwire.UnmarshalBounded(raw, 0, &mod); err != nil {
		return ContactRecord{}, err
	}
	return decodeContactRecord(raw, &mod)
}

// DecodeDeletedContact parses one NewSync DelContact (command 4) payload.
func DecodeDeletedContact(payload []byte) (string, error) {
	var msg pb.DelContact
	if err := pbwire.UnmarshalBounded(payload, 0, &msg); err != nil {
		return "", err
	}
	userBytes, present := pbwire.SKStringBytes(msg.GetUserName())
	if !present {
		return "", errors.New("missing deleted contact identity")
	}
	if !utf8.Valid(userBytes) {
		return "", errors.New("invalid deleted contact identity")
	}
	username := string(userBytes)
	if username == "" || len(username) > 512 {
		return "", errors.New("invalid deleted contact identity")
	}
	for _, r := range username {
		if unicode.IsControl(r) {
			return "", errors.New("invalid deleted contact identity")
		}
	}
	return username, nil
}

// InitContactsRequest builds one CGI 851 initcontact bootstrap request.
func InitContactsRequest(ownUsername string, contactSequence, roomSequence uint32) ([]byte, error) {
	user, err := text(ownUsername, maxContactIdentityBytes, false)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.InitContactReq{
		UserName:                pbwire.NonNilBytes(user),
		CurrentWxContactSeq:       proto.Uint32(contactSequence),
		CurrentChatRoomContactSeq: proto.Uint32(roomSequence),
	}, 0)
}

// DecodeInitContacts parses one CGI 851 initcontact response page.
func DecodeInitContacts(input []byte) (InitContactPage, error) {
	var msg pb.InitContactResp
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return InitContactPage{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return InitContactPage{}, err
	}
	if err := checkCode("contact_bootstrap", code); err != nil {
		return InitContactPage{}, err
	}
	seen := make(map[string]struct{})
	var usernames []string
	for _, raw := range msg.GetContactUsernameList() {
		if !utf8.Valid(raw) {
			return InitContactPage{}, errors.New("invalid contact bootstrap identity")
		}
		user := string(raw)
		if user == "" || len(user) > 512 || len(usernames) >= 10000 {
			return InitContactPage{}, errors.New("invalid contact bootstrap identity")
		}
		for _, r := range user {
			if unicode.IsControl(r) || unicode.IsSpace(r) {
				return InitContactPage{}, errors.New("invalid contact bootstrap identity")
			}
		}
		if _, dup := seen[user]; dup {
			return InitContactPage{}, errors.New("duplicate contact bootstrap identity")
		}
		seen[user] = struct{}{}
		usernames = append(usernames, user)
	}
	return InitContactPage{
		ContactSequence: msg.GetCurrentWxContactSeq(),
		RoomSequence:    msg.GetCurrentChatRoomContactSeq(),
		More:            msg.GetContinueFlag() != 0,
		Usernames:       usernames,
	}, nil
}

func decodeContactRecord(raw []byte, mod *pb.ModContact) (ContactRecord, error) {
	username, present, err := contactSKString(mod.GetUserName())
	if err != nil || !present || username == "" {
		return ContactRecord{}, errors.New("contact has no identity")
	}
	nickname, _, err := contactSKString(mod.GetNickName())
	if err != nil {
		return ContactRecord{}, err
	}
	remark, _, err := contactSKString(mod.GetRemark())
	if err != nil {
		return ContactRecord{}, err
	}
	alias, _, err := contactDirectString(mod.Alias)
	if err != nil {
		return ContactRecord{}, err
	}
	largeAvatar, _, err := contactDirectString(mod.BigHeadImgUrl)
	if err != nil {
		return ContactRecord{}, err
	}
	smallAvatar, _, err := contactDirectString(mod.SmallHeadImgUrl)
	if err != nil {
		return ContactRecord{}, err
	}
	province, _, err := contactDirectString(mod.Province)
	if err != nil {
		return ContactRecord{}, err
	}
	city, _, err := contactDirectString(mod.City)
	if err != nil {
		return ContactRecord{}, err
	}
	signature, _, err := contactDirectString(mod.Signature)
	if err != nil {
		return ContactRecord{}, err
	}
	owner, _, err := contactDirectString(mod.ChatRoomOwner)
	if err != nil {
		return ContactRecord{}, err
	}
	sex := mod.GetSex()
	// ModContact field 7 is BitMask (e.g. 0xffffffff) and field 8 is BitVal
	// (primary contact flags: 0x01 saved friend, 0x40 starred, etc.).
	bitMask := mod.GetBitMask()
	bitVal := mod.GetBitVal()
	return ContactRecord{
		Username:       username,
		Nickname:       nickname,
		Remark:         remark,
		Alias:          alias,
		LargeAvatarURL: largeAvatar,
		SmallAvatarURL: smallAvatar,
		Sex:            sex,
		BitMask:        bitMask,
		BitVal:         bitVal,
		Province:       province,
		City:           city,
		Signature:      signature,
		ChatRoomOwner:  owner,
		Raw:            append([]byte(nil), raw...),
	}, nil
}

func contactSKString(sk *pb.SKBuiltinString) (string, bool, error) {
	if sk == nil {
		return "", false, nil
	}
	if sk.Value == nil {
		return "", true, nil
	}
	if !utf8.Valid(sk.Value) {
		return "", true, errors.New("invalid contact text")
	}
	return string(sk.Value), true, nil
}

func contactDirectString(value []byte) (string, bool, error) {
	if value == nil {
		return "", false, nil
	}
	if !utf8.Valid(value) {
		return "", true, errors.New("invalid contact text")
	}
	return string(value), true, nil
}

// ContactRemarkRequest builds the official oplog opcode 2 remark write from a
// complete raw ModContact snapshot. Unknown bytes and field order are preserved.
func ContactRemarkRequest(record ContactRecord, remark string) ([]byte, error) {
	if err := ValidateContactTarget(record.Username); err != nil {
		return nil, err
	}
	if err := ValidateContactRemark(remark); err != nil {
		return nil, err
	}
	var mod pb.ModContact
	if err := pbwire.UnmarshalBounded(record.Raw, 0, &mod); err != nil {
		return nil, err
	}
	decoded, err := decodeContactRecord(record.Raw, &mod)
	if err != nil || decoded.Username != record.Username {
		return nil, errors.New("contact identity mismatch")
	}
	if mod.UserName == nil || mod.NickName == nil || mod.PyInitial == nil || mod.QuanPin == nil ||
		mod.Sex == nil || mod.ImgBuf == nil || mod.BitMask == nil || mod.BitVal == nil ||
		mod.ImgFlag == nil || mod.Remark == nil || mod.RemarkPyInitial == nil ||
		mod.RemarkQuanPin == nil || mod.ContactType == nil || mod.ChatroomNotify == nil {
		return nil, errors.New("contact snapshot incomplete")
	}
	if *mod.BitMask != math.MaxUint32 {
		return nil, errors.New("contact flags unresolved")
	}
	controlled, err := controlledContactFields(&mod)
	if err != nil || controlled[8] {
		return nil, errors.New("contact flags unresolved")
	}
	payload, err := replaceContactRemark(record.Raw, remark)
	if err != nil {
		return nil, err
	}
	return roomOplogRequest(2, payload)
}

// ValidateContactTarget checks the supported ordinary-contact identity form.
func ValidateContactTarget(username string) error {
	if username == "" || len(username) > maxContactIdentityBytes ||
		!utf8.ValidString(username) || strings.Contains(username, "@") {
		return errors.New("ordinary contact required")
	}
	for _, r := range username {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return errors.New("ordinary contact required")
		}
	}
	return nil
}

// ValidateContactRemark checks a personal remark submitted with a contact write.
func ValidateContactRemark(remark string) error {
	if len(remark) > maxContactRemarkBytes || !utf8.ValidString(remark) ||
		strings.TrimSpace(remark) != remark {
		return errors.New("invalid contact remark")
	}
	for _, r := range remark {
		if unicode.IsControl(r) {
			return errors.New("invalid contact remark")
		}
	}
	return nil
}

func replaceContactRemark(raw []byte, remark string) ([]byte, error) {
	var payload []byte
	rest := raw
	for len(rest) > 0 {
		num, wtype, tagLen := protowire.ConsumeTag(rest)
		if tagLen < 0 {
			return nil, errors.New("invalid contact snapshot")
		}
		valLen := protowire.ConsumeFieldValue(num, wtype, rest[tagLen:])
		if valLen < 0 {
			return nil, errors.New("invalid contact snapshot")
		}
		totalLen := tagLen + valLen
		switch num {
		case 10:
			sk, err := pbwire.MarshalBounded(pbwire.MakeSKString(remark), 0)
			if err != nil {
				return nil, err
			}
			payload = protowire.AppendTag(payload, 10, protowire.BytesType)
			payload = protowire.AppendBytes(payload, sk)
		case 11, 12:
			sk, err := pbwire.MarshalBounded(pbwire.MakeSKString(""), 0)
			if err != nil {
				return nil, err
			}
			payload = protowire.AppendTag(payload, num, protowire.BytesType)
			payload = protowire.AppendBytes(payload, sk)
		default:
			payload = append(payload, rest[:totalLen]...)
		}
		rest = rest[totalLen:]
	}
	return payload, nil
}

func controlledContactFields(mod *pb.ModContact) (map[uint32]bool, error) {
	list := mod.GetControlList()
	if list == nil {
		return map[uint32]bool{}, nil
	}
	entries := list.GetList()
	if len(entries) > 256 {
		return nil, errors.New("invalid contact control")
	}
	ids := make(map[uint32]bool)
	for _, info := range entries {
		fields := info.GetEntryList()
		if len(fields) > 256 {
			return nil, errors.New("invalid contact control")
		}
		for _, entry := range fields {
			if entry.Id == nil || len(entry.ProtoReflect().GetUnknown()) != 0 || !allowedContactControl(*entry.Id) {
				return nil, errors.New("unsupported contact update control")
			}
			ids[*entry.Id] = true
		}
		if info.EntryCount != nil && *info.EntryCount != uint32(len(fields)) {
			return nil, errors.New("contact control count mismatch")
		}
	}
	if list.Count != nil && *list.Count != uint32(len(entries)) {
		return nil, errors.New("contact control count mismatch")
	}
	return ids, nil
}

func allowedContactControl(id uint32) bool {
	switch id {
	case 8, 10, 11, 12, 27, 59, 60, 61, 62, 68, 83, 84, 87:
		return true
	default:
		return false
	}
}
