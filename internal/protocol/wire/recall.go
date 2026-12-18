package wire

import (
	"errors"
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

// RecallResult is one decoded CGI 594 message-recall reply.
type RecallResult struct {
	Accepted    bool
	ServiceCode int32
}

// RecallRequest builds the one-shot CGI 594 revokemsg request for an exact own
// message. The server correlation ID is peer_time_localID.
func RecallRequest(profile *DeviceProfile, uin uint32, ownUsername, peer, serverID string, localID, createTime uint32) ([]byte, error) {
	if err := validRecallIdentity(ownUsername, 256); err != nil {
		return nil, err
	}
	if err := validRecallIdentity(peer, 512); err != nil {
		return nil, err
	}
	server, err := canonicalServerID(serverID)
	if err != nil {
		return nil, err
	}
	if localID == 0 || createTime == 0 {
		return nil, errors.New("invalid recall source")
	}
	clientID := recallClientID(peer, localID, createTime)
	if len(clientID) > 1024 || !utf8.ValidString(clientID) {
		return nil, errors.New("invalid recall client ID")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.RevokeMsgRequest{
		BaseRequest:    base,
		ClientMsgId:    []byte(clientID),
		NewClientMsgId: proto.Uint32(localID),
		CreateTime:     proto.Uint32(createTime),
		IndexOfRequest: proto.Uint32(0),
		FromUserName:   []byte(ownUsername),
		ToUserName:     []byte(peer),
		MsgId:          proto.Uint32(0),
		SvrNewMsgId:    proto.Uint64(server),
	}, 0)
}

// DecodeRecall parses a CGI 594 reply. Only an initialized zero base code is an
// acceptance; optional reply strings carry no target identity.
func DecodeRecall(input []byte) (RecallResult, error) {
	var msg pb.RevokeMsgResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return RecallResult{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return RecallResult{}, err
	}
	return RecallResult{Accepted: code == 0, ServiceCode: code}, nil
}

func validRecallIdentity(value string, max int) error {
	if value == "" || len(value) > max || !utf8.ValidString(value) {
		return errors.New("invalid recall identity")
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return errors.New("invalid recall identity")
		}
	}
	return nil
}

func canonicalServerID(value string) (uint64, error) {
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil || parsed == 0 || strconv.FormatUint(parsed, 10) != value {
		return 0, errors.New("invalid recall server identity")
	}
	return parsed, nil
}

func recallClientID(peer string, localID, createTime uint32) string {
	return peer + "_" + strconv.FormatUint(uint64(createTime), 10) + "_" +
		strconv.FormatUint(uint64(localID), 10)
}
