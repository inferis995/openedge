package reports

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // organization logos
	_ "image/png"
	"log"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
	_ "golang.org/x/image/webp"

	"github.com/ralph/industrial-edge-middleware/internal/notifications"
	"github.com/ralph/industrial-edge-middleware/internal/orgzone"
)

// RoleSource says whether this server is the active one of a pair
// (cluster.Node). A standby server's database is read-only or not its own:
// it queues and generates nothing.
type RoleSource interface {
	Observe(ctx context.Context) (string, error)
}

// MailFunc sends an email with attachments (notifications.SendMail).
type MailFunc func(ctx context.Context, to []string, subject, body string, atts []notifications.Attachment) error

// Service generates, queues, archives and delivers reports.
type Service struct {
	DB    *sql.DB
	Store *Store
	// Node is the HA role; nil on a single server.
	Node RoleSource
	// NodeName goes into report_jobs.locked_by.
	NodeName string
	// LinkKey signs download links (LinkKey(auth secret)).
	LinkKey []byte
	// PublicURL is the address recipients reach the server at
	// (OPENEDGE_PUBLIC_URL). Without it an email cannot carry a link and
	// always attaches the files.
	PublicURL string
	Mail      MailFunc
	// MailConfigured reports whether there is an SMTP relay.
	MailConfigured func() bool
	Now            func() time.Time
	Tick           time.Duration

	kickOnce sync.Once
	kick     chan struct{}
}

// Generated is a report rendered in one or more formats.
type Generated struct {
	Doc   *Document
	Files map[string][]byte
	Zone  *time.Location
}

// ContentTypes of the formats.
var ContentTypes = map[string]string{
	"pdf":  "application/pdf",
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Zone resolves the time zone a run of a template uses.
func (s *Service) Zone(ctx context.Context, orgID int, scheduleZone string, def *Definition) (*time.Location, error) {
	settings, err := s.Store.GetSettings(ctx, orgID)
	if err != nil {
		return nil, err
	}
	return settings.ZoneOr(scheduleZone, def.Header.SiteID, orgzone.Load(ctx, s.DB, orgID).Names(def.Header.SiteID)...)
}

const maxLogoPixels = 4096 * 4096

// header reads the organization's name, the header site's name and the
// logo.
func (s *Service) header(ctx context.Context, orgID int, def *Definition) (string, string, image.Image) {
	var name string
	var logo []byte
	_ = s.DB.QueryRowContext(ctx, `SELECT name, logo FROM organizations WHERE id = $1`, orgID).Scan(&name, &logo)
	var site string
	if def.Header.SiteID > 0 {
		_ = s.DB.QueryRowContext(ctx, `SELECT name FROM sites WHERE id = $1 AND org_id = $2`, def.Header.SiteID, orgID).Scan(&site)
	}
	var img image.Image
	if def.Header.ShowLogo && len(logo) > 0 {
		// The logo was uploaded by a user: check its size before decoding
		// it, a small file can declare an enormous image.
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(logo)); err == nil && cfg.Width*cfg.Height <= maxLogoPixels {
			if im, _, err := image.Decode(bytes.NewReader(logo)); err == nil {
				img = im
			}
		}
	}
	return name, site, img
}

// Generate renders a template over [from, to) in loc.
func (s *Service) Generate(ctx context.Context, orgID int, def *Definition, kind string, from, to time.Time, loc *time.Location, formats []string) (*Generated, error) {
	cal, err := s.Store.ResolveCalendar(ctx, orgID, def.Calendar)
	if err != nil {
		return nil, err
	}
	org, site, logo := s.header(ctx, orgID, def)
	doc, err := Build(ctx, &DBSource{DB: s.DB, OrgID: orgID}, def, &Input{
		Organization: org, Site: site, Logo: logo, PeriodKind: kind, From: from, To: to, Zone: loc,
		Calendar: cal, GeneratedAt: s.now(),
	})
	if err != nil {
		return nil, err
	}
	g := &Generated{Doc: doc, Files: map[string][]byte{}, Zone: loc}
	for _, f := range formats {
		var data []byte
		switch f {
		case "pdf":
			data, err = RenderPDF(doc)
		case "xlsx":
			data, err = RenderXLSX(doc)
		default:
			err = fmt.Errorf("unknown format %q", f)
		}
		if err != nil {
			return nil, err
		}
		g.Files[f] = data
	}
	return g, nil
}

var unsafeName = regexp.MustCompile(`[^\pL\pN._-]+`)

// FileName is the name a generated file is saved under.
func FileName(title string, from time.Time, kind, format string) string {
	base := strings.Trim(unsafeName.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if base == "" {
		base = "report"
	}
	stamp := from.Format("2006-01-02")
	if kind == PeriodMonth {
		stamp = from.Format("2006-01")
	}
	return fmt.Sprintf("%s_%s.%s", base, stamp, format)
}

// ---- the queue ----------------------------------------------------------------

// EnqueueTemplate queues a run of a template over a period: archived, and
// sent to the recipients if any.
func (s *Service) EnqueueTemplate(ctx context.Context, orgID, templateID int, period PeriodSpec, zone string, formats []string, r Recipients, by string) (*Job, error) {
	tpl, err := s.Store.GetTemplate(ctx, orgID, templateID)
	if err != nil {
		return nil, err
	}
	if err = period.Validate(); err != nil {
		return nil, invalid("%v", err)
	}
	if formats, err = normalizeFormats(formats); err != nil {
		return nil, err
	}
	if err = s.Store.checkRecipients(ctx, orgID, &r); err != nil {
		return nil, err
	}
	if _, err = LoadZone(zone); err != nil {
		return nil, invalid("%v", err)
	}
	loc, err := s.Zone(ctx, orgID, zone, &tpl.Definition)
	if err != nil {
		return nil, invalid("%v", err)
	}
	from, to, err := period.Resolve(s.now(), loc)
	if err != nil {
		return nil, invalid("%v", err)
	}
	j := &Job{OrgID: orgID, TemplateID: templateID, PeriodKind: period.Kind, PeriodFrom: from, PeriodTo: to,
		Timezone: loc.String(), Formats: formats, Recipients: r, RequestedBy: by, RunAfter: s.now()}
	id, err := s.Store.enqueue(ctx, s.DB, j)
	if err != nil {
		return nil, err
	}
	s.Kick()
	return s.Store.GetJob(ctx, orgID, id)
}

// EnqueueSchedule queues a run of a schedule now ("run now"), over the
// period the schedule would cover if it ran at this moment.
func (s *Service) EnqueueSchedule(ctx context.Context, orgID, scheduleID int, by string) (*Job, error) {
	sc, err := s.Store.GetSchedule(ctx, orgID, scheduleID)
	if err != nil {
		return nil, err
	}
	job, err := s.scheduleJob(ctx, sc, s.now(), by)
	if err != nil {
		return nil, err
	}
	id, err := s.Store.enqueue(ctx, s.DB, job)
	if err != nil {
		return nil, err
	}
	s.Kick()
	return s.Store.GetJob(ctx, orgID, id)
}

func (s *Service) scheduleJob(ctx context.Context, sc *Schedule, at time.Time, by string) (*Job, error) {
	tpl, err := s.Store.GetTemplate(ctx, sc.OrgID, sc.TemplateID)
	if err != nil {
		return nil, err
	}
	loc, err := s.Zone(ctx, sc.OrgID, sc.Timezone, &tpl.Definition)
	if err != nil {
		return nil, err
	}
	from, to, err := sc.Period.Resolve(at, loc)
	if err != nil {
		return nil, err
	}
	id := sc.ID
	return &Job{OrgID: sc.OrgID, ScheduleID: &id, TemplateID: sc.TemplateID, PeriodKind: sc.Period.Kind,
		PeriodFrom: from, PeriodTo: to, Timezone: loc.String(), Formats: sc.Formats, Recipients: sc.Recipients, RequestedBy: by,
		RunAfter: s.now()}, nil
}

// kickChan is the worker's wake-up channel, made once: handlers kick it
// while Start may not have run yet.
func (s *Service) kickChan() chan struct{} {
	s.kickOnce.Do(func() { s.kick = make(chan struct{}, 1) })
	return s.kick
}

// Kick wakes the worker: a job was queued.
func (s *Service) Kick() {
	select {
	case s.kickChan() <- struct{}{}:
	default:
	}
}

// Start runs the scheduler and the queue until ctx ends.
func (s *Service) Start(ctx context.Context) {
	if s.Tick <= 0 {
		s.Tick = 30 * time.Second
	}
	kick := s.kickChan()
	t := time.NewTicker(s.Tick)
	defer t.Stop()
	lastCleanup := time.Time{}
	log.Printf("[REPORTS] scheduler started (every %s)", s.Tick)
	for {
		if s.active(ctx) {
			if n, err := s.EnqueueDue(ctx); err != nil {
				log.Printf("[REPORTS] scheduling: %v", err)
			} else if n > 0 {
				log.Printf("[REPORTS] %d scheduled report(s) queued", n)
			}
			for {
				did, err := s.RunOne(ctx)
				if err != nil {
					log.Printf("[REPORTS] queue: %v", err)
				}
				if !did || ctx.Err() != nil {
					break
				}
			}
			if s.now().Sub(lastCleanup) > time.Hour {
				s.Cleanup(ctx)
				lastCleanup = s.now()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
	}
}

func (s *Service) active(ctx context.Context) bool {
	if s.Node == nil {
		return true
	}
	// Observed, never taken: the scheduler runs in core-api, which must
	// not compete with driver-manager for shared mode's lock.
	role, err := s.Node.Observe(ctx)
	return err == nil && role != "standby"
}

// EnqueueDue queues a job for every schedule whose time has come and moves
// it to its next run. The schedules are locked FOR UPDATE SKIP LOCKED:
// with two servers on one database, each due schedule is taken by exactly
// one of them.
//
// A schedule that missed several runs (the server was down) runs once, for
// the period of its latest missed time, and then continues from now.
func (s *Service) EnqueueDue(ctx context.Context) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now()
	rows, err := tx.QueryContext(ctx, `SELECT id, org_id, next_run_at FROM report_schedules
		WHERE enabled AND next_run_at IS NOT NULL AND next_run_at <= $1
		ORDER BY next_run_at LIMIT 50 FOR UPDATE SKIP LOCKED`, now)
	if err != nil {
		return 0, err
	}
	type due struct {
		id, org int
		at      time.Time
	}
	var list []due
	for rows.Next() {
		var d due
		if err := rows.Scan(&d.id, &d.org, &d.at); err != nil {
			_ = rows.Close()
			return 0, err
		}
		list = append(list, d)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	_ = rows.Close()
	n := 0
	for _, d := range list {
		sc, err := s.Store.GetSchedule(ctx, d.org, d.id)
		if err != nil {
			continue
		}
		var next interface{}
		if cr, cerr := ParseCron(sc.Cron); cerr == nil {
			if loc, zerr := s.zoneOfSchedule(ctx, sc); zerr == nil {
				if nx := cr.Next(now, loc); !nx.IsZero() {
					next = nx
				}
			}
		}
		job, jerr := s.scheduleJob(ctx, sc, d.at, "schedule")
		status := ""
		if jerr != nil {
			status = "failed: " + jerr.Error()
		} else if _, err := s.Store.enqueue(ctx, tx, job); err != nil {
			return 0, err
		} else {
			n++
			status = "queued"
		}
		if _, err := tx.ExecContext(ctx, `UPDATE report_schedules SET next_run_at = $2, last_run_at = $3, last_status = $4 WHERE id = $1`,
			d.id, next, now, status); err != nil {
			return 0, err
		}
	}
	return n, tx.Commit()
}

func (s *Service) zoneOfSchedule(ctx context.Context, sc *Schedule) (*time.Location, error) {
	tpl, err := s.Store.GetTemplate(ctx, sc.OrgID, sc.TemplateID)
	if err != nil {
		return nil, err
	}
	return s.Zone(ctx, sc.OrgID, sc.Timezone, &tpl.Definition)
}

// lease is how long a claimed job belongs to the server that claimed it. A
// server that dies mid-job leaves it to be claimed again after this.
const lease = 15 * time.Minute

// claim takes the next job due: queued and due, or running on a server
// whose lease ran out.
func (s *Service) claim(ctx context.Context) (*Job, error) {
	now := s.now()
	j, err := scanJob(s.DB.QueryRowContext(ctx, `
		UPDATE report_jobs SET status = 'running', attempts = attempts + 1, locked_by = $2, locked_until = $3
		WHERE id = (
			SELECT id FROM report_jobs
			WHERE (status = 'queued' AND run_after <= $1) OR (status = 'running' AND locked_until < $1)
			ORDER BY run_after, id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+jobCols, now, s.NodeName, now.Add(lease)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return j, err
}

// Backoff is the wait before the n-th retry: 1, 2, 4 … minutes, at most an
// hour.
func Backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := time.Duration(math.Pow(2, float64(attempt-1))) * time.Minute
	if d > time.Hour {
		d = time.Hour
	}
	return d
}

// RunOne claims and runs one job. did is false when the queue had nothing
// due.
func (s *Service) RunOne(ctx context.Context) (did bool, err error) {
	j, err := s.claim(ctx)
	if err != nil || j == nil {
		return false, err
	}
	runErr := s.process(ctx, j)
	now := s.now()
	if runErr == nil {
		_, err = s.DB.ExecContext(ctx, `UPDATE report_jobs SET status = 'done', finished_at = $2, locked_until = NULL, last_error = ''
			WHERE id = $1`, j.ID, now)
		s.scheduleStatus(ctx, j, "ok")
		return true, err
	}
	log.Printf("[REPORTS] job %d (org %d) attempt %d: %v", j.ID, j.OrgID, j.Attempts, runErr)
	if j.Attempts < j.MaxAttempts {
		_, err = s.DB.ExecContext(ctx, `UPDATE report_jobs SET status = 'queued', run_after = $2, locked_until = NULL, last_error = $3
			WHERE id = $1`, j.ID, now.Add(Backoff(j.Attempts)), runErr.Error())
		s.scheduleStatus(ctx, j, "retrying: "+runErr.Error())
	} else {
		_, err = s.DB.ExecContext(ctx, `UPDATE report_jobs SET status = 'failed', finished_at = $2, locked_until = NULL, last_error = $3
			WHERE id = $1`, j.ID, now, runErr.Error())
		s.scheduleStatus(ctx, j, "failed: "+runErr.Error())
	}
	return true, err
}

func (s *Service) scheduleStatus(ctx context.Context, j *Job, status string) {
	if j.ScheduleID == nil {
		return
	}
	if len(status) > 500 {
		status = status[:500]
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE report_schedules SET last_status = $3 WHERE id = $1 AND org_id = $2`, *j.ScheduleID, j.OrgID, status)
}

// process generates and archives the report (once: a retry after a failed
// delivery sends the archived files again) and delivers it.
func (s *Service) process(ctx context.Context, j *Job) error {
	if j.ArchiveID == nil {
		id, err := s.generateAndArchive(ctx, j)
		if err != nil {
			return err
		}
		j.ArchiveID = &id
		if _, err := s.DB.ExecContext(ctx, `UPDATE report_jobs SET archive_id = $2 WHERE id = $1`, j.ID, id); err != nil {
			return err
		}
	}
	if len(j.Recipients.UserIDs)+len(j.Recipients.Emails) == 0 {
		return s.setDelivery(ctx, j.OrgID, *j.ArchiveID, "archived", map[string]interface{}{"mode": "none"})
	}
	return s.deliver(ctx, j)
}

func (s *Service) generateAndArchive(ctx context.Context, j *Job) (int64, error) {
	tpl, err := s.Store.GetTemplate(ctx, j.OrgID, j.TemplateID)
	if err != nil {
		return 0, fmt.Errorf("template %d: %w", j.TemplateID, err)
	}
	loc, err := LoadZone(j.Timezone)
	if err != nil {
		return 0, err
	}
	g, err := s.Generate(ctx, j.OrgID, &tpl.Definition, j.PeriodKind, j.PeriodFrom, j.PeriodTo, loc, j.Formats)
	if err != nil {
		return 0, err
	}
	settings, err := s.Store.GetSettings(ctx, j.OrgID)
	if err != nil {
		return 0, err
	}
	return s.archive(ctx, j, tpl.Definition.Title, g, s.now().AddDate(0, 0, settings.RetentionDays))
}

func (s *Service) archive(ctx context.Context, j *Job, title string, g *Generated, expires time.Time) (int64, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO report_archive (org_id, job_id, schedule_id, template_id, title, period_kind,
			period_from, period_to, timezone, expires_at, delivery_status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'pending') RETURNING id`,
		j.OrgID, j.ID, j.ScheduleID, j.TemplateID, title, j.PeriodKind, j.PeriodFrom, j.PeriodTo, j.Timezone, expires).Scan(&id); err != nil {
		return 0, err
	}
	for f, data := range g.Files {
		sum := sha256.Sum256(data)
		if _, err := tx.ExecContext(ctx, `INSERT INTO report_files (archive_id, format, content, size, sha256) VALUES ($1, $2, $3, $4, $5)`,
			id, f, data, len(data), hex.EncodeToString(sum[:])); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	// The generation in the audit trail (docs/modules/COMPLIANCE.md), with each
	// file's hash: what was produced can be compared later with what is kept.
	files := map[string]string{}
	for f, data := range g.Files {
		sum := sha256.Sum256(data)
		files[f] = hex.EncodeToString(sum[:])
	}
	details, _ := json.Marshal(map[string]interface{}{"org_id": j.OrgID, "archive_id": id, "job_id": j.ID, "title": title,
		"template_id": j.TemplateID, "schedule_id": j.ScheduleID, "period_from": j.PeriodFrom, "period_to": j.PeriodTo, "files_sha256": files})
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO audit_logs (org_id, username, action, ip_address, user_agent, details, success)
		VALUES ($1, 'reports', 'report.generate', '0.0.0.0', 'openedge/reports', $2, true)`, j.OrgID, details); err != nil {
		log.Printf("[REPORTS] audit of archive %d: %v", id, err)
	}
	return id, nil
}

func (s *Service) setDelivery(ctx context.Context, orgID int, archiveID int64, status string, details map[string]interface{}) error {
	b, _ := json.Marshal(details)
	_, err := s.DB.ExecContext(ctx, `UPDATE report_archive SET delivery_status = $3, delivery = $4 WHERE id = $1 AND org_id = $2`,
		archiveID, orgID, status, b)
	return err
}

// recipientAddresses resolves the users to their addresses (users of the
// organization only, with an address) and adds the external ones.
func (s *Service) recipientAddresses(ctx context.Context, orgID int, r Recipients) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	add := func(a string) {
		a = strings.TrimSpace(a)
		if a != "" && !seen[strings.ToLower(a)] {
			seen[strings.ToLower(a)] = true
			out = append(out, a)
		}
	}
	if len(r.UserIDs) > 0 {
		rows, err := s.DB.QueryContext(ctx, `SELECT email FROM users WHERE org_id = $1 AND id = ANY($2) AND COALESCE(email, '') <> ''
			ORDER BY id`, orgID, pq.Array(r.UserIDs))
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var e string
			if rows.Scan(&e) == nil {
				add(e)
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		_ = rows.Close()
	}
	for _, e := range r.Emails {
		add(e)
	}
	return out, nil
}

// deliver sends the archived report by email: the files attached, or, when
// together they are bigger than the organization's threshold, a signed link
// to each.
func (s *Service) deliver(ctx context.Context, j *Job) error {
	to, err := s.recipientAddresses(ctx, j.OrgID, j.Recipients)
	if err != nil {
		return err
	}
	if len(to) == 0 {
		return s.setDelivery(ctx, j.OrgID, *j.ArchiveID, "no_recipients",
			map[string]interface{}{"mode": "none", "note": "no recipient has an email address"})
	}
	if s.MailConfigured != nil && !s.MailConfigured() {
		// Not something a retry fixes: the report stays in the archive and
		// the archive says why nobody got it.
		return s.setDelivery(ctx, j.OrgID, *j.ArchiveID, "not_sent",
			map[string]interface{}{"mode": "none", "error": notifications.ErrSMTPNotConfigured.Error(), "recipients": to})
	}
	entry, err := s.Store.GetArchive(ctx, j.OrgID, *j.ArchiveID)
	if err != nil {
		return err
	}
	settings, err := s.Store.GetSettings(ctx, j.OrgID)
	if err != nil {
		return err
	}
	loc, _ := LoadZone(entry.Timezone)
	from, to2 := entry.PeriodFrom.In(loc), entry.PeriodTo.In(loc)
	period := PeriodLabel(entry.PeriodKind, from, to2, "it")
	total := 0
	for _, f := range entry.Files {
		total += f.Size
	}
	useLink := s.PublicURL != "" && len(s.LinkKey) > 0 && total > settings.LinkThresholdKB*1024
	subject := fmt.Sprintf("[OpenEdge] %s — %s", entry.Title, period)
	var body strings.Builder
	fmt.Fprintf(&body, "%s\n%s: %s (%s)\n\n", entry.Title, "Periodo / Period", period, entry.Timezone)
	details := map[string]interface{}{"recipients": to, "size": total}
	var atts []notifications.Attachment
	if useLink {
		exp := s.now().Add(time.Duration(settings.LinkTTLHours) * time.Hour)
		fmt.Fprintf(&body, "Il report è troppo grande per essere allegato: scaricalo da questi link, validi fino al %s.\n"+
			"The report is too large to attach: download it from these links, valid until %s.\n\n",
			exp.In(loc).Format("02/01/2006 15:04"), exp.In(loc).Format("2006-01-02 15:04 MST"))
		for _, f := range entry.Files {
			fmt.Fprintf(&body, "%s (%s): %s/api/reports/download/%s\n", strings.ToUpper(f.Format), humanSize(f.Size),
				strings.TrimRight(s.PublicURL, "/"), SignLink(s.LinkKey, entry.ID, f.Format, exp))
		}
		details["mode"] = "link"
		details["link_expires_at"] = exp
	} else {
		fmt.Fprintf(&body, "In allegato / Attached:\n")
		for _, f := range entry.Files {
			data, _, ferr := s.Store.File(ctx, j.OrgID, entry.ID, f.Format)
			if ferr != nil {
				return ferr
			}
			name := FileName(entry.Title, from, entry.PeriodKind, f.Format)
			fmt.Fprintf(&body, "- %s (%s)\n", name, humanSize(f.Size))
			atts = append(atts, notifications.Attachment{Filename: name, ContentType: ContentTypes[f.Format], Data: data})
		}
		details["mode"] = "attachments"
	}
	body.WriteString("\n— OpenEdge\n")
	if err := s.Mail(ctx, to, subject, body.String(), atts); err != nil {
		details["error"] = err.Error()
		_ = s.setDelivery(ctx, j.OrgID, entry.ID, "retrying", details)
		return fmt.Errorf("sending the email: %w", err)
	}
	details["sent_at"] = s.now()
	return s.setDelivery(ctx, j.OrgID, entry.ID, "sent", details)
}

func humanSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}

// Cleanup removes archived reports past their organization's retention and
// finished jobs older than 90 days.
func (s *Service) Cleanup(ctx context.Context) {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM report_archive a
		USING organizations o LEFT JOIN report_settings rs ON rs.org_id = o.id
		WHERE a.org_id = o.id AND a.created_at < $1::timestamptz - make_interval(days => COALESCE(rs.retention_days, 365))`, s.now())
	if err != nil {
		log.Printf("[REPORTS] archive retention: %v", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[REPORTS] %d archived report(s) past retention removed", n)
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM report_jobs WHERE status IN ('done', 'failed') AND created_at < $1::timestamptz - INTERVAL '90 days'`,
		s.now()); err != nil {
		log.Printf("[REPORTS] job cleanup: %v", err)
	}
}

// LinkFile serves a file through a signed link: no organization, the token
// is the authority. ErrBadLink for anything not valid now.
func (s *Service) LinkFile(ctx context.Context, token string) ([]byte, string, string, error) {
	if len(s.LinkKey) == 0 {
		return nil, "", "", ErrBadLink
	}
	id, format, _, err := VerifyLink(s.LinkKey, token, s.now())
	if err != nil {
		return nil, "", "", err
	}
	var (
		content           []byte
		title, kind, zone string
		from              time.Time
	)
	err = s.DB.QueryRowContext(ctx, `SELECT f.content, a.title, a.period_kind, a.period_from, a.timezone
		FROM report_files f JOIN report_archive a ON a.id = f.archive_id
		WHERE f.archive_id = $1 AND f.format = $2`, id, format).Scan(&content, &title, &kind, &from, &zone)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", "", ErrBadLink
	}
	if err != nil {
		return nil, "", "", err
	}
	loc, _ := LoadZone(zone)
	return content, format, FileName(title, from.In(loc), kind, format), nil
}

// Link makes a signed link to an archived file of the organization.
func (s *Service) Link(ctx context.Context, orgID int, id int64, format string, ttl time.Duration) (string, time.Time, error) {
	if len(s.LinkKey) == 0 {
		return "", time.Time{}, fmt.Errorf("download links are not available")
	}
	if _, _, err := s.Store.File(ctx, orgID, id, format); err != nil {
		return "", time.Time{}, err
	}
	exp := s.now().Add(ttl)
	return "/api/reports/download/" + SignLink(s.LinkKey, id, format, exp), exp, nil
}

// ArchiveRecord keeps files generated on request for a record (an
// assessment's report) in the archive, like a scheduled report's: listed,
// downloaded, linked and removed by the retention like the others. Nothing
// is sent.
func (s *Service) ArchiveRecord(ctx context.Context, orgID int, title string, from, to time.Time, g *Generated, by string) (int64, error) {
	days := 365
	if st, err := s.Store.GetSettings(ctx, orgID); err == nil && st.RetentionDays > 0 {
		days = st.RetentionDays
	}
	tz := "UTC"
	if g.Zone != nil {
		tz = g.Zone.String()
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	delivery, _ := json.Marshal(map[string]interface{}{"reason": "generated on request", "by": by})
	if err := tx.QueryRowContext(ctx, `INSERT INTO report_archive (org_id, title, period_kind, period_from, period_to, timezone, expires_at,
			delivery_status, delivery) VALUES ($1, $2, $3, $4, $5, $6, $7, 'not_sent', $8) RETURNING id`,
		orgID, title, PeriodCustom, from, to, tz, s.now().AddDate(0, 0, days), delivery).Scan(&id); err != nil {
		return 0, err
	}
	for f, data := range g.Files {
		sum := sha256.Sum256(data)
		if _, err := tx.ExecContext(ctx, `INSERT INTO report_files (archive_id, format, content, size, sha256) VALUES ($1, $2, $3, $4, $5)`,
			id, f, data, len(data), hex.EncodeToString(sum[:])); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}
