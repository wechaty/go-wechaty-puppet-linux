package client

import (
	"context"
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/wire"
	"google.golang.org/protobuf/proto"
)

func TestAccountClientPhase4ExtendedRPCs(t *testing.T) {
	state := testAccountState(t)
	client, err := NewAccountClient(state, AccountOptions{})
	if err != nil {
		t.Fatal(err)
	}
	baseOK := &pb.BaseResponse{Ret: proto.Int32(0)}
	client.rpc = func(_ context.Context, cgi uint16, path string, req []byte) ([]byte, error) {
		switch cgi {
		case 993:
			return proto.Marshal(&pb.SetChatRoomAnnouncementResponse{BaseResponse: baseOK})
		case 168:
			return proto.Marshal(&pb.RoomQRCodeResponse{
				BaseResponse:    baseOK,
				RevokeQrcodeUrl: []byte("https://weixin.qq.com/g/testroom"),
			})
		case 182:
			modContact, _ := proto.Marshal(&pb.ModContact{
				UserName:    pbwire.MakeSKString("alice"),
				NickName:    pbwire.MakeSKString("Alice"),
				LabelIdList: []byte("1,2"),
			})
			return proto.Marshal(&pb.GetContactResponse{
				BaseResponse:   baseOK,
				ContactCount:   proto.Uint32(1),
				ContactRawList: [][]byte{modContact},
				Ret:            []int32{0},
			})
		case 522:
			var sendReq pb.NewSendMsgRequest
			_ = pbwire.UnmarshalBounded(req, 0, &sendReq)
			item := sendReq.GetList()[0]
			return proto.Marshal(&pb.NewSendMsgResponse{
				BaseResponse: baseOK,
				Count:        proto.Uint32(1),
				List: []*pb.TextSendRespItem{{
					Ret:         proto.Int32(0),
					ToUserName:  item.GetToUserName(),
					MsgId:       proto.Uint32(1),
					ClientMsgId: proto.Uint32(item.GetClientMsgId()),
					CreateTime:  proto.Uint32(1700000000),
					Unknown_6:   proto.Uint32(0),
					Type:        proto.Uint32(42),
					NewMsgId:    proto.Uint64(998877),
				}},
			})
		case 222:
			return proto.Marshal(&pb.SendAppMsgResponse{
				BaseResponse: baseOK,
				ToUserName:   []byte("fwd-key-1"),
				MsgId:        proto.Uint32(1),
				CreateTime:   proto.Uint32(1700000000),
				NewMsgId:     proto.Uint64(776655),
			})
		case 639, 635:
			return proto.Marshal(&pb.GetContactLabelListResponse{
				BaseResponse: baseOK,
				LabelCount:   proto.Uint32(1),
				LabelPairList: []*pb.ContactLabelPair{{
					LabelName: []byte("VIP"),
					LabelId:   proto.Uint32(1),
				}},
			})
		case 636, 638:
			return proto.Marshal(&pb.ContactLabelAckResponse{BaseResponse: baseOK})
		default:
			t.Fatalf("unexpected cgi %d (%s)", cgi, path)
			return nil, nil
		}
	}

	if res, err := client.SetRoomAnnouncement(context.Background(), "room@chatroom", "Hello team"); err != nil || !res.Accepted {
		t.Fatalf("SetRoomAnnouncement = %+v, %v", res, err)
	}
	if qr, err := client.RoomQRCode(context.Background(), "room@chatroom"); err != nil || qr.URL != "https://weixin.qq.com/g/testroom" {
		t.Fatalf("RoomQRCode = %+v, %v", qr, err)
	}
	cardRes, cardXML, err := client.SendContactCard(context.Background(), "bob", "alice", SendTextOptions{IdempotencyKey: "card-1", CreatedAt: 1700000000})
	if err != nil || !cardRes.Accepted || !strings.Contains(cardXML, `username="alice"`) {
		t.Fatalf("SendContactCard = %+v, %q, %v", cardRes, cardXML, err)
	}
	locRes, locXML, err := client.SendLocation(context.Background(), "bob", 22.3, 114.2, "HK", "Central", 15, SendTextOptions{IdempotencyKey: "loc-1", CreatedAt: 1700000000})
	if err != nil || !locRes.Accepted || !strings.Contains(locXML, `poiname="HK"`) {
		t.Fatalf("SendLocation = %+v, %q, %v", locRes, locXML, err)
	}
	fwdRes, _, err := client.ForwardAppMessage(context.Background(), "bob", `<msg><appmsg><type>5</type><title>Link</title></appmsg></msg>`, SendAppOptions{IdempotencyKey: "fwd-key-1", CreatedAt: 1700000000})
	if err != nil || !fwdRes.Accepted || fwdRes.ServerMessageID == nil || *fwdRes.ServerMessageID != "776655" {
		t.Fatalf("ForwardAppMessage = %+v, %v", fwdRes, err)
	}
	labels, err := client.ListContactLabels(context.Background())
	if err != nil || len(labels) != 1 || labels[0].Name != "VIP" {
		t.Fatalf("ListContactLabels = %+v, %v", labels, err)
	}
	ids, err := client.ContactLabelIDs(context.Background(), "alice")
	if err != nil || len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("ContactLabelIDs = %v, %v", ids, err)
	}
	if _, err := client.AddContactLabels(context.Background(), []string{"VIP"}); err != nil {
		t.Fatal(err)
	}
	if err := client.SetContactLabels(context.Background(), "alice", []uint32{1}); err != nil {
		t.Fatal(err)
	}
	if err := client.DeleteContactLabels(context.Background(), []uint32{1}); err != nil {
		t.Fatal(err)
	}
	_ = wire.ClientMessageID([]byte("ok"))
}
