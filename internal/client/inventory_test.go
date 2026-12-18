package client

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

type staticAvatarDoer struct {
	resp *http.Response
	err  error
}

func (s *staticAvatarDoer) Do(*http.Request) (*http.Response, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.resp, nil
}

func TestDownloadAvatarURLValidation(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.SetRGBA(0, 0, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes := buf.Bytes()

	header := make(http.Header)
	header.Set("Content-Length", strconv.Itoa(len(pngBytes)))
	doer := &staticAvatarDoer{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     header,
		Body:       io.NopCloser(bytes.NewReader(pngBytes)),
	}}
	got, mediaType, err := DownloadAvatarURLWithDoer(context.Background(), "https://wx.qlogo.cn/head/1", doer)
	if err != nil || mediaType != "image/png" || !bytes.Equal(got, pngBytes) {
		t.Fatalf("download = %d bytes, %q, %v", len(got), mediaType, err)
	}

	// Reject gzip content-encoding.
	gzipHeader := make(http.Header)
	gzipHeader.Set("Content-Encoding", "gzip")
	if _, _, err := DownloadAvatarURLWithDoer(context.Background(), "https://wx.qlogo.cn/head/1", &staticAvatarDoer{
		resp: &http.Response{StatusCode: http.StatusOK, Header: gzipHeader, Body: io.NopCloser(bytes.NewReader(pngBytes))},
	}); err == nil {
		t.Fatal("gzip avatar accepted")
	}

	// Reject disallowed host.
	if _, _, err := DownloadAvatarURLWithDoer(context.Background(), "https://evil.invalid/head/1", doer); err == nil {
		t.Fatal("disallowed host accepted")
	}
}

func TestAccountClientInventoryRPCs(t *testing.T) {
	client, err := NewAccountClient(testAccountState(t), AccountOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()

	baseZero := &pb.BaseResponse{Ret: proto.Int32(0)}
	client.rpc = func(_ context.Context, cgi uint16, path string, _ []byte) ([]byte, error) {
		switch cgi {
		case 851:
			if path != "/cgi-bin/micromsg-bin/initcontact" {
				t.Fatalf("path = %s", path)
			}
			return proto.Marshal(&pb.InitContactResp{
				BaseResponse:              baseZero,
				CurrentWxContactSeq:       proto.Uint32(1),
				CurrentChatRoomContactSeq: proto.Uint32(2),
				ContinueFlag:              proto.Uint32(0),
				ContactUsernameList:       [][]byte{[]byte("alice"), []byte("room@chatroom")},
			})
		case 182:
			rec, _ := proto.Marshal(&pb.ModContact{
				UserName:      pbwire.MakeSKString("alice"),
				NickName:      pbwire.MakeSKString("Alice"),
				BigHeadImgUrl: []byte("https://wx.qlogo.cn/a"),
			})
			return proto.Marshal(&pb.GetContactResponse{
				BaseResponse:   baseZero,
				ContactCount:   proto.Uint32(1),
				ContactRawList: [][]byte{rec},
			})
		case 551:
			member, _ := proto.Marshal(&pb.ChatRoomMemberEntry{
				UserName:           []byte("alice"),
				NickName:           []byte("Alice"),
				DisplayName:        []byte("AliceRoom"),
				ChatroomMemberFlag: proto.Uint32(1),
			})
			return proto.Marshal(&pb.GetChatRoomMemberDetailResponse{
				BaseResponse:     baseZero,
				ChatroomUserName: []byte("room@chatroom"),
				ServerVersion:    proto.Uint32(3),
				NewChatroomData: &pb.ChatRoomMemberData{
					MemberCount:   proto.Uint32(1),
					MemberRawList: [][]byte{member},
				},
				ChatRoomOwner: []byte("alice"),
			})
		case 223:
			return proto.Marshal(&pb.GetChatRoomInfoDetailResponse{
				BaseResponse:        baseZero,
				Announcement:        []byte("Room Rules"),
				ChatroomInfoVersion: proto.Uint32(2),
				AnnouncementEditor:  []byte("alice"),
			})
		default:
			t.Fatalf("unexpected cgi %d", cgi)
			return nil, nil
		}
	}

	page, err := client.InitContacts(context.Background(), 0, 0)
	if err != nil || len(page.Usernames) != 2 {
		t.Fatalf("InitContacts = %+v, %v", page, err)
	}
	contacts, err := client.LookupContacts(context.Background(), []string{"alice"})
	if err != nil || len(contacts) != 1 || contacts[0].Nickname != "Alice" {
		t.Fatalf("LookupContacts = %+v, %v", contacts, err)
	}
	roster, err := client.LookupRoom(context.Background(), "room@chatroom", 0)
	if err != nil || roster.Owner != "alice" || len(roster.Members) != 1 {
		t.Fatalf("LookupRoom = %+v, %v", roster, err)
	}
	detail, err := client.GroupDetail(context.Background(), "room@chatroom")
	if err != nil || detail.Announcement != "Room Rules" {
		t.Fatalf("GroupDetail = %+v, %v", detail, err)
	}
}
