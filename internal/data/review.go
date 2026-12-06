package data

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"review-service/internal/biz"
	"review-service/internal/data/model"
	"review-service/internal/data/query"
	"review-service/pkg/snowflake"

	"github.com/elastic/go-elasticsearch/v9/typedapi/types"
	"github.com/elastic/go-elasticsearch/v9/typedapi/types/enums/sortorder"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type reviewRepo struct {
	data *Data
}

func NewReviewRepo(data *Data) biz.ReviewRepo {
	return &reviewRepo{data: data}
}

func (r *reviewRepo) SaveReview(ctx context.Context, review *model.ReviewInfo) (*model.ReviewInfo, error) {
	err := r.data.Query.ReviewInfo.WithContext(ctx).Save(review)
	return review, err
}

func (r *reviewRepo) GetReviewByOrderID(ctx context.Context, orderID int64) ([]*model.ReviewInfo, error) {
	return r.data.Query.ReviewInfo.WithContext(ctx).Where(r.data.Query.ReviewInfo.OrderID.Eq(orderID)).Find()
}

func (r *reviewRepo) SaveReply(ctx context.Context, reply *model.ReviewReplyInfo) (*model.ReviewReplyInfo, error) {
	// 数据校验
	// 已回复的不许再回复
	review, err := r.data.Query.ReviewInfo.WithContext(ctx).Where(r.data.Query.ReviewInfo.ReviewID.Eq(reply.ReviewID)).First()
	if err != nil {
		return nil, err
	}
	if review.HasReply == 1 {
		return nil, errors.New("该评价已回复")
	}
	// 水平越权校验
	if review.StoreID != reply.StoreID {
		return nil, errors.New("水平越权")
	}
	// 更新数据库中数据
	err = r.data.Query.Transaction(func(tx *query.Query) error {
		if err := tx.ReviewReplyInfo.WithContext(ctx).Save(reply); err != nil {
			r.data.logger.Log(ctx, slog.LevelError, "SaveReply create reply failed")
			return err
		}
		if _, err := tx.ReviewInfo.WithContext(ctx).Where(r.data.Query.ReviewInfo.ReviewID.
			Eq(reply.ReviewID)).Update(r.data.Query.ReviewInfo.HasReply, 1); err != nil {
			r.data.logger.Log(ctx, slog.LevelError, "SaveReply update review failed")
			return err
		}
		return nil
	})

	// 返回
	return reply, err
}

func (r *reviewRepo) GetReview(ctx context.Context, reviewID int64) (*model.ReviewInfo, error) {
	return r.data.Query.ReviewInfo.WithContext(ctx).Where(r.data.Query.ReviewInfo.ReviewID.Eq(reviewID)).First()
}

func (r *reviewRepo) GetReviewReply(ctx context.Context, replyID int64) (*model.ReviewReplyInfo, error) {
	return r.data.Query.ReviewReplyInfo.WithContext(ctx).Where(r.data.Query.ReviewReplyInfo.ReplyID.Eq(replyID)).First()
}

func (r *reviewRepo) AuditReview(context.Context, *biz.AuditParam) error {
	return nil
}

func (r *reviewRepo) AppealReview(ctx context.Context, param *biz.AppealParam) (*model.ReviewAppealInfo, error) {
	const pendingStatus = 10

	appeal := &model.ReviewAppealInfo{
		AppealID:  snowflake.GenID(),
		Status:    pendingStatus,
		ReviewID:  param.ReviewID,
		StoreID:   param.StoreID,
		Reason:    param.Reason,
		Content:   param.Content,
		PicInfo:   param.PicInfo,
		VideoInfo: param.VideoInfo,
	}
	var saved *model.ReviewAppealInfo
	err := r.data.Query.Transaction(func(tx *query.Query) error {
		q := tx.ReviewAppealInfo
		if err := q.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(appeal); err != nil {
			return err
		}

		if _, err := q.WithContext(ctx).Where(
			q.ReviewID.Eq(param.ReviewID),
			q.StoreID.Eq(param.StoreID),
			q.Status.Eq(pendingStatus),
		).UpdateSimple(
			q.Reason.Value(appeal.Reason),
			q.Content.Value(appeal.Content),
			q.PicInfo.Value(appeal.PicInfo),
			q.VideoInfo.Value(appeal.VideoInfo),
		); err != nil {
			return err
		}

		row, err := q.WithContext(ctx).Where(
			q.ReviewID.Eq(param.ReviewID),
			q.StoreID.Eq(param.StoreID),
		).First()
		if err != nil {
			return err
		}
		if row.Status != pendingStatus {
			return errors.New("该评价已有审核过的申诉记录")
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
	const pendingStatus = 10
	err := r.data.Query.Transaction(func(tx *query.Query) error {
		q := tx.ReviewAppealInfo
		ret, err := q.WithContext(ctx).
			Where(q.AppealID.Eq(param.AppealID)).First()
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("未查到该申诉记录")
			}
			return err
		}
		if ret.Status > 10 {
			return errors.New("该申诉已被审批，不可重复申诉")
		}
		result, err := q.WithContext(ctx).Where(
			q.AppealID.Eq(param.AppealID),
			q.ReviewID.Eq(param.ReviewID),
			q.Status.Eq(pendingStatus),
		).UpdateSimple(
			q.Status.Value(param.Status),
			q.OpUser.Value(param.OpUser),
		)
		if err != nil {
			return err
		}
		if result.RowsAffected == 0 {
			return errors.New("申诉状态已变化或评价 ID 不匹配")
		}
		if param.Status == 20 {
			if result, err := tx.ReviewInfo.WithContext(ctx).
				Where(tx.ReviewInfo.ReviewID.Eq(param.ReviewID)).
				Update(tx.ReviewInfo.Status, 40); err != nil {
				return err
			} else if result.RowsAffected == 0 {
				ret, err := tx.ReviewInfo.WithContext(ctx).
					Where(tx.ReviewInfo.ReviewID.Eq(param.ReviewID)).First()
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return errors.New("未查到原评价")
				}
				if err != nil {
					return err
				}
				if ret.Status != 40 {
					return errors.New("原评价未成功隐藏")
				}
			}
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
		Where(q.UserID.Eq(userID), q.Status.Neq(40), q.DeleteAt.IsNull()).
		Order(q.ReviewID.Desc(), q.ID.Desc()).
		Offset(offset).Limit(limit).Find()
}

func (r *reviewRepo) ListReviewByStoreID(ctx context.Context, storeID int64, offset, limit int) ([]*model.ReviewInfo, error) {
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
	temps := make([]*model.ReviewInfo, 0, len(resp.Hits.Hits))
	for _, hit := range resp.Hits.Hits {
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
		temps = append(temps, doc.ReviewInfo)
	}
	return temps, nil
}
