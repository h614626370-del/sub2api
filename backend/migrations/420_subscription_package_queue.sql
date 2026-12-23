-- Existing subscriptions retain their original windows, usage and expiry.
ALTER TABLE subscription_plans ADD COLUMN IF NOT EXISTS total_quota_usd NUMERIC(20,10);
UPDATE subscription_plans p
SET total_quota_usd = NULLIF(g.monthly_limit_usd, 0)
FROM groups g WHERE p.group_id = g.id;
ALTER TABLE subscription_plans ADD CONSTRAINT subscription_plan_total_quota_positive
    CHECK (total_quota_usd IS NULL OR total_quota_usd > 0);

ALTER TABLE payment_orders ADD COLUMN IF NOT EXISTS subscription_snapshot JSONB;
ALTER TABLE user_subscriptions
    ADD COLUMN IF NOT EXISTS package_snapshot JSONB,
    ADD COLUMN IF NOT EXISTS total_usage_usd NUMERIC(20,10) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS purchase_order_id BIGINT;
ALTER TABLE user_subscriptions ALTER COLUMN starts_at DROP NOT NULL;
ALTER TABLE user_subscriptions ALTER COLUMN expires_at DROP NOT NULL;

-- Legacy assignment callers retain one legacy row per user and group.
DROP INDEX IF EXISTS user_subscriptions_user_group_unique_active;
CREATE UNIQUE INDEX IF NOT EXISTS idx_user_subscriptions_legacy_user_group
    ON user_subscriptions(user_id, group_id)
    WHERE deleted_at IS NULL AND package_snapshot IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_user_subscriptions_current_package
    ON user_subscriptions(user_id, group_id)
    WHERE deleted_at IS NULL AND status IN ('active', 'suspended');
CREATE UNIQUE INDEX IF NOT EXISTS idx_user_subscriptions_purchase_order
    ON user_subscriptions(purchase_order_id) WHERE purchase_order_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_user_subscriptions_package_queue
    ON user_subscriptions(user_id, group_id, created_at, id)
    WHERE deleted_at IS NULL AND status = 'queued';
