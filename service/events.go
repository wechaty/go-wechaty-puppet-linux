package service

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"

	pbwechatypuppet "github.com/wechaty/go-grpc/wechaty/puppet"
	wechatypuppet "github.com/wechaty/go-wechaty/wechaty-puppet"
	"github.com/wechaty/go-wechaty/wechaty-puppet/events"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"
)

type registeredListener struct {
	name     events.EventName
	listener events.Listener
}

type eventHub struct {
	puppet    wechatypuppet.IPuppetAbstract
	queueSize int
	logger    Logger

	mu          sync.Mutex
	closed      bool
	lastScan    *pbwechatypuppet.EventResponse
	subscribers map[chan *pbwechatypuppet.EventResponse]struct{}
	listeners   []registeredListener
	target      *atomic.Pointer[eventHub]
	ready       bool
	backlog     []*pbwechatypuppet.EventResponse
	overflow    atomic.Uint64
}

func newEventHub(puppet wechatypuppet.IPuppetAbstract, queueSize int, logger Logger) *eventHub {
	h := &eventHub{
		puppet:      puppet,
		queueSize:   queueSize,
		logger:      logger,
		subscribers: make(map[chan *pbwechatypuppet.EventResponse]struct{}),
	}
	h.target = new(atomic.Pointer[eventHub])
	h.target.Store(h)
	h.ready = puppet.SelfID() != ""
	h.attach()
	return h
}

func (h *eventHub) attach() {
	bindings := []struct {
		name      schemas.PuppetEventName
		eventType pbwechatypuppet.EventType
	}{
		{schemas.PuppetEventNameScan, pbwechatypuppet.EventType_EVENT_TYPE_SCAN},
		{schemas.PuppetEventNameLogin, pbwechatypuppet.EventType_EVENT_TYPE_LOGIN},
		{schemas.PuppetEventNameLogout, pbwechatypuppet.EventType_EVENT_TYPE_LOGOUT},
		{schemas.PuppetEventNameMessage, pbwechatypuppet.EventType_EVENT_TYPE_MESSAGE},
		{schemas.PuppetEventNameFriendship, pbwechatypuppet.EventType_EVENT_TYPE_FRIENDSHIP},
		{schemas.PuppetEventNameRoomInvite, pbwechatypuppet.EventType_EVENT_TYPE_ROOM_INVITE},
		{schemas.PuppetEventNameRoomJoin, pbwechatypuppet.EventType_EVENT_TYPE_ROOM_JOIN},
		{schemas.PuppetEventNameRoomLeave, pbwechatypuppet.EventType_EVENT_TYPE_ROOM_LEAVE},
		{schemas.PuppetEventNameRoomTopic, pbwechatypuppet.EventType_EVENT_TYPE_ROOM_TOPIC},
		{schemas.PuppetEventNameDong, pbwechatypuppet.EventType_EVENT_TYPE_DONG},
		{schemas.PuppetEventNameError, pbwechatypuppet.EventType_EVENT_TYPE_ERROR},
		{schemas.PuppetEventNameHeartbeat, pbwechatypuppet.EventType_EVENT_TYPE_HEARTBEAT},
		{schemas.PuppetEventNameReady, pbwechatypuppet.EventType_EVENT_TYPE_READY},
		{schemas.PuppetEventNameReset, pbwechatypuppet.EventType_EVENT_TYPE_RESET},
		{schemas.PuppetEventNameDirty, pbwechatypuppet.EventType_EVENT_TYPE_DIRTY},
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	target := h.target
	for _, b := range bindings {
		evType := b.eventType
		evName := b.name
		fn := events.Listener(func(args ...interface{}) {
			if active := target.Load(); active != nil {
				active.handleEvent(evType, args...)
			}
		})
		h.puppet.On(evName, fn)
		h.listeners = append(h.listeners, registeredListener{
			name:     evName,
			listener: fn,
		})
	}
}

func (h *eventHub) Close() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	h.target.Store(nil)
	h.backlog = nil
	subs := h.subscribers
	h.subscribers = nil
	h.lastScan = nil
	h.mu.Unlock()

	// Legacy external emitters read listener maps without locking. Disarm
	// their tiny forwarding closures instead of mutating a live map.
	if safe, ok := h.puppet.(interface {
		RemoveListenerSafe(events.EventName, events.Listener)
	}); ok {
		for _, l := range h.listeners {
			safe.RemoveListenerSafe(l.name, l.listener)
		}
	}
	h.listeners = nil
	for ch := range subs {
		close(ch)
	}
}

func (h *eventHub) subscribe() (<-chan *pbwechatypuppet.EventResponse, []*pbwechatypuppet.EventResponse, func()) {
	ch := make(chan *pbwechatypuppet.EventResponse, h.queueSize)

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		close(ch)
		return ch, nil, func() {}
	}
	h.subscribers[ch] = struct{}{}

	var initial []*pbwechatypuppet.EventResponse
	if selfID := h.puppet.SelfID(); selfID != "" {
		if payload, err := json.Marshal(map[string]interface{}{"contactId": selfID}); err == nil {
			initial = append(initial, &pbwechatypuppet.EventResponse{
				Type:    pbwechatypuppet.EventType_EVENT_TYPE_LOGIN,
				Payload: string(payload),
			})
		}
		if h.ready {
			initial = append(initial, &pbwechatypuppet.EventResponse{
				Type:    pbwechatypuppet.EventType_EVENT_TYPE_READY,
				Payload: `{}`,
			})
		}
		initial = append(initial, h.backlog...)
		h.backlog = nil
	} else if h.lastScan != nil {
		initial = append(initial, h.lastScan)
	}
	h.mu.Unlock()

	unsubscribe := func() {
		h.mu.Lock()
		if h.subscribers != nil {
			if _, ok := h.subscribers[ch]; ok {
				delete(h.subscribers, ch)
				close(ch)
			}
		}
		h.mu.Unlock()
	}
	return ch, initial, unsubscribe
}

func (h *eventHub) handleEvent(evType pbwechatypuppet.EventType, args ...interface{}) {
	var raw interface{}
	if len(args) > 0 {
		raw = args[0]
	}
	payloadJSON, err := encodeEventPayload(evType, raw)
	if err != nil {
		if h.logger != nil {
			h.logger.Printf("service: encode event %s failed: %v", evType, err)
		}
		return
	}

	ev := &pbwechatypuppet.EventResponse{
		Type:    evType,
		Payload: payloadJSON,
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return
	}
	switch evType {
	case pbwechatypuppet.EventType_EVENT_TYPE_SCAN:
		switch scanStatusOf(raw) {
		case schemas.ScanStatusWaiting, schemas.ScanStatusScanned:
			h.lastScan = ev
		case schemas.ScanStatusTimeout, schemas.ScanStatusCancel, schemas.ScanStatusConfirmed:
			h.lastScan = nil
		default:
			h.lastScan = ev
		}
	case pbwechatypuppet.EventType_EVENT_TYPE_LOGIN, pbwechatypuppet.EventType_EVENT_TYPE_LOGOUT:
		h.lastScan = nil
		h.ready = false
		h.backlog = nil
	case pbwechatypuppet.EventType_EVENT_TYPE_READY:
		h.ready = true
	}
	for ch := range h.subscribers {
		select {
		case ch <- ev:
		default:
			h.overflow.Add(1)
			if evType != pbwechatypuppet.EventType_EVENT_TYPE_HEARTBEAT && evType != pbwechatypuppet.EventType_EVENT_TYPE_DONG {
				delete(h.subscribers, ch)
				close(ch)
			}
		}
	}
	if len(h.subscribers) == 0 && evType == pbwechatypuppet.EventType_EVENT_TYPE_MESSAGE {
		if len(h.backlog) >= h.queueSize {
			h.backlog = h.backlog[1:]
			h.overflow.Add(1)
		}
		h.backlog = append(h.backlog, ev)
	}

}

func scanStatusOf(raw interface{}) schemas.ScanStatus {
	switch v := raw.(type) {
	case *schemas.EventScanPayload:
		if v != nil {
			return v.Status
		}
	case schemas.EventScanPayload:
		return v.Status
	}
	return schemas.ScanStatusUnknown
}

func encodeEventPayload(evType pbwechatypuppet.EventType, raw interface{}) (string, error) {
	var m map[string]interface{}
	switch v := raw.(type) {
	case nil:
		m = map[string]interface{}{}
	case *schemas.EventScanPayload:
		if v != nil {
			m = map[string]interface{}{
				"qrcode": v.QrCode,
				"status": v.Status,
				"data":   v.Data,
			}
		}
	case schemas.EventScanPayload:
		m = map[string]interface{}{
			"qrcode": v.QrCode,
			"status": v.Status,
			"data":   v.Data,
		}
	case *schemas.EventLoginPayload:
		if v != nil {
			m = map[string]interface{}{"contactId": v.ContactId}
		}
	case schemas.EventLoginPayload:
		m = map[string]interface{}{"contactId": v.ContactId}
	case *schemas.EventLogoutPayload:
		if v != nil {
			m = map[string]interface{}{"contactId": v.ContactId, "data": v.Data}
		}
	case schemas.EventLogoutPayload:
		m = map[string]interface{}{"contactId": v.ContactId, "data": v.Data}
	case *schemas.EventMessagePayload:
		if v != nil {
			m = map[string]interface{}{"messageId": v.MessageId}
		}
	case schemas.EventMessagePayload:
		m = map[string]interface{}{"messageId": v.MessageId}
	case *schemas.EventFriendshipPayload:
		if v != nil {
			m = map[string]interface{}{"friendshipId": v.FriendshipID}
		}
	case schemas.EventFriendshipPayload:
		m = map[string]interface{}{"friendshipId": v.FriendshipID}
	case *schemas.EventRoomInvitePayload:
		if v != nil {
			m = map[string]interface{}{"roomInvitationId": v.RoomInvitationId}
		}
	case schemas.EventRoomInvitePayload:
		m = map[string]interface{}{"roomInvitationId": v.RoomInvitationId}
	case *schemas.EventRoomJoinPayload:
		if v != nil {
			m = map[string]interface{}{
				"inviteeIdList": v.InviteeIdList,
				"inviterId":     v.InviterId,
				"roomId":        v.RoomId,
				"timestamp":     v.Timestamp,
			}
		}
	case schemas.EventRoomJoinPayload:
		m = map[string]interface{}{
			"inviteeIdList": v.InviteeIdList,
			"inviterId":     v.InviterId,
			"roomId":        v.RoomId,
			"timestamp":     v.Timestamp,
		}
	case *schemas.EventRoomLeavePayload:
		if v != nil {
			m = map[string]interface{}{
				"removeeIdList": v.RemoveeIdList,
				"removerId":     v.RemoverId,
				"roomId":        v.RoomId,
				"timestamp":     v.Timestamp,
			}
		}
	case schemas.EventRoomLeavePayload:
		m = map[string]interface{}{
			"removeeIdList": v.RemoveeIdList,
			"removerId":     v.RemoverId,
			"roomId":        v.RoomId,
			"timestamp":     v.Timestamp,
		}
	case *schemas.EventRoomTopicPayload:
		if v != nil {
			m = map[string]interface{}{
				"changerId": v.ChangerId,
				"newTopic":  v.NewTopic,
				"oldTopic":  v.OldTopic,
				"roomId":    v.RoomId,
				"timestamp": v.Timestamp,
			}
		}
	case schemas.EventRoomTopicPayload:
		m = map[string]interface{}{
			"changerId": v.ChangerId,
			"newTopic":  v.NewTopic,
			"oldTopic":  v.OldTopic,
			"roomId":    v.RoomId,
			"timestamp": v.Timestamp,
		}
	case *schemas.EventDirtyPayload:
		if v != nil {
			m = map[string]interface{}{
				"payloadType": v.PayloadType,
				"payloadId":   v.PayloadId,
			}
		}
	case schemas.EventDirtyPayload:
		m = map[string]interface{}{
			"payloadType": v.PayloadType,
			"payloadId":   v.PayloadId,
		}
	case *schemas.BaseEventPayload:
		if v != nil {
			m = map[string]interface{}{"data": v.Data}
		}
	case schemas.BaseEventPayload:
		m = map[string]interface{}{"data": v.Data}
	default:
		return "", fmt.Errorf("unexpected payload type %T for event %s", raw, evType)
	}
	if m == nil {
		m = map[string]interface{}{}
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}
