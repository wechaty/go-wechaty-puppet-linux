package pbwire

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestMakeAndUnbufferEmptyAndNonEmpty(t *testing.T) {
	empty := MakeBuffer(nil)
	raw, err := MarshalBounded(empty, 0)
	if err != nil {
		t.Fatalf("MarshalBounded(empty): %v", err)
	}
	var decoded pb.SKBuiltinBuffer
	if err := UnmarshalBounded(raw, 0, &decoded); err != nil {
		t.Fatalf("UnmarshalBounded(empty): %v", err)
	}
	out, err := Unbuffer(&decoded)
	if err != nil || len(out) != 0 {
		t.Fatalf("Unbuffer(empty) = (%x, %v), want empty", out, err)
	}

	full := MakeBuffer([]byte("hello"))
	raw, err = MarshalBounded(full, 0)
	if err != nil {
		t.Fatalf("MarshalBounded(full): %v", err)
	}
	decoded.Reset()
	if err := UnmarshalBounded(raw, 0, &decoded); err != nil {
		t.Fatalf("UnmarshalBounded(full): %v", err)
	}
	out, err = Unbuffer(&decoded)
	if err != nil || !bytes.Equal(out, []byte("hello")) {
		t.Fatalf("Unbuffer(full) = (%q, %v), want hello", out, err)
	}
}

func TestUnmarshalBoundedRejectsDuplicatesAndOutOfRange(t *testing.T) {
	// Duplicate singular field 2 (next_time)
	var dup []byte
	dup = protowire.AppendTag(dup, 1, protowire.BytesType)
	dup = protowire.AppendBytes(dup, []byte{0x08, 0x00})
	dup = protowire.AppendTag(dup, 2, protowire.VarintType)
	dup = protowire.AppendVarint(dup, 10)
	dup = protowire.AppendTag(dup, 2, protowire.VarintType)
	dup = protowire.AppendVarint(dup, 20)
	dup = protowire.AppendTag(dup, 3, protowire.VarintType)
	dup = protowire.AppendVarint(dup, 1)

	var hb pb.HeartbeatResponse
	if err := UnmarshalBounded(dup, 0, &hb); err == nil {
		t.Fatal("expected error for duplicate singular field")
	} else if !strings.Contains(err.Error(), "HeartbeatResponse") || !strings.Contains(err.Error(), "ambiguous field 2") {
		t.Fatalf("unexpected duplicate field error: %v", err)
	}

	// Varint 1<<32 for uint32 field
	var overflow []byte
	overflow = protowire.AppendTag(overflow, 1, protowire.BytesType)
	overflow = protowire.AppendBytes(overflow, []byte{0x08, 0x00})
	overflow = protowire.AppendTag(overflow, 2, protowire.VarintType)
	overflow = protowire.AppendVarint(overflow, uint64(math.MaxUint32)+1)
	overflow = protowire.AppendTag(overflow, 3, protowire.VarintType)
	overflow = protowire.AppendVarint(overflow, 1)

	hb.Reset()
	if err := UnmarshalBounded(overflow, 0, &hb); err == nil {
		t.Fatal("expected error for uint32 overflow")
	}

	// Valid negative int32 (-13) in BaseResponse.ret
	var neg []byte
	var base []byte
	base = protowire.AppendTag(base, 1, protowire.VarintType)
	base = protowire.AppendVarint(base, ^uint64(12))
	neg = protowire.AppendTag(neg, 1, protowire.BytesType)
	neg = protowire.AppendBytes(neg, base)

	hb.Reset()
	if err := UnmarshalBounded(neg, 0, &hb); err != nil {
		t.Fatalf("unexpected error for negative BaseResponse.ret: %v", err)
	}
	code, err := BaseCode(hb.GetBaseResponse())
	if err != nil || code != -13 {
		t.Fatalf("BaseCode = (%d, %v), want -13", code, err)
	}
}

func TestUnmarshalBoundedEmptyBytesPresence(t *testing.T) {
	req := &pb.HybridEcdhRequest{
		Mode:      proto.Uint32(1),
		AuthBlock: NonNilBytes(nil),
	}
	raw, err := MarshalBounded(req, 0)
	if err != nil {
		t.Fatalf("MarshalBounded: %v", err)
	}
	var decoded pb.HybridEcdhRequest
	if err := UnmarshalBounded(raw, 0, &decoded); err != nil {
		t.Fatalf("UnmarshalBounded: %v", err)
	}
	if decoded.AuthBlock == nil || len(decoded.AuthBlock) != 0 {
		t.Fatalf("expected present empty AuthBlock, got nil=%v len=%d", decoded.AuthBlock == nil, len(decoded.AuthBlock))
	}
}

func TestUnbufferOmittedEmptyBufferField(t *testing.T) {
	// WeChat C++ server encodes empty SKBuiltinBuffer_t as [0x08, 0x00] (i_len=0, omitted field 2).
	var emptyOmitted pb.SKBuiltinBuffer
	if err := UnmarshalBounded([]byte{0x08, 0x00}, 0, &emptyOmitted); err != nil {
		t.Fatalf("UnmarshalBounded([0x08, 0x00]): %v", err)
	}
	out, err := Unbuffer(&emptyOmitted)
	if err != nil || len(out) != 0 {
		t.Fatalf("Unbuffer(i_len=0, omitted buffer) = (%x, %v), want empty nil err", out, err)
	}

	// Non-zero i_len with omitted buffer must still fail with length mismatch.
	var nonZeroOmitted pb.SKBuiltinBuffer
	if err := UnmarshalBounded([]byte{0x08, 0x04}, 0, &nonZeroOmitted); err != nil {
		t.Fatalf("UnmarshalBounded([0x08, 0x04]): %v", err)
	}
	if _, err := Unbuffer(&nonZeroOmitted); err == nil {
		t.Fatal("expected length mismatch error for i_len=4 with omitted buffer")
	}
}

func TestUnmarshalBoundedAcceptsCanonicalNegativeUint32(t *testing.T) {
	// Canonical 64-bit sign-extension of int32(-1) on a uint32 field.
	var raw []byte
	raw = protowire.AppendTag(raw, 1, protowire.BytesType)
	raw = protowire.AppendBytes(raw, []byte{0x08, 0x00})
	raw = protowire.AppendTag(raw, 2, protowire.VarintType)
	raw = protowire.AppendVarint(raw, ^uint64(0))
	raw = protowire.AppendTag(raw, 3, protowire.VarintType)
	raw = protowire.AppendVarint(raw, 1)

	var hb pb.HeartbeatResponse
	if err := UnmarshalBounded(raw, 0, &hb); err != nil {
		t.Fatalf("UnmarshalBounded rejected canonical sign-extended uint32: %v", err)
	}
}
