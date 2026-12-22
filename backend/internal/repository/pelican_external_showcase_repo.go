package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type pelicanExternalShowcaseRepository struct{ db *sql.DB }

func NewPelicanExternalShowcaseRepository(db *sql.DB) service.PelicanExternalShowcaseRepository {
	return &pelicanExternalShowcaseRepository{db: db}
}

func (r *pelicanExternalShowcaseRepository) LastSync(ctx context.Context, revision string) (time.Time, error) {
	var synced time.Time
	err := r.db.QueryRowContext(ctx, `SELECT synced_at FROM pelican_external_showcase_sync_state WHERE revision = $1`, revision).Scan(&synced)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	return synced, err
}

// Replace publishes a complete successful import atomically. A failed fetch never
// calls this method, so the previous locally saved artwork stays available.
func (r *pelicanExternalShowcaseRepository) Replace(ctx context.Context, revision string, items []service.PelicanExternalCachedItem, syncedAt time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM pelican_external_showcase_items`); err != nil {
		return err
	}
	for _, cached := range items {
		item := cached.Item
		if _, err := tx.ExecContext(ctx, `INSERT INTO pelican_external_showcase_items
 (revision, external_group_id, external_item_id, local_group_id, model_id, reasoning_effort, latency_ms, generated_at, response_text)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, revision, cached.ExternalGroupID, -item.ID, cached.LocalGroupID,
			item.ModelID, item.ReasoningEffort, item.LatencyMs, item.GeneratedAt, item.ResponseText); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO pelican_external_showcase_sync_state (id, revision, synced_at)
 VALUES (1,$1,$2) ON CONFLICT (id) DO UPDATE SET revision=EXCLUDED.revision, synced_at=EXCLUDED.synced_at`, revision, syncedAt); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *pelicanExternalShowcaseRepository) List(ctx context.Context, revision string) ([]service.PelicanExternalCachedItem, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT external_group_id, local_group_id, external_item_id,
 model_id, reasoning_effort, latency_ms, generated_at, response_text
 FROM pelican_external_showcase_items WHERE revision=$1 ORDER BY local_group_id, generated_at DESC, external_item_id DESC`, revision)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]service.PelicanExternalCachedItem, 0)
	for rows.Next() {
		var cached service.PelicanExternalCachedItem
		var itemID int64
		if err := rows.Scan(&cached.ExternalGroupID, &cached.LocalGroupID, &itemID, &cached.Item.ModelID,
			&cached.Item.ReasoningEffort, &cached.Item.LatencyMs, &cached.Item.GeneratedAt, &cached.Item.ResponseText); err != nil {
			return nil, err
		}
		cached.Revision = revision
		cached.Item.ID = -itemID
		cached.Item.GroupID = -cached.ExternalGroupID
		items = append(items, cached)
	}
	return items, rows.Err()
}

func (r *pelicanExternalShowcaseRepository) Get(ctx context.Context, revision string, externalGroupID, externalItemID int64) (*service.PelicanExternalCachedItem, error) {
	var cached service.PelicanExternalCachedItem
	var itemID int64
	err := r.db.QueryRowContext(ctx, `SELECT external_group_id, local_group_id, external_item_id,
 model_id, reasoning_effort, latency_ms, generated_at, response_text
 FROM pelican_external_showcase_items WHERE revision=$1 AND external_group_id=$2 AND external_item_id=$3`, revision, externalGroupID, externalItemID).Scan(
		&cached.ExternalGroupID, &cached.LocalGroupID, &itemID, &cached.Item.ModelID, &cached.Item.ReasoningEffort,
		&cached.Item.LatencyMs, &cached.Item.GeneratedAt, &cached.Item.ResponseText)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cached.Revision = revision
	cached.Item.ID = -itemID
	cached.Item.GroupID = -cached.ExternalGroupID
	return &cached, nil
}
