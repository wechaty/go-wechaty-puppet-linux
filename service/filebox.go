package service

import (
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"

	pbwechaty "github.com/wechaty/go-grpc/wechaty"
	pbwechatypuppet "github.com/wechaty/go-grpc/wechaty/puppet"
	"github.com/wechaty/go-wechaty/wechaty-puppet/filebox"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const streamChunkSize = 256 * 1024

type wireFileBoxJSON struct {
	Name      string                 `json:"name"`
	Metadata  map[string]interface{} `json:"metadata,omitempty"`
	Type      filebox.Type           `json:"type"`
	BoxType   filebox.Type           `json:"boxType"`
	Size      int64                  `json:"size,omitempty"`
	MD5       string                 `json:"md5,omitempty"`
	MediaType string                 `json:"mediaType,omitempty"`
	Base64    string                 `json:"base64,omitempty"`
	RemoteURL string                 `json:"url,omitempty"`
	QRCode    string                 `json:"qrCode,omitempty"`
	UUID      string                 `json:"uuid,omitempty"`
}

func (p wireFileBoxJSON) resolvedType() filebox.Type {
	if p.Type != filebox.TypeUnknown {
		return p.Type
	}
	return p.BoxType
}

func readBounded(r io.Reader, maxBytes int) ([]byte, error) {
	if r == nil {
		return nil, errors.New("service: nil FileBox reader")
	}
	limited := io.LimitReader(r, int64(maxBytes)+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, status.Errorf(codes.ResourceExhausted, "file exceeds max size %d bytes", maxBytes)
	}
	return data, nil
}

func readFileBoxBytes(fb *filebox.FileBox, maxBytes int) ([]byte, error) {
	if fb == nil {
		return nil, status.Error(codes.NotFound, "missing filebox")
	}
	r, err := fb.ToReader()
	if err != nil {
		return nil, err
	}
	if closer, ok := r.(io.Closer); ok {
		defer func() { _ = closer.Close() }()
	}
	return readBounded(r, maxBytes)
}

func encodeFileBox(fb *filebox.FileBox, blobs *blobStore, inlineThreshold, maxBytes int) (string, error) {
	if fb == nil {
		return "", status.Error(codes.NotFound, "missing filebox")
	}
	switch fb.Type() {
	case filebox.TypeUrl, filebox.TypeQRCode:
		return fb.ToJSON()
	}

	data, err := readFileBoxBytes(fb, maxBytes)
	if err != nil {
		return "", err
	}
	name := fb.Name
	if name == "" {
		name = "file.dat"
	}
	sum := md5.Sum(data)
	sumHex := hex.EncodeToString(sum[:])

	wire := wireFileBoxJSON{
		Name:      name,
		Metadata:  fb.MetaData(),
		Size:      int64(len(data)),
		MD5:       sumHex,
		MediaType: guessMediaType(name),
	}

	if len(data) <= inlineThreshold || blobs == nil {
		wire.Type = filebox.TypeBase64
		wire.BoxType = filebox.TypeBase64
		wire.Base64 = base64.StdEncoding.EncodeToString(data)
	} else {
		id, err := blobs.Put(data)
		if err != nil {
			return "", status.Errorf(codes.ResourceExhausted, "store blob: %v", err)
		}
		wire.Type = filebox.TypeUuid
		wire.BoxType = filebox.TypeUuid
		wire.UUID = id
	}

	encoded, err := json.Marshal(wire)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func decodeFileBox(rawJSON string, blobs *blobStore, maxBytes int) (*filebox.FileBox, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return nil, status.Error(codes.InvalidArgument, "empty filebox payload")
	}
	var wire wireFileBoxJSON
	if err := json.Unmarshal([]byte(rawJSON), &wire); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid filebox JSON: %v", err)
	}

	var opts []filebox.Option
	if wire.Name != "" {
		opts = append(opts, filebox.WithName(wire.Name))
	}
	if len(wire.Metadata) > 0 {
		opts = append(opts, filebox.WithMetadata(wire.Metadata))
	}
	if wire.MD5 != "" {
		opts = append(opts, filebox.WithMd5(wire.MD5))
	}
	if wire.Size > 0 {
		opts = append(opts, filebox.WithSize(wire.Size))
	}

	switch wire.resolvedType() {
	case filebox.TypeBase64:
		if wire.Base64 == "" {
			return nil, status.Error(codes.InvalidArgument, "missing base64 data")
		}
		if base64.StdEncoding.DecodedLen(len(wire.Base64)) > maxBytes+3 {
			return nil, status.Errorf(codes.ResourceExhausted, "base64 file exceeds %d bytes", maxBytes)
		}
		data, err := base64.StdEncoding.DecodeString(wire.Base64)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "decode base64 file: %v", err)
		}
		if len(data) > maxBytes {
			return nil, status.Errorf(codes.ResourceExhausted, "file exceeds %d bytes", maxBytes)
		}
		return filebox.FromStream(bytes.NewReader(data), opts...), nil

	case filebox.TypeUuid:
		if blobs == nil || wire.UUID == "" {
			return nil, status.Error(codes.InvalidArgument, "missing filebox uuid")
		}
		data, ok := blobs.Get(wire.UUID)
		if !ok {
			return nil, status.Errorf(codes.NotFound, "blob %q not found or expired", wire.UUID)
		}
		if len(data) > maxBytes {
			return nil, status.Errorf(codes.ResourceExhausted, "file exceeds %d bytes", maxBytes)
		}
		return filebox.FromStream(bytes.NewReader(data), opts...), nil

	case filebox.TypeUrl:
		if wire.RemoteURL == "" {
			return nil, status.Error(codes.InvalidArgument, "missing filebox url")
		}
		return filebox.FromUrl(wire.RemoteURL, opts...), nil

	case filebox.TypeQRCode:
		if wire.QRCode == "" {
			return nil, status.Error(codes.InvalidArgument, "missing filebox qrCode")
		}
		return filebox.FromQRCode(wire.QRCode, opts...), nil

	default:
		return nil, status.Errorf(codes.InvalidArgument, "unsupported filebox type %d", wire.resolvedType())
	}
}

func guessMediaType(name string) string {
	if strings.HasSuffix(name, ".sil") || strings.HasSuffix(name, ".silk") || strings.HasSuffix(name, ".slk") {
		return "audio/silk"
	}
	return mime.TypeByExtension(filepath.Ext(name))
}

func streamFileBoxChunks(fb *filebox.FileBox, maxBytes int, send func(*pbwechatypuppet.FileBoxChunk) error) error {
	if fb == nil {
		return status.Error(codes.NotFound, "missing filebox")
	}
	r, err := fb.ToReader()
	if err != nil {
		return mapError(err)
	}
	if closer, ok := r.(io.Closer); ok {
		defer func() { _ = closer.Close() }()
	}
	name := fb.Name
	if name == "" {
		name = "file.dat"
	}
	// First chunk must carry Name because go-wechaty requires FileBoxChunk.GetName() != "".
	if err := send(&pbwechatypuppet.FileBoxChunk{Name: &name}); err != nil {
		return err
	}
	limited := io.LimitReader(r, int64(maxBytes)+1)
	for {
		chunk := make([]byte, streamChunkSize)
		n, err := io.ReadFull(limited, chunk)
		if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
			return mapError(err)
		}
		if n > maxBytes {
			return status.Error(codes.ResourceExhausted, "file too large")
		}
		if n > 0 {
			if e := send(&pbwechatypuppet.FileBoxChunk{Data: chunk[:n]}); e != nil {
				return e
			}
		}
		maxBytes -= n
		if err != nil {
			return nil
		}
	}
}

// Spool large streams to a private temporary file until all metadata is
// available. The RPC handler owns the spool, including on cancellation.
type fileSpool struct {
	buf  bytes.Buffer
	file *os.File
	size int
}

func (b *fileSpool) close() {
	if b.file != nil {
		_ = b.file.Close()
		_ = os.Remove(b.file.Name())
		b.file = nil
	}
}

func (b *fileSpool) append(data []byte) error {
	if b.file == nil && b.size+len(data) > 1<<20 {
		f, err := os.CreateTemp("", "puppet-media-*")
		if err != nil {
			return err
		}
		b.file = f
		if _, err = b.buf.WriteTo(f); err != nil {
			return err
		}
		b.buf = bytes.Buffer{}
	}
	b.size += len(data)
	if b.file != nil {
		_, err := b.file.Write(data)
		return err
	}
	_, err := b.buf.Write(data)
	return err
}

func (b *fileSpool) reader() io.Reader {
	if b.file == nil {
		return &b.buf
	}
	return io.NewSectionReader(b.file, 0, int64(b.size))
}

func readSendFileStream(stream pbwechaty.Puppet_MessageSendFileStreamServer, maxBytes int, buf *fileSpool) (conversationID string, fb *filebox.FileBox, err error) {
	var fileName string
	for {
		req, recvErr := stream.Recv()
		if errors.Is(recvErr, io.EOF) {
			break
		}
		if recvErr != nil {
			return "", nil, recvErr
		}
		if req.ConversationId != nil && *req.ConversationId != "" {
			conversationID = *req.ConversationId
		}
		if chunk := req.FileBoxChunk; chunk != nil {
			if chunk.Name != nil && *chunk.Name != "" {
				fileName = *chunk.Name
			}
			if len(chunk.Data) > 0 {
				if len(chunk.Data) > maxBytes-buf.size {
					return "", nil, status.Errorf(codes.ResourceExhausted, "streamed file exceeds %d bytes", maxBytes)
				}
				if e := buf.append(chunk.Data); e != nil {
					return "", nil, status.Error(codes.ResourceExhausted, "cannot spool upload")
				}
			}
		}
	}
	if conversationID == "" {
		return "", nil, status.Error(codes.InvalidArgument, "missing conversationId in stream")
	}
	if fileName == "" {
		fileName = "stream.dat"
	}
	if buf.size == 0 {
		return "", nil, status.Error(codes.InvalidArgument, "empty file stream")
	}
	fb = filebox.FromStream(buf.reader(), filebox.WithName(fileName), filebox.WithSize(int64(buf.size)))
	if fb == nil {
		return "", nil, fmt.Errorf("service: construct FileBox from stream")
	}
	return conversationID, fb, nil
}
