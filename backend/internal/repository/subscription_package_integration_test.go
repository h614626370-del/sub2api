//go:build integration

package repository

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func queueTestFixture(t *testing.T) (context.Context, *dbent.Client, *userSubscriptionRepository, int64, int64) {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)
	user, err := client.User.Create().SetEmail(fmt.Sprintf("queue-%d@example.test", time.Now().UnixNano())).
		SetPasswordHash("test-hash").Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM user_subscriptions WHERE user_id=$1", user.ID)
		require.NoError(t, err)
	})
	group, err := client.Group.Create().SetName(fmt.Sprintf("queue-%d", user.ID)).
		SetSubscriptionType("subscription").SetMonthlyLimitUsd(100).Save(ctx)
	require.NoError(t, err)
	return ctx, client, NewUserSubscriptionRepository(client).(*userSubscriptionRepository), user.ID, group.ID
}

func queueTestPurchase(t *testing.T, ctx context.Context, repo *userSubscriptionRepository, userID, groupID int64, orderID *int64, name string) *service.UserSubscription {
	t.Helper()
	limit := 100.0
	sub, err := repo.EnqueuePackage(ctx, &service.SubscriptionPackageInput{
		UserID: userID, GroupID: groupID, OrderID: orderID,
		Snapshot: &domain.SubscriptionPackageSnapshot{Name: name, ValidityDays: 30, TotalQuotaUSD: &limit},
	})
	require.NoError(t, err)
	return sub
}

func TestSubscriptionPackageFIFOConcurrentAdmissionAndLateSettlement(t *testing.T) {
	ctx, client, repo, userID, groupID := queueTestFixture(t)
	first := queueTestPurchase(t, ctx, repo, userID, groupID, nil, "First")
	second := queueTestPurchase(t, ctx, repo, userID, groupID, nil, "Second")
	require.True(t, first.StartsAt.IsZero())
	require.True(t, first.ExpiresAt.IsZero())
	require.True(t, service.HasUsableSubscription(ctx, repo, userID, groupID))
	active, err := repo.ListActiveByUserID(ctx, userID)
	require.NoError(t, err)
	require.Empty(t, active)

	// Editing catalog configuration must leave purchased rights unchanged.
	_, err = client.Group.UpdateOneID(groupID).SetMonthlyLimitUsd(1).Save(ctx)
	require.NoError(t, err)
	now := time.Now()
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sub, err := repo.ResolvePackageSubscription(ctx, userID, groupID, now)
			if err != nil {
				t.Errorf("resolve package: %v", err)
				return
			}
			require.Equal(t, first.ID, sub.ID)
			require.Equal(t, 100.0, *sub.PackageSnapshot.TotalQuotaUSD)
		}()
	}
	wg.Wait()
	first, err = repo.GetByID(ctx, first.ID)
	require.NoError(t, err)
	require.WithinDuration(t, now, first.StartsAt, time.Second)
	require.WithinDuration(t, now.AddDate(0, 0, 30), first.ExpiresAt, time.Second)
	require.NoError(t, repo.IncrementUsage(ctx, first.ID, 101))
	next, err := repo.ResolvePackageSubscription(ctx, userID, groupID, now.Add(time.Second))
	require.NoError(t, err)
	require.Equal(t, second.ID, next.ID)

	// An already admitted request can finish after the handover and overshoot.
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, incrementUsageBillingSubscription(ctx, tx, first.ID, 17))
	require.NoError(t, tx.Commit())
	first, err = repo.GetByID(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, 118.0, first.TotalUsageUSD)
	require.Equal(t, service.SubscriptionStatusExhausted, first.Status)
	second, err = repo.GetByID(ctx, second.ID)
	require.NoError(t, err)
	require.Zero(t, second.TotalUsageUSD)
	require.NoError(t, repo.IncrementUsage(ctx, second.ID, 100))
	for range 2 {
		sub, err := repo.ResolvePackageSubscription(ctx, userID, groupID, now.Add(2*time.Second))
		require.NoError(t, err)
		require.Equal(t, second.ID, sub.ID)
		require.False(t, sub.CheckMonthlyLimit(sub.Group, 0))
	}
}

func TestSubscriptionPackageLegacyHandover(t *testing.T) {
	for _, tc := range []struct {
		name        string
		used        float64
		futureReset bool
		expired     bool
		handover    bool
	}{
		{name: "remaining", used: 65},
		{name: "negative adjusted usage", used: -40},
		{name: "final window exhausted", used: 110, handover: true},
		{name: "future monthly entitlement", used: 110, futureReset: true},
		{name: "expired", expired: true, handover: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, client, repo, userID, groupID := queueTestFixture(t)
			now := time.Now()
			start := now.Add(-time.Hour)
			expiry := now.AddDate(0, 0, 20)
			if tc.futureReset {
				expiry = now.AddDate(0, 0, 60)
			}
			if tc.expired {
				expiry = now.Add(-time.Minute)
			}
			legacy, err := client.UserSubscription.Create().SetUserID(userID).SetGroupID(groupID).
				SetStartsAt(start).SetExpiresAt(expiry).SetMonthlyWindowStart(start).
				SetMonthlyUsageUsd(tc.used).Save(ctx)
			require.NoError(t, err)
			svc := service.NewSubscriptionService(NewGroupRepository(client, integrationDB), repo, nil, client, nil)
			t.Cleanup(svc.Stop)
			waiting, err := svc.AssignSubscription(ctx, &service.AssignSubscriptionInput{
				UserID: userID, GroupID: groupID, ValidityDays: 30, AssignedBy: userID, Notes: "Successor",
			})
			require.NoError(t, err)
			require.Equal(t, service.SubscriptionStatusQueued, waiting.Status)
			require.True(t, waiting.StartsAt.IsZero())
			require.True(t, waiting.ExpiresAt.IsZero())
			selected, err := repo.ResolvePackageSubscription(ctx, userID, groupID, now)
			require.NoError(t, err)
			if tc.handover {
				require.Equal(t, waiting.ID, selected.ID)
			} else {
				require.Equal(t, legacy.ID, selected.ID)
				require.Equal(t, tc.used, selected.MonthlyUsageUSD)
				require.WithinDuration(t, expiry, selected.ExpiresAt, time.Second)
			}
			original, err := repo.GetByID(ctx, legacy.ID)
			require.NoError(t, err)
			require.Equal(t, tc.used, original.MonthlyUsageUSD)
			require.WithinDuration(t, expiry, original.ExpiresAt, time.Second)
		})
	}
}

func TestSubscriptionPackageOrderIdempotencyAndIndependentGroups(t *testing.T) {
	ctx, client, repo, userID, groupID := queueTestFixture(t)
	orderID := -time.Now().UnixNano()
	first := queueTestPurchase(t, ctx, repo, userID, groupID, &orderID, "Purchased")
	duplicate := queueTestPurchase(t, ctx, repo, userID, groupID, &orderID, "Changed catalog")
	require.Equal(t, first.ID, duplicate.ID)
	require.Equal(t, "Purchased", duplicate.PackageSnapshot.Name)
	other, err := client.Group.Create().SetName(fmt.Sprintf("second-%d", userID)).Save(ctx)
	require.NoError(t, err)
	second := queueTestPurchase(t, ctx, repo, userID, other.ID, nil, "Other group")
	now := time.Now()
	sub, err := repo.ResolvePackageSubscription(ctx, userID, groupID, now)
	require.NoError(t, err)
	require.Equal(t, first.ID, sub.ID)
	sub, err = repo.ResolvePackageSubscription(ctx, userID, other.ID, now)
	require.NoError(t, err)
	require.Equal(t, second.ID, sub.ID)
}

func TestSubscriptionPackagePaymentOrderAcceptsQueueMode(t *testing.T) {
	ctx, client, repo, userID, groupID := queueTestFixture(t)
	limit := 100.0
	snapshot := &domain.SubscriptionPackageSnapshot{
		Name: "Purchased", ValidityDays: 30, TotalQuotaUSD: &limit,
	}
	order, err := client.PaymentOrder.Create().SetUserID(userID).
		SetUserEmail("queue-order@example.test").SetUserName("Queue test").
		SetRechargeCode("").SetPaymentType("alipay").SetPaymentTradeNo("").
		SetClientIP("127.0.0.1").SetSrcHost("preview.test").
		SetAmount(19.9).SetPayAmount(19.9).SetExpiresAt(time.Now().Add(time.Hour)).
		SetOutTradeNo(fmt.Sprintf("queue-test-%d", time.Now().UnixNano())).
		SetSubscriptionRenewalMode("queue").SetSubscriptionSnapshot(snapshot).Save(ctx)
	require.NoError(t, err)
	purchasedAt := time.Now().Add(-time.Hour)
	sub, err := repo.EnqueuePackage(ctx, &service.SubscriptionPackageInput{
		UserID: userID, GroupID: groupID, OrderID: &order.ID,
		Snapshot: snapshot, PurchasedAt: purchasedAt,
	})
	require.NoError(t, err)
	require.WithinDuration(t, purchasedAt, sub.CreatedAt, time.Microsecond)
	require.Equal(t, order.ID, *sub.PurchaseOrderID)
}

func TestSubscriptionPackageRefundAndRevocationTransitions(t *testing.T) {
	ctx, client, repo, userID, groupID := queueTestFixture(t)
	first := queueTestPurchase(t, ctx, repo, userID, groupID, nil, "First")
	second := queueTestPurchase(t, ctx, repo, userID, groupID, nil, "Second")
	third := queueTestPurchase(t, ctx, repo, userID, groupID, nil, "Third")
	require.NoError(t, repo.SetPackageStatus(ctx, second.ID, service.SubscriptionStatusQueued, service.SubscriptionStatusRevoked))
	now := time.Now()
	sub, err := repo.ResolvePackageSubscription(ctx, userID, groupID, now)
	require.NoError(t, err)
	require.Equal(t, first.ID, sub.ID)
	require.NoError(t, repo.SetPackageStatus(ctx, first.ID, service.SubscriptionStatusActive, service.SubscriptionStatusRefunding))
	require.Error(t, repo.SetPackageStatus(ctx, first.ID, service.SubscriptionStatusActive, service.SubscriptionStatusQueued))
	// A provider failure restores the original package and its original expiry.
	require.NoError(t, repo.SetPackageStatus(ctx, first.ID, service.SubscriptionStatusRefunding, service.SubscriptionStatusQueued))
	oldExpiry := now.Add(-time.Second)
	_, err = client.UserSubscription.UpdateOneID(first.ID).SetExpiresAt(oldExpiry).Save(ctx)
	require.NoError(t, err)
	sub, err = repo.ResolvePackageSubscription(ctx, userID, groupID, now)
	require.NoError(t, err)
	require.Equal(t, third.ID, sub.ID)
	first, err = repo.GetByID(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, service.SubscriptionStatusExpired, first.Status)
	require.NoError(t, repo.SetPackageStatus(ctx, third.ID, service.SubscriptionStatusActive, service.SubscriptionStatusRefunding))
	require.NoError(t, repo.SetPackageStatus(ctx, third.ID, service.SubscriptionStatusRefunding, service.SubscriptionStatusRefunded))
}

func TestSubscriptionPackageAdminAndRedeemGrantsJoinExistingQueue(t *testing.T) {
	limitedQuota, unlimitedQuota := 100.0, 0.0
	for _, tc := range []struct {
		name  string
		quota *float64
	}{
		{name: "limited", quota: &limitedQuota},
		{name: "zero means unlimited", quota: &unlimitedQuota},
		{name: "null means unlimited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, client, repo, userID, groupID := queueTestFixture(t)
			update := client.Group.UpdateOneID(groupID).ClearMonthlyLimitUsd()
			if tc.quota != nil {
				update.SetMonthlyLimitUsd(*tc.quota)
			}
			require.NoError(t, update.Exec(ctx))
			first := queueTestPurchase(t, ctx, repo, userID, groupID, nil, "Purchased")
			_, err := repo.ResolvePackageSubscription(ctx, userID, groupID, time.Now())
			require.NoError(t, err)
			svc := service.NewSubscriptionService(NewGroupRepository(client, integrationDB), repo, nil, client, nil)
			t.Cleanup(svc.Stop)
			input := &service.AssignSubscriptionInput{UserID: userID, GroupID: groupID, ValidityDays: 7, Notes: "grant"}
			granted, err := svc.AssignSubscription(ctx, input)
			require.NoError(t, err)
			require.Equal(t, service.SubscriptionStatusQueued, granted.Status)
			require.Equal(t, 7, granted.PackageSnapshot.ValidityDays)
			if tc.quota == nil || *tc.quota == 0 {
				require.Nil(t, granted.PackageSnapshot.TotalQuotaUSD)
			} else {
				require.Equal(t, *tc.quota, *granted.PackageSnapshot.TotalQuotaUSD)
			}
			repeated, err := svc.AssignSubscription(ctx, input)
			require.NoError(t, err)
			require.NotEqual(t, granted.ID, repeated.ID)
			require.Equal(t, service.SubscriptionStatusQueued, repeated.Status)
			redeemed, _, err := svc.AssignOrExtendSubscription(ctx, input)
			require.NoError(t, err)
			require.Equal(t, service.SubscriptionStatusQueued, redeemed.Status)
			current, err := repo.GetActiveByUserIDAndGroupID(ctx, userID, groupID)
			require.NoError(t, err)
			require.Equal(t, first.ID, current.ID)
			require.NoError(t, repo.IncrementUsage(ctx, first.ID, 100))
			next, err := repo.ResolvePackageSubscription(ctx, userID, groupID, time.Now())
			require.NoError(t, err)
			require.Equal(t, granted.ID, next.ID)
		})
	}
}
