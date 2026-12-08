package data

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"review-service/internal/biz"
	"review-service/internal/data/model"
	"review-service/internal/data/query"
	"review-service/pkg/snowflake"
	"strconv"
	"strings"
	"time"

	"github.com/elastic/go-elasticsearch/v9/typedapi/types"
	"github.com/elastic/go-elasticsearch/v9/typedapi/types/enums/sortorder"
	"github.com/go-redis/redis"
	"github.com/go-sql-driver/mysql"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	hiddenReviewStatus = 40
	mysqlDuplicateKey  = 1062
)

type reviewRepo struct {
	data *Data
}

func NewReviewRepo(data *Data) biz.ReviewRepo {
	return &reviewRepo{data: data}
}

func (r *reviewRepo) SaveReview(ctx context.Context, review *model.ReviewInfo) (*model.ReviewInfo, error) {
	q := r.data.Query.ReviewInfo
	err := q.WithContext(ctx).Create(review)
	if err == nil {
		return review, nil
	}

	var mysqlErr *mysql.MySQLError
	if !errors.As(err, &mysqlErr) || mysqlErr.Number != mysqlDuplicateKey {
		return nil, err
	}
	// A duplicate review ID also produces 1062, so check that the order is taken.
	count, lookupErr := q.WithContext(ctx).Where(q.OrderID.Eq(review.OrderID)).Count()
	if lookupErr == nil && count > 0 {
		return nil, biz.ErrReviewAlreadyExists
	}
	return nil, err
}

func (r *reviewRepo) GetReviewByOrderID(ctx context.Context, orderID int64) ([]*model.ReviewInfo, error) {
	return r.data.Query.ReviewInfo.WithContext(ctx).Where(r.data.Query.ReviewInfo.OrderID.Eq(orderID)).Find()
}

func (r *reviewRepo) SaveReply(ctx context.Context, reply *model.ReviewReplyInfo) (*model.ReviewReplyInfo, error) {
	err := r.data.Query.Transaction(func(tx *query.Query) error {
		q := tx.ReviewInfo
		result, err := q.WithContext(ctx).
			Where(q.ReviewID.Eq(reply.ReviewID), q.StoreID.Eq(reply.StoreID), q.HasReply.Eq(0), q.DeleteAt.IsNull()).
			Update(q.HasReply, 1)
		if err != nil {
			return err
		}
		if result.RowsAffected > 0 {
			return tx.ReviewReplyInfo.WithContext(ctx).Create(reply)
		}

		review, err := q.WithContext(ctx).Select(q.StoreID).
			Where(q.ReviewID.Eq(reply.ReviewID), q.DeleteAt.IsNull()).First()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return biz.ErrReviewNotFound
		}
		if err != nil {
			return err
		}
		if review.StoreID != reply.StoreID {
			return biz.ErrReviewReplyForbidden
		}
		return biz.ErrReviewAlreadyReplied
	})
	if err != nil {
		return nil, err
	}
	return reply, nil
}

func (r *reviewRepo) GetReview(ctx context.Context, reviewID int64) (*model.ReviewInfo, error) {
	q := r.data.Query.ReviewInfo
	review, err := q.WithContext(ctx).
		Where(q.ReviewID.Eq(reviewID), q.Status.Neq(hiddenReviewStatus), q.DeleteAt.IsNull()).
		First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrReviewNotFound
	}
	return review, err
}

func (r *reviewRepo) GetReviewReply(ctx context.Context, replyID int64) (*model.ReviewReplyInfo, error) {
	return r.data.Query.ReviewReplyInfo.WithContext(ctx).Where(r.data.Query.ReviewReplyInfo.ReplyID.Eq(replyID)).First()
}

func (r *reviewRepo) AuditReview(ctx context.Context, param *biz.AuditParam) error {
	q := r.data.Query.ReviewInfo
	result, err := q.WithContext(ctx).
		Where(q.ReviewID.Eq(param.ReviewID), q.Status.Eq(biz.ReviewStatusPending), q.DeleteAt.IsNull()).
		UpdateSimple(
			q.Status.Value(param.Status),
			q.OpUser.Value(param.OpUser),
			q.OpReason.Value(param.OpReason),
			q.OpRemarks.Value(param.OpRemarks),
		)
	if err != nil || result.RowsAffected > 0 {
		return err
	}

	_, err = q.WithContext(ctx).Select(q.ID).
		Where(q.ReviewID.Eq(param.ReviewID), q.DeleteAt.IsNull()).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return biz.ErrReviewNotFound
	}
	if err != nil {
		return err
	}
	return biz.ErrReviewNotPending
}

func (r *reviewRepo) AppealReview(ctx context.Context, param *biz.AppealParam) (*model.ReviewAppealInfo, error) {
	var saved *model.ReviewAppealInfo
	err := r.data.Query.Transaction(func(tx *query.Query) error {
		reviews := tx.ReviewInfo
		review, err := reviews.WithContext(ctx).Select(reviews.StoreID).
			Where(reviews.ReviewID.Eq(param.ReviewID), reviews.DeleteAt.IsNull()).First()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return biz.ErrReviewNotFound
		}
		if err != nil {
			return err
		}
		if review.StoreID != param.StoreID {
			return biz.ErrReviewAppealForbidden
		}

		appeal := &model.ReviewAppealInfo{
			AppealID:  snowflake.GenID(),
			Status:    biz.AppealStatusPending,
			ReviewID:  param.ReviewID,
			StoreID:   param.StoreID,
			Reason:    param.Reason,
			Content:   param.Content,
			PicInfo:   param.PicInfo,
			VideoInfo: param.VideoInfo,
		}
		q := tx.ReviewAppealInfo
		if err := q.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(appeal); err != nil {
			return err
		}

		if _, err := q.WithContext(ctx).Where(
			q.ReviewID.Eq(param.ReviewID),
			q.StoreID.Eq(param.StoreID),
			q.Status.Eq(biz.AppealStatusPending),
			q.DeleteAt.IsNull(),
		).UpdateSimple(
			q.Reason.Value(appeal.Reason),
			q.Content.Value(appeal.Content),
			q.PicInfo.Value(appeal.PicInfo),
			q.VideoInfo.Value(appeal.VideoInfo),
		); err != nil {
			return err
		}

		// A concurrent request may have created the appeal after our first read.
		row, err := q.WithContext(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where(
			q.ReviewID.Eq(param.ReviewID),
			q.StoreID.Eq(param.StoreID),
		).First()
		if err != nil {
			return err
		}
		if row.Status != biz.AppealStatusPending || row.DeleteAt != nil {
			return biz.ErrReviewAppealClosed
		}

		saved = row
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

func (r *reviewRepo) AuditAppeal(ctx context.Context, param *biz.AuditAppealParam) (int64, int32, error) {
	err := r.data.Query.Transaction(func(tx *query.Query) error {
		q := tx.ReviewAppealInfo
		appeal, err := q.WithContext(ctx).Select(q.ID, q.StoreID).
			Where(q.AppealID.Eq(param.AppealID), q.ReviewID.Eq(param.ReviewID), q.DeleteAt.IsNull()).
			First()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return biz.ErrReviewAppealNotFound
		}
		if err != nil {
			return err
		}
		result, err := q.WithContext(ctx).
			Where(q.ID.Eq(appeal.ID), q.Status.Eq(biz.AppealStatusPending), q.DeleteAt.IsNull()).
			UpdateSimple(q.Status.Value(param.Status), q.OpUser.Value(param.OpUser))
		if err != nil {
			return err
		}
		if result.RowsAffected == 0 {
			return biz.ErrReviewAppealClosed
		}
		if param.Status != biz.AppealStatusApproved {
			return nil
		}

		reviews := tx.ReviewInfo
		review, err := reviews.WithContext(ctx).Select(reviews.ID, reviews.Status).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(reviews.ReviewID.Eq(param.ReviewID), reviews.StoreID.Eq(appeal.StoreID), reviews.DeleteAt.IsNull()).
			First()
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return biz.ErrReviewNotFound
		}
		if err != nil {
			return err
		}
		if review.Status == hiddenReviewStatus {
			return nil
		}
		result, err = reviews.WithContext(ctx).Where(reviews.ID.Eq(review.ID)).Update(reviews.Status, hiddenReviewStatus)
		if err != nil {
			return err
		}
		if result.RowsAffected == 0 {
			return biz.ErrReviewNotFound
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return param.AppealID, param.Status, nil
}

func (r *reviewRepo) ListReviewByUserID(ctx context.Context, userID int64, offset, limit int) ([]*model.ReviewInfo, error) {
	q := r.data.Query.ReviewInfo
	return q.WithContext(ctx).
		Where(q.UserID.Eq(userID), q.Status.Neq(hiddenReviewStatus), q.DeleteAt.IsNull()).
		Order(q.ReviewID.Desc(), q.ID.Desc()).
		Offset(offset).Limit(limit).Find()
}

const storeReviewCachePrefix = "review-service:v2:"

var g singleflight.Group

func (r *reviewRepo) ListReviewByStoreID(ctx context.Context, storeID int64, offset, limit int) ([]*model.ReviewInfo, error) {
	key := fmt.Sprintf(
		storeReviewCachePrefix+"%s:store:%d:offset:%d:limit:%d",
		r.data.reviewIndex, storeID, offset, limit,
	)
	b, err := r.getDataBySingleflight(ctx, key)
	if err != nil {
		return nil, err
	}
	hm := new(types.HitsMetadata)
	if err := json.Unmarshal(b, hm); err != nil {
		return nil, err
	}

	reviews := make([]*model.ReviewInfo, 0, len(hm.Hits))
	for _, hit := range hm.Hits {
		doc := struct {
			*model.ReviewInfo
			ID json.Number `json:"id"`
		}{ReviewInfo: &model.ReviewInfo{}}
		if err := json.Unmarshal(hit.Source_, &doc); err != nil {
			r.data.logger.Error("decode Elasticsearch review document", "error", err)
			continue
		}
		if doc.ID != "" {
			id, err := doc.ID.Int64()
			if err != nil {
				r.data.logger.Error("decode Elasticsearch review document ID", "error", err)
				continue
			}
			doc.ReviewInfo.ID = id
		}
		reviews = append(reviews, doc.ReviewInfo)
	}
	return r.filterVisibleStoreReviews(ctx, storeID, reviews)
}

func (r *reviewRepo) filterVisibleStoreReviews(ctx context.Context, storeID int64, reviews []*model.ReviewInfo) ([]*model.ReviewInfo, error) {
	if len(reviews) == 0 {
		return reviews, nil
	}

	reviewIDs := make([]int64, 0, len(reviews))
	for _, review := range reviews {
		reviewIDs = append(reviewIDs, review.ReviewID)
	}

	// MySQL may already have hidden a review that Redis or Elasticsearch still returns.
	q := r.data.Query.ReviewInfo
	visible, err := q.WithContext(ctx).
		Select(q.ReviewID).
		Where(q.ReviewID.In(reviewIDs...), q.StoreID.Eq(storeID), q.Status.Neq(hiddenReviewStatus), q.DeleteAt.IsNull()).
		Find()
	if err != nil {
		return nil, fmt.Errorf("verify store review visibility: %w", err)
	}

	visibleIDs := make(map[int64]struct{}, len(visible))
	for _, review := range visible {
		visibleIDs[review.ReviewID] = struct{}{}
	}
	result := reviews[:0]
	for _, review := range reviews {
		if _, ok := visibleIDs[review.ReviewID]; ok {
			result = append(result, review)
		}
	}
	return result, nil
}

func (r *reviewRepo) getDataBySingleflight(ctx context.Context, key string) ([]byte, error) {
	value, err, _ := g.Do(key, func() (any, error) {
		rdb := r.data.rdb
		writeCache := false
		if rdb != nil {
			cached, err := rdb.Get(key).Bytes()
			if err == nil {
				return cached, nil
			}
			writeCache = errors.Is(err, redis.Nil)
			if !writeCache {
				r.data.logger.Warn("read store review cache", "error", err)
			}
		}

		result, err := r.getDataFromES(ctx, key)
		if err != nil {
			return nil, err
		}
		if writeCache {
			if err := rdb.Set(key, result, 10*time.Second).Err(); err != nil {
				r.data.logger.Warn("write store review cache", "error", err)
			}
		}
		return result, nil
	})
	if err != nil {
		return nil, err
	}
	return value.([]byte), nil
}

func (r *reviewRepo) getDataFromES(ctx context.Context, key string) ([]byte, error) {
	prefix := storeReviewCachePrefix + r.data.reviewIndex + ":store:"
	suffix, ok := strings.CutPrefix(key, prefix)
	parts := strings.Split(suffix, ":")
	if !ok || len(parts) != 5 || parts[1] != "offset" || parts[3] != "limit" {
		return nil, fmt.Errorf("invalid store review cache key %q", key)
	}
	storeID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || storeID <= 0 {
		return nil, fmt.Errorf("invalid store ID in review cache key %q", key)
	}
	offset, err := strconv.Atoi(parts[2])
	if err != nil || offset < 0 {
		return nil, fmt.Errorf("invalid offset in review cache key %q", key)
	}
	limit, err := strconv.Atoi(parts[4])
	if err != nil || limit <= 0 {
		return nil, fmt.Errorf("invalid limit in review cache key %q", key)
	}

	resp, err := r.data.es.Search().Index(r.data.reviewIndex).From(offset).Size(limit).
		Sort(
			&types.SortOptions{SortOptions: map[string]types.FieldSort{"review_id": {Order: &sortorder.Desc}}},
			&types.SortOptions{SortOptions: map[string]types.FieldSort{"id": {Order: &sortorder.Desc}}},
		).
		Query(&types.Query{
			Bool: &types.BoolQuery{
				Filter: []types.Query{
					{
						Term: map[string]types.TermQuery{
							"store_id": {Value: storeID},
						},
					},
				},
			},
		}).Do(ctx)
	if err != nil {
		return nil, err
	}
	return json.Marshal(resp.Hits)
}
