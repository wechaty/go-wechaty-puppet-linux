package wire

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

const (
	// VoiceDownloadChunkBytes is the CGI 128 downloadvoice chunk ceiling.
	VoiceDownloadChunkBytes = 32 * 1024
	// VoiceUploadChunkBytes is the CGI 127 uploadvoice chunk ceiling.
	VoiceUploadChunkBytes = 32 * 1024
	// MaxVoiceMessageBytes matches upstream MAX_MESSAGE_BYTES for voice download.
	MaxVoiceMessageBytes = 16 * 1024 * 1024
	// MaxVoiceNoteBytes is the bounded 60-second SILK upload ceiling (256 KiB).
	MaxVoiceNoteBytes = 256 * 1024
	// MaxVoiceNoteMS is the 60-second voice note duration limit.
	MaxVoiceNoteMS = 60_000
	// MaxReservedFileBytes is the large-file reservation ceiling (512 MiB).
	MaxReservedFileBytes = 512 * 1024 * 1024
)

// ErrVoiceCancelled reports a terminal CancelFlag=1 on CGI 128 downloadvoice.
var ErrVoiceCancelled = errors.New("voice_cancelled")

// VoiceChunk is one decoded CGI 128 downloadvoice reply chunk.
type VoiceChunk struct {
	Offset         uint32
	NextOffset     uint32
	TotalLength    uint32
	Complete       bool
	Bytes          []byte
	EchoedServerID string
	OffsetMatches  bool
}

func voiceRange(total, offset uint32) (uint32, error) {
	if total == 0 || total > MaxVoiceMessageBytes || offset >= total {
		return 0, errors.New("invalid voice range")
	}
	rem := total - offset
	if rem > VoiceDownloadChunkBytes {
		rem = VoiceDownloadChunkBytes
	}
	return rem, nil
}

// VoiceDownloadRequest builds CGI 128 /cgi-bin/micromsg-bin/downloadvoice.
func VoiceDownloadRequest(profile *DeviceProfile, uin uint32, serverID uint64, total, offset uint32) ([]byte, error) {
	if serverID == 0 {
		return nil, errors.New("missing voice server ID")
	}
	length, err := voiceRange(total, offset)
	if err != nil {
		return nil, err
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.DownloadVoiceRequest{
		MsgId:       proto.Uint32(0),
		Offset:      proto.Uint32(offset),
		Length:      proto.Uint32(length),
		BaseRequest: base,
		NewMsgId:    proto.Uint64(serverID),
	}, 0)
}

// DecodeVoiceDownload decodes one CGI 128 downloadvoice reply chunk.
func DecodeVoiceDownload(input []byte, serverID uint64, total, offset uint32) (VoiceChunk, error) {
	if _, err := voiceRange(total, offset); err != nil {
		return VoiceChunk{}, err
	}
	var msg pb.DownloadVoiceResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return VoiceChunk{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return VoiceChunk{}, err
	}
	if err := checkCode("voice", code); err != nil {
		return VoiceChunk{}, err
	}
	if msg.CancelFlag != nil && *msg.CancelFlag == 1 {
		return VoiceChunk{}, ErrVoiceCancelled
	}
	var payload []byte
	if buf := msg.GetData(); buf != nil && buf.Buffer != nil {
		payload = append([]byte(nil), buf.Buffer...)
	}
	if len(payload) > MaxVoiceMessageBytes {
		return VoiceChunk{}, errors.New("voice response length invalid")
	}
	echoed := ""
	if msg.NewMsgId != nil && *msg.NewMsgId != 0 {
		if *msg.NewMsgId != serverID {
			return VoiceChunk{}, errors.New("foreign voice server ID")
		}
		echoed = stringifyUint(*msg.NewMsgId)
	}
	chunkLen := uint64(len(payload))
	nextOffset := uint64(offset) + chunkLen
	if nextOffset > MaxVoiceMessageBytes {
		return VoiceChunk{}, errors.New("voice chunk overflow")
	}
	offsetMatches := true
	if msg.Offset != nil {
		offsetMatches = *msg.Offset == offset
	}
	totalOut := total
	if uint32(nextOffset) > totalOut {
		totalOut = uint32(nextOffset)
	}
	return VoiceChunk{
		Offset:         offset,
		NextOffset:     uint32(nextOffset),
		TotalLength:    totalOut,
		Complete:       len(payload) > 0 && uint32(nextOffset) >= total,
		Bytes:          payload,
		EchoedServerID: echoed,
		OffsetMatches:  offsetMatches,
	}, nil
}

// VoiceUpload tracks one multi-range CGI 127 uploadvoice state machine.
type VoiceUpload struct {
	destination string
	clientID    string
	createdAt   uint32
	durationMS  uint32
	encoded     []byte
	offset      int
	serverMsgID uint32
	hasServerID bool
	newMsgID    uint64
	hasNewMsgID bool
}

// NewVoiceUpload validates a WeChat-prefixed SILK v3 stream and initializes a
// multi-range CGI 127 uploadvoice state machine.
func NewVoiceUpload(destination, clientID string, createdAt, durationMS uint32, encoded []byte) (*VoiceUpload, error) {
	if _, err := text(destination, 512, false); err != nil {
		return nil, err
	}
	if _, err := text(clientID, 128, false); err != nil {
		return nil, err
	}
	if len(clientID) < 16 {
		return nil, errors.New("invalid voice client ID")
	}
	for i := 0; i < len(clientID); i++ {
		b := clientID[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
			(b >= '0' && b <= '9') || b == '_' || b == '-' {
			continue
		}
		return nil, errors.New("invalid voice client ID")
	}
	if createdAt == 0 || durationMS == 0 || durationMS > MaxVoiceNoteMS ||
		len(encoded) < 12 || len(encoded) > MaxVoiceNoteBytes ||
		encoded[0] != 2 || string(encoded[1:10]) != "#!SILK_V3" {
		return nil, errors.New("unsupported bounded SILK voice profile")
	}
	return &VoiceUpload{
		destination: destination,
		clientID:    clientID,
		createdAt:   createdAt,
		durationMS:  durationMS,
		encoded:     append([]byte(nil), encoded...),
	}, nil
}

// IsFinal reports whether the next Request carries the final range (endflag=1).
func (v *VoiceUpload) IsFinal() bool {
	end := v.offset + VoiceUploadChunkBytes
	if end > len(v.encoded) {
		end = len(v.encoded)
	}
	return end == len(v.encoded)
}

// Request builds the next CGI 127 uploadvoice protobuf request.
func (v *VoiceUpload) Request(profile *DeviceProfile, uin uint32, ownUsername string) ([]byte, error) {
	own, err := text(ownUsername, 256, false)
	if err != nil {
		return nil, err
	}
	end := v.offset + VoiceUploadChunkBytes
	if end > len(v.encoded) {
		end = len(v.encoded)
	}
	chunk := v.encoded[v.offset:end]
	client := []byte(v.clientID)
	endFlag := uint32(0)
	if end == len(v.encoded) {
		endFlag = 1
	}
	req := &pb.UploadVoiceRequest{
		FromUserName: pbwire.NonNilBytes(own),
		ToUserName:   []byte(v.destination),
		Offset:       proto.Uint32(uint32(v.offset)),
		Length:       proto.Uint32(uint32(len(chunk))),
		ClientMsgId:  pbwire.NonNilBytes(client),
		VoiceLength:  proto.Uint32(v.durationMS),
		Data:         pbwire.MakeBuffer(chunk),
		EndFlag:      proto.Uint32(endFlag),
		BaseRequest:  nil,
		CancelFlag:   proto.Uint32(0),
		ForwardFlag:  proto.Uint32(4),
		VoiceFormat:  proto.Uint32(0),
		UicreateTime: proto.Uint32(0),
		CreateTime:   proto.Uint32(v.createdAt),
		ReqTime:      []byte{},
	}
	basePB, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	req.BaseRequest = basePB
	if v.hasServerID {
		req.MsgId = proto.Uint32(v.serverMsgID)
	}
	if v.offset == 0 {
		req.ClientMsgIdBuf = pbwire.MakeBuffer(client)
	}
	return pbwire.MarshalBounded(req, 0)
}

// VoiceSendResult is one decoded final CGI 127 uploadvoice result.
type VoiceSendResult struct {
	Accepted        bool
	NeedsReview     bool
	ServiceCode     int32
	ServerMessageID *string
	ClientIDMatches bool
}

// AcceptReply advances the upload state machine with one CGI 127 reply.
// Returns (nil, nil) when another range must be sent, or (result, nil) on
// final completion or rejection.
func (v *VoiceUpload) AcceptReply(input []byte) (*VoiceSendResult, error) {
	continued := v.offset > 0
	if v.IsFinal() {
		res, err := DecodeVoiceSend(input, v.clientID)
		if err != nil {
			return nil, err
		}
		changed := v.hasNewMsgID && (res.ServerMessageID == nil || *res.ServerMessageID != stringifyUint(v.newMsgID))
		if (continued && !res.Accepted) || changed {
			res.Accepted = false
			res.NeedsReview = true
		}
		return &res, nil
	}
	var msg pb.UploadVoiceResponse
	code, err := decodeVoiceReply(input, &msg)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return &VoiceSendResult{
			Accepted:    false,
			NeedsReview: continued,
			ServiceCode: code,
		}, nil
	}
	if msg.EndFlag != nil && *msg.EndFlag != 0 {
		return nil, errors.New("voice upload ended before its last range")
	}
	if msg.MsgId != nil && *msg.MsgId != 0 {
		id := *msg.MsgId
		if v.hasServerID && v.serverMsgID != id {
			return nil, errors.New("voice upload message ID changed")
		}
		v.serverMsgID = id
		v.hasServerID = true
	}
	if msg.NewMsgId != nil && *msg.NewMsgId != 0 {
		id := *msg.NewMsgId
		if v.hasNewMsgID && v.newMsgID != id {
			return nil, errors.New("voice upload new message ID changed")
		}
		v.newMsgID = id
		v.hasNewMsgID = true
	}
	end := v.offset + VoiceUploadChunkBytes
	if end > len(v.encoded) {
		end = len(v.encoded)
	}
	v.offset = end
	return nil, nil
}

func decodeVoiceReply(input []byte, msg *pb.UploadVoiceResponse) (int32, error) {
	if err := pbwire.UnmarshalBounded(input, 0, msg); err != nil {
		return 0, err
	}
	return pbwire.BaseCode(msg.GetBaseResponse())
}

// DecodeVoiceSend decodes the final CGI 127 uploadvoice reply.
func DecodeVoiceSend(input []byte, clientID string) (VoiceSendResult, error) {
	var msg pb.UploadVoiceResponse
	code, err := decodeVoiceReply(input, &msg)
	if err != nil {
		return VoiceSendResult{}, err
	}
	if code != 0 {
		return VoiceSendResult{ServiceCode: code}, nil
	}
	if msg.Offset == nil || msg.Length == nil || msg.CreateTime == nil ||
		msg.MsgId == nil || msg.VoiceLength == nil || msg.EndFlag == nil {
		return VoiceSendResult{}, errors.New("invalid voice send response")
	}
	if msg.NewMsgId == nil || *msg.NewMsgId == 0 {
		return VoiceSendResult{}, errors.New("accepted voice response has no server ID")
	}
	id := *msg.NewMsgId
	matches := 0
	for _, raw := range [][]byte{msg.FromUserName, msg.ToUserName, msg.ClientMsgId} {
		if raw == nil {
			continue
		}
		if !utf8.Valid(raw) {
			return VoiceSendResult{}, errors.New("invalid voice response text")
		}
		if string(raw) == clientID {
			matches++
		}
	}
	serverID := stringifyUint(id)
	return VoiceSendResult{
		Accepted:        matches == 1,
		NeedsReview:     matches != 1,
		ServerMessageID: &serverID,
		ClientIDMatches: matches == 1,
	}, nil
}

// VideoSendParams holds validated CDN metadata for CGI 149 uploadvideo.
type VideoSendParams struct {
	Destination string
	ClientID    string
	PlaySeconds uint32
	VideoFileID string
	VideoAESKey []byte
	VideoMD5    string
	VideoBytes  uint32
	ThumbFileID string
	ThumbAESKey []byte
	ThumbBytes  uint32
	ThumbWidth  uint32
	ThumbHeight uint32
}

// VideoSendRequest builds CGI 149 /cgi-bin/micromsg-bin/uploadvideo.
func VideoSendRequest(profile *DeviceProfile, uin uint32, ownUsername string, params VideoSendParams) ([]byte, error) {
	own, err := text(ownUsername, 256, false)
	if err != nil {
		return nil, err
	}
	dest, err := text(params.Destination, 512, false)
	if err != nil {
		return nil, err
	}
	cid, err := text(params.ClientID, 1024, false)
	if err != nil {
		return nil, err
	}
	if params.PlaySeconds == 0 || params.VideoBytes == 0 || params.ThumbBytes == 0 ||
		params.ThumbWidth == 0 || params.ThumbHeight == 0 ||
		params.ThumbWidth > 8192 || params.ThumbHeight > 8192 ||
		len(params.VideoAESKey) != 16 || len(params.ThumbAESKey) != 16 ||
		!validHex32(params.VideoMD5) {
		return nil, errors.New("invalid video send parameters")
	}
	videoID, err := text(params.VideoFileID, 8192, false)
	if err != nil {
		return nil, err
	}
	thumbID, err := text(params.ThumbFileID, 8192, false)
	if err != nil {
		return nil, err
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.UploadVideoRequest{
		BaseRequest:       base,
		ClientMsgId:       pbwire.NonNilBytes(cid),
		FromUserName:      pbwire.NonNilBytes(own),
		ToUserName:        pbwire.NonNilBytes(dest),
		ThumbTotalLen:     proto.Uint32(params.ThumbBytes),
		ThumbStartPos:     proto.Uint32(0),
		ThumbData:         pbwire.MakeBuffer(nil),
		VideoTotalLen:     proto.Uint32(params.VideoBytes),
		VideoStartPos:     proto.Uint32(0),
		VideoData:         pbwire.MakeBuffer(nil),
		PlayLength:        proto.Uint32(params.PlaySeconds),
		NetworkEnv:        proto.Uint32(1),
		CameraType:        proto.Uint32(0),
		FuncFlag:          proto.Uint32(0),
		MsgSource:         []byte{},
		CdnVideoUrl:       pbwire.NonNilBytes(videoID),
		AesKey:            []byte(hex.EncodeToString(params.VideoAESKey)),
		EncryVer:          proto.Int32(1),
		CdnThumbUrl:       pbwire.NonNilBytes(thumbID),
		CdnThumbImgSize:   proto.Int32(int32(params.ThumbBytes)),
		CdnThumbImgHeight: proto.Int32(int32(params.ThumbHeight)),
		CdnThumbImgWidth:  proto.Int32(int32(params.ThumbWidth)),
		CdnThumbAesKey:    []byte(hex.EncodeToString(params.ThumbAESKey)),
		VideoMd5:          []byte(strings.ToLower(params.VideoMD5)),
		SendMsgExtra:      []byte{},
		HitMd5:            proto.Uint32(0),
	}, 0)
}

// DecodeVideoSend decodes a CGI 149 uploadvideo reply.
func DecodeVideoSend(input []byte, clientID string) (AppSendResult, error) {
	var msg pb.UploadVideoResponse
	if err := pbwire.UnmarshalBounded(input, 0, &msg); err != nil {
		return AppSendResult{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return AppSendResult{}, err
	}
	if code != 0 {
		return AppSendResult{ServiceCode: code}, nil
	}
	if msg.MsgId == nil || msg.ThumbStartPos == nil || msg.VideoStartPos == nil {
		return AppSendResult{}, errors.New("invalid video send response")
	}
	if msg.NewMsgId == nil || *msg.NewMsgId == 0 {
		return AppSendResult{}, errors.New("accepted video response has no server ID")
	}
	id := *msg.NewMsgId
	matches := false
	for _, raw := range [][]byte{msg.ClientMsgId, msg.AesKey, msg.Extra_8} {
		if raw == nil {
			continue
		}
		if !utf8.Valid(raw) {
			return AppSendResult{}, errors.New("invalid video response text")
		}
		if string(raw) == clientID {
			matches = true
		}
	}
	serverID := stringifyUint(id)
	return AppSendResult{
		Accepted:        true,
		ServerMessageID: &serverID,
		ClientIDMatches: matches,
	}, nil
}

// FileUploadReservation is the CGI 6691 sendfileuploadmsg receipt for large files.
type FileUploadReservation struct {
	FileUploadToken   string
	OverwriteNewMsgID uint64
}

// Validate validates the reservation token format matching upstream file_upload.rs.
func (r FileUploadReservation) Validate() error {
	if r.OverwriteNewMsgID == 0 || len(r.FileUploadToken) > 16*1024 {
		return errors.New("invalid file upload reservation")
	}
	if !strings.HasPrefix(r.FileUploadToken, "v1_") {
		return errors.New("unsupported file upload token")
	}
	encoded := strings.TrimPrefix(r.FileUploadToken, "v1_")
	if encoded == "" {
		return errors.New("unsupported file upload token")
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(decoded) == 0 {
		return errors.New("invalid file upload token")
	}
	return nil
}

// FileUploadReservationRequest builds CGI 6691 /cgi-bin/micromsg-bin/sendfileuploadmsg.
func FileUploadReservationRequest(profile *DeviceProfile, uin uint32, destination, progressClientID, fileName string, plaintextBytes uint64, md5Hex string) ([]byte, error) {
	dest, err := text(destination, 256, false)
	if err != nil {
		return nil, err
	}
	pid, err := text(progressClientID, 1024, false)
	if err != nil {
		return nil, err
	}
	if fileName == "" || len(fileName) > 255 || fileName == "." || fileName == ".." ||
		strings.ContainsAny(fileName, `/\`) || !utf8.ValidString(fileName) {
		return nil, errors.New("expected a single filename component")
	}
	for _, r := range fileName {
		if unicode.IsControl(r) {
			return nil, errors.New("expected a single filename component")
		}
	}
	if plaintextBytes == 0 || plaintextBytes > MaxReservedFileBytes || !validHex32(md5Hex) {
		return nil, errors.New("invalid reserved file metadata")
	}
	ext := ""
	if dot := strings.LastIndexByte(fileName, '.'); dot > 0 && dot < len(fileName)-1 {
		ext = fileName[dot+1:]
	}
	base, err := baseRequestPB(profile, uin, 0)
	if err != nil {
		return nil, err
	}
	return pbwire.MarshalBounded(&pb.SendFileUploadMsgRequest{
		BaseRequest: base,
		ToUserName:  pbwire.NonNilBytes(dest),
		ClientMsgId: pbwire.NonNilBytes(pid),
		Unknown_4:   proto.Uint32(1),
		FileInfo: &pb.FileUploadInfo{
			FileName: []byte(fileName),
			FileExt:  pbwire.NonNilBytes([]byte(ext)),
			Md5:      []byte(strings.ToLower(md5Hex)),
			FileSize: proto.Uint64(plaintextBytes),
		},
		Unknown_7:  proto.Uint32(0),
		Unknown_12: proto.Uint32(0),
	}, 0)
}

// DecodeFileUploadReservation decodes a CGI 6691 sendfileuploadmsg reply.
func DecodeFileUploadReservation(input []byte) (FileUploadReservation, error) {
	if len(input) > 64*1024 {
		return FileUploadReservation{}, errors.New("file upload reservation response too large")
	}
	var msg pb.SendFileUploadMsgResponse
	if err := pbwire.UnmarshalBounded(input, 64*1024, &msg); err != nil {
		return FileUploadReservation{}, err
	}
	code, err := pbwire.BaseCode(msg.GetBaseResponse())
	if err != nil {
		return FileUploadReservation{}, err
	}
	if code != 0 {
		return FileUploadReservation{}, &ServiceRejected{
			Service: "file_upload_reservation",
			Code:    code,
		}
	}
	if msg.FileUploadToken == nil || !utf8.Valid(msg.FileUploadToken) {
		return FileUploadReservation{}, errors.New("invalid file upload reservation token")
	}
	if msg.OverwriteNewMsgId == nil {
		return FileUploadReservation{}, errors.New("missing file upload overwrite ID")
	}
	res := FileUploadReservation{
		FileUploadToken:   string(msg.FileUploadToken),
		OverwriteNewMsgID: *msg.OverwriteNewMsgId,
	}
	if err := res.Validate(); err != nil {
		return FileUploadReservation{}, err
	}
	return res, nil
}

func validHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F') {
			continue
		}
		return false
	}
	return true
}
