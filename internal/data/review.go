package data

import (
	"context"
	"errors"
	"log/slog"
	"review-service/internal/biz"
	"review-service/internal/data/model"
	"review-service/internal/data/query"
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

func (r *reviewRepo) AppealReview(context.Context, *biz.AppealParam) error {
	return nil
}

func (r *reviewRepo) AuditAppeal(context.Context, *biz.AuditAppealParam) error {
	return nil
}

func (r *reviewRepo) ListReviewByUserID(ctx context.Context, userID int64, offset, limit int) ([]*model.ReviewInfo, error) {
	return nil, nil
}
