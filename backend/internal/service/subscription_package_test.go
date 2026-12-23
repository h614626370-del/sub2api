//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

type packageRepoTestDouble struct {
	userSubRepoNoop
	packages       map[int64]*UserSubscription
	failStatusOnce string
}

func (r *packageRepoTestDouble) EnqueuePackage(_ context.Context, input *SubscriptionPackageInput) (*UserSubscription, error) {
	for _, sub := range r.packages {
		if input.OrderID != nil && sub.PurchaseOrderID != nil && *input.OrderID == *sub.PurchaseOrderID {
			return sub, nil
		}
	}
	sub := &UserSubscription{
		ID: int64(len(r.packages) + 1), UserID: input.UserID, GroupID: input.GroupID,
		PurchaseOrderID: input.OrderID, PackageSnapshot: input.Snapshot, Status: SubscriptionStatusQueued,
		CreatedAt: input.PurchasedAt, AssignedBy: input.AssignedBy, Notes: input.Notes,
	}
	r.packages[sub.ID] = sub
	return sub, nil
}
func (r *packageRepoTestDouble) ResolvePackageSubscription(context.Context, int64, int64, time.Time) (*UserSubscription, error) {
	panic("unexpected resolve")
}
func (r *packageRepoTestDouble) GetPackageByOrder(_ context.Context, id int64) (*UserSubscription, error) {
	for _, sub := range r.packages {
		if sub.PurchaseOrderID != nil && *sub.PurchaseOrderID == id {
			return sub, nil
		}
	}
	return nil, ErrSubscriptionNotFound
}
func (r *packageRepoTestDouble) SetPackageStatus(_ context.Context, id int64, expected, status string) error {
	if r.failStatusOnce == status {
		r.failStatusOnce = ""
		return errors.New("injected package write failure")
	}
	sub := r.packages[id]
	if sub == nil || sub.Status != expected {
		return ErrSubscriptionNotFound
	}
	sub.Status = status
	return nil
}
func (r *packageRepoTestDouble) ListQueuedByUserID(_ context.Context, userID int64) ([]UserSubscription, error) {
	var out []UserSubscription
	for _, sub := range r.packages {
		if sub.UserID == userID && sub.Status == SubscriptionStatusQueued {
			out = append(out, *sub)
		}
	}
	return out, nil
}
func (r *packageRepoTestDouble) GetActiveByUserIDAndGroupID(_ context.Context, userID, groupID int64) (*UserSubscription, error) {
	for _, sub := range r.packages {
		if sub.UserID == userID && sub.GroupID == groupID && sub.IsActive() {
			return sub, nil
		}
	}
	return nil, ErrSubscriptionNotFound
}

func TestSubscriptionPackageMultiGroupRoutingRecognizesWaitingPurchaseWithoutActivation(t *testing.T) {
	ctx := context.Background()
	primary := int64(1)
	groups := map[int64]*Group{
		1: {ID: 1, Status: StatusActive, SubscriptionType: "subscription", RateMultiplier: 0.2},
		2: {ID: 2, Status: StatusActive, SubscriptionType: "subscription", RateMultiplier: 0.8},
	}
	snapshot := &domain.SubscriptionPackageSnapshot{Name: "Waiting", ValidityDays: 30}
	sub := &UserSubscription{ID: 1, UserID: 7, GroupID: 1, Status: SubscriptionStatusQueued, PackageSnapshot: snapshot}
	repo := &packageRepoTestDouble{packages: map[int64]*UserSubscription{1: sub}}
	key := &APIKey{ID: 11, UserID: 7, GroupID: &primary, GroupIDs: []int64{1, 2}, Group: groups[1], User: &User{ID: 7}}
	keys := &APIKeyService{groupRepo: multiGroupRepoStub{groups: groups}, userSubRepo: repo,
		userGroupRateRepo: multiGroupRateStub{}, groupRouter: multiGroupRouterStub{1: {Available: true}}}
	subscriptions := &SubscriptionService{userSubRepo: repo, now: time.Now}
	selected, err := keys.SelectRequestGroup(ctx, key, []string{"gpt-5"}, "token", subscriptions, nil, true)
	require.NoError(t, err)
	require.Equal(t, primary, *selected.GroupID)
	listed, err := keys.ModelListingGroups(ctx, key, nil)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	require.Equal(t, SubscriptionStatusQueued, sub.Status)
	require.True(t, sub.StartsAt.IsZero())
}
func (r *packageRepoTestDouble) HasPackageHistory(_ context.Context, userID, groupID int64) (bool, error) {
	for _, sub := range r.packages {
		if sub.UserID == userID && sub.GroupID == groupID && sub.PackageSnapshot != nil {
			return true, nil
		}
	}
	return false, nil
}
func (r *packageRepoTestDouble) WithSubscriptionQueueLock(ctx context.Context, _, _ int64, fn func(context.Context) error) error {
	return fn(ctx)
}

func TestSubscriptionPackageRepeatedAdminAssignmentsCreateSeparatePackages(t *testing.T) {
	for _, status := range []string{SubscriptionStatusQueued, SubscriptionStatusActive} {
		t.Run(status, func(t *testing.T) {
			ctx := context.Background()
			adminID := int64(42)
			current := &UserSubscription{
				ID: 1, UserID: 7, GroupID: 9, Status: status, AssignedBy: &adminID, Notes: "grant",
				StartsAt: time.Now(), ExpiresAt: time.Now().AddDate(0, 0, 7),
				PackageSnapshot: &domain.SubscriptionPackageSnapshot{Name: "Granted", ValidityDays: 7},
			}
			repo := &packageRepoTestDouble{packages: map[int64]*UserSubscription{1: current}}
			svc := &SubscriptionService{
				userSubRepo: repo,
				groupRepo: &subscriptionGroupRepoStub{group: &Group{
					ID: 9, Name: "Group", SubscriptionType: "subscription",
				}},
			}
			for range 2 {
				granted, err := svc.AssignSubscription(ctx, &AssignSubscriptionInput{
					UserID: 7, GroupID: 9, ValidityDays: 7, AssignedBy: adminID, Notes: "grant",
				})
				require.NoError(t, err)
				require.Equal(t, SubscriptionStatusQueued, granted.Status)
				require.True(t, granted.StartsAt.IsZero())
				require.True(t, granted.ExpiresAt.IsZero())

				result, err := svc.BulkAssignSubscription(ctx, &BulkAssignSubscriptionInput{
					UserIDs: []int64{7}, GroupID: 9, ValidityDays: 7, AssignedBy: adminID, Notes: "grant",
				})
				require.NoError(t, err)
				require.Equal(t, 1, result.CreatedCount)
				require.Zero(t, result.ReusedCount)
				require.Zero(t, result.FailedCount)
				require.Len(t, result.Subscriptions, 1)
				require.NotEqual(t, granted.ID, result.Subscriptions[0].ID)
				require.Equal(t, SubscriptionStatusQueued, result.Subscriptions[0].Status)
			}
			require.Len(t, repo.packages, 5)
			require.Equal(t, status, current.Status)
		})
	}
}

func TestSubscriptionPackageAdminAssignmentsQueueWithoutPackageHistory(t *testing.T) {
	for _, mode := range []string{"single", "bulk"} {
		for _, tc := range []struct {
			name   string
			status string
		}{
			{name: "first subscription"},
			{name: "active legacy", status: SubscriptionStatusActive},
			{name: "suspended legacy", status: SubscriptionStatusSuspended},
			{name: "expired legacy", status: SubscriptionStatusExpired},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				ctx := context.Background()
				quota := 150.0
				start := time.Now().Add(-time.Hour)
				legacy := &UserSubscription{
					ID: 1, UserID: 7, GroupID: 9, Status: tc.status,
					StartsAt: start, ExpiresAt: start.AddDate(0, 0, 20),
					DailyWindowStart: &start, WeeklyWindowStart: &start, MonthlyWindowStart: &start,
					DailyUsageUSD: 1, WeeklyUsageUSD: 2, MonthlyUsageUSD: 35, Notes: "legacy",
				}
				if tc.status == SubscriptionStatusExpired {
					legacy.ExpiresAt = start
				}
				original := *legacy
				repo := &packageRepoTestDouble{packages: map[int64]*UserSubscription{}}
				if tc.status != "" {
					repo.packages[legacy.ID] = legacy
				}
				svc := &SubscriptionService{
					userSubRepo: repo,
					groupRepo: &subscriptionGroupRepoStub{group: &Group{
						ID: 9, Name: "Group", SubscriptionType: SubscriptionTypeSubscription, MonthlyLimitUSD: &quota,
					}},
				}
				exists, err := repo.HasPackageHistory(ctx, 7, 9)
				require.NoError(t, err)
				require.False(t, exists)

				var granted *UserSubscription
				if mode == "bulk" {
					result, assignErr := svc.BulkAssignSubscription(ctx, &BulkAssignSubscriptionInput{
						UserIDs: []int64{7}, GroupID: 9, ValidityDays: 7, AssignedBy: 42, Notes: "new grant",
					})
					require.NoError(t, assignErr)
					require.Equal(t, 1, result.CreatedCount)
					require.Zero(t, result.ReusedCount)
					require.Zero(t, result.FailedCount)
					require.Len(t, result.Subscriptions, 1)
					granted = &result.Subscriptions[0]
				} else {
					granted, err = svc.AssignSubscription(ctx, &AssignSubscriptionInput{
						UserID: 7, GroupID: 9, ValidityDays: 7, AssignedBy: 42, Notes: "new grant",
					})
					require.NoError(t, err)
				}
				require.Equal(t, SubscriptionStatusQueued, granted.Status)
				require.True(t, granted.StartsAt.IsZero())
				require.True(t, granted.ExpiresAt.IsZero())
				require.Equal(t, "Group", granted.PackageSnapshot.Name)
				require.Equal(t, 7, granted.PackageSnapshot.ValidityDays)
				require.Equal(t, quota, *granted.PackageSnapshot.TotalQuotaUSD)
				require.Equal(t, int64(42), *granted.AssignedBy)
				require.Equal(t, "new grant", granted.Notes)
				if tc.status != "" {
					require.NotEqual(t, legacy.ID, granted.ID)
					require.Equal(t, original, *repo.packages[legacy.ID])
					require.Len(t, repo.packages, 2)
				} else {
					require.Len(t, repo.packages, 1)
				}
			})
		}
	}
}

func TestSubscriptionPackagePaymentFulfillmentKeepsOrderSnapshotAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	repo := &packageRepoTestDouble{packages: map[int64]*UserSubscription{}}
	svc := &PaymentService{entClient: client, subscriptionSvc: &SubscriptionService{userSubRepo: repo}}
	limit := 250.0
	paidAt := time.Now().Add(-time.Hour)
	order := &dbent.PaymentOrder{
		ID: 42, UserID: 7, PaidAt: &paidAt,
		SubscriptionSnapshot: &domain.SubscriptionPackageSnapshot{Name: "Purchased name", TotalQuotaUSD: &limit, ValidityDays: 15},
	}
	for range 2 {
		require.NoError(t, svc.ensurePaymentSubscriptionAssigned(ctx, order, 9, 15))
	}
	require.Len(t, repo.packages, 1)
	sub, err := repo.GetPackageByOrder(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, SubscriptionStatusQueued, sub.Status)
	require.Equal(t, "Purchased name", sub.PackageSnapshot.Name)
	require.Equal(t, 250.0, *sub.PackageSnapshot.TotalQuotaUSD)
	require.Equal(t, paidAt, sub.CreatedAt)
}

func TestSubscriptionPackageLegacyPendingOrderJoinsExistingQueue(t *testing.T) {
	for _, tc := range []struct {
		name  string
		quota float64
	}{
		{name: "limited", quota: 90},
		{name: "zero means unlimited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client := newPaymentConfigServiceTestClient(t)
			group, err := client.Group.Create().SetName("Original group").SetMonthlyLimitUsd(tc.quota).Save(ctx)
			require.NoError(t, err)
			order := createCompletedRefundableOrderForTest(t, ctx, client, "legacy-pending-package")
			order, err = client.PaymentOrder.UpdateOneID(order.ID).SetOrderType(payment.OrderTypeSubscription).
				SetSubscriptionGroupID(group.ID).SetSubscriptionDays(14).Save(ctx)
			require.NoError(t, err)
			current := &UserSubscription{ID: 1, UserID: order.UserID, GroupID: group.ID,
				Status: SubscriptionStatusActive, PackageSnapshot: &domain.SubscriptionPackageSnapshot{Name: "Current"}}
			repo := &packageRepoTestDouble{packages: map[int64]*UserSubscription{1: current}}
			svc := &PaymentService{entClient: client, subscriptionSvc: &SubscriptionService{userSubRepo: repo}}
			require.NoError(t, svc.ensurePaymentSubscriptionAssigned(ctx, order, group.ID, 14))
			sub, err := repo.GetPackageByOrder(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, SubscriptionStatusQueued, sub.Status)
			require.Equal(t, 14, sub.PackageSnapshot.ValidityDays)
			require.Equal(t, order.Amount, sub.PackageSnapshot.Price)
			if tc.quota == 0 {
				require.Nil(t, sub.PackageSnapshot.TotalQuotaUSD)
			} else {
				require.Equal(t, tc.quota, *sub.PackageSnapshot.TotalQuotaUSD)
			}
			require.Equal(t, SubscriptionStatusActive, current.Status)
			fresh, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.NotNil(t, fresh.SubscriptionSnapshot)
		})
	}
}

func TestSubscriptionPackageRefundAccountingFailureRemainsPending(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createCompletedRefundableOrderForTest(t, ctx, client, "package-accounting")
	snapshot := &domain.SubscriptionPackageSnapshot{Name: "Purchased", ValidityDays: 30}
	order, err := client.PaymentOrder.UpdateOneID(order.ID).SetOrderType(payment.OrderTypeSubscription).
		SetSubscriptionSnapshot(snapshot).SetStatus(OrderStatusRefunding).Save(ctx)
	require.NoError(t, err)
	purchased := &UserSubscription{ID: 1, PurchaseOrderID: &order.ID,
		Status: SubscriptionStatusRefunding, PackageSnapshot: snapshot}
	repo := &packageRepoTestDouble{
		packages: map[int64]*UserSubscription{1: purchased}, failStatusOnce: SubscriptionStatusRefunded,
	}
	prov := &pendingRefundProviderTestDouble{queryStatus: payment.ProviderStatusSuccess}
	restore := replacePaymentProviderFactoryForTest(t, prov)
	defer restore()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{},
		subscriptionSvc: &SubscriptionService{userSubRepo: repo}}
	plan := &RefundPlan{OrderID: order.ID, Order: order, RefundAmount: order.Amount,
		SubscriptionID: purchased.ID, PackagePriorStatus: SubscriptionStatusActive,
		DeductionType: payment.DeductionTypeSubscription}
	result, err := svc.finishRefund(ctx, plan, &payment.RefundResponse{Status: payment.ProviderStatusSuccess})
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Equal(t, SubscriptionStatusRefunding, purchased.Status)
	fresh, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusRefundPending, fresh.Status)
	result, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Equal(t, SubscriptionStatusRefunded, purchased.Status)
	require.Zero(t, prov.refundCalls)
}

func TestSubscriptionPackageRefundPendingFinalizesThePurchasedPackage(t *testing.T) {
	for _, tc := range []struct {
		name, providerStatus, wantPackageStatus, wantOrderStatus string
	}{
		{"success", payment.ProviderStatusSuccess, SubscriptionStatusRefunded, OrderStatusRefunded},
		{"failed", payment.ProviderStatusFailed, SubscriptionStatusQueued, OrderStatusRefundFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client := newPaymentConfigServiceTestClient(t)
			order := createCompletedRefundableOrderForTest(t, ctx, client, "package-"+tc.name)
			snapshot := &domain.SubscriptionPackageSnapshot{Name: "Purchased", ValidityDays: 30}
			order, err := client.PaymentOrder.UpdateOneID(order.ID).SetOrderType(payment.OrderTypeSubscription).
				SetSubscriptionSnapshot(snapshot).Save(ctx)
			require.NoError(t, err)
			start, expiry := time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour)
			purchased := &UserSubscription{ID: 11, PurchaseOrderID: &order.ID, Status: SubscriptionStatusActive,
				PackageSnapshot: snapshot, StartsAt: start, ExpiresAt: expiry, TotalUsageUSD: 65}
			successor := &UserSubscription{ID: 12, Status: SubscriptionStatusQueued, PackageSnapshot: snapshot}
			repo := &packageRepoTestDouble{packages: map[int64]*UserSubscription{11: purchased, 12: successor}}
			prov := &pendingRefundProviderTestDouble{queryStatus: tc.providerStatus}
			restore := replacePaymentProviderFactoryForTest(t, prov)
			defer restore()
			svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{},
				subscriptionSvc: &SubscriptionService{userSubRepo: repo}}
			plan, early, err := svc.PrepareRefund(ctx, order.ID, 0, "refund", false, true)
			require.NoError(t, err)
			require.Nil(t, early)
			require.Equal(t, purchased.ID, plan.SubscriptionID)
			result, err := svc.ExecuteRefund(ctx, plan)
			require.NoError(t, err)
			require.False(t, result.Success)
			require.Equal(t, SubscriptionStatusRefunding, purchased.Status)
			result, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, tc.providerStatus == payment.ProviderStatusSuccess, result.Success)
			require.Equal(t, tc.wantPackageStatus, purchased.Status)
			require.Equal(t, SubscriptionStatusQueued, successor.Status)
			require.Equal(t, start, purchased.StartsAt)
			require.Equal(t, expiry, purchased.ExpiresAt)
			require.Equal(t, 65.0, purchased.TotalUsageUSD)
			fresh, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, tc.wantOrderStatus, fresh.Status)
			require.Equal(t, 1, prov.refundCalls)
		})
	}
}
