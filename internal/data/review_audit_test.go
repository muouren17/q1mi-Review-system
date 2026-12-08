package data

import (
	"net/http"
	"testing"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"

	"review-service/internal/biz"
	"review-service/internal/data/model"
	"review-service/internal/data/query"
)

func TestAuditReviewTransitionsOnlyPendingReviews(t *testing.T) {
	db := newReviewListTestDB(t)
	deleted := time.Now()
	rows := []model.ReviewInfo{
		{ReviewID: 11, Status: 10},
		{ReviewID: 12, Status: 10},
		{ReviewID: 13, Status: 40},
		{ReviewID: 14, Status: 10, DeleteAt: &deleted},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	q := query.Use(db)
	repo := &reviewRepo{data: &Data{Query: q}}
	ctx := t.Context()
	for _, test := range []struct {
		name     string
		reviewID int64
		status   int32
		wantCode int
	}{
		{"approve", 11, 20, http.StatusOK},
		{"reject", 12, 30, http.StatusOK},
		{"repeat", 11, 30, http.StatusConflict},
		{"hidden", 13, 20, http.StatusConflict},
		{"soft deleted", 14, 20, http.StatusNotFound},
		{"missing", 15, 20, http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := repo.AuditReview(ctx, &biz.AuditParam{
				ReviewID: test.reviewID, Status: test.status, OpUser: test.name,
				OpReason: "review checked", OpRemarks: "audit notes",
			})
			if code := kratoserrors.Code(err); code != test.wantCode {
				t.Fatalf("audit code=%d, want %d (error %v)", code, test.wantCode, err)
			}
		})
	}
	for _, expected := range []struct {
		id     int64
		status int32
		user   string
	}{{11, 20, "approve"}, {12, 30, "reject"}, {13, 40, ""}, {14, 10, ""}} {
		row, err := q.ReviewInfo.WithContext(ctx).Where(q.ReviewInfo.ReviewID.Eq(expected.id)).First()
		if err != nil {
			t.Fatal(err)
		}
		if row.Status != expected.status || row.OpUser != expected.user {
			t.Errorf("review %d: status=%d user=%q, want %d %q", expected.id, row.Status, row.OpUser, expected.status, expected.user)
		}
		if expected.user != "" && (row.OpReason != "review checked" || row.OpRemarks != "audit notes") {
			t.Errorf("review %d: audit reason or remarks not stored", expected.id)
		}
	}
}
