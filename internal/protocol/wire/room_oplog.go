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

// RoomRenameRequest builds the CGI 681 oplog rename operation.
func RoomRenameRequest(ownUsername, roomID, name string) ([]byte, error) {
	if err := validRoomIdentity(ownUsername); err != nil {
		return nil, err
	}
	if err := validGroupIdentity(roomID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) == "" || len(name) > maxRoomTitleBytes || !utf8.ValidString(name) {
		return nil, errors.New("invalid group title")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return nil, errors.New("invalid group title")
		}
	}
	payload, err := pbwire.MarshalBounded(&pb.ModChatRoomTopic{
		ChatRoomName:  pbwire.MakeSKString(roomID),
		ChatRoomTopic: pbwire.MakeSKString(name),
	}, 0)
	if err != nil {
		return nil, err
	}
	return roomOplogRequest(27, payload)
}

// RoomLeaveRequests builds the ordered CGI 681 oplog cleanup and quit steps.
func RoomLeaveRequests(ownUsername, roomID string) ([][]byte, error) {
	if err := validRoomIdentity(ownUsername); err != nil {
		return nil, err
	}
	if err := validGroupIdentity(roomID); err != nil {
		return nil, err
	}
	removeSelf, err := pbwire.MarshalBounded(&pb.QuitChatRoom{
		ChatRoomName: pbwire.MakeSKString(roomID),
		UserName:     pbwire.MakeSKString(ownUsername),
	}, 0)
	if err != nil {
		return nil, err
	}
	cleanup, err := pbwire.MarshalBounded(&pb.DelContactMsg{
		UserName: pbwire.MakeSKString(roomID),
	}, 0)
	if err != nil {
		return nil, err
	}
	first, err := roomOplogRequest(4, cleanup)
	if err != nil {
		return nil, err
	}
	second, err := roomOplogRequest(7, cleanup)
	if err != nil {
		return nil, err
	}
	third, err := roomOplogRequest(16, removeSelf)
	if err != nil {
		return nil, err
	}
	return [][]byte{first, second, third}, nil
}

func roomOplogRequest(opcode uint32, payload []byte) ([]byte, error) {
	return pbwire.MarshalBounded(&pb.RoomOplogRequest{
		Oplog: &pb.RoomOplogCmdList{
			Count: proto.Uint32(1),
			List: []*pb.RoomOplogCmdItem{{
				CmdId:  proto.Uint32(opcode),
				CmdBuf: pbwire.MakeBuffer(payload),
			}},
		},
	}, 0)
}

// DecodeRoomOplog parses one CGI 681 oplog reply. The outer status and the
// single signed command result are both checked; -433 remains uncertain.
func DecodeRoomOplog(input []byte) (RoomMutationResult, error) {
	var msg pb.RoomOplogResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return RoomMutationResult{}, err
	}
	if msg.Ret == nil {
		return RoomMutationResult{}, errors.New("missing oplog status")
	}
	code := *msg.Ret
	result := RoomMutationResult{ServiceCode: code}
	if code != 0 {
		result.Uncertain = code == -433
		return result, nil
	}
	ret := msg.GetOplogRet()
	if ret == nil || ret.Count == nil {
		return RoomMutationResult{}, errors.New("missing group command result")
	}
	values := ret.GetRet()
	if *ret.Count != 1 || len(values) != 1 {
		return RoomMutationResult{}, errors.New("invalid group command count")
	}
	result.Accepted = values[0] == 0
	result.ServiceCode = values[0]
	result.Uncertain = values[0] == -433
	return result, nil
}
