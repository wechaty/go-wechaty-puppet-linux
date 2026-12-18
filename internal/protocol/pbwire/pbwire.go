// Package pbwire provides bounded, strict protobuf encoding/decoding helpers
// and native wire container constructors on top of proto2-generated types.
package pbwire

import (
	"errors"
	"fmt"
	"math"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/limits"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const (
	maxDecodedFields = 65536
	maxNestingDepth  = 32
)

// MarshalBounded serializes msg deterministically and enforces maxBytes.
// When maxBytes <= 0, limits.MaxMessageBytes is used.
func MarshalBounded(msg proto.Message, maxBytes int) ([]byte, error) {
	if msg == nil {
		return nil, errors.New("nil protobuf message")
	}
	if maxBytes <= 0 {
		maxBytes = limits.MaxMessageBytes
	}
	out, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
	if err != nil {
		return nil, err
	}
	if len(out) > maxBytes {
		return nil, errors.New("protobuf message exceeds limit")
	}
	return out, nil
}

// UnmarshalBounded strictly validates input against msg's descriptor (enforcing
// size bounds, field count bounds, wire types, 32-bit integer ranges, and no
// duplicate singular fields) before unmarshaling into msg.
// When maxBytes <= 0, limits.MaxMessageBytes is used.
func UnmarshalBounded(input []byte, maxBytes int, msg proto.Message) error {
	if msg == nil {
		return errors.New("nil protobuf message")
	}
	if maxBytes <= 0 {
		maxBytes = limits.MaxMessageBytes
	}
	if len(input) > maxBytes {
		return errors.New("protobuf message exceeds limit")
	}
	var fieldsSeen int
	if err := validateMessage(input, msg.ProtoReflect().Descriptor(), 0, &fieldsSeen); err != nil {
		return err
	}
	return proto.Unmarshal(input, msg)
}

func msgName(desc protoreflect.MessageDescriptor) string {
	if desc != nil {
		return string(desc.Name())
	}
	return "protobuf"
}

func validateMessage(input []byte, desc protoreflect.MessageDescriptor, depth int, totalFields *int) error {
	if depth > maxNestingDepth {
		return fmt.Errorf("%s: protobuf nesting limit exceeded", msgName(desc))
	}
	seenSingular := make(map[protoreflect.FieldNumber]bool)
	rest := input
	for len(rest) > 0 {
		num, wtype, tagLen := protowire.ConsumeTag(rest)
		if tagLen < 0 {
			return protowire.ParseError(tagLen)
		}
		rest = rest[tagLen:]
		*totalFields++
		if *totalFields > maxDecodedFields {
			return fmt.Errorf("%s: protobuf field limit exceeded", msgName(desc))
		}
		if num <= 0 {
			return fmt.Errorf("%s: invalid protobuf field number", msgName(desc))
		}

		var fd protoreflect.FieldDescriptor
		if desc != nil {
			fd = desc.Fields().ByNumber(num)
		}
		if fd != nil && !fd.IsList() {
			if seenSingular[num] {
				return fmt.Errorf("%s: ambiguous field %d", msgName(desc), num)
			}
			seenSingular[num] = true
		}

		switch wtype {
		case protowire.VarintType:
			v, n := protowire.ConsumeVarint(rest)
			if n < 0 {
				return protowire.ParseError(n)
			}
			rest = rest[n:]
			if fd != nil {
				if err := validateVarintField(desc, fd, v); err != nil {
					return err
				}
			}
		case protowire.Fixed32Type:
			if len(rest) < 4 {
				return fmt.Errorf("%s: truncated fixed32 protobuf field", msgName(desc))
			}
			rest = rest[4:]
			if fd != nil && fd.Kind() != protoreflect.Fixed32Kind && fd.Kind() != protoreflect.Sfixed32Kind && fd.Kind() != protoreflect.FloatKind {
				return fmt.Errorf("%s: unexpected wire type for field %d", msgName(desc), num)
			}
		case protowire.Fixed64Type:
			if len(rest) < 8 {
				return fmt.Errorf("%s: truncated fixed64 protobuf field", msgName(desc))
			}
			rest = rest[8:]
			if fd != nil && fd.Kind() != protoreflect.Fixed64Kind && fd.Kind() != protoreflect.Sfixed64Kind && fd.Kind() != protoreflect.DoubleKind {
				return fmt.Errorf("%s: unexpected wire type for field %d", msgName(desc), num)
			}
		case protowire.BytesType:
			raw, n := protowire.ConsumeBytes(rest)
			if n < 0 {
				return protowire.ParseError(n)
			}
			rest = rest[n:]
			if fd != nil {
				if err := validateBytesField(desc, fd, raw, depth, totalFields); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("%s: unsupported protobuf wire type", msgName(desc))
		}
	}
	return nil
}

func validateVarintField(desc protoreflect.MessageDescriptor, fd protoreflect.FieldDescriptor, v uint64) error {
	switch fd.Kind() {
	case protoreflect.Int32Kind:
		if !ValidWire32(v) {
			return fmt.Errorf("%s: int32 field %d out of range", msgName(desc), fd.Number())
		}
	case protoreflect.Uint32Kind:
		if !ValidWire32(v) {
			return fmt.Errorf("%s: uint32 field %d out of range", msgName(desc), fd.Number())
		}
	case protoreflect.Int64Kind, protoreflect.Uint64Kind, protoreflect.BoolKind, protoreflect.EnumKind:
		// All 64-bit / bool / enum varints are valid in proto2.
	default:
		return fmt.Errorf("%s: unexpected varint wire type for field %d", msgName(desc), fd.Number())
	}
	return nil
}

func validateBytesField(desc protoreflect.MessageDescriptor, fd protoreflect.FieldDescriptor, raw []byte, depth int, totalFields *int) error {
	switch fd.Kind() {
	case protoreflect.BytesKind, protoreflect.StringKind:
		return nil
	case protoreflect.MessageKind:
		return validateMessage(raw, fd.Message(), depth+1, totalFields)
	case protoreflect.Int32Kind, protoreflect.Uint32Kind, protoreflect.Int64Kind, protoreflect.Uint64Kind, protoreflect.BoolKind, protoreflect.EnumKind:
		if !fd.IsList() {
			return fmt.Errorf("%s: unexpected bytes wire type for field %d", msgName(desc), fd.Number())
		}
		b := raw
		for len(b) > 0 {
			*totalFields++
			if *totalFields > maxDecodedFields {
				return fmt.Errorf("%s: protobuf field limit exceeded", msgName(desc))
			}
			v, n := protowire.ConsumeVarint(b)
			if n < 0 {
				return protowire.ParseError(n)
			}
			b = b[n:]
			if err := validateVarintField(desc, fd, v); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("%s: unexpected bytes wire type for field %d", msgName(desc), fd.Number())
	}
}

// ValidWire32 reports whether a wire varint represents a valid 32-bit integer
// (either an unsigned 32-bit value or a canonical 64-bit sign-extension of a
// negative int32).
func ValidWire32(v uint64) bool {
	if v <= math.MaxUint32 {
		return true
	}
	s := int32(uint32(v))
	return s < 0 && v == uint64(int64(s))
}

// Wire32ToUint32 converts a wire 32-bit varint (including canonical sign-extended
// negative values) to uint32.
func Wire32ToUint32(v uint64) (uint32, bool) {
	if !ValidWire32(v) {
		return 0, false
	}
	return uint32(v), true
}

// NonNilBytes returns a non-nil slice containing data so proto2 optional bytes
// fields emit an empty length-delimited field when len(data) == 0.
func NonNilBytes(data []byte) []byte {
	if len(data) == 0 {
		return []byte{}
	}
	return append([]byte(nil), data...)
}

// MakeBuffer constructs a SKBuiltinBuffer length-and-payload wrapper.
func MakeBuffer(data []byte) *pb.SKBuiltinBuffer {
	return &pb.SKBuiltinBuffer{
		ILen:   proto.Uint32(uint32(len(data))),
		Buffer: NonNilBytes(data),
	}
}

// Unbuffer validates and extracts the payload from a SKBuiltinBuffer message.
func Unbuffer(buf *pb.SKBuiltinBuffer) ([]byte, error) {
	if buf == nil || buf.ILen == nil {
		return nil, errors.New("missing protobuf buffer")
	}
	if uint64(*buf.ILen) != uint64(len(buf.Buffer)) {
		return nil, errors.New("protobuf buffer length mismatch")
	}
	if len(buf.Buffer) == 0 {
		return []byte{}, nil
	}
	return append([]byte(nil), buf.Buffer...), nil
}

// MakeSKString constructs a SKBuiltinString value wrapper.
func MakeSKString(value string) *pb.SKBuiltinString {
	return &pb.SKBuiltinString{
		Value: NonNilBytes([]byte(value)),
	}
}

// SKStringBytes extracts the raw byte payload and presence of a SKBuiltinString.
func SKStringBytes(s *pb.SKBuiltinString) ([]byte, bool) {
	if s == nil || s.Value == nil {
		return nil, false
	}
	return append([]byte(nil), s.Value...), true
}

// SKString extracts the string value and presence of a SKBuiltinString.
func SKString(s *pb.SKBuiltinString) (string, bool) {
	if s == nil || s.Value == nil {
		return "", false
	}
	return string(s.Value), true
}

// BaseCode extracts BaseResponse.ret, requiring both BaseResponse and ret to be present.
func BaseCode(resp *pb.BaseResponse) (int32, error) {
	if resp == nil || resp.Ret == nil {
		return 0, errors.New("missing base response code")
	}
	return *resp.Ret, nil
}
