package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// Scheduled reports: templates of sections rendered to PDF and Excel over a
// period (optionally by time band, e.g. F1/F2/F3), schedules that run them
// and email them, the archive of what was generated (docs/modules/REPORTS.md).

var reportsCmd = &cobra.Command{
	Use:   "reports",
	Short: "Scheduled reports: templates, schedules, run now, archive and download",
}

var (
	repFile     string
	repID       int
	repFormat   string
	repOut      string
	repPeriod   string
	repOffset   int
	repFrom     string
	repTo       string
	repEmails   string
	repSchedule int
	repTemplate int
	repLimit    int
	repTTL      int
)

// readJSONFile reads a JSON document from a file ("-" is standard input).
func readJSONFile(path string) (json.RawMessage, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("%s is not valid JSON", path)
	}
	return data, nil
}

func reportPeriodBody() map[string]interface{} {
	p := map[string]interface{}{"kind": repPeriod, "offset": repOffset}
	if repPeriod == "custom" {
		p["from"], p["to"] = repFrom, repTo
	}
	return p
}

func printOrDump(raw []byte, table func()) {
	if flagJSON || table == nil {
		fmt.Println(prettyJSON(raw))
		return
	}
	table()
}

var reportsTemplatesCmd = &cobra.Command{
	Use:   "templates",
	Short: "List the organization's report templates",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/reports/templates")
		if err != nil {
			PrintError("%v", err)
		}
		var list []struct {
			ID          int    `json:"id"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Definition  struct {
				Title    string            `json:"title"`
				Sections []json.RawMessage `json:"sections"`
				Calendar string            `json:"calendar"`
			} `json:"definition"`
		}
		_ = json.Unmarshal(raw, &list)
		printOrDump(raw, func() {
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, ColorBold+"ID\tNAME\tTITLE\tSECTIONS\tCALENDAR"+ColorReset)
			for _, t := range list {
				_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%d\t%s\n", t.ID, t.Name, t.Definition.Title, len(t.Definition.Sections), t.Definition.Calendar)
			}
			_ = w.Flush()
		})
	},
}

var reportsTemplateCmd = &cobra.Command{
	Use:   "template <id>",
	Short: "Show a template (JSON: name, description, definition)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/reports/templates/" + args[0])
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var reportsTemplateSaveCmd = &cobra.Command{
	Use:   "template-save -f template.json [--id N]",
	Short: "Create a template from a JSON file ({name, description, definition}), or replace template --id",
	Run: func(cmd *cobra.Command, args []string) {
		saveFromFile("/api/reports/templates", repID)
	},
}

var reportsSchedulesCmd = &cobra.Command{
	Use:   "schedules",
	Short: "List the schedules: cron, period, recipients, next run, last outcome",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/reports/schedules")
		if err != nil {
			PrintError("%v", err)
		}
		var list []struct {
			ID           int    `json:"id"`
			Name         string `json:"name"`
			TemplateName string `json:"template_name"`
			Cron         string `json:"cron"`
			Period       struct {
				Kind   string `json:"kind"`
				Offset int    `json:"offset"`
			} `json:"period"`
			Timezone   string     `json:"timezone"`
			Enabled    bool       `json:"enabled"`
			NextRunAt  *time.Time `json:"next_run_at"`
			LastStatus string     `json:"last_status"`
		}
		_ = json.Unmarshal(raw, &list)
		printOrDump(raw, func() {
			plant, err := plantZone(cmd.Context(), GetClient(), "")
			if err != nil {
				PrintError("%v", err)
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, ColorBold+"ID\tNAME\tTEMPLATE\tCRON\tPERIOD\tNEXT RUN\tLAST"+ColorReset)
			for _, s := range list {
				next := "-"
				if s.NextRunAt != nil && s.Enabled {
					loc := plant
					if s.Timezone != "" {
						loc = zoneOf(s.Timezone)
					}
					next = s.NextRunAt.In(loc).Format(minuteAndZone)
				}
				_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s %d\t%s\t%s\n", s.ID, s.Name, s.TemplateName, s.Cron,
					s.Period.Kind, s.Period.Offset, next, s.LastStatus)
			}
			_ = w.Flush()
		})
	},
}

var reportsScheduleSaveCmd = &cobra.Command{
	Use:   "schedule-save -f schedule.json [--id N]",
	Short: "Create a schedule from JSON ({template_id, name, cron, timezone, period, formats, recipients, enabled}), or replace --id",
	Run: func(cmd *cobra.Command, args []string) {
		saveFromFile("/api/reports/schedules", repID)
	},
}

func saveFromFile(base string, id int) {
	if repFile == "" {
		PrintError("give the JSON with -f (or -f - for standard input)")
	}
	body, err := readJSONFile(repFile)
	if err != nil {
		PrintError("%v", err)
	}
	method, path := "POST", base
	if id > 0 {
		method, path = "PUT", base+"/"+strconv.Itoa(id)
	}
	raw, err := GetClient().Do(method, path, body, "application/json")
	if err != nil {
		PrintError("%v", err)
	}
	fmt.Println(prettyJSON(raw))
}

var reportsRunCmd = &cobra.Command{
	Use:   "run (--schedule N | --template N [--period day --offset -1] [--email a@x,b@y])",
	Short: "Generate a report now: archived, and emailed to the schedule's (or the given) recipients",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		var raw []byte
		var err error
		switch {
		case repSchedule > 0:
			raw, err = GetClient().RawPost(fmt.Sprintf("/api/reports/schedules/%d/run", repSchedule), nil)
		case repTemplate > 0:
			raw, err = GetClient().RawPost(fmt.Sprintf("/api/reports/templates/%d/run", repTemplate), map[string]interface{}{
				"period":     reportPeriodBody(),
				"recipients": map[string]interface{}{"emails": splitKeys(repEmails)},
			})
		default:
			PrintError("give --schedule or --template")
		}
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var reportsPreviewCmd = &cobra.Command{
	Use:   "preview <template-id> -o report.pdf",
	Short: "Generate a template now and save the file (nothing archived or sent)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		// A month of a whole plant takes longer than an ordinary question.
		data, err := historyClient().RawPost("/api/reports/templates/"+args[0]+"/preview", map[string]interface{}{
			"period": reportPeriodBody(), "format": repFormat,
		})
		if err != nil {
			PrintError("%v", err)
		}
		writeOut(data)
	},
}

var reportsArchiveCmd = &cobra.Command{
	Use:   "archive",
	Short: "The reports generated, newest first: period, delivery, files",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet(fmt.Sprintf("/api/reports/archive?limit=%d", repLimit))
		if err != nil {
			PrintError("%v", err)
		}
		var list []archivedReport
		_ = json.Unmarshal(raw, &list)
		printOrDump(raw, func() { printArchive(os.Stdout, list) })
	},
}

type archivedReport struct {
	ID             int64     `json:"id"`
	Title          string    `json:"title"`
	PeriodFrom     time.Time `json:"period_from"`
	PeriodTo       time.Time `json:"period_to"`
	Timezone       string    `json:"timezone"`
	CreatedAt      time.Time `json:"created_at"`
	DeliveryStatus string    `json:"delivery_status"`
	Files          []struct {
		Format string `json:"format"`
		Size   int    `json:"size"`
	} `json:"files"`
}

// printArchive writes the times of each report in its own zone.
func printArchive(out io.Writer, list []archivedReport) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, ColorBold+"ID\tTITLE\tFROM\tTO\tGENERATED\tDELIVERY\tFILES"+ColorReset)
	for i := range list {
		a := &list[i]
		var files []string
		for _, f := range a.Files {
			files = append(files, fmt.Sprintf("%s %dKB", f.Format, f.Size/1024))
		}
		at := func(t time.Time) string { return t.In(zoneOf(a.Timezone)).Format(minuteAndZone) }
		_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", a.ID, a.Title, at(a.PeriodFrom), at(a.PeriodTo), at(a.CreatedAt),
			a.DeliveryStatus, strings.Join(files, ", "))
	}
	_ = w.Flush()
}

var reportsDownloadCmd = &cobra.Command{
	Use:   "download <archive-id> --format pdf|xlsx -o file",
	Short: "Download an archived report",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		data, err := GetClient().RawGet("/api/reports/archive/" + args[0] + "/files/" + repFormat)
		if err != nil {
			PrintError("%v", err)
		}
		writeOut(data)
	},
}

var reportsLinkCmd = &cobra.Command{
	Use:   "link <archive-id> --format pdf|xlsx [--ttl-hours 24]",
	Short: "A signed download link to an archived report, for somebody without an account",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawPost("/api/reports/archive/"+args[0]+"/link", map[string]interface{}{
			"format": repFormat, "ttl_hours": repTTL,
		})
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var reportsMetaCmd = &cobra.Command{
	Use:   "presets",
	Short: "What a template can hold: sections, aggregates, the shipped band calendars (F1/F2/F3) and templates",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/reports/meta")
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

const minuteAndZone = "2006-01-02 15:04 -07:00"

func writeOut(data []byte) {
	if repOut == "" || repOut == "-" {
		_, _ = os.Stdout.Write(data)
		return
	}
	if err := os.WriteFile(repOut, data, 0o644); err != nil {
		PrintError("%v", err)
	}
	PrintSuccess("saved %s (%d bytes)", repOut, len(data))
}

func init() {
	for _, c := range []*cobra.Command{reportsTemplateSaveCmd, reportsScheduleSaveCmd} {
		c.Flags().StringVarP(&repFile, "file", "f", "", "JSON file (- for standard input)")
		c.Flags().IntVar(&repID, "id", 0, "replace this one instead of creating")
	}
	for _, c := range []*cobra.Command{reportsRunCmd, reportsPreviewCmd} {
		c.Flags().StringVar(&repPeriod, "period", "day", "day, week, month or custom")
		c.Flags().IntVar(&repOffset, "offset", -1, "0 the current period, -1 the last one, …")
		c.Flags().StringVar(&repFrom, "from", "", "custom period start (YYYY-MM-DD or RFC 3339)")
		c.Flags().StringVar(&repTo, "to", "", "custom period end, exclusive")
	}
	reportsRunCmd.Flags().IntVar(&repSchedule, "schedule", 0, "run this schedule now")
	reportsRunCmd.Flags().IntVar(&repTemplate, "template", 0, "run this template now")
	reportsRunCmd.Flags().StringVar(&repEmails, "email", "", "with --template: send to these addresses (comma-separated)")
	for _, c := range []*cobra.Command{reportsPreviewCmd, reportsDownloadCmd, reportsLinkCmd} {
		c.Flags().StringVar(&repFormat, "format", "pdf", "pdf or xlsx")
	}
	for _, c := range []*cobra.Command{reportsPreviewCmd, reportsDownloadCmd} {
		c.Flags().StringVarP(&repOut, "output", "o", "", "file to write (standard output when empty)")
	}
	reportsArchiveCmd.Flags().IntVar(&repLimit, "limit", 50, "how many")
	reportsLinkCmd.Flags().IntVar(&repTTL, "ttl-hours", 0, "hours the link works (the organization's setting by default)")
	reportsCmd.AddCommand(reportsTemplatesCmd, reportsTemplateCmd, reportsTemplateSaveCmd, reportsSchedulesCmd,
		reportsScheduleSaveCmd, reportsRunCmd, reportsPreviewCmd, reportsArchiveCmd, reportsDownloadCmd, reportsLinkCmd, reportsMetaCmd)
	rootCmd.AddCommand(reportsCmd)
}

// ---- MCP ---------------------------------------------------------------------

func reportTools() []mcpTool {
	period := propAny("Period: {\"kind\": \"day\"|\"week\"|\"month\"|\"custom\", \"offset\": -1 (the last one; 0 the current), " +
		"\"from\"/\"to\" for custom (YYYY-MM-DD, to exclusive)}")
	recipients := propAny("{\"user_ids\": [users of the organization], \"emails\": [other addresses]}")
	return []mcpTool{
		{
			Name: "list_report_templates",
			Description: "The organization's report templates: title, sections (table, chart, kpi, alarms, text), band calendar. " +
				"Use get_report_template for one in full.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "get_report_template",
			Description: "One report template in full: its definition JSON, to read or to change and save back.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"template_id": propInt("Template ID")}, []string{"template_id"}),
		},
		{
			Name: "save_report_template",
			Description: "Create (no template_id) or replace a report template. definition: {title, language it|en, orientation " +
				"portrait|landscape, header {show_organization, show_logo, site_id, subtitle}, calendar (\"it-arera-f123\" for the " +
				"Italian F1/F2/F3 bands, or \"calendar:<id>\"), sections: [{type: table, title, tags: [ids], aggregates: [avg|min|max|" +
				"last|sum|count|delta|integral], by_band, decimals} | {type: chart, tags, chart: line|bar, aggregate, interval: auto|" +
				"hour|day, stacked} | {type: kpi, tiles: [{label, tag_id, aggregate, band, unit}]} | {type: alarms, severities, top, " +
				"list, limit} | {type: text, text with {{organization}} {{site}} {{period}}}]}. delta is a counter's growth (energy " +
				"meters), integral a rate's time integral (kW → kWh). Tags must belong to the organization.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"template_id": propInt("Template to replace (omit to create)"),
				"name":        propStr("Unique name in the organization"),
				"description": propStr("Description"),
				"definition":  propAny("The template definition (see the tool description)"),
			}, []string{"name", "definition"}),
		},
		{
			Name:        "list_report_schedules",
			Description: "The report schedules: template, cron, time zone, period, formats, recipients, next run and last outcome.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "save_report_schedule",
			Description: "Create (no schedule_id) or replace a schedule that generates a template on a cron (5 fields, in the " +
				"schedule's time zone, e.g. \"0 6 * * *\" every day at 06:00, \"0 7 1 * *\" on the 1st) over a period (usually the " +
				"last day/week/month), archives it and emails it: files attached, or signed links above the organization's size threshold.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"schedule_id": propInt("Schedule to replace (omit to create)"),
				"template_id": propInt("Template to run"),
				"name":        propStr("Name"),
				"cron":        propStr("Cron expression, 5 fields"),
				"timezone":    propStr("IANA zone (default: the site's or the organization's)"),
				"period":      period,
				"formats":     propAny("[\"pdf\", \"xlsx\"] (default both)"),
				"recipients":  recipients,
				"enabled":     propBool("Default true"),
			}, []string{"template_id", "name", "cron", "period"}),
		},
		{
			Name: "run_report",
			Description: "Generate a report now and archive it: a schedule (schedule_id, sent to its recipients), or a template " +
				"(template_id, period, optional recipients). Answers the queued job; list_report_archive shows the result.",
			InputSchema: jsonSchema(map[string]interface{}{
				"schedule_id": propInt("Schedule to run now"),
				"template_id": propInt("Template to run (with period)"),
				"period":      period,
				"recipients":  recipients,
			}),
		},
		{
			Name:        "list_report_archive",
			Description: "Generated reports, newest first: title, period, files (pdf/xlsx), delivery (sent, link, not_sent and why).",
			InputSchema: jsonSchema(map[string]interface{}{"limit": propInt("How many (default 50)")}),
		},
		{
			Name: "get_report_link",
			Description: "A signed, expiring download link to an archived report file, for somebody without an account. " +
				"The answer is a path: prefix it with the server's address.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{
				"archive_id": propInt("Archived report ID"),
				"format":     propStr("pdf (default) or xlsx"),
				"ttl_hours":  propInt("Hours the link works (default: the organization's setting)"),
			}, []string{"archive_id"}),
		},
	}
}

func (s *mcpServer) reportTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_report_templates":
		out, err := s.toolGet("/api/reports/templates")
		return out, true, err
	case "get_report_template":
		id := intArg(args, "template_id")
		if id <= 0 {
			return "", true, fmt.Errorf("template_id is required")
		}
		out, err := s.toolGet(fmt.Sprintf("/api/reports/templates/%d", id))
		return out, true, err
	case "save_report_template":
		body := map[string]interface{}{"name": strArg(args, "name"), "description": strArg(args, "description"), "definition": args["definition"]}
		if id := intArg(args, "template_id"); id > 0 {
			out, err := s.toolPut(fmt.Sprintf("/api/reports/templates/%d", id), body)
			return out, true, err
		}
		out, err := s.toolPost("/api/reports/templates", body)
		return out, true, err
	case "list_report_schedules":
		out, err := s.toolGet("/api/reports/schedules")
		return out, true, err
	case "save_report_schedule":
		body := map[string]interface{}{
			"template_id": intArg(args, "template_id"), "name": strArg(args, "name"), "cron": strArg(args, "cron"),
			"timezone": strArg(args, "timezone"), "period": args["period"], "formats": stringList(args["formats"]),
			"recipients": args["recipients"], "enabled": true,
		}
		if _, ok := args["enabled"]; ok {
			body["enabled"] = boolArg(args, "enabled")
		}
		if args["recipients"] == nil {
			body["recipients"] = map[string]interface{}{}
		}
		if id := intArg(args, "schedule_id"); id > 0 {
			out, err := s.toolPut(fmt.Sprintf("/api/reports/schedules/%d", id), body)
			return out, true, err
		}
		out, err := s.toolPost("/api/reports/schedules", body)
		return out, true, err
	case "run_report":
		if id := intArg(args, "schedule_id"); id > 0 {
			out, err := s.toolPost(fmt.Sprintf("/api/reports/schedules/%d/run", id), nil)
			return out, true, err
		}
		id := intArg(args, "template_id")
		if id <= 0 {
			return "", true, fmt.Errorf("give schedule_id, or template_id with a period")
		}
		body := map[string]interface{}{"period": args["period"], "recipients": args["recipients"]}
		if args["recipients"] == nil {
			body["recipients"] = map[string]interface{}{}
		}
		out, err := s.toolPost(fmt.Sprintf("/api/reports/templates/%d/run", id), body)
		return out, true, err
	case "list_report_archive":
		limit := intArg(args, "limit")
		if limit <= 0 {
			limit = 50
		}
		out, err := s.toolGet(fmt.Sprintf("/api/reports/archive?limit=%d", limit))
		return out, true, err
	case "get_report_link":
		id := intArg(args, "archive_id")
		if id <= 0 {
			return "", true, fmt.Errorf("archive_id is required")
		}
		format := strArg(args, "format")
		if format == "" {
			format = "pdf"
		}
		out, err := s.toolPost(fmt.Sprintf("/api/reports/archive/%d/link", id),
			map[string]interface{}{"format": format, "ttl_hours": intArg(args, "ttl_hours")})
		return out, true, err
	}
	return "", false, nil
}
