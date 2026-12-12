//go:build integration

package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

const transitionMigration = "260z_h614626370_transition.sql"

func transitionBaseline(t *testing.T, version string) fs.FS {
	t.Helper()
	dir := filepath.Join("..", "..", "migrations", "legacy_h614626370")
	data, err := os.ReadFile(filepath.Join(dir, version+".json"))
	require.NoError(t, err)
	var manifest struct {
		Migrations map[string]string `json:"migrations"`
	}
	require.NoError(t, json.Unmarshal(data, &manifest))
	require.NotEmpty(t, manifest.Migrations)
	baseline := fstest.MapFS{}
	for name, checksum := range manifest.Migrations {
		content, err := migrations.FS.ReadFile(name)
		if os.IsNotExist(err) {
			content, err = os.ReadFile(filepath.Join(dir, name))
		}
		require.NoError(t, err, name)
		sum := sha256.Sum256([]byte(strings.TrimSpace(string(content))))
		require.Equal(t, checksum, hex.EncodeToString(sum[:]), name)
		baseline[name] = &fstest.MapFile{Data: content}
	}
	return baseline
}

func transitionUpstream(t *testing.T) fs.FS {
	t.Helper()
	upstream := fstest.MapFS{}
	names, err := fs.Glob(migrations.FS, "*.sql")
	require.NoError(t, err)
	for _, name := range names {
		if name == transitionMigration {
			continue
		}
		data, err := migrations.FS.ReadFile(name)
		require.NoError(t, err)
		upstream[name] = &fstest.MapFile{Data: data}
	}
	return upstream
}

// Use actual historical migration files, the real runner, and independent test
// databases. No production credentials, accounts, or network model calls.
func TestH614626370TransitionUpgrade(t *testing.T) {
	ctx := context.Background()
	pg, err := tcpostgres.Run(ctx, selectDockerImage(ctx, postgresImageTag),
		tcpostgres.WithDatabase("bridge_admin"), tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"), tcpostgres.BasicWaitStrategies())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pg.Terminate(ctx)) })
	dsn, err := pg.ConnectionString(ctx, "sslmode=disable", "TimeZone=UTC")
	require.NoError(t, err)
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, admin.Close()) })

	for i, version := range []string{"v0.2.7.8", "v0.2.10.1", "upstream"} {
		t.Run(version, func(t *testing.T) {
			name := fmt.Sprintf("bridge_case_%d", i)
			_, err := admin.ExecContext(ctx, "CREATE DATABASE "+name)
			require.NoError(t, err)
			u, err := url.Parse(dsn)
			require.NoError(t, err)
			u.Path = "/" + name
			db, err := sql.Open("postgres", u.String())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, db.Close()) })
			var baseline fs.FS = transitionUpstream(t)
			if version != "upstream" {
				baseline = transitionBaseline(t, version)
			}
			require.NoError(t, applyMigrationsFS(ctx, db, baseline))
			fixture, err := os.ReadFile("testdata/h614626370_transition_fixture.sql")
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, string(fixture))
			require.NoError(t, err)
			before := transitionBusinessSnapshot(t, db)
			var oldLedger string
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT jsonb_object_agg(filename, checksum)::text FROM schema_migrations`).Scan(&oldLedger))

			require.NoError(t, ApplyMigrations(ctx, db))
			require.Equal(t, before, transitionBusinessSnapshot(t, db), "business data changed")
			var assignedUsers, assignedKeys int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT (SELECT count(*) FROM users WHERE subsite_id IS NOT NULL),
				        (SELECT count(*) FROM api_keys WHERE team_id IS NOT NULL)`).Scan(&assignedUsers, &assignedKeys))
			require.Zero(t, assignedUsers, "historical users must not be assigned to a subsite")
			require.Zero(t, assignedKeys, "historical API keys must not be assigned to a team")
			var claimedDomesticRoutes int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM accounts WHERE domestic_route_probe_at IS NOT NULL`).Scan(&claimedDomesticRoutes))
			require.Zero(t, claimedDomesticRoutes, "historical accounts must not acquire a domestic route probe claim")
			var moderationRevision int64
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT moderation_status_revision FROM users WHERE id=1`).Scan(&moderationRevision))
			require.Zero(t, moderationRevision, "historical users must not acquire a moderation status change")
			var localizedGroups int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM groups WHERE i18n <> '{}'::jsonb`).Scan(&localizedGroups))
			require.Zero(t, localizedGroups, "historical groups must retain their original display text")
			var imageCountBillingGroups int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM groups WHERE image_count_billing`).Scan(&imageCountBillingGroups))
			require.Zero(t, imageCountBillingGroups, "historical groups must not enable per-image billing on upgrade")
			var policyKeys, measuredUsage int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM api_keys WHERE model_mapping <> '{}'::jsonb OR reasoning_effort <> '' OR NOT allow_long_context`).Scan(&policyKeys))
			require.Zero(t, policyKeys, "historical keys must retain their model, reasoning and long-context behavior")
			var contextLimitedKeys, freeUltrafastGroups, populatedUsage int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM api_keys WHERE context_token_limit <> 0`).Scan(&contextLimitedKeys))
			require.Zero(t, contextLimitedKeys, "historical keys must not acquire a context token limit")
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM groups WHERE free_openai_ultrafast`).Scan(&freeUltrafastGroups))
			require.Zero(t, freeUltrafastGroups, "historical groups must not enable free UltraFast on upgrade")
			var forcedUltrafastGroups int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM groups WHERE force_openai_ultrafast`).Scan(&forcedUltrafastGroups))
			require.Zero(t, forcedUltrafastGroups, "historical groups must not force UltraFast on upgrade")
			var oauthOnlyGroups int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM groups WHERE force_openai_fast_oauth_only OR force_openai_ultrafast_oauth_only`).Scan(&oauthOnlyGroups))
			require.Zero(t, oauthOnlyGroups, "historical groups must retain the all-account forced tier scope")
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM usage_logs WHERE platform IS NOT NULL OR customer_cost_details IS NOT NULL OR cache_creation_30m_tokens <> 0 OR cache_creation_12h_tokens <> 0`).Scan(&populatedUsage))
			require.Zero(t, populatedUsage, "historical usage must not acquire fabricated platform, cost details or cache write tokens")
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM usage_logs WHERE queue_wait_ms IS NOT NULL OR queue_timing IS NOT NULL`).Scan(&measuredUsage))
			require.Zero(t, measuredUsage, "historical usage must not acquire fabricated timing observations")
			var snapshottedUsage int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM usage_logs WHERE procurement_cost_snapshot IS NOT NULL`).Scan(&snapshottedUsage))
			require.Zero(t, snapshottedUsage, "historical usage must not acquire fabricated procurement costs")
			var excludedUsage int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM usage_logs WHERE sla_excluded`).Scan(&excludedUsage))
			require.Zero(t, excludedUsage, "historical usage must remain eligible for SLA statistics")
			for _, table := range []string{"request_timing_details", "request_connection_traces"} {
				var absent bool
				require.NoError(t, db.QueryRowContext(ctx, `SELECT to_regclass($1) IS NULL`, table).Scan(&absent))
				require.True(t, absent, table)
			}
			if version != "upstream" {
				var aiOpsRevision int64
				require.NoError(t, db.QueryRowContext(ctx,
					`SELECT ai_ops_revision FROM accounts WHERE name='bridge_fixture_account'`).Scan(&aiOpsRevision))
				require.EqualValues(t, 1, aiOpsRevision, "historical accounts start at the initial AI operations revision")
			}
			if version != "upstream" {
				var used string
				var complete bool
				require.NoError(t, db.QueryRowContext(ctx,
					`SELECT conversion_used_usd::text, conversion_usage_complete FROM user_subscriptions WHERE id=1`).Scan(&used, &complete))
				require.Equal(t, "9.8765432100", used, "historical counters must seed lifetime consumption")
				require.False(t, complete, "missing historical billing logs must block conversion")
			}
			var nonDefaultKeys, nonDefaultOrders, restrictedGroups int
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM api_keys WHERE concurrency_limit <> 0`).Scan(&nonDefaultKeys))
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM payment_orders WHERE bonus_amount <> 0`).Scan(&nonDefaultOrders))
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT count(*) FROM groups WHERE codex_cli_only OR block_subagents`).Scan(&restrictedGroups))
			require.Zero(t, nonDefaultKeys, "new concurrency limits must preserve unrestricted keys")
			require.Zero(t, nonDefaultOrders, "historical orders must not acquire a bonus")
			require.Zero(t, restrictedGroups, "historical groups must not acquire client or subagent restrictions")
			var renewalMode string
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT subscription_renewal_mode FROM payment_orders WHERE id=1`).Scan(&renewalMode))
			require.Equal(t, "extend", renewalMode, "historical orders must retain extension semantics")
			var nodeID sql.NullInt64
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT mihomo_node_id FROM proxies WHERE id=1`).Scan(&nodeID))
			require.False(t, nodeID.Valid, "historical proxies must not acquire a managed node")
			var preservesLedger bool
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT jsonb_object_agg(filename, checksum) @> $1::jsonb FROM schema_migrations`, oldLedger).Scan(&preservesLedger))
			require.True(t, preservesLedger)
			var enabled, extras string
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT value FROM settings WHERE key='openai_codex_ticket_enabled'`).Scan(&enabled))
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT extra::text FROM accounts WHERE name='bridge_fixture_account'`).Scan(&extras))
			if version == "upstream" {
				require.Equal(t, "true", enabled, "upstream settings must not be reset")
				require.Contains(t, extras, "codex_turn_ticket:gpt-test")
			} else {
				require.Equal(t, "false", enabled)
				require.NotContains(t, extras, "codex_turn_ticket:")
				require.NotContains(t, extras, "account_timezone_")
				require.NotContains(t, extras, "openai_bps_enabled")
				for _, table := range []string{"openai_codex_ticket_audits", "codex_ticket_attempts", "codex_ticket_invalidations", "codex_ticket_attempts_id_seq"} {
					var absent bool
					require.NoError(t, db.QueryRowContext(ctx, `SELECT to_regclass($1) IS NULL`, table).Scan(&absent))
					require.True(t, absent, table)
				}
			}
			require.Contains(t, extras, "openai_excel_bps")
			require.Contains(t, extras, "keep_extra")
			// Restart must not override administrator choices or regenerate tickets.
			_, err = db.ExecContext(ctx, `UPDATE settings SET value='true' WHERE key='openai_codex_ticket_enabled'`)
			require.NoError(t, err)
			require.NoError(t, ApplyMigrations(ctx, db))
			bridge, err := migrations.FS.ReadFile(transitionMigration)
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, string(bridge))
			require.NoError(t, err)
			require.NoError(t, db.QueryRowContext(ctx,
				`SELECT value FROM settings WHERE key='openai_codex_ticket_enabled'`).Scan(&enabled))
			require.Equal(t, "true", enabled)

			// Hand off to the exact upstream migration set, without the bridge.
			require.NoError(t, applyMigrationsFS(ctx, db, transitionUpstream(t)))
			require.Equal(t, before, transitionBusinessSnapshot(t, db))
		})
	}
}

func transitionBusinessSnapshot(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	queries := map[string]string{
		"users":         `SELECT COALESCE(jsonb_agg(to_jsonb(t)-'observer_group_ids'-'moderation_status_revision'-'subsite_id' ORDER BY id), '[]')::text FROM users t`,
		"groups":        `SELECT COALESCE(jsonb_agg(to_jsonb(t)-'stream_only'-'i18n'-'codex_cli_only'-'block_subagents'-'image_count_billing'-'free_openai_ultrafast'-'force_openai_ultrafast'-'force_openai_fast_oauth_only'-'force_openai_ultrafast_oauth_only' ORDER BY id), '[]')::text FROM groups t`,
		"api_keys":      `SELECT COALESCE(jsonb_agg(to_jsonb(t)-'concurrency_limit'-'model_mapping'-'reasoning_effort'-'allow_long_context'-'context_token_limit'-'team_id' ORDER BY id), '[]')::text FROM api_keys t`,
		"subscriptions": `SELECT COALESCE(jsonb_agg(to_jsonb(t)-'conversion_used_usd'-'conversion_usage_complete' ORDER BY id), '[]')::text FROM user_subscriptions t`,
		"orders":        `SELECT COALESCE(jsonb_agg(to_jsonb(t)-'bonus_amount'-'subscription_renewal_mode' ORDER BY id), '[]')::text FROM payment_orders t`,
		"usage":         `SELECT COALESCE(jsonb_agg(to_jsonb(t)-'queue_wait_ms'-'queue_timing'-'platform'-'customer_cost_details'-'cache_creation_30m_tokens'-'cache_creation_12h_tokens'-'procurement_cost_snapshot'-'sla_excluded' ORDER BY id), '[]')::text FROM usage_logs t`,
		"credentials":   `SELECT COALESCE(jsonb_agg(to_jsonb(t)-'extra'-'updated_at'-'group_rate_multiplier'-'ai_ops_revision'-'domestic_route_probe_at' ORDER BY id), '[]')::text FROM accounts t`,
		"memberships":   `SELECT COALESCE(jsonb_agg(to_jsonb(t)-'allowed_models' ORDER BY account_id,group_id), '[]')::text FROM account_groups t`,
		"proxies":       `SELECT COALESCE(jsonb_agg(to_jsonb(t)-'mihomo_node_id' ORDER BY id), '[]')::text FROM proxies t`,
	}
	result := make(map[string]string, len(queries))
	for key, query := range queries {
		var value string
		require.NoError(t, db.QueryRow(query).Scan(&value), key)
		result[key] = value
	}
	return result
}

func TestH614626370TransitionRefusesUnknownDependency(t *testing.T) {
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `DELETE FROM schema_migrations WHERE filename=$1`, transitionMigration)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations(filename,checksum)
		VALUES ('239_openai_codex_ticket_audits.sql','fixture') ON CONFLICT DO NOTHING;
		CREATE TABLE openai_codex_ticket_audits(id bigint);
		CREATE VIEW bridge_unknown_dependency AS SELECT id FROM openai_codex_ticket_audits;`)
	require.NoError(t, err)
	data, err := migrations.FS.ReadFile(transitionMigration)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(data))
	require.ErrorContains(t, err, "depend")
}

func TestH614626370TransitionRefusesLegacyBPSData(t *testing.T) {
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `DELETE FROM schema_migrations WHERE filename=$1`, transitionMigration)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `INSERT INTO schema_migrations(filename,checksum)
		VALUES ('239_openai_codex_ticket_audits.sql','fixture') ON CONFLICT DO NOTHING;
		INSERT INTO accounts(name,platform,type) VALUES ('legacy_bps_fixture','openai_bps','oauth');`)
	require.NoError(t, err)
	data, err := migrations.FS.ReadFile(transitionMigration)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(data))
	require.ErrorContains(t, err, "reviewed data conversion")
}
