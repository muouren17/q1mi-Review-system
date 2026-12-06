package data

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"review-service/internal/conf"
	"review-service/internal/data/query"

	"github.com/elastic/go-elasticsearch/v9"
	"github.com/go-redis/redis"
	"github.com/google/wire"
	"gorm.io/driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// ProviderSet supplies the database to Wire.
var ProviderSet = wire.NewSet(NewDB, NewData, NewReviewRepo, NewESClient, NewRedis)

// Data holds the GORM connection shared by repositories.
type Data struct {
	// DB *gorm.DB
	Query       *query.Query
	logger      *slog.Logger
	es          *elasticsearch.TypedClient
	reviewIndex string
	rdb         *redis.Client
}

func NewRedis(c *conf.Data) (*redis.Client, error) {
	cfg := c.GetRedis()
	addr := strings.TrimSpace(cfg.GetAddr())
	if addr == "" {
		return nil, nil
	}
	rdb := redis.NewClient(&redis.Options{
		Network:      cfg.GetNetwork(),
		Addr:         addr,
		ReadTimeout:  cfg.GetReadTimeout().AsDuration(),
		WriteTimeout: cfg.GetWriteTimeout().AsDuration(),
	})
	if err := rdb.Ping().Err(); err != nil {
		_ = rdb.Close()
		slog.Warn("store review cache disabled", "error", err)
		return nil, nil
	}
	return rdb, nil
}

func NewDB(c *conf.Data) (*gorm.DB, error) {
	cfg := c.GetDatabase()
	switch strings.ToLower(cfg.Driver) {
	case "mysql":
		db, err := gorm.Open(mysql.Open(cfg.Source))
		if err != nil {
			panic(fmt.Errorf("connect db fail: %w", err))
		}
		return db, nil
	case "sqlite":
		db, err := gorm.Open(sqlite.Open(cfg.Source))
		if err != nil {
			panic(fmt.Errorf("connect db fail: %w", err))
		}
		return db, nil
	}
	panic(errors.New("connectDB fail unsupported db driver"))

}

// NewData opens the database connection and returns its cleanup function.
func NewData(db *gorm.DB, esClient *elasticsearch.TypedClient, rdb *redis.Client, logger *slog.Logger, c *conf.Data) (*Data, func(), error) {
	cfg := c.GetDatabase()
	if cfg == nil || strings.TrimSpace(cfg.GetSource()) == "" {
		return nil, nil, errors.New("database source is required")
	}
	if cfg.GetDriver() != "mysql" {
		return nil, nil, fmt.Errorf("unsupported database driver %q, expected mysql", cfg.GetDriver())
	}

	query.SetDefault(db)

	cleanup := func() {
		if rdb != nil {
			if err := rdb.Close(); err != nil {
				logger.Warn("close Redis client", "error", err)
			}
		}
		logger.Info("running data cleanup")
	}
	index := strings.TrimSpace(c.GetReviewIndex())
	if index == "" {
		index = "reviews-v1"
	}
	return &Data{Query: query.Q, es: esClient, logger: logger, reviewIndex: index, rdb: rdb}, cleanup, nil
}

func NewESClient(cfg *conf.Elasticsearch) (*elasticsearch.TypedClient, func(), error) {
	addresses := cfg.GetAddresses()
	if len(addresses) == 0 {
		return nil, nil, errors.New("elasticsearch.addresses is required")
	}
	client, err := elasticsearch.NewTyped(elasticsearch.WithAddresses(addresses...))
	if err != nil {
		return nil, nil, fmt.Errorf("create Elasticsearch client: %w", err)
	}
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := client.Close(ctx); err != nil {
			slog.Warn("close Elasticsearch client", "error", err)
		}
	}
	return client, cleanup, nil
}
