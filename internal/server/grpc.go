package server

import (
	reviewv1 "github.com/muouren17/evaluation-apis/api/review/v1"
	"review-service/internal/conf"
	"review-service/internal/service"

	consul "github.com/go-kratos/kratos/contrib/registry/consul/v3"
	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/registry"
	"github.com/go-kratos/kratos/v3/transport/grpc"
	consulapi "github.com/hashicorp/consul/api"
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

func NewRegistrar(c *conf.Registry) registry.Registrar {
	cfg := consulapi.DefaultConfig()
	consulConfig := c.GetConsul()

	if address := consulConfig.GetAddress(); address != "" {
		cfg.Address = address
	}
	if scheme := consulConfig.GetScheme(); scheme != "" {
		cfg.Scheme = scheme
	}

	client, err := consulapi.NewClient(cfg)
	if err != nil {
		return nil
	}
	return consul.New(client, consul.WithHealthCheck(true))
}
