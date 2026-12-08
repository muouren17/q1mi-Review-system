package data

import (
	"net/http"
	"testing"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"

	"review-service/internal/biz"
	"review-service/internal/data/model"
	"review-service/internal/data/query"
	"review-service/pkg/snowflake"
)

func TestAppealReviewChecksOwnershipAndUpdatesOnlyPendingAppeal(t *testing.T) {
	db := newReviewListTestDB(t)
	if err := db.AutoMigrate(&model.ReviewAppealInfo{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE UNIQUE INDEX uk_review_id ON review_appeal_info(review_id)").Error; err != nil {
		t.Fatal(err)
	}
	if err := snowflake.Init("2020-01-01", 1018); err != nil {
		t.Fatal(err)
	}
	deletedAt := time.Now()
	reviews := []model.ReviewInfo{
		{ReviewID: 11, StoreID: 21},
		{ReviewID: 12, StoreID: 21, DeleteAt: &deletedAt},
		{ReviewID: 13, StoreID: 21},
	}
	if err := db.Create(&reviews).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ReviewAppealInfo{
		AppealID: 44, ReviewID: 13, StoreID: 21, Status: 10, DeleteAt: &deletedAt,
	}).Error; err != nil {
		t.Fatal(err)
	}
	q := query.Use(db)
	repo := &reviewRepo{data: &Data{Query: q}}
	ctx := t.Context()

	for _, item := range []struct {
		name     string
		reviewID int64
		storeID  int64
		wantCode int
	}{
		{"wrong store", 11, 22, http.StatusForbidden},
		{"soft-deleted review", 12, 21, http.StatusNotFound},
		{"missing review", 14, 21, http.StatusNotFound},
		{"closed appeal", 13, 21, http.StatusConflict},
	} {
		t.Run(item.name, func(t *testing.T) {
			record, err := repo.AppealReview(ctx, &biz.AppealParam{
				ReviewID: item.reviewID, StoreID: item.storeID, Content: "must not be saved",
			})
			if code := kratoserrors.Code(err); code != item.wantCode || record != nil {
				t.Fatalf("appeal returned HTTP %d, record=%+v, error=%v; want HTTP %d without a record", code, record, err, item.wantCode)
			}
		})
	}
	count, err := q.ReviewAppealInfo.WithContext(ctx).Count()
	if err != nil || count != 1 {
		t.Fatalf("denied submissions modified appeal count: %d, err=%v", count, err)
	}

	param := &biz.AppealParam{ReviewID: 11, StoreID: 21, Reason: "initial reason", Content: "initial content"}
	first, err := repo.AppealReview(ctx, param)
	if err != nil || first == nil || first.AppealID <= 0 {
		t.Fatalf("create appeal: record=%+v err=%v", first, err)
	}
	param.Reason = "updated reason"
	param.Content = "updated content"
	param.PicInfo = "updated image"
	param.VideoInfo = "updated video"
	second, err := repo.AppealReview(ctx, param)
	if err != nil || second == nil || second.AppealID != first.AppealID || second.Status != 10 ||
		second.Reason != param.Reason || second.Content != param.Content || second.PicInfo != param.PicInfo || second.VideoInfo != param.VideoInfo {
		t.Fatalf("pending update should use the same appeal: record=%+v err=%v", second, err)
	}

	if _, err := q.ReviewAppealInfo.WithContext(ctx).Where(q.ReviewAppealInfo.AppealID.Eq(first.AppealID)).
		Update(q.ReviewAppealInfo.Status, 20); err != nil {
		t.Fatal(err)
	}
	param.Content = "attempt to edit audited appeal"
	record, err := repo.AppealReview(ctx, param)
	if code := kratoserrors.Code(err); code != http.StatusConflict || record != nil {
		t.Fatalf("audited appeal should reject updates: HTTP %d record=%+v error=%v", code, record, err)
	}
	records, err := q.ReviewAppealInfo.WithContext(ctx).Where(q.ReviewAppealInfo.ReviewID.Eq(11)).Find()
	if err != nil || len(records) != 1 || records[0].Status != 20 || records[0].Content != "updated content" {
		t.Fatalf("expected the single audited record with its previous content: rows=%+v err=%v", records, err)
	}
}

func TestAuditAppealChecksPairAndUpdatesVisibilityAtomically(t *testing.T) {
	db := newReviewListTestDB(t)
	if err := db.AutoMigrate(&model.ReviewAppealInfo{}); err != nil {
		t.Fatal(err)
	}
	deletedAt := time.Now()
	reviews := []model.ReviewInfo{
		{ReviewID: 11, StoreID: 21, Status: 20},
		{ReviewID: 12, StoreID: 21, Status: 20},
		{ReviewID: 13, StoreID: 21, Status: 20},
		{ReviewID: 14, StoreID: 21, Status: 20, DeleteAt: &deletedAt},
		{ReviewID: 15, StoreID: 21, Status: 40},
		{ReviewID: 16, StoreID: 22, Status: 20},
	}
	appeals := []model.ReviewAppealInfo{
		{AppealID: 31, ReviewID: 11, StoreID: 21, Status: 10},
		{AppealID: 32, ReviewID: 12, StoreID: 21, Status: 10},
		{AppealID: 33, ReviewID: 13, StoreID: 21, Status: 10, DeleteAt: &deletedAt},
		{AppealID: 34, ReviewID: 14, StoreID: 21, Status: 10},
		{AppealID: 35, ReviewID: 15, StoreID: 21, Status: 10},
		{AppealID: 36, ReviewID: 16, StoreID: 21, Status: 10},
	}
	if err := db.Create(&reviews).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&appeals).Error; err != nil {
		t.Fatal(err)
	}
	q := query.Use(db)
	repo := &reviewRepo{data: &Data{Query: q}}
	ctx := t.Context()
	for _, item := range []struct {
		name               string
		appealID, reviewID int64
		target             int32
		wantCode           int
	}{
		{"missing appeal", 39, 11, 20, http.StatusNotFound},
		{"mismatched IDs", 31, 12, 20, http.StatusNotFound},
		{"approve", 31, 11, 20, http.StatusOK},
		{"repeat with different decision", 31, 11, 30, http.StatusConflict},
		{"reject", 32, 12, 30, http.StatusOK},
		{"do not audit a soft-deleted appeal", 33, 13, 20, http.StatusNotFound},
		{"roll back when original review was deleted", 34, 14, 20, http.StatusNotFound},
		{"approve when already hidden", 35, 15, 20, http.StatusOK},
		{"roll back when appeal store mismatches review", 36, 16, 20, http.StatusNotFound},
	} {
		t.Run(item.name, func(t *testing.T) {
			id, status, err := repo.AuditAppeal(ctx, &biz.AuditAppealParam{
				AppealID: item.appealID, ReviewID: item.reviewID, Status: item.target, OpUser: item.name,
			})
			if got := kratoserrors.Code(err); got != item.wantCode {
				t.Fatalf("audit HTTP %d, want %d: %v", got, item.wantCode, err)
			}
			if item.wantCode == http.StatusOK && (id != item.appealID || status != item.target) {
				t.Fatalf("unexpected response fields: appealID=%d status=%d", id, status)
			}
		})
	}
	for _, item := range []struct {
		appealID, reviewID int64
		appeal, review     int32
		operator           string
	}{
		{31, 11, 20, 40, "approve"},
		{32, 12, 30, 20, "reject"},
		{33, 13, 10, 20, ""},
		{34, 14, 10, 20, ""},
		{35, 15, 20, 40, "approve when already hidden"},
		{36, 16, 10, 20, ""},
	} {
		appeal, err := q.ReviewAppealInfo.WithContext(ctx).Where(q.ReviewAppealInfo.AppealID.Eq(item.appealID)).First()
		if err != nil || appeal.Status != item.appeal || appeal.OpUser != item.operator {
			t.Errorf("appeal %d state/operator mismatch: %+v (%v)", item.appealID, appeal, err)
		}
		review, err := q.ReviewInfo.WithContext(ctx).Where(q.ReviewInfo.ReviewID.Eq(item.reviewID)).First()
		if err != nil || review.Status != item.review {
			t.Errorf("review %d state mismatch: %+v (%v)", item.reviewID, review, err)
		}
	}
}
