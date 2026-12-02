package server

import (
	v1 "github.com/muouren17/evaluation-apis/api/review/v1"
	"review-service/internal/conf"
	"review-service/internal/service"

	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer constructs the HTTP server.
func NewHTTPServer(c *conf.Server, reviewer *service.ReviewService) *http.Server {
	opts := []http.ServerOption{http.Middleware(recovery.Recovery(), requestValidator())}
	transport := c.GetHttp()
	if network := transport.GetNetwork(); network != "" {
		opts = append(opts, http.Network(network))
	}
	if addr := transport.GetAddr(); addr != "" {
		opts = append(opts, http.Address(addr))
	}
	if timeout := transport.GetTimeout(); timeout != nil {
		opts = append(opts, http.Timeout(timeout.AsDuration()))
	}
	srv := http.NewServer(opts...)
	v1.RegisterReviewHTTPServer(srv, reviewer)
	return srv
}
