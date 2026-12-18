package wire

import (
	"errors"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

// RoomMember is one member returned by CGI 551 getchatroommemberdetail.
type RoomMember struct {
	Username        string
	Nickname        string
	RoomDisplayName string
	Flags           uint32
	Raw             []byte
}

// RoomRoster is one decoded CGI 551 getchatroommemberdetail reply.
type RoomRoster struct {
	RoomID           string
	Version          uint32
	Members          []RoomMember
	FullMemberIDs    []string
	HasFullMemberIDs bool
	Owner            string
	AdminIDs         []string
	HasAdminIDs      bool
}

// GroupDetail is one decoded CGI 223 getchatroominfodetail reply.
type GroupDetail struct {
	GroupID      string
	Version      uint32
	Announcement string
	Editor       string
	PublishedAt  uint32
	Status       uint32
	XML          string
}

// AvatarBytes is one raw avatar payload returned by CGI 123 batchgetheadimg.
type AvatarBytes struct {
	Username string
	Bytes    []byte
}

// RoomRosterRequest builds CGI 551 getchatroommemberdetail.
func RoomRosterRequest(profile *DeviceProfile, uin uint32, roomID string, version uint32) ([]byte, error) {
	if !strings.HasSuffix(roomID, "@chatroom") {
		return nil, errors.New("invalid room identity")
	}
	room, err := text(roomID, maxContactIdentityBytes, false)
	if err != nil {
		return nil, err
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.GetChatRoomMemberDetailRequest{
		BaseRequest:      base,
		ChatroomUserName: pbwire.NonNilBytes(room),
		ClientVersion:    proto.Uint32(version),
	}, 0)
}

// DecodeRoomRoster parses CGI 551 getchatroommemberdetail.
func DecodeRoomRoster(input []byte, roomID string) (RoomRoster, error) {
	var msg pb.GetChatRoomMemberDetailResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return RoomRoster{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return RoomRoster{}, err
	}
	if err := checkCode("room", code); err != nil {
		return RoomRoster{}, err
	}
	if msg.ChatroomUserName != nil && string(msg.ChatroomUserName) != roomID {
		return RoomRoster{}, errors.New("foreign room reply")
	}
	if msg.ServerVersion == nil {
		return RoomRoster{}, errors.New("invalid room version")
	}
	version := *msg.ServerVersion
	memberData := msg.GetNewChatroomData()
	if memberData == nil {
		return RoomRoster{}, errors.New("missing member data")
	}
	var members []RoomMember
	seen := make(map[string]struct{})
	for _, rawMember := range memberData.GetMemberRawList() {
		var entry pb.ChatRoomMemberEntry
		if err := pbwire.UnmarshalBounded(rawMember, 0, &entry); err != nil {
			return RoomRoster{}, err
		}
		if entry.UserName == nil || !utf8.Valid(entry.UserName) || len(entry.UserName) == 0 {
			return RoomRoster{}, errors.New("invalid member identity")
		}
		username := string(entry.UserName)
		if _, dup := seen[username]; dup {
			return RoomRoster{}, errors.New("duplicate member identity")
		}
		seen[username] = struct{}{}
		nick, _, err := contactDirectString(entry.NickName)
		if err != nil {
			return RoomRoster{}, err
		}
		display, _, err := contactDirectString(entry.DisplayName)
		if err != nil {
			return RoomRoster{}, err
		}
		if entry.ChatroomMemberFlag == nil {
			return RoomRoster{}, errors.New("invalid member flags")
		}
		members = append(members, RoomMember{
			Username:        username,
			Nickname:        nick,
			RoomDisplayName: display,
			Flags:           *entry.ChatroomMemberFlag,
			Raw:             append([]byte(nil), rawMember...),
		})
	}
	if memberData.MemberCount != nil && *memberData.MemberCount != uint32(len(members)) {
		return RoomRoster{}, errors.New("member count mismatch")
	}

	var fullIDs []string
	fullSeen := make(map[string]struct{})
	for _, nested := range msg.GetFullMemberList() {
		rawName, present := pbwire.SKStringBytes(nested)
		if !present || !utf8.Valid(rawName) {
			return RoomRoster{}, errors.New("invalid full member identity")
		}
		name := string(rawName)
		if name == "" || len(name) > 256 || len(fullIDs) >= 10000 {
			return RoomRoster{}, errors.New("invalid full member identity")
		}
		for _, r := range name {
			if unicode.IsControl(r) || unicode.IsSpace(r) {
				return RoomRoster{}, errors.New("invalid full member identity")
			}
		}
		if _, dup := fullSeen[name]; dup {
			return RoomRoster{}, errors.New("duplicate full member identity")
		}
		fullSeen[name] = struct{}{}
		fullIDs = append(fullIDs, name)
	}
	hasFull := false
	if msg.FullMemberCount != nil {
		if int(*msg.FullMemberCount) != len(fullIDs) {
			return RoomRoster{}, errors.New("full member count mismatch")
		}
		hasFull = true
	} else if len(fullIDs) != 0 {
		return RoomRoster{}, errors.New("missing full member count")
	}

	adminCtrl := msg.GetAdminControl()
	var adminIDs []string
	adminSeen := make(map[string]struct{})
	if len(msg.GetAdminList()) > 10000 {
		return RoomRoster{}, errors.New("invalid administrator identity")
	}
	for _, nested := range msg.GetAdminList() {
		rawName, _ := pbwire.SKStringBytes(nested)
		if !utf8.Valid(rawName) {
			return RoomRoster{}, errors.New("invalid administrator identity")
		}
		name := string(rawName)
		if name == "" {
			continue
		}
		if len(name) > 256 {
			return RoomRoster{}, errors.New("invalid administrator identity")
		}
		for _, r := range name {
			if unicode.IsControl(r) || unicode.IsSpace(r) {
				return RoomRoster{}, errors.New("invalid administrator identity")
			}
		}
		if _, dup := adminSeen[name]; dup {
			return RoomRoster{}, errors.New("duplicate administrator identity")
		}
		adminSeen[name] = struct{}{}
		adminIDs = append(adminIDs, name)
	}
	owner, _, err := contactDirectString(msg.ChatRoomOwner)
	if err != nil {
		return RoomRoster{}, err
	}
	return RoomRoster{
		RoomID:           roomID,
		Version:          version,
		Members:          members,
		FullMemberIDs:    fullIDs,
		HasFullMemberIDs: hasFull,
		Owner:            owner,
		AdminIDs:         adminIDs,
		HasAdminIDs:      adminCtrl != 0,
	}, nil
}

// GroupDetailRequest builds CGI 223 getchatroominfodetail.
func GroupDetailRequest(profile *DeviceProfile, uin uint32, groupID string) ([]byte, error) {
	if !strings.HasSuffix(groupID, "@chatroom") || len(groupID) <= len("@chatroom") {
		return nil, errors.New("invalid group identity")
	}
	group, err := text(groupID, maxContactIdentityBytes, false)
	if err != nil {
		return nil, err
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.GetChatRoomInfoDetailRequest{
		BaseRequest:      base,
		ChatroomUserName: pbwire.NonNilBytes(group),
	}, 0)
}

// DecodeGroupDetail parses CGI 223 getchatroominfodetail.
func DecodeGroupDetail(input []byte, groupID string) (GroupDetail, error) {
	var msg pb.GetChatRoomInfoDetailResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return GroupDetail{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return GroupDetail{}, err
	}
	if err := checkCode("group_detail", code); err != nil {
		return GroupDetail{}, err
	}
	optText := func(raw []byte) (string, error) {
		if raw == nil {
			return "", nil
		}
		if !utf8.Valid(raw) {
			return "", errors.New("invalid group detail text")
		}
		return string(raw), nil
	}
	announcement, err := optText(msg.Announcement)
	if err != nil {
		return GroupDetail{}, err
	}
	editor, err := optText(msg.AnnouncementEditor)
	if err != nil {
		return GroupDetail{}, err
	}
	xmlText, err := optText(msg.AnnouncementXml)
	if err != nil {
		return GroupDetail{}, err
	}
	return GroupDetail{
		GroupID:      groupID,
		Version:      msg.GetChatroomInfoVersion(),
		Announcement: announcement,
		Editor:       editor,
		PublishedAt:  msg.GetAnnouncementPublishTime(),
		Status:       msg.GetChatroomStatus(),
		XML:          xmlText,
	}, nil
}

// AvatarBatchRequest builds CGI 123 batchgetheadimg for 1 or 2 usernames.
func AvatarBatchRequest(profile *DeviceProfile, uin uint32, usernames []string) ([]byte, error) {
	if len(usernames) == 0 || len(usernames) > 2 {
		return nil, errors.New("supported avatar batch is 1 or 2 identities")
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
			return nil, errors.New("duplicate avatar identity")
		}
		seen[username] = struct{}{}
		list = append(list, &pb.SKBuiltinString{Value: pbwire.NonNilBytes(user)})
	}
	return pbwire.MarshalBounded(&pb.BatchGetHeadImgRequest{
		BaseRequest:  base,
		Count:        proto.Uint32(uint32(len(usernames))),
		UserNameList: list,
	}, 0)
}

// DecodeAvatars parses CGI 123 batchgetheadimg replies.
func DecodeAvatars(input []byte, requested []string) ([]AvatarBytes, error) {
	var msg pb.BatchGetHeadImgResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return nil, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return nil, err
	}
	if err := checkCode("avatar", code); err != nil {
		return nil, err
	}
	want := make(map[string]struct{}, len(requested))
	for _, u := range requested {
		want[u] = struct{}{}
	}
	var out []AvatarBytes
	seen := make(map[string]struct{}, len(requested))
	for _, pair := range msg.GetImgList() {
		username, present, err := contactSKString(pair.GetUserName())
		if err != nil || !present || username == "" {
			return nil, errors.New("missing avatar identity")
		}
		if _, ok := want[username]; !ok {
			return nil, errors.New("foreign avatar identity")
		}
		if _, dup := seen[username]; dup {
			return nil, errors.New("duplicate avatar identity")
		}
		seen[username] = struct{}{}
		data, err := pbwire.Unbuffer(pair.GetImgBuf())
		if err != nil {
			return nil, err
		}
		if len(data) == 0 || len(data) > 2<<20 {
			return nil, errors.New("avatar bytes outside limit")
		}
		out = append(out, AvatarBytes{Username: username, Bytes: data})
	}
	if msg.Count == nil || *msg.Count != uint32(len(out)) || len(out) > len(requested) {
		return nil, errors.New("avatar count mismatch")
	}
	return out, nil
}

// ValidateAvatarURL checks an advertised WeChat avatar URL against the exact
// upstream allowlist of avatar hosts and URL constraints.
func ValidateAvatarURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("avatar source invalid")
	}
	if (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.Fragment != "" || u.Port() != "" {
		return nil, errors.New("avatar source not allowed")
	}
	switch u.Hostname() {
	case "wx.qlogo.cn", "mmhead.c2c.wechat.com", "mmhead.hk.wechat.com", "wework.qpic.cn":
		return u, nil
	default:
		return nil, errors.New("avatar source not allowed")
	}
}
