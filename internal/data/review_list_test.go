package data

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"review-service/internal/conf"
	"review-service/internal/data/model"
	"review-service/internal/data/query"
)

func TestListReviewByUserIDFiltersAndPaginates(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&model.ReviewInfo{}); err != nil {
		t.Fatal(err)
	}

	deletedAt := time.Now()
	rows := []model.ReviewInfo{
		{ID: 1, UserID: 5, ReviewID: 11, Status: 20},
		{ID: 2, UserID: 5, ReviewID: 12, Status: 10},
		{ID: 3, UserID: 5, ReviewID: 13, Status: 40},
		{ID: 4, UserID: 6, ReviewID: 14, Status: 20},
		{ID: 5, UserID: 5, ReviewID: 15, Status: 20, DeleteAt: &deletedAt},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	repo := &reviewRepo{data: &Data{Query: query.Use(db)}}
	for _, test := range []struct {
		offset, limit int
		want          []int64
	}{
		{0, 10, []int64{12, 11}},
		{1, 1, []int64{11}},
		{2, 1, []int64{}},
	} {
		result, err := repo.ListReviewByUserID(context.Background(), 5, test.offset, test.limit)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]int64, 0, len(result))
		for _, review := range result {
			got = append(got, review.ReviewID)
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("offset %d limit %d returned %v, want %v", test.offset, test.limit, got, test.want)
		}
	}
}

func TestListReviewByStoreIDDecodesIndexedReview(t *testing.T) {
	es := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/reviews-test/_search" {
			t.Errorf("unexpected Elasticsearch path %q", r.URL.Path)
		}
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"hits":{"hits":[{"_source":{"id":"7","review_id":9007199254740993,"order_id":10,"store_id":81}}]}}`)
	}))
	defer es.Close()
	client, cleanup, err := NewESClient(&conf.Elasticsearch{Addresses: []string{es.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	repo := &reviewRepo{data: &Data{es: client, reviewIndex: "reviews-test", logger: slog.Default()}}
	rows, err := repo.ListReviewByStoreID(context.Background(), 81, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != 7 || rows[0].ReviewID != 9007199254740993 || rows[0].OrderID != 10 {
		t.Fatalf("unexpected indexed reviews: %+v", rows)
	}
}
