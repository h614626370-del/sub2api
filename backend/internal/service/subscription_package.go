package service

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

const (
	SubscriptionStatusQueued    = "queued"
	SubscriptionStatusExhausted = "exhausted"
	SubscriptionStatusRefunding = "refunding"
	SubscriptionStatusRefunded  = "refunded"
)

type SubscriptionPackageInput struct {
	UserID, GroupID int64
	OrderID         *int64
	Snapshot        *domain.SubscriptionPackageSnapshot
	Notes           string
	AssignedBy      *int64
	PurchasedAt     time.Time
}

// HasUsableSubscription includes a waiting first purchase without activating it.
func HasUsableSubscription(ctx context.Context, repo UserSubscriptionRepository, userID, groupID int64) bool {
	if _, err := repo.GetActiveByUserIDAndGroupID(ctx, userID, groupID); err == nil {
		return true
	}
	waiting, _ := hasWaitingPackage(ctx, repo, userID, groupID)
	return waiting
}

func hasWaitingPackage(ctx context.Context, repo UserSubscriptionRepository, userID, groupID int64) (bool, error) {
	packages, ok := repo.(SubscriptionPackageRepository)
	if !ok {
		return false, nil
	}
	subs, err := packages.ListQueuedByUserID(ctx, userID)
	if err != nil {
		return false, err
	}
	now := time.Now()
	for _, sub := range subs {
		if sub.GroupID == groupID && sub.Status == SubscriptionStatusQueued && sub.PackageSnapshot != nil &&
			(sub.StartsAt.IsZero() || sub.ExpiresAt.After(now)) && !sub.QueueExhaustedAt(now) {
			return true, nil
		}
	}
	return false, nil
}

// Package operations serialize on the user/group queue inside the transaction.
type SubscriptionPackageRepository interface {
	EnqueuePackage(context.Context, *SubscriptionPackageInput) (*UserSubscription, error)
	ResolvePackageSubscription(context.Context, int64, int64, time.Time) (*UserSubscription, error)
	GetPackageByOrder(context.Context, int64) (*UserSubscription, error)
	SetPackageStatus(context.Context, int64, string, string) error
	ListQueuedByUserID(context.Context, int64) ([]UserSubscription, error)
	HasPackageHistory(context.Context, int64, int64) (bool, error)
	WithSubscriptionQueueLock(context.Context, int64, int64, func(context.Context) error) error
}

func (s *SubscriptionService) withAssignmentQueue(ctx context.Context, input *AssignSubscriptionInput, assign func(context.Context) (*UserSubscription, bool, error)) (*UserSubscription, bool, error) {
	repo, ok := s.userSubRepo.(SubscriptionPackageRepository)
	if !ok {
		return assign(ctx)
	}
	var sub *UserSubscription
	var reused bool
	err := repo.WithSubscriptionQueueLock(ctx, input.UserID, input.GroupID, func(txCtx context.Context) error {
		var err error
		sub, reused, err = assign(txCtx)
		return err
	})
	return sub, reused, err
}

// System grants join the package queue after the first package exists.
func (s *SubscriptionService) enqueueGrantForPackageUser(ctx context.Context, input *AssignSubscriptionInput, group *Group) (*UserSubscription, error) {
	repo, ok := s.userSubRepo.(SubscriptionPackageRepository)
	if !ok {
		return nil, nil
	}
	exists, err := repo.HasPackageHistory(ctx, input.UserID, input.GroupID)
	if err != nil || !exists {
		return nil, err
	}
	return s.enqueueGrantedPackage(ctx, input, group)
}

func (s *SubscriptionService) enqueueGrantedPackage(ctx context.Context, input *AssignSubscriptionInput, group *Group) (*UserSubscription, error) {
	repo, ok := s.userSubRepo.(SubscriptionPackageRepository)
	if !ok {
		return nil, nil
	}
	var assignedBy *int64
	if input.AssignedBy > 0 {
		assignedBy = &input.AssignedBy
	}
	totalQuota := group.MonthlyLimitUSD
	if !group.HasMonthlyLimit() {
		totalQuota = nil
	}
	return repo.EnqueuePackage(ctx, &SubscriptionPackageInput{
		UserID: input.UserID, GroupID: input.GroupID, Notes: input.Notes,
		AssignedBy: assignedBy,
		Snapshot: &domain.SubscriptionPackageSnapshot{
			Name: group.Name, GroupName: group.Name,
			ValidityDays: normalizeAssignValidityDays(input.ValidityDays), TotalQuotaUSD: totalQuota,
		},
	})
}

func listBindableSubscriptions(ctx context.Context, repo UserSubscriptionRepository, userID int64) ([]UserSubscription, error) {
	subs, err := repo.ListActiveByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if packages, ok := repo.(SubscriptionPackageRepository); ok {
		queued, err := packages.ListQueuedByUserID(ctx, userID)
		if err != nil {
			return nil, err
		}
		subs = append(subs, queued...)
	}
	return subs, nil
}

// GetSubscriptionForRequest selects and, if necessary, activates a package.
// Display and notification reads continue to use GetActiveSubscription.
func (s *SubscriptionService) GetSubscriptionForRequest(ctx context.Context, userID, groupID int64) (*UserSubscription, error) {
	repo, ok := s.userSubRepo.(SubscriptionPackageRepository)
	if !ok {
		return s.GetActiveSubscription(ctx, userID, groupID)
	}
	now := time.Now()
	if s.now != nil {
		now = s.now()
	}
	sub, err := repo.ResolvePackageSubscription(ctx, userID, groupID, now)
	if err != nil {
		return nil, err
	}
	sub.QueueAdmission = true
	return sub, nil
}
