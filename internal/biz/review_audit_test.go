package biz

import (
	"context"
	"log/slog"
	"net/http"
	"testing"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
)

type auditReviewRepoSpy struct {
	ReviewRepo
	calls int
}

func (s *auditReviewRepoSpy) AuditReview(context.Context, *AuditParam) error {
	s.calls++
	return nil
}

func TestAuditReviewRejectsInvalidTargetStatuses(t *testing.T) {
	repo := &auditReviewRepoSpy{}
	uc := NewReviewUsecase(repo, slog.Default())
	for _, status := range []int32{10, 40, 99} {
		err := uc.AuditReview(t.Context(), &AuditParam{ReviewID: 1, Status: status})
		if code := kratoserrors.Code(err); code != http.StatusBadRequest {
			t.Errorf("status %d: got HTTP %d, want 400", status, code)
		}
	}
	if repo.calls != 0 {
		t.Errorf("invalid audit status reached the repository %d times", repo.calls)
	}
	for _, status := range []int32{20, 30} {
		if err := uc.AuditReview(t.Context(), &AuditParam{ReviewID: 1, Status: status}); err != nil {
			t.Errorf("status %d: audit failed: %v", status, err)
		}
	}
	if repo.calls != 2 {
		t.Errorf("repository called %d times, want 2", repo.calls)
	}
}

type auditAppealRepoSpy struct {
	ReviewRepo
	calls int
}

func (s *auditAppealRepoSpy) AuditAppeal(_ context.Context, param *AuditAppealParam) (int64, int32, error) {
	s.calls++
	return param.AppealID, param.Status, nil
}

func TestAuditAppealRejectsInvalidTargetStatuses(t *testing.T) {
	repo := &auditAppealRepoSpy{}
	uc := NewReviewUsecase(repo, slog.Default())
	for _, status := range []int32{10, 40, 99} {
		_, _, err := uc.AuditAppeal(t.Context(), &AuditAppealParam{AppealID: 1, Status: status})
		if code := kratoserrors.Code(err); code != http.StatusBadRequest {
			t.Errorf("status %d: got HTTP %d, want 400", status, code)
		}
	}
	if repo.calls != 0 {
		t.Fatalf("invalid appeal audit reached the repository %d times", repo.calls)
	}
	for _, status := range []int32{20, 30} {
		id, got, err := uc.AuditAppeal(t.Context(), &AuditAppealParam{AppealID: 1, Status: status})
		if err != nil || id != 1 || got != status {
			t.Errorf("status %d: audit returned id=%d status=%d err=%v", status, id, got, err)
		}
	}
}
