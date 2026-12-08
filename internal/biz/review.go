package biz

import (
	"context"
	"log/slog"
	v1 "review-service/api/review/v1"
	"review-service/internal/data/model"
	"review-service/pkg/snowflake"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
)

const (
	ReviewStatusPending  int32 = 10
	ReviewStatusApproved int32 = 20
	ReviewStatusRejected int32 = 30

	AppealStatusPending  int32 = 10
	AppealStatusApproved int32 = 20
	AppealStatusRejected int32 = 30
)

var (
	ErrReviewAlreadyExists      = errors.BadRequest(v1.ErrorReason_REVIEW_ALREADY_EXISTS.String(), "该订单已评价")
	ErrReviewNotFound           = errors.NotFound(v1.ErrorReason_REVIEW_NOT_FOUND.String(), "评价不存在")
	ErrReviewAlreadyReplied     = errors.Conflict(v1.ErrorReason_ERROR_REASON_UNSPECIFIED.String(), "该评价已回复")
	ErrReviewReplyForbidden     = errors.Forbidden(v1.ErrorReason_ERROR_REASON_UNSPECIFIED.String(), "只能回复本店铺的评价")
	ErrReviewAppealForbidden    = errors.Forbidden(v1.ErrorReason_ERROR_REASON_UNSPECIFIED.String(), "只能申诉本店铺的评价")
	ErrReviewAppealClosed       = errors.Conflict(v1.ErrorReason_ERROR_REASON_UNSPECIFIED.String(), "该评价的申诉已处理或关闭")
	ErrReviewAppealNotFound     = errors.NotFound(v1.ErrorReason_ERROR_REASON_UNSPECIFIED.String(), "申诉不存在或与评价不匹配")
	ErrInvalidAppealAuditStatus = errors.BadRequest(v1.ErrorReason_ERROR_REASON_UNSPECIFIED.String(), "申诉审核结果必须为通过或驳回")
	ErrInvalidReviewAuditStatus = errors.BadRequest(v1.ErrorReason_ERROR_REASON_UNSPECIFIED.String(), "审核结果必须为通过或驳回")
	ErrReviewNotPending         = errors.Conflict(v1.ErrorReason_ERROR_REASON_UNSPECIFIED.String(), "只有待审核的评价可以审核")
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
	GetReview(context.Context, int64) (*model.ReviewInfo, error)
	SaveReply(context.Context, *model.ReviewReplyInfo) (*model.ReviewReplyInfo, error)
	GetReviewReply(context.Context, int64) (*model.ReviewReplyInfo, error)
	AuditReview(context.Context, *AuditParam) error
	AppealReview(context.Context, *AppealParam) (*model.ReviewAppealInfo, error)
	AuditAppeal(context.Context, *AuditAppealParam) (int64, int32, error)
	ListReviewByUserID(ctx context.Context, userID int64, offset, limit int) ([]*model.ReviewInfo, error)
	ListReviewByStoreID(ctx context.Context, userID int64, offset, limit int) ([]*model.ReviewInfo, error)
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
		return nil, ErrReviewAlreadyExists
	}
	// 生成reviewID
	review.ReviewID = snowflake.GenID()

	// 查询订单和商品快照信息

	// 拼装数据入库
	return uc.repo.SaveReview(ctx, review)
}

func (uc *ReviewUsecase) GetReview(ctx context.Context, reviewID int64) (*model.ReviewInfo, error) {
	uc.logger.DebugContext(ctx, "[biz] GetReview")
	return uc.repo.GetReview(ctx, reviewID)
}

func (uc *ReviewUsecase) CreateReply(ctx context.Context, param *ReplyParam) (*model.ReviewReplyInfo, error) {
	uc.logger.DebugContext(ctx, "[biz] CreateReply")
	reply := &model.ReviewReplyInfo{
		ReplyID:   snowflake.GenID(),
		ReviewID:  param.ReviewID,
		StoreID:   param.StoreID,
		Content:   param.Content,
		PicInfo:   param.PicInfo,
		VideoInfo: param.VideoInfo,
	}
	return uc.repo.SaveReply(ctx, reply)
}

func (uc *ReviewUsecase) AuditReview(ctx context.Context, param *AuditParam) error {
	uc.logger.DebugContext(ctx, "[biz] AuditReview")
	if param.Status != ReviewStatusApproved && param.Status != ReviewStatusRejected {
		return ErrInvalidReviewAuditStatus
	}
	return uc.repo.AuditReview(ctx, param)
}

func (uc *ReviewUsecase) AppealReview(ctx context.Context, param *AppealParam) (*model.ReviewAppealInfo, error) {
	uc.logger.DebugContext(ctx, "[biz] AppealReview")
	return uc.repo.AppealReview(ctx, param)
}

func (uc *ReviewUsecase) AuditAppeal(ctx context.Context, param *AuditAppealParam) (int64, int32, error) {
	uc.logger.DebugContext(ctx, "[biz] AuditAppeal")
	if param.Status != AppealStatusApproved && param.Status != AppealStatusRejected {
		return 0, 0, ErrInvalidAppealAuditStatus
	}
	return uc.repo.AuditAppeal(ctx, param)
}

func (uc *ReviewUsecase) ListReviewByUserID(ctx context.Context, userID int64, page int, size int) ([]*model.ReviewInfo, error) {
	uc.logger.DebugContext(ctx, "[biz] ListReviewByUserID")
	if page <= 0 {
		page = 1
	}
	if size <= 0 || size > 20 {
		size = 10
	}
	offset := (page - 1) * size
	limit := size

	return uc.repo.ListReviewByUserID(ctx, userID, offset, limit)
}

func (uc *ReviewUsecase) ListReviewByStoreID(ctx context.Context, storeID int64, page int, size int) ([]*model.ReviewInfo, error) {
	uc.logger.DebugContext(ctx, "[biz] ListReviewByStoreID")
	if page <= 0 {
		page = 1
	}
	if size <= 0 || size > 20 {
		size = 10
	}
	offset := (page - 1) * size
	limit := size

	return uc.repo.ListReviewByStoreID(ctx, storeID, offset, limit)
}
