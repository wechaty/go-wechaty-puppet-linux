package wire

import (
	"encoding/binary"
	"errors"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

const (
	// PushCommandSelector is the long-link notification command carrying a
	// four-byte big-endian selector.
	PushCommandSelector uint32 = 24
	// PushCommandContactHint announces a contact metadata change (biz 11).
	PushCommandContactHint uint32 = 356
	// ContactReliableBiz is bit 11 of the action-11 ReliableNotify biz mask.
	ContactReliableBiz uint64 = 1 << 11
	// ContactSyncSelector is the historical contact-sync bit used in tests.
	ContactSyncSelector uint32 = 0x20004
)

// PushNotification is one decoded long-link notification.
type PushNotification struct {
	Command  uint32
	Selector uint32
}

// DecodePushNotification parses a notification packet. Unknown or irrelevant
// commands return ok=false and no error.
func DecodePushNotification(command, sequence uint32, payload []byte) (PushNotification, bool, error) {
	if sequence != 0 {
		return PushNotification{}, false, nil
	}
	switch command {
	case PushCommandSelector:
		if len(payload) != 4 {
			return PushNotification{}, false, errors.New("invalid push selector")
		}
		selector := binary.BigEndian.Uint32(payload)
		if selector&7 == 0 {
			return PushNotification{}, false, nil
		}
		return PushNotification{Command: command, Selector: selector}, true, nil
	case PushCommandContactHint:
		if len(payload) > 128*1024 {
			return PushNotification{}, false, errors.New("contact hint exceeds limit")
		}
		var msg pb.NewNotifyPush
		if err := pbwire.UnmarshalBounded(payload, 0, &msg); err != nil {
			return PushNotification{}, false, err
		}
		if msg.Kind == nil {
			return PushNotification{}, false, errors.New("missing push notification kind")
		}
		if *msg.Kind != 11 || len(msg.Notice) == 0 {
			return PushNotification{}, false, nil
		}
		var notice pb.SyncNoticeBody
		if err := pbwire.UnmarshalBounded(msg.Notice, 0, &notice); err != nil {
			return PushNotification{}, false, err
		}
		if notice.SelectorMask == nil || (*notice.SelectorMask&ContactReliableBiz) == 0 {
			return PushNotification{}, false, nil
		}
		var selector uint32
		if len(notice.SelectorInfo) > 0 {
			var info pb.SyncNoticeSelector
			if err := pbwire.UnmarshalBounded(notice.SelectorInfo, 0, &info); err != nil {
				return PushNotification{}, false, err
			}
			if info.Selector != nil {
				selector = *info.Selector
			}
		}
		return PushNotification{Command: command, Selector: selector}, true, nil
	default:
		return PushNotification{}, false, nil
	}
}

// Heartbeat is one decoded CGI 518 heartbeat reply.
type Heartbeat struct {
	NextInterval uint32
	Selector     uint32
}

// HeartbeatRequest builds the CGI 518 heartbeat request carried on the long link.
func HeartbeatRequest(profile *DeviceProfile, uin uint32, cursor []byte) ([]byte, error) {
	if len(cursor) > 65536 {
		return nil, errors.New("invalid heartbeat cursor")
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.HeartbeatRequest{
		BaseRequest: base,
		TimeStamp:   proto.Uint32(UnixTime()),
		KeyBuf:      pbwire.MakeBuffer(cursor),
	}, 0)
}

// DecodeHeartbeat parses a CGI 518 response and preserves service rejections.
func DecodeHeartbeat(input []byte) (Heartbeat, error) {
	var msg pb.HeartbeatResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return Heartbeat{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return Heartbeat{}, err
	}
	if err := checkCode("heartbeat", code); err != nil {
		return Heartbeat{}, err
	}
	if msg.NextTime == nil {
		return Heartbeat{}, errors.New("invalid heartbeat interval")
	}
	if msg.Selector == nil {
		return Heartbeat{}, errors.New("invalid heartbeat selector")
	}
	return Heartbeat{NextInterval: *msg.NextTime, Selector: *msg.Selector}, nil
}
