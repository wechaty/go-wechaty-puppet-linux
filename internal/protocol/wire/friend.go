package wire

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

const (
	maxFriendQueryBytes   = 512
	maxFriendTicketBytes  = 65536
	maxFriendMessageBytes = 4096
)

// FriendSearchResult is one direct WeChat-ID discovery match. Ticket is private
// account material and must not be logged or exposed to callers.
type FriendSearchResult struct {
	Username string
	Ticket   string
	Scene    uint32
}

// FriendSearchRequest builds the CGI 106 searchcontact request.
func FriendSearchRequest(profile *DeviceProfile, uin uint32, query string) ([]byte, error) {
	if err := validFriendText(query, maxFriendQueryBytes, false); err != nil {
		return nil, err
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.SearchContactRequest{
		BaseRequest: base,
		UserName:    pbwire.MakeSKString(query),
		OpCode:      proto.Uint32(1),
	}, 0)
}

// DecodeFriendSearch parses a CGI 106 reply. A non-zero service code is a
// rejected search, not an empty result.
func DecodeFriendSearch(input []byte) (FriendSearchResult, error) {
	var msg pb.SearchContactResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return FriendSearchResult{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return FriendSearchResult{}, err
	}
	if err := checkCode("contact", code); err != nil {
		return FriendSearchResult{}, err
	}
	usernameRaw, present := pbwire.SKStringBytes(msg.GetUserName())
	if !present {
		return FriendSearchResult{}, errors.New("missing contact search result")
	}
	if !utf8.Valid(usernameRaw) {
		return FriendSearchResult{}, errors.New("invalid contact search result")
	}
	username := string(usernameRaw)
	if err := validFriendText(username, maxFriendQueryBytes, false); err != nil {
		return FriendSearchResult{}, err
	}
	ticket := ""
	if msg.AntispamTicket != nil {
		ticketRaw := msg.AntispamTicket
		if !utf8.Valid(ticketRaw) || len(ticketRaw) > maxFriendTicketBytes {
			return FriendSearchResult{}, errors.New("invalid contact ticket")
		}
		ticket = string(ticketRaw)
	}
	return FriendSearchResult{Username: username, Ticket: ticket, Scene: 3}, nil
}

// FriendAddRequest builds the CGI 137 verifyuser operation for an outgoing
// verification request.
func FriendAddRequest(profile *DeviceProfile, uin uint32, username, ticket, message string, scene uint32) ([]byte, error) {
	if err := validFriendIdentity(username); err != nil {
		return nil, err
	}
	if err := validFriendText(ticket, maxFriendTicketBytes, false); err != nil {
		return nil, err
	}
	if err := validFriendText(message, maxFriendMessageBytes, true); err != nil {
		return nil, err
	}
	if scene == 0 {
		return nil, errors.New("invalid contact scene")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.VerifyUserRequest{
		BaseRequest:        base,
		OpCode:             proto.Uint32(2),
		VerifyUserListSize: proto.Uint32(1),
		VerifyUserList: []*pb.VerifyUserItem{{
			Value:            []byte(username),
			VerifyUserTicket: []byte(ticket),
		}},
		VerifyContent:  pbwire.NonNilBytes([]byte(message)),
		SceneListCount: proto.Uint32(1),
		SceneList:      []uint32{scene},
	}, 0)
}

// AcceptFriendRequest builds the CGI 137 verifyuser operation for accepting an
// incoming verification ticket. The greeting is empty by protocol.
func AcceptFriendRequest(profile *DeviceProfile, uin uint32, username, ticket string, scene uint32) ([]byte, error) {
	if err := validFriendIdentity(username); err != nil {
		return nil, err
	}
	if err := validFriendText(ticket, maxFriendTicketBytes, false); err != nil {
		return nil, err
	}
	if scene == 0 {
		return nil, errors.New("invalid contact scene")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.VerifyUserRequest{
		BaseRequest:        base,
		OpCode:             proto.Uint32(3),
		VerifyUserListSize: proto.Uint32(1),
		VerifyUserList: []*pb.VerifyUserItem{{
			Value:          []byte(username),
			AntispamTicket: []byte(ticket),
		}},
		VerifyContent:  []byte{},
		SceneListCount: proto.Uint32(1),
		SceneList:      []uint32{scene},
	}, 0)
}

// DecodeFriendAdd parses a CGI 137 reply. A non-zero service code is a definite
// rejection.
func DecodeFriendAdd(input []byte) error {
	var msg pb.VerifyUserResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return err
	}
	return checkCode("contact", code)
}

func validFriendIdentity(username string) error {
	if err := validFriendText(username, maxFriendQueryBytes, false); err != nil {
		return err
	}
	identity := strings.TrimSuffix(username, "@stranger")
	if identity == "" || strings.Contains(identity, "@") {
		return errors.New("ordinary contact required")
	}
	for _, r := range identity {
		if unicode.IsSpace(r) {
			return errors.New("ordinary contact required")
		}
	}
	return nil
}

func validFriendText(value string, max int, empty bool) error {
	if (!empty && strings.TrimSpace(value) == "") || len(value) > max || !utf8.ValidString(value) {
		return errors.New("invalid contact input")
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return errors.New("invalid contact input")
		}
	}
	return nil
}
