package biz

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"review-service/internal/data/model"
	"review-service/pkg/snowflake"
	"time"
)

type Review struct {
	Title     string
	Content   string
	Completed bool
	Status    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TodoRepo is a todo repo.
type ReviewRepo interface {
	SaveReview(context.Context, *model.ReviewInfo) (*model.ReviewInfo, error)
	GetReviewByOrderID(context.Context, int64) ([]*model.ReviewInfo, error)
}

type ReviewUsecase struct {
	repo   ReviewRepo
	logger *slog.Logger
}

func NewReviewUsecase(repo ReviewRepo, logger *slog.Logger) *ReviewUsecase {
	return &ReviewUsecase{repo: repo, logger: logger}
}

func (uc *ReviewUsecase) CreateReview(ctx context.Context, review *model.ReviewInfo) (*model.ReviewInfo, error) {
	uc.logger.DebugContext(ctx, "[biz] CreateReview, req:%v", review)
	// 数据校验
	// 评价是否已存在
	reviews, err := uc.repo.GetReviewByOrderID(ctx, review.OrderID)
	if err != nil {
		return nil, errors.New("内部错误")
	}
	if len(reviews) > 0 {
		return nil, fmt.Errorf("该订单%v已有评论，不可再次评论", review.OrderID)
	}
	// 生成reviewID
	review.ReviewID = snowflake.GenID()

	// 查询订单和商品快照信息

	// 拼装数据入库
	return uc.repo.SaveReview(ctx, review)
}
