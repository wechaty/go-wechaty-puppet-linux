package service

import (
	"context"
	"crypto/subtle"
	"net"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func isUnauthenticatedHealthMethod(fullMethod string) bool {
	return fullMethod == "/grpc.health.v1.Health/Check" ||
		fullMethod == "/grpc.health.v1.Health/Watch"
}

func unaryAuthInterceptor(token string) grpc.UnaryServerInterceptor {
	tokenHasColon := strings.Contains(token, ":")
	return func(
		ctx context.Context,
		req interface{},
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (interface{}, error) {
		if !isUnauthenticatedHealthMethod(info.FullMethod) {
			if err := authorizeContext(ctx, token, tokenHasColon); err != nil {
				return nil, err
			}
		}
		return handler(ctx, req)
	}
}

func streamAuthInterceptor(token string) grpc.StreamServerInterceptor {
	tokenHasColon := strings.Contains(token, ":")
	return func(
		srv interface{},
		ss grpc.ServerStream,
		info *grpc.StreamServerInfo,
		handler grpc.StreamHandler,
	) error {
		if !isUnauthenticatedHealthMethod(info.FullMethod) {
			if err := authorizeContext(ss.Context(), token, tokenHasColon); err != nil {
				return err
			}
		}
		return handler(srv, ss)
	}
}

func authorizeContext(ctx context.Context, token string, tokenHasColon bool) error {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return status.Error(codes.Unauthenticated, "missing request metadata")
	}

	for _, raw := range md.Get("authorization") {
		trimmed := strings.TrimSpace(raw)
		const prefix = "wechaty "
		if len(trimmed) >= len(prefix) && strings.EqualFold(trimmed[:len(prefix)], prefix) {
			candidate := strings.TrimSpace(trimmed[len(prefix):])
			if constantTimeEqual(candidate, token) {
				return nil
			}
			return status.Error(codes.Unauthenticated, "invalid authorization token")
		}
	}

	for _, raw := range md.Get(":authority") {
		candidate := strings.TrimSpace(raw)
		if candidate == "" {
			continue
		}
		if !tokenHasColon {
			if host, _, err := net.SplitHostPort(candidate); err == nil {
				if constantTimeEqual(host, token) {
					return nil
				}
			}
		}
		if constantTimeEqual(candidate, token) {
			return nil
		}
	}

	return status.Error(codes.Unauthenticated, "missing or invalid puppet service token")
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
