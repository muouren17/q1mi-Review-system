package data

import (
	"context"
	"review-service/internal/biz"
	"review-service/internal/data/model"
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
