package server

import (
	reviewv1 "review-service/api/review/v1"
	"review-service/internal/conf"
	"review-service/internal/service"

	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer constructs the gRPC server.
func NewGRPCServer(c *conf.Server, reviewer *service.ReviewService) *grpc.Server {
	opts := []grpc.ServerOption{grpc.Middleware(recovery.Recovery(), requestValidator())}
	transport := c.GetGrpc()
	if network := transport.GetNetwork(); network != "" {
		opts = append(opts, grpc.Network(network))
	}
	if addr := transport.GetAddr(); addr != "" {
		opts = append(opts, grpc.Address(addr))
	}
	if timeout := transport.GetTimeout(); timeout != nil {
		opts = append(opts, grpc.Timeout(timeout.AsDuration()))
	}
	srv := grpc.NewServer(opts...)
	reviewv1.RegisterReviewServer(srv, reviewer)
	return srv
}
