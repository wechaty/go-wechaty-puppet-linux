package wire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

// TextSendResult is one verified newsendmsg receipt.
type TextSendResult struct {
	Accepted                   bool
	OuterCode                  int32
	ItemCode                   *int32
	ServerMessageID            *string
	ReturnedDestinationMatches bool
	ReturnedClientIDMatches    bool
}

// TextSendRequest builds CGI 522 newsendmsg.
func TextSendRequest(destination, content string, createdAt, clientID uint32, source string) ([]byte, error) {
	if createdAt == 0 || clientID == 0 {
		return nil, errors.New("invalid send timestamp/client ID")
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
		Type:        proto.Uint32(1),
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

// ClientMessageID derives the native client message ID from a task ID. It is
// not a server idempotency guarantee.
func ClientMessageID(data []byte) uint32 {
	const maxInt32 = 1<<31 - 1
	if len(data) == 0 || len(data) > maxInt32 {
		return 0
	}
	word := func(i int) uint32 {
		return uint32(binary.LittleEndian.Uint16(data[i : i+2]))
	}
	signed := func(i int) uint32 {
		return uint32(int32(int8(data[i])))
	}
	h := uint32(len(data))
	p := 0
	for i := 0; i < len(data)/4; i++ {
		h += word(p)
		tmp := (word(p+2) << 11) ^ h
		h = (h << 16) ^ tmp
		p += 4
		h += h >> 11
	}
	switch len(data) & 3 {
	case 3:
		h += word(p)
		h = (h << 16) ^ h ^ (signed(p+2) << 18)
		h += h >> 11
	case 2:
		h += word(p)
		h ^= h << 11
		h += h >> 17
	case 1:
		h += signed(p)
		h ^= h << 10
		h += h >> 1
	}
	h ^= h << 3
	h += h >> 5
	h ^= h << 4
	h += h >> 17
	h ^= h << 25
	return h + (h >> 6)
}

// DecodeTextSend parses a CGI 522 response.
func DecodeTextSend(input []byte, destination string, clientID uint32) (TextSendResult, error) {
	var msg pb.NewSendMsgResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return TextSendResult{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return TextSendResult{}, err
	}
	if code != 0 {
		return TextSendResult{Accepted: false, OuterCode: code}, nil
	}
	if msg.Count == nil || *msg.Count != 1 || len(msg.GetList()) != 1 {
		return TextSendResult{}, errors.New("send response cardinality differs")
	}
	item := msg.GetList()[0]
	if item.Ret == nil {
		return TextSendResult{}, errors.New("missing item code")
	}
	itemCode := *item.Ret
	returnedDestination, present := pbwire.SKStringBytes(item.GetToUserName())
	if !present {
		return TextSendResult{}, errors.New("missing returned destination")
	}
	if item.MsgId == nil || item.ClientMsgId == nil || item.CreateTime == nil || item.Unknown_6 == nil || item.Type == nil {
		return TextSendResult{}, errors.New("missing send response scalar")
	}
	var serverID *string
	if itemCode == 0 {
		if item.NewMsgId == nil || *item.NewMsgId == 0 {
			return TextSendResult{}, errors.New("accepted send has no server ID")
		}
		value := stringifyUint(*item.NewMsgId)
		serverID = &value
	}
	return TextSendResult{
		Accepted:                   itemCode == 0,
		OuterCode:                  code,
		ItemCode:                   &itemCode,
		ServerMessageID:            serverID,
		ReturnedDestinationMatches: bytes.Equal(returnedDestination, []byte(destination)),
		ReturnedClientIDMatches:    *item.ClientMsgId == clientID,
	}, nil
}

// LogoutResult is one decoded CGI 282 logout reply. Acceptance does not
// establish saved-device revocation or removal from the phone's device list.
type LogoutResult struct {
	ServiceCode int32
	Accepted    bool
}

// LogoutRequest builds CGI 282 logout.
func LogoutRequest(profile *DeviceProfile, uin uint32) ([]byte, error) {
	if uin == 0 {
		return nil, errors.New("invalid logout account")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.LogoutRequest{BaseRequest: base}, 0)
}

// DecodeLogout parses a CGI 282 response and preserves a non-zero service code.
func DecodeLogout(input []byte) (LogoutResult, error) {
	var msg pb.LogoutResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return LogoutResult{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return LogoutResult{}, err
	}
	return LogoutResult{ServiceCode: code, Accepted: code == 0}, nil
}

// SyncCommand is one numbered NewSync command.
type SyncCommand struct {
	ID      int32
	Payload []byte
}

// SyncBatch is one decoded NewSync page.
type SyncBatch struct {
	Code         int32
	Flags        uint32
	Cursor       []byte
	Commands     []SyncCommand
	Continuation bool
}

// SyncRequest builds CGI 138 newsync. cursor must be non-empty; callers send
// []byte{0} for an initial sync.
func SyncRequest(cursor []byte, deviceType string, scene uint32) ([]byte, error) {
	if len(cursor) == 0 || len(cursor) > 65536 {
		return nil, errors.New("invalid sync cursor")
	}
	device, err := text(deviceType, 1024, false)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.NewSyncRequest{
		Oplog:         &pb.SyncSelector{SyncFlag: proto.Uint32(0)},
		Selector:      proto.Uint32(7),
		KeyBuf:        pbwire.MakeBuffer(cursor),
		Scene:         proto.Uint32(scene),
		DeviceType:    pbwire.NonNilBytes(device),
		SyncMsgDigest: proto.Uint32(0),
	}, 0)
}

// DecodeSync parses a CGI 138 response and merges its cursor with prior.
func DecodeSync(input, prior []byte) (SyncBatch, error) {
	var msg pb.NewSyncResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return SyncBatch{}, err
	}
	if msg.Ret == nil {
		return SyncBatch{}, errors.New("missing sync code")
	}
	code := *msg.Ret
	if code != -2006 {
		if code != 0 {
			return SyncBatch{}, &ServiceRejected{Service: "sync", Code: code}
		}
	}
	list := msg.GetCmdList()
	if list == nil {
		return SyncBatch{}, errors.New("missing sync command list")
	}
	if msg.ContinueFlag == nil {
		return SyncBatch{}, errors.New("missing sync flags")
	}
	flags := *msg.ContinueFlag
	incoming, err := pbwire.Unbuffer(msg.GetKeyBuf())
	if err != nil {
		return SyncBatch{}, err
	}
	if len(incoming) != 0 {
		if _, err := decodeCursor(incoming); err != nil {
			return SyncBatch{}, err
		}
	}
	var commands []SyncCommand
	for _, item := range list.GetList() {
		if item.CmdId == nil {
			return SyncBatch{}, errors.New("missing sync command id")
		}
		payload, err := pbwire.Unbuffer(item.GetCmdBuf())
		if err != nil {
			return SyncBatch{}, err
		}
		commands = append(commands, SyncCommand{ID: int32(*item.CmdId), Payload: payload})
	}
	if list.Count == nil || *list.Count != uint32(len(commands)) {
		return SyncBatch{}, errors.New("sync command count mismatch")
	}
	cursor, err := ApplyCursor(prior, incoming, code)
	if err != nil {
		return SyncBatch{}, err
	}
	sent := prior
	if len(sent) == 0 {
		sent = []byte{0}
	}
	return SyncBatch{
		Code:         code,
		Flags:        flags,
		Cursor:       cursor,
		Commands:     commands,
		Continuation: flags&7 != 0 && !bytes.Equal(incoming, sent),
	}, nil
}

type cursorPair struct {
	key   uint32
	value uint32
}

func decodeCursor(input []byte) ([]cursorPair, error) {
	var msg pb.SyncKeyList
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return nil, err
	}
	if msg.Count == nil {
		return nil, errors.New("missing sync cursor count")
	}
	var out []cursorPair
	for _, entry := range msg.GetList() {
		if entry.Key == nil || entry.Val == nil {
			return nil, errors.New("missing sync cursor entry")
		}
		out = append(out, cursorPair{key: *entry.Key, value: *entry.Val})
	}
	return out, nil
}

// ApplyCursor merges a returned SyncKey with the prior cursor.
func ApplyCursor(prior, incoming []byte, code int32) ([]byte, error) {
	if code == -2006 {
		return append([]byte(nil), incoming...), nil
	}
	if code != 0 {
		return nil, errors.New("unsupported sync status")
	}
	if len(incoming) == 0 {
		return append([]byte(nil), prior...), nil
	}
	if len(prior) == 0 {
		return append([]byte(nil), incoming...), nil
	}
	priorPairs, err := decodeCursor(prior)
	if err != nil {
		return nil, err
	}
	incomingPairs, err := decodeCursor(incoming)
	if err != nil {
		return nil, err
	}
	merged := make(map[uint32]uint32, len(priorPairs)+len(incomingPairs))
	for _, pair := range priorPairs {
		merged[pair.key] = pair.value
	}
	for _, pair := range incomingPairs {
		if pair.value > merged[pair.key] {
			merged[pair.key] = pair.value
		}
	}
	keys := make([]uint32, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	entries := make([]*pb.SyncKeyEntry, 0, len(keys))
	for _, key := range keys {
		entries = append(entries, &pb.SyncKeyEntry{
			Key: proto.Uint32(key),
			Val: proto.Uint32(merged[key]),
		})
	}
	return pbwire.MarshalBounded(&pb.SyncKeyList{
		Count: proto.Uint32(uint32(len(keys))),
		List:  entries,
	}, 0)
}

// AddMessage is one decoded AddMsg command (command ID 5).
type AddMessage struct {
	From            string
	To              string
	Peer            string
	SenderID        *string
	Outgoing        bool
	ServerMessageID *string
	Numbered1       int32
	MessageType     int32
	Content         []byte
	ContentText     *string
	Numbered6       uint32
	Numbered7       uint32
	InlineData      []byte
	CreatedAt       uint32
	MsgSource       []byte
	Opaque11        []byte
	Numbered13      *uint32
	Raw             []byte
}

// DecodeAddMessage parses command ID 5 for the given account.
func DecodeAddMessage(input []byte, ownUsername string) (AddMessage, error) {
	var msg pb.AddMsg
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return AddMessage{}, err
	}
	sk := func(field *pb.SKBuiltinString) ([]byte, error) {
		if field == nil {
			return nil, errors.New("missing message field")
		}
		if field.Value == nil {
			if len(field.ProtoReflect().GetUnknown()) > 0 {
				return nil, errors.New("missing message field")
			}
			return nil, nil
		}
		return append([]byte(nil), field.Value...), nil
	}
	fromRaw, err := sk(msg.GetFromUserName())
	if err != nil {
		return AddMessage{}, err
	}
	toRaw, err := sk(msg.GetToUserName())
	if err != nil {
		return AddMessage{}, err
	}
	if !utf8.Valid(fromRaw) || !utf8.Valid(toRaw) {
		return AddMessage{}, errors.New("invalid message identities")
	}
	from, to := string(fromRaw), string(toRaw)
	if from == "" || to == "" || len(from) > 512 || len(to) > 512 || ownUsername == "" {
		return AddMessage{}, errors.New("invalid message identities")
	}
	if msg.MsgType == nil {
		return AddMessage{}, errors.New("missing message type")
	}
	messageType := *msg.MsgType
	peer := from
	if messageType == 10000 {
		peer = from
	} else if from == ownUsername {
		peer = to
	}
	if from != ownUsername && to != ownUsername && !isGroupChatID(peer) {
		return AddMessage{}, errors.New("message does not match account")
	}
	content, err := sk(msg.GetContent())
	if err != nil {
		return AddMessage{}, err
	}
	var contentText *string
	if utf8.Valid(content) {
		value := string(content)
		contentText = &value
	}
	var serverID *string
	if msg.NewMsgId != nil && *msg.NewMsgId != 0 {
		s := stringifyUint(*msg.NewMsgId)
		serverID = &s
	}
	var numbered13 *uint32
	if msg.MsgSeq != nil {
		v := *msg.MsgSeq
		numbered13 = &v
	}
	if msg.MsgId == nil || msg.Status == nil || msg.ImgStatus == nil || msg.CreateTime == nil {
		return AddMessage{}, errors.New("missing add message metadata")
	}
	inline, err := pbwire.Unbuffer(msg.GetImgBuf())
	if err != nil {
		return AddMessage{}, err
	}
	var senderID *string
	if !isGroupChatID(from) {
		value := from
		senderID = &value
	}
	return AddMessage{
		From:            from,
		To:              to,
		Peer:            peer,
		SenderID:        senderID,
		Outgoing:        from == ownUsername,
		ServerMessageID: serverID,
		Numbered1:       *msg.MsgId,
		MessageType:     messageType,
		Content:         content,
		ContentText:     contentText,
		Numbered6:       *msg.Status,
		Numbered7:       *msg.ImgStatus,
		InlineData:      inline,
		CreatedAt:       *msg.CreateTime,
		MsgSource:       append([]byte(nil), msg.GetMsgSource()...),
		Opaque11:        append([]byte(nil), msg.GetPushContent()...),
		Numbered13:      numbered13,
		Raw:             append([]byte(nil), input...),
	}, nil
}

func isGroupChatID(value string) bool {
	return strings.HasSuffix(value, "@chatroom") || strings.HasSuffix(value, "@im.chatroom")
}

func stringifyUint(value uint64) string {
	var buf [20]byte
	i := len(buf)
	if value == 0 {
		return "0"
	}
	for value > 0 {
		i--
		buf[i] = byte('0' + value%10)
		value /= 10
	}
	return string(buf[i:])
}
