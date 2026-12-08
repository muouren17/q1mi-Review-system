package data

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"

	"review-service/internal/data/model"
	"review-service/internal/data/query"
)

func TestSaveReviewRecognizesDuplicateOrder(t *testing.T) {
	db := newReviewListTestDB(t)
	if err := db.Create(&model.ReviewInfo{ReviewID: 11, OrderID: 21}).Error; err != nil {
		t.Fatal(err)
	}
	duplicate := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry"}
	if err := db.Callback().Create().Before("gorm:create").Register("test:duplicate_key", func(db *gorm.DB) {
		db.AddError(fmt.Errorf("insert review: %w", duplicate))
	}); err != nil {
		t.Fatal(err)
	}
	repo := &reviewRepo{data: &Data{Query: query.Use(db)}}
	ctx := t.Context()

	_, err := repo.SaveReview(ctx, &model.ReviewInfo{ReviewID: 12, OrderID: 21})
	if kratoserrors.Code(err) != http.StatusBadRequest || kratoserrors.Reason(err) != "REVIEW_ALREADY_EXISTS" {
		t.Fatalf("duplicate order should use the existing business error, got %v", err)
	}

	_, err = repo.SaveReview(ctx, &model.ReviewInfo{ReviewID: 11, OrderID: 22})
	if !errors.Is(err, duplicate) {
		t.Fatalf("duplicate review ID should preserve its storage error, got %v", err)
	}
}
