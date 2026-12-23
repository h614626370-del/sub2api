ALTER TABLE payment_orders DROP CONSTRAINT IF EXISTS payment_orders_subscription_renewal_mode_check;
ALTER TABLE payment_orders ADD CONSTRAINT payment_orders_subscription_renewal_mode_check
    CHECK (subscription_renewal_mode IN ('restart', 'extend', 'queue'));
