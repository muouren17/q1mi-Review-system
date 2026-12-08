package data

import (
	"errors"
	"log/slog"
	"net/http"
	"testing"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	"gorm.io/gorm"

	"review-service/internal/data/model"
	"review-service/internal/data/query"
)

func TestSaveReplyChecksOwnershipAndAllowsOneReply(t *testing.T) {
	db := newReviewListTestDB(t)
	if err := db.AutoMigrate(&model.ReviewReplyInfo{}); err != nil {
		t.Fatal(err)
	}
	deleted := time.Now()
	fixtures := []model.ReviewInfo{
		{ReviewID: 11, StoreID: 21},
		{ReviewID: 12, StoreID: 21, DeleteAt: &deleted},
	}
	if err := db.Create(&fixtures).Error; err != nil {
		t.Fatal(err)
	}
	q := query.Use(db)
	repo := &reviewRepo{data: &Data{Query: q}}
	ctx := t.Context()
	for _, item := range []struct {
		name                string
		reply, review, shop int64
		wantCode            int
	}{
		{"wrong store before reply", 31, 11, 22, http.StatusForbidden},
		{"owner reply", 32, 11, 21, http.StatusOK},
		{"duplicate reply", 33, 11, 21, http.StatusConflict},
		{"wrong store after reply", 34, 11, 22, http.StatusForbidden},
		{"soft deleted", 35, 12, 21, http.StatusNotFound},
		{"missing", 36, 13, 21, http.StatusNotFound},
	} {
		t.Run(item.name, func(t *testing.T) {
			saved, err := repo.SaveReply(ctx, &model.ReviewReplyInfo{
				ReplyID: item.reply, ReviewID: item.review, StoreID: item.shop, Content: "test reply",
			})
			if code := kratoserrors.Code(err); code != item.wantCode {
				t.Fatalf("reply returned %d, want %d: %v", code, item.wantCode, err)
			}
			if item.wantCode == http.StatusOK && (saved == nil || saved.ID == 0 || saved.ReplyID != item.reply) {
				t.Fatalf("reply not inserted: %+v", saved)
			}
		})
	}
	count, err := q.ReviewReplyInfo.WithContext(ctx).Count()
	if err != nil || count != 1 {
		t.Fatalf("reply count=%d, want 1: %v", count, err)
	}
	review, err := q.ReviewInfo.WithContext(ctx).Where(q.ReviewInfo.ReviewID.Eq(11)).First()
	if err != nil || review.HasReply != 1 {
		t.Fatalf("reply flag not set: row=%+v err=%v", review, err)
	}
}

func TestSaveReplyRollsBackFlagWhenInsertFails(t *testing.T) {
	db := newReviewListTestDB(t)
	if err := db.AutoMigrate(&model.ReviewReplyInfo{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ReviewInfo{ReviewID: 11, StoreID: 21}).Error; err != nil {
		t.Fatal(err)
	}
	insertError := errors.New("injected reply insert failure")
	if err := db.Callback().Create().Before("gorm:create").Register("test:fail_reply_insert", func(tx *gorm.DB) {
		if tx.Statement.Table == model.TableNameReviewReplyInfo {
			tx.AddError(insertError)
		}
	}); err != nil {
		t.Fatal(err)
	}
	q := query.Use(db)
	repo := &reviewRepo{data: &Data{Query: q, logger: slog.Default()}}
	ctx := t.Context()
	_, err := repo.SaveReply(ctx, &model.ReviewReplyInfo{ReplyID: 31, ReviewID: 11, StoreID: 21})
	if !errors.Is(err, insertError) {
		t.Fatalf("expected insert error, got %v", err)
	}
	row, err := q.ReviewInfo.WithContext(ctx).Where(q.ReviewInfo.ReviewID.Eq(11)).First()
	if err != nil || row.HasReply != 0 {
		t.Fatalf("reply flag not rolled back: row=%+v err=%v", row, err)
	}
	count, err := q.ReviewReplyInfo.WithContext(ctx).Count()
	if err != nil || count != 0 {
		t.Fatalf("failed reply left a row: count=%d err=%v", count, err)
	}
}
