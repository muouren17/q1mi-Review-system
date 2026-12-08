package data

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/go-redis/redis"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"review-service/internal/conf"
	"review-service/internal/data/model"
	"review-service/internal/data/query"
)

func newReviewListTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.ReviewInfo{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestGetReviewVisibility(t *testing.T) {
	db := newReviewListTestDB(t)
	deletedAt := time.Now()
	fixtures := []model.ReviewInfo{
		{ReviewID: 11, Status: 10, Content: "pending review"},
		{ReviewID: 12, Status: 20, Content: "approved review"},
		{ReviewID: 13, Status: 30, Content: "rejected review"},
		{ReviewID: 14, Status: 40, Content: "hidden review"},
		{ReviewID: 15, Status: 20, DeleteAt: &deletedAt, Content: "deleted review"},
	}
	if err := db.Create(&fixtures).Error; err != nil {
		t.Fatal(err)
	}
	repo := &reviewRepo{data: &Data{Query: query.Use(db)}}
	for _, test := range []struct {
		name     string
		reviewID int64
		content  string
	}{
		{name: "pending", reviewID: 11, content: "pending review"},
		{name: "approved", reviewID: 12, content: "approved review"},
		{name: "rejected", reviewID: 13, content: "rejected review"},
		{name: "hidden", reviewID: 14},
		{name: "soft deleted", reviewID: 15},
		{name: "missing", reviewID: 16},
	} {
		t.Run(test.name, func(t *testing.T) {
			row, err := repo.GetReview(t.Context(), test.reviewID)
			if test.content == "" {
				if row != nil || kratoserrors.Code(err) != 404 || kratoserrors.Reason(err) != "REVIEW_NOT_FOUND" {
					t.Fatalf("expected a not-found error and no review, got row=%+v error=%v", row, err)
				}
				return
			}
			if err != nil || row == nil || row.ReviewID != test.reviewID || row.Content != test.content {
				t.Fatalf("expected the visible review %d, got row=%+v error=%v", test.reviewID, row, err)
			}
		})
	}
}

func TestListReviewByUserIDFiltersAndPaginates(t *testing.T) {
	db := newReviewListTestDB(t)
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
	db := newReviewListTestDB(t)
	deletedAt := time.Now()
	fixtures := []model.ReviewInfo{
		{ID: 7, ReviewID: 9007199254740993, OrderID: 10, StoreID: 81, Status: 20},
		{ID: 8, ReviewID: 8, StoreID: 81, Status: 40},
		{ID: 9, ReviewID: 9, StoreID: 81, Status: 20, DeleteAt: &deletedAt},
		{ID: 10, ReviewID: 10, StoreID: 82, Status: 20},
		{ID: 11, ReviewID: 11, StoreID: 81, Status: 20},
	}
	if err := db.Create(&fixtures).Error; err != nil {
		t.Fatal(err)
	}
	es := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/reviews-test/_search" {
			t.Errorf("unexpected Elasticsearch path %q", r.URL.Path)
		}
		var request struct {
			From  int             `json:"from"`
			Size  int             `json:"size"`
			Query json.RawMessage `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode Elasticsearch request: %v", err)
		} else if request.From != 10 || request.Size != 6 || !strings.Contains(string(request.Query), `"store_id":{"value":81}`) {
			t.Errorf("unexpected Elasticsearch request %+v", request)
		}
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"hits":{"hits":[
			{"_source":{"id":"7","review_id":9007199254740993,"order_id":10,"store_id":81}},
			{"_source":{"id":"12","review_id":12,"store_id":81}},
			{"_source":{"id":"8","review_id":8,"store_id":81}},
			{"_source":{"id":"9","review_id":9,"store_id":81}},
			{"_source":{"id":"10","review_id":10,"store_id":81}},
			{"_source":{"id":"11","review_id":11,"store_id":81}}
		]}}`)
	}))
	defer es.Close()
	client, cleanup, err := NewESClient(&conf.Elasticsearch{Addresses: []string{es.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()

	unavailable := redis.NewClient(&redis.Options{})
	if err := unavailable.Close(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		rdb  *redis.Client
	}{
		{name: "cache disabled"},
		{name: "Redis read failure", rdb: unavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := &reviewRepo{data: &Data{Query: query.Use(db), es: client, rdb: test.rdb,
				reviewIndex: "reviews-test", logger: slog.Default()}}
			rows, err := repo.ListReviewByStoreID(context.Background(), 81, 10, 6)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 2 || rows[0].ID != 7 || rows[0].ReviewID != 9007199254740993 ||
				rows[0].OrderID != 10 || rows[1].ID != 11 {
				t.Fatalf("expected only reviews 7 and 11 in search order, got %+v", rows)
			}
		})
	}
}

func TestGetDataFromESRejectsInvalidReviewCacheKey(t *testing.T) {
	repo := &reviewRepo{data: &Data{reviewIndex: "reviews-test"}}
	for _, key := range []string{
		"review-service:reviews-test:store:81:offset:10:limit:5",
		"review-service:v2:reviews-other:store:81:offset:10:limit:5",
		"review-service:v2:reviews-test:store:0:offset:10:limit:5",
		"review-service:v2:reviews-test:store:81:page:10:limit:5",
		"review-service:v2:reviews-test:store:81:offset:-1:limit:5",
		"review-service:v2:reviews-test:store:81:offset:10:limit:0",
		"review-service:v2:reviews-test:store:81:offset:10:limit:5:extra",
	} {
		t.Run(key, func(t *testing.T) {
			if _, err := repo.getDataFromES(context.Background(), key); err == nil {
				t.Fatal("expected invalid key error")
			}
		})
	}
}
