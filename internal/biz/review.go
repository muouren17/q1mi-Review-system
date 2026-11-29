package biz

import (
	"context"
	"log/slog"
	"review-service/internal/data/model"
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
	return uc.repo.SaveReview(ctx, review)
}
