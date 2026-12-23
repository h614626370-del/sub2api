package repository

import (
	"context"
	"errors"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/usersubscription"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *userSubscriptionRepository) withPackageQueueTx(ctx context.Context, userID, groupID int64, fn func(context.Context, *dbent.Client) error) error {
	if dbent.TxFromContext(ctx) != nil {
		client := clientFromContext(ctx, r.client)
		if _, err := client.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('subscription-queue:' || $1::text || ':' || $2::text, 0))`, userID, groupID); err != nil {
			return err
		}
		return fn(ctx, client)
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := dbent.NewTxContext(ctx, tx)
	if err := r.withPackageQueueTx(txCtx, userID, groupID, fn); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *userSubscriptionRepository) EnqueuePackage(ctx context.Context, input *service.SubscriptionPackageInput) (*service.UserSubscription, error) {
	if input == nil || input.Snapshot == nil || input.Snapshot.ValidityDays <= 0 || input.Snapshot.ValidityDays > service.MaxValidityDays {
		return nil, service.ErrSubscriptionNilInput
	}
	var result *service.UserSubscription
	err := r.withPackageQueueTx(ctx, input.UserID, input.GroupID, func(ctx context.Context, client *dbent.Client) error {
		if input.OrderID != nil {
			existing, err := r.GetPackageByOrder(ctx, *input.OrderID)
			if err == nil {
				result = existing
				return nil
			}
			if !errors.Is(err, service.ErrSubscriptionNotFound) {
				return err
			}
		}
		builder := client.UserSubscription.Create().
			SetUserID(input.UserID).SetGroupID(input.GroupID).
			SetStatus(service.SubscriptionStatusQueued).
			SetPackageSnapshot(input.Snapshot).
			SetNillableAssignedBy(input.AssignedBy).
			SetNillablePurchaseOrderID(input.OrderID).
			SetNotes(input.Notes)
		if !input.PurchasedAt.IsZero() {
			builder.SetCreatedAt(input.PurchasedAt)
		}
		row, err := builder.Save(ctx)
		if err != nil {
			return err
		}
		result = userSubscriptionEntityToService(row)
		return nil
	})
	return result, err
}

func (r *userSubscriptionRepository) WithSubscriptionQueueLock(ctx context.Context, userID, groupID int64, fn func(context.Context) error) error {
	return r.withPackageQueueTx(ctx, userID, groupID, func(txCtx context.Context, _ *dbent.Client) error {
		return fn(txCtx)
	})
}

func (r *userSubscriptionRepository) HasPackageHistory(ctx context.Context, userID, groupID int64) (bool, error) {
	return clientFromContext(ctx, r.client).UserSubscription.Query().
		Where(usersubscription.UserIDEQ(userID), usersubscription.GroupIDEQ(groupID), usersubscription.PackageSnapshotNotNil()).
		Exist(ctx)
}

func (r *userSubscriptionRepository) ResolvePackageSubscription(ctx context.Context, userID, groupID int64, now time.Time) (*service.UserSubscription, error) {
	// A fresh read keeps admission tied to settled usage and avoids stale cache
	// increments from a previous package. Locks are needed only for a handover.
	sub, err := r.GetActiveByUserIDAndGroupID(ctx, userID, groupID)
	if err == nil && !sub.QueueExhaustedAt(now) {
		return sub, nil
	}
	if err != nil && !errors.Is(err, service.ErrSubscriptionNotFound) {
		return nil, err
	}
	var selected *service.UserSubscription
	err = r.withPackageQueueTx(ctx, userID, groupID, func(ctx context.Context, client *dbent.Client) error {
		current, err := client.UserSubscription.Query().
			Where(usersubscription.UserIDEQ(userID), usersubscription.GroupIDEQ(groupID),
				usersubscription.StatusIn(service.SubscriptionStatusActive, service.SubscriptionStatusSuspended)).
			WithGroup().ForUpdate().Only(ctx)
		if err != nil && !dbent.IsNotFound(err) {
			return err
		}
		closeStatus := ""
		if current != nil {
			selected = userSubscriptionEntityToService(current)
			if current.Status == service.SubscriptionStatusSuspended {
				return nil
			}
			if !current.ExpiresAt.After(now) {
				closeStatus = service.SubscriptionStatusExpired
			} else if selected.QueueExhaustedAt(now) {
				closeStatus = service.SubscriptionStatusExhausted
			} else {
				return nil
			}
		}
		waiting, err := client.UserSubscription.Query().
			Where(usersubscription.UserIDEQ(userID), usersubscription.GroupIDEQ(groupID),
				usersubscription.StatusEQ(service.SubscriptionStatusQueued),
				usersubscription.PackageSnapshotNotNil()).
			Order(dbent.Asc(usersubscription.FieldCreatedAt), dbent.Asc(usersubscription.FieldID)).
			ForUpdate().All(ctx)
		if err != nil {
			return err
		}
		var next *dbent.UserSubscription
		for _, candidate := range waiting {
			prior := userSubscriptionEntityToService(candidate)
			status := ""
			if !candidate.StartsAt.IsZero() && !candidate.ExpiresAt.After(now) {
				status = service.SubscriptionStatusExpired
			} else if prior.QueueExhaustedAt(now) {
				status = service.SubscriptionStatusExhausted
			}
			if status == "" {
				next = candidate
				break
			}
			if _, err := client.UserSubscription.UpdateOneID(candidate.ID).SetStatus(status).Save(ctx); err != nil {
				return err
			}
		}
		if next == nil {
			// Keep an exhausted current record addressable so repeated requests
			// return the same quota error until another purchase arrives.
			return nil
		}
		if current != nil {
			if _, err := client.UserSubscription.UpdateOneID(current.ID).SetStatus(closeStatus).Save(ctx); err != nil {
				return err
			}
		}
		if next.PackageSnapshot.ValidityDays <= 0 || next.PackageSnapshot.ValidityDays > service.MaxValidityDays {
			return service.ErrSubscriptionNilInput
		}
		expires := now.AddDate(0, 0, next.PackageSnapshot.ValidityDays)
		starts := now
		if !next.StartsAt.IsZero() {
			starts = next.StartsAt
			expires = next.ExpiresAt
		}
		if expires.After(service.MaxExpiresAt) {
			expires = service.MaxExpiresAt
		}
		if _, err := client.UserSubscription.UpdateOneID(next.ID).
			SetStatus(service.SubscriptionStatusActive).
			SetStartsAt(starts).SetExpiresAt(expires).Save(ctx); err != nil {
			return err
		}
		selected, err = r.GetByID(ctx, next.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	if selected == nil {
		return nil, service.ErrSubscriptionNotFound
	}
	return selected, nil
}

func (r *userSubscriptionRepository) GetPackageByOrder(ctx context.Context, orderID int64) (*service.UserSubscription, error) {
	row, err := clientFromContext(ctx, r.client).UserSubscription.Query().
		Where(usersubscription.PurchaseOrderIDEQ(orderID)).
		WithGroup().Only(ctx)
	if err != nil {
		return nil, translatePersistenceError(err, service.ErrSubscriptionNotFound, nil)
	}
	return userSubscriptionEntityToService(row), nil
}

func (r *userSubscriptionRepository) ListQueuedByUserID(ctx context.Context, userID int64) ([]service.UserSubscription, error) {
	rows, err := clientFromContext(ctx, r.client).UserSubscription.Query().
		Where(usersubscription.UserIDEQ(userID), usersubscription.StatusEQ(service.SubscriptionStatusQueued)).
		WithGroup().Order(dbent.Asc(usersubscription.FieldCreatedAt), dbent.Asc(usersubscription.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return userSubscriptionEntitiesToService(rows), nil
}

func (r *userSubscriptionRepository) SetPackageStatus(ctx context.Context, id int64, expectedStatus, status string) error {
	sub, err := r.GetByID(ctx, id)
	if err != nil {
		return err
	}
	return r.withPackageQueueTx(ctx, sub.UserID, sub.GroupID, func(ctx context.Context, client *dbent.Client) error {
		_, err := client.UserSubscription.UpdateOneID(id).
			Where(usersubscription.PackageSnapshotNotNil(), usersubscription.StatusEQ(expectedStatus)).
			SetStatus(status).Save(ctx)
		return err
	})
}
