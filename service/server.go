package service

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	pbwechaty "github.com/wechaty/go-grpc/wechaty"
	wechatypuppet "github.com/wechaty/go-wechaty/wechaty-puppet"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	puppetlinux "github.com/wechaty/go-wechaty-puppet-linux"
)

// Server exposes a Wechaty IPuppetAbstract over gRPC as a Wechaty Puppet Service.
type Server struct {
	opts       Options
	puppet     wechatypuppet.IPuppetAbstract
	grpcServer *grpc.Server
	healthSrv  *health.Server
	blobs      *blobStore
	events     *eventHub

	mu            sync.Mutex
	lis           net.Listener
	serving       bool
	startedPuppet bool
	stopped       bool
	serveDone     chan struct{}
	cancelLoop    context.CancelFunc
}

type puppetRPCHandler struct {
	pbwechaty.UnimplementedPuppetServer
	*Server
}

// NewServer constructs a configured Puppet Service gRPC server.
func NewServer(opts Options) (*Server, error) {
	if opts.Puppet == nil {
		return nil, errors.New("service: Options.Puppet is required")
	}
	if strings.TrimSpace(opts.Token) == "" {
		return nil, errors.New("service: Options.Token must be non-empty")
	}
	opts = opts.withDefaults()

	slots := make(chan struct{}, max(1, min(8, opts.MaxBlobTotalBytes/int64(opts.MaxBlobBytes))))
	grpcOpts := []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			if isTransfer(info.FullMethod) {
				if !reserveTransfer(slots) {
					return nil, status.Error(codes.ResourceExhausted, "transfer limit reached")
				}
				defer func() { <-slots }()
			}
			if err := ctx.Err(); err != nil {
				return nil, status.FromContextError(err).Err()
			}
			return next(ctx, req)
		}),
		grpc.ChainStreamInterceptor(func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			if isTransfer(info.FullMethod) {
				if !reserveTransfer(slots) {
					return status.Error(codes.ResourceExhausted, "transfer limit reached")
				}
				defer func() { <-slots }()
			}
			return next(srv, stream)
		}),
		grpc.MaxRecvMsgSize(opts.MaxMessageBytes),
		grpc.MaxSendMsgSize(opts.MaxMessageBytes),
		grpc.UnaryInterceptor(unaryAuthInterceptor(opts.Token)),
		grpc.StreamInterceptor(streamAuthInterceptor(opts.Token)),
	}
	if opts.TLS != nil {
		tlsCfg, err := opts.TLS.buildServerTLS()
		if err != nil {
			return nil, err
		}
		grpcOpts = append(grpcOpts, grpc.Creds(credentials.NewTLS(tlsCfg)))
	}

	grpcServer := grpc.NewServer(grpcOpts...)
	healthSrv := health.NewServer()
	blobs := newBlobStore(opts.MaxBlobBytes, opts.MaxBlobTotalBytes, opts.BlobTTL)
	hub := newEventHub(opts.Puppet, opts.EventQueueSize, opts.Logger)

	srv := &Server{
		opts:       opts,
		puppet:     opts.Puppet,
		grpcServer: grpcServer,
		healthSrv:  healthSrv,
		blobs:      blobs,
		events:     hub,
	}
	pbwechaty.RegisterPuppetServer(grpcServer, &puppetRPCHandler{Server: srv})
	grpc_health_v1.RegisterHealthServer(grpcServer, healthSrv)
	return srv, nil
}

// Addr returns the active network address once Start or Serve has bound a listener.
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lis == nil {
		return nil
	}
	return s.lis.Addr()
}

// Start starts the underlying puppet (unless DisablePuppetLifecycle is true),
// binds Options.Address, launches discovery reporting if configured, and begins
// serving gRPC requests in the background.
func (s *Server) Start(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	lis, err := net.Listen("tcp", s.opts.Address)
	if err != nil {
		return fmt.Errorf("service: listen %q: %w", s.opts.Address, err)
	}

	serveErr := make(chan error, 1)
	s.mu.Lock()
	if s.serving || s.stopped {
		s.mu.Unlock()
		_ = lis.Close()
		return errors.New("service: server already started or stopped")
	}
	s.mu.Unlock()

	if err := s.beginServing(ctx, lis); err != nil {
		_ = lis.Close()
		return err
	}

	go func() {
		serveErr <- s.runServe(ctx, lis)
	}()

	select {
	case err := <-serveErr:
		return err
	default:
		return nil
	}
}

// Serve serves gRPC requests synchronously on lis until ctx is canceled or Stop is called.
func (s *Server) Serve(ctx context.Context, lis net.Listener) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if lis == nil {
		return errors.New("service: nil net.Listener")
	}
	if err := s.beginServing(ctx, lis); err != nil {
		return err
	}
	return s.runServe(ctx, lis)
}

func (s *Server) beginServing(ctx context.Context, lis net.Listener) error {
	s.mu.Lock()
	if s.serving || s.stopped {
		s.mu.Unlock()
		return errors.New("service: server already started or stopped")
	}
	s.lis = lis
	s.serving = true
	s.serveDone = make(chan struct{})
	loopCtx, cancel := context.WithCancel(ctx)
	s.cancelLoop = cancel
	s.mu.Unlock()

	if !s.opts.DisablePuppetLifecycle {
		if err := s.puppet.Start(); err != nil {
			s.cleanupStartFailure(ctx)
			return fmt.Errorf("service: start puppet: %w", err)
		}
		s.mu.Lock()
		s.startedPuppet = true
		s.mu.Unlock()
	}

	if s.opts.Discovery != nil {
		ep := s.discoveryEndpoint(lis.Addr())
		if err := s.opts.Discovery.Start(loopCtx, ep); err != nil {
			s.cleanupStartFailure(ctx)
			return fmt.Errorf("service: start discovery: %w", err)
		}
	}
	s.healthSrv.SetServingStatus("", grpc_health_v1.HealthCheckResponse_SERVING)
	return nil
}

func (s *Server) cleanupStartFailure(ctx context.Context) {
	s.mu.Lock()
	cancel := s.cancelLoop
	startedPuppet := s.startedPuppet
	done := s.serveDone
	s.cancelLoop = nil
	s.serving = false
	s.stopped = true
	s.startedPuppet = false
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if startedPuppet {
		s.puppet.Stop()
	}
	s.events.Close()
	s.blobs.Close()
	if done != nil {
		close(done)
	}
	_ = ctx
}

func (s *Server) runServe(ctx context.Context, lis net.Listener) error {
	s.mu.Lock()
	loopCtx := ctx
	done := s.serveDone
	s.mu.Unlock()
	defer close(done)

	watchDone := make(chan struct{})
	defer close(watchDone)
	go func() {
		select {
		case <-loopCtx.Done():
			_ = s.stopServerOnly(context.Background())
		case <-watchDone:
		}
	}()

	err := s.grpcServer.Serve(lis)
	if err != nil && !errors.Is(err, grpc.ErrServerStopped) {
		return err
	}
	return nil
}

// Stop gracefully shuts down discovery reporting, gRPC listeners, event streams,
// blob storage, and (unless DisablePuppetLifecycle is set) the underlying puppet.
func (s *Server) Stop(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	stopErr := s.stopServerOnly(ctx)

	s.mu.Lock()
	done := s.serveDone
	s.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			if stopErr == nil {
				stopErr = ctx.Err()
			}
		}
	}
	return stopErr
}

func (s *Server) stopServerOnly(ctx context.Context) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	cancel := s.cancelLoop
	s.cancelLoop = nil
	startedPuppet := s.startedPuppet
	s.startedPuppet = false
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	s.healthSrv.SetServingStatus("", grpc_health_v1.HealthCheckResponse_NOT_SERVING)

	var errs []error
	if s.opts.Discovery != nil {
		stopCtx, stopCancel := context.WithTimeout(ctx, defaultShutdownGrace)
		if err := s.opts.Discovery.Stop(stopCtx); err != nil {
			errs = append(errs, err)
		}
		stopCancel()
	}

	s.events.Close()

	graceDone := make(chan struct{})
	go func() {
		s.grpcServer.GracefulStop()
		close(graceDone)
	}()
	timer := time.NewTimer(defaultShutdownGrace)
	select {
	case <-graceDone:
		timer.Stop()
	case <-ctx.Done():
		timer.Stop()
		s.grpcServer.Stop()
		<-graceDone
	case <-timer.C:
		s.grpcServer.Stop()
		<-graceDone
	}

	s.blobs.Close()
	if startedPuppet && !s.opts.DisablePuppetLifecycle {
		s.puppet.Stop()
	}
	return errors.Join(errs...)
}

func (s *Server) discoveryEndpoint(addr net.Addr) DiscoveryEndpoint {
	host := s.opts.AdvertiseHost
	port := s.opts.AdvertisePort
	if tcpAddr, ok := addr.(*net.TCPAddr); ok {
		if port <= 0 {
			port = tcpAddr.Port
		}
		if host == "" && tcpAddr.IP != nil && !tcpAddr.IP.IsUnspecified() {
			host = tcpAddr.IP.String()
		}
	}
	return DiscoveryEndpoint{
		Token: s.opts.Token,
		Host:  host,
		Port:  port,
		TLS:   s.opts.TLS != nil,
		Metadata: map[string]string{
			"puppet":  "wechaty-puppet-linux",
			"version": s.opts.Version,
		},
	}
}

func mapError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	switch {
	case errors.Is(err, puppetlinux.ErrUnsupported):
		return status.Error(codes.Unimplemented, err.Error())
	case errors.Is(err, puppetlinux.ErrNotFound),
		errors.Is(err, puppetlinux.ErrFriendRequestMissing):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, puppetlinux.ErrInvalidMention),
		errors.Is(err, puppetlinux.ErrInvalidShare),
		errors.Is(err, puppetlinux.ErrInvalidRecall),
		errors.Is(err, puppetlinux.ErrInvalidFile):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, puppetlinux.ErrSendUncertain),
		errors.Is(err, puppetlinux.ErrRecallUncertain),
		errors.Is(err, puppetlinux.ErrRoomMutationUncertain),
		errors.Is(err, puppetlinux.ErrFriendRequestUncertain),
		errors.Is(err, puppetlinux.ErrContactMutationUncertain):
		return status.Error(codes.Aborted, err.Error())
	case errors.Is(err, puppetlinux.ErrMediaUpload):
		return status.Error(codes.Unavailable, err.Error())
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}

// EventOverflows counts queue overruns, including expendable heartbeats.
func (s *Server) EventOverflows() uint64 { return s.events.overflow.Load() }
func reserveTransfer(slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func isTransfer(method string) bool {
	switch method[strings.LastIndexByte(method, '/')+1:] {
	case "Upload", "Download", "MessageSendFile", "MessageSendFileStream", "MessageFile", "MessageFileStream", "MessageImage", "MessageImageStream", "ContactAvatar", "RoomAvatar":
		return true
	}
	return false
}

func (s *puppetRPCHandler) forRequest(ctx context.Context) wechatypuppet.IPuppetAbstract {
	if factory, ok := s.puppet.(interface {
		ForRequest(context.Context) wechatypuppet.IPuppetAbstract
	}); ok {
		return factory.ForRequest(ctx)
	}
	return s.puppet
}
