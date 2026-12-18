package wire

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

const (
	maxRoomMembers       = 40
	maxRoomIdentityBytes = 256
	maxRoomTitleBytes    = 512
)

// RoomMutationKind selects one ordinary group mutation.
type RoomMutationKind uint8

const (
	// RoomCreate creates a group with the supplied non-self members.
	RoomCreate RoomMutationKind = iota + 1
	// RoomAddMembers adds non-self members to an existing group.
	RoomAddMembers
	// RoomRemoveMembers removes non-self members from an existing group.
	RoomRemoveMembers
)

// RoomMutationResult is one verified group-mutation reply.
type RoomMutationResult struct {
	Accepted    bool
	ServiceCode int32
	RoomID      string
	Uncertain   bool
}

// RoomMutationRequest builds one CGI 119/120/179 group mutation.
func RoomMutationRequest(profile *DeviceProfile, uin uint32, ownUsername string,
	kind RoomMutationKind, roomID, name string, members []string) ([]byte, error) {
	if err := validRoomIdentity(ownUsername); err != nil {
		return nil, err
	}
	switch kind {
	case RoomCreate:
		if err := validRoomMembers(members, ownUsername, 2); err != nil {
			return nil, err
		}
		if err := validRoomTitle(name); err != nil {
			return nil, err
		}
	case RoomAddMembers, RoomRemoveMembers:
		if err := validGroupIdentity(roomID); err != nil {
			return nil, err
		}
		if err := validRoomMembers(members, ownUsername, 1); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("invalid room mutation")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	memberReqs := make([]*pb.RoomMemberReq, 0, len(members))
	for _, member := range members {
		memberReqs = append(memberReqs, &pb.RoomMemberReq{
			MemberName: pbwire.MakeSKString(member),
		})
	}
	switch kind {
	case RoomCreate:
		return pbwire.MarshalBounded(&pb.CreateChatRoomRequest{
			BaseRequest: base,
			Topic:       pbwire.MakeSKString(name),
			MemberCount: proto.Uint32(uint32(len(members))),
			MemberList:  memberReqs,
		}, 0)
	case RoomAddMembers:
		return pbwire.MarshalBounded(&pb.AddChatRoomMemberRequest{
			BaseRequest:  base,
			MemberCount:  proto.Uint32(uint32(len(members))),
			MemberList:   memberReqs,
			ChatRoomName: pbwire.MakeSKString(roomID),
		}, 0)
	case RoomRemoveMembers:
		return pbwire.MarshalBounded(&pb.DelChatRoomMemberRequest{
			BaseRequest:  base,
			MemberCount:  proto.Uint32(uint32(len(members))),
			MemberList:   memberReqs,
			ChatRoomName: []byte(roomID),
			Scene:        proto.Uint32(0),
		}, 0)
	default:
		return nil, errors.New("invalid room mutation")
	}
}

// DecodeRoomMutation parses one CGI 119/120/179 reply. A non-zero service code
// is a rejection; -433 remains explicitly uncertain.
func DecodeRoomMutation(input []byte, kind RoomMutationKind, requested []string) (RoomMutationResult, error) {
	switch kind {
	case RoomCreate:
		var msg pb.CreateChatRoomResponse
		if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
			return RoomMutationResult{}, err
		}
		code, err := pbwire.BaseCode(msg.GetBaseResponse())
		if err != nil {
			return RoomMutationResult{}, err
		}
		result := RoomMutationResult{ServiceCode: code}
		if code != 0 {
			result.Uncertain = code == -433
			return result, nil
		}
		roomID, err := roomTextField(msg.GetChatRoomName())
		if err != nil {
			return RoomMutationResult{}, err
		}
		if err := validGroupIdentity(roomID); err != nil {
			return RoomMutationResult{}, errors.New("missing created group")
		}
		for _, field := range []*pb.SKBuiltinString{msg.GetTopic(), msg.GetPyInitial(), msg.GetQuanPin()} {
			if _, err := roomTextField(field); err != nil {
				return RoomMutationResult{}, err
			}
		}
		if msg.MemberCount == nil {
			return RoomMutationResult{}, errors.New("invalid group number")
		}
		if _, err := pbwire.Unbuffer(msg.GetImgBuf()); err != nil {
			return RoomMutationResult{}, err
		}
		if err := decodeRoomMemberReplies(msg.GetMemberList(), requested, false); err != nil {
			return RoomMutationResult{}, err
		}
		result.RoomID = roomID
		result.Accepted = true
		return result, nil
	case RoomAddMembers, RoomRemoveMembers:
		var msg pb.RoomMemberMutationResponse
		if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
			return RoomMutationResult{}, err
		}
		code, err := pbwire.BaseCode(msg.GetBaseResponse())
		if err != nil {
			return RoomMutationResult{}, err
		}
		result := RoomMutationResult{ServiceCode: code}
		if code != 0 {
			result.Uncertain = code == -433
			return result, nil
		}
		if msg.MemberCount == nil {
			return RoomMutationResult{}, errors.New("invalid group number")
		}
		if err := decodeRoomMemberReplies(msg.GetMemberList(), requested, kind == RoomRemoveMembers); err != nil {
			return RoomMutationResult{}, err
		}
		result.Accepted = true
		return result, nil
	default:
		return RoomMutationResult{}, errors.New("invalid room mutation")
	}
}

func validRoomIdentity(value string) error {
	if value == "" || len(value) > maxRoomIdentityBytes || !utf8.ValidString(value) {
		return errors.New("invalid group identity")
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return errors.New("invalid group identity")
		}
	}
	return nil
}

func validGroupIdentity(value string) error {
	if err := validRoomIdentity(value); err != nil {
		return err
	}
	if !strings.HasSuffix(value, "@chatroom") || len(value) <= len("@chatroom") {
		return errors.New("invalid group identity")
	}
	return nil
}

func validRoomMembers(members []string, own string, minimum int) error {
	if len(members) < minimum || len(members) > maxRoomMembers {
		return errors.New("invalid group members")
	}
	seen := make(map[string]bool, len(members))
	for _, member := range members {
		if err := validRoomIdentity(member); err != nil || member == own ||
			strings.Contains(member, "@") || seen[member] {
			return errors.New("invalid group members")
		}
		seen[member] = true
	}
	return nil
}

func validRoomTitle(value string) error {
	if len(value) > maxRoomTitleBytes || !utf8.ValidString(value) {
		return errors.New("invalid group title")
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return errors.New("invalid group title")
		}
	}
	return nil
}

func roomTextField(sk *pb.SKBuiltinString) (string, error) {
	if sk == nil {
		return "", errors.New("missing group text")
	}
	if sk.Value == nil {
		if len(sk.ProtoReflect().GetUnknown()) > 0 {
			return "", errors.New("missing group text")
		}
		return "", nil
	}
	if !utf8.Valid(sk.Value) {
		return "", errors.New("invalid group text")
	}
	return string(sk.Value), nil
}

func decodeRoomMemberReplies(members []*pb.RoomMemberResp, requested []string, remove bool) error {
	allowed := make(map[string]bool, len(requested))
	for _, username := range requested {
		allowed[username] = true
	}
	seen := make(map[string]bool)
	for _, member := range members {
		username, err := roomTextField(member.GetMemberName())
		if err != nil {
			return err
		}
		if !allowed[username] || seen[username] {
			return fmt.Errorf("foreign group member reply %q", username)
		}
		seen[username] = true
		if remove {
			continue
		}
		if member.MemberStatus == nil {
			return errors.New("invalid group number")
		}
		for _, field := range []*pb.SKBuiltinString{
			member.GetNickName(), member.GetPyInitial(), member.GetQuanPin(),
			member.GetRemark(), member.GetRemarkPyInitial(), member.GetRemarkQuanPin(),
		} {
			if _, err := roomTextField(field); err != nil {
				return err
			}
		}
		if member.Sex == nil || member.ContactType == nil {
			return errors.New("invalid group member reply")
		}
	}
	return nil
}
