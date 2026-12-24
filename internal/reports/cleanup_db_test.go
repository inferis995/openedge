package reports

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The retention of the archive and of the finished jobs: the statements did
// not run at all (an untyped parameter minus an interval), and nothing was
// ever deleted.
func TestCleanupDeletesWhatIsPastRetention(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	now := time.Now()
	tpl := mustTemplate(t, &Store{DB: d}, 1, 1)
	for _, q := range []string{
		`INSERT INTO report_settings (org_id, retention_days) VALUES (2, 30)`,
		`INSERT INTO report_archive (org_id, title, period_from, period_to, created_at) SELECT o, d::text, NOW(), NOW(), NOW() - make_interval(days => d)
			FROM unnest(ARRAY[1, 2]) o, unnest(ARRAY[1, 40, 400]) d`,
		`INSERT INTO report_jobs (org_id, template_id, period_kind, period_from, period_to, timezone, formats, status, created_at)
			SELECT 1, $1, 'day', NOW(), NOW(), 'UTC', '{pdf}', st, NOW() - make_interval(days => d)
			FROM (VALUES ('done', 91), ('done', 89), ('queued', 91)) v (st, d)`,
	} {
		if _, err := d.ExecContext(ctx, strings.ReplaceAll(q, "$1", fmt.Sprint(tpl.ID))); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	newTestService(d, "n", func() time.Time { return now }, nil).Cleanup(ctx)
	var a, b, jobs int
	if err := d.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM report_archive WHERE org_id = 1), (SELECT COUNT(*) FROM report_archive WHERE org_id = 2),
		(SELECT COUNT(*) FROM report_jobs)`).Scan(&a, &b, &jobs); err != nil {
		t.Fatal(err)
	}
	if a != 2 || b != 1 || jobs != 2 {
		t.Errorf("left: %d reports with the default year, %d with 30 days, %d jobs: want 2, 1, 2", a, b, jobs)
	}
}
