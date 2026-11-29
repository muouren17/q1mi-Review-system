package data

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"review-service/internal/conf"
	"review-service/internal/data/query"

	"github.com/google/wire"
	"gorm.io/driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// ProviderSet supplies the database to Wire.
var ProviderSet = wire.NewSet(NewDB, NewData, NewReviewRepo)

// Data holds the GORM connection shared by repositories.
type Data struct {
	// DB *gorm.DB
	Query  *query.Query
	logger *slog.Logger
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
func NewData(db *gorm.DB, logger *slog.Logger, c *conf.Data) (*Data, func(), error) {
	cfg := c.GetDatabase()
	if cfg == nil || strings.TrimSpace(cfg.GetSource()) == "" {
		return nil, nil, errors.New("database source is required")
	}
	if cfg.GetDriver() != "mysql" {
		return nil, nil, fmt.Errorf("unsupported database driver %q, expected mysql", cfg.GetDriver())
	}

	query.SetDefault(db)

	cleanup := func() {
		logger.Info("running data cleanup")
	}
	return &Data{Query: query.Q, logger: logger}, cleanup, nil
}
