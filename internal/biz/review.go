package biz

import (
	"context"
	"log/slog"
	"review-service/internal/data/model"
	"review-service/pkg/snowflake"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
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
	uc.logger.DebugContext(ctx, "[biz] CreateReview")
	// 数据校验
	// 评价是否已存在
	reviews, err := uc.repo.GetReviewByOrderID(ctx, review.OrderID)
	if err != nil {
		return nil, errors.InternalServer("REVIEW_STORAGE_FAILED", "数据库存储失败")
	}
	if len(reviews) > 0 {
		return nil, errors.BadRequest("REVIEW_ALREADY_EXISTS", "该订单已评价")
	}
	// 生成reviewID
	review.ReviewID = snowflake.GenID()

	// 查询订单和商品快照信息

	// 拼装数据入库
	return uc.repo.SaveReview(ctx, review)
}
