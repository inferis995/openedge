package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// The NIS2 registers (openedge nis2; module nis2_registers of the Sicurezza
// OT pack, docs/modules/NIS2_REGISTERS.md): duties, documents, suppliers,
// training, services. A document is approved only on the web page, by the
// person who approves it (with an electronic signature when the Compliance
// pack asks). The MCP server closes no duty and attaches no receipt either:
// the server refuses both to agents and API keys.

var (
	nrState, nrRelevance, nrQ, nrGroup, nrValid, nrColumns, nrLang, nrFormat, nrFile string
	nrYear, nrDays                                                                   int
	nrApply                                                                          bool
	nrSet                                                                            []string
)

var nis2Cmd = &cobra.Command{Use: "nis2",
	Short: "NIS2 registers: duties towards the authority, approved documents, suppliers, training, activities and services"}

// nrFields are the fields of a record and how a --set value is read: a
// number, a list separated by commas, yes/no, a JSON object, or text (dates
// are YYYY-MM-DD). An empty value clears the field.
type nrFields map[string]string

var (
	nrDutyFields = nrFields{"status": "text", "reason": "text", "owner_id": "number", "done_on": "text", "done_by": "text", "note": "text", "reference": "text"}
	nrOwnDuty    = nrFields{"title": "text", "description": "text", "reference": "text", "recurrence": "text", "start_on": "text", "due_on": "text",
		"owner_id": "number", "ended": "bool"}
	nrChangeFields = nrFields{"happened_on": "text", "note": "text", "owner_id": "number"}
	nrDocFields    = nrFields{"doc_type": "text", "type_label": "text", "title": "text", "owner_id": "number", "measure_codes": "list", "next_review_on": "text",
		"note": "text", "retired": "bool"}
	nrVersionFields  = nrFields{"version": "text", "location": "text", "change_note": "text"}
	nrSupplierFields = nrFields{"name": "text", "tax_code": "text", "vat_number": "text", "country": "text", "cpv_codes": "list", "relevance": "text",
		"relevance_reason": "text", "services": "text", "remote_access": "bool", "remote_note": "text", "contact_name": "text", "contact_email": "text",
		"contact_phone": "text", "contract_ref": "text", "contract_end": "text", "clauses": "object", "owner_id": "number", "next_review_on": "text",
		"note": "text", "ended": "bool", "asset_ids": "numbers"}
	nrReviewFields   = nrFields{"reviewed_on": "text", "outcome": "text", "note": "text", "reviewed_by": "text", "next_review_on": "text"}
	nrTrainingFields = nrFields{"user_id": "number", "person_name": "text", "role_group": "text", "course": "text", "provider": "text", "held_on": "text",
		"expires_on": "text", "hours": "number", "verified": "text", "note": "text", "left": "bool"}
	nrServiceFields = nrFields{"name": "text", "description": "text", "macro_area": "text", "category": "text", "category_reason": "text",
		"rto_hours": "number", "rpo_hours": "number", "level_name": "text", "new_level": "object", "note": "text", "site_ids": "numbers"}
	nrSettingFields = nrFields{"listed_on": "text", "acn_model": "number", "reminders": "bool", "alert_days": "numbers", "alert_overdue": "bool"}
)

func (f nrFields) names() []string {
	out := make([]string, 0, len(f))
	for k := range f {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// body reads the --set flags.
func (f nrFields) body(set []string) (map[string]interface{}, error) {
	out := map[string]interface{}{}
	for _, kv := range set {
		k, v, ok := strings.Cut(kv, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || f[k] == "" {
			return nil, fmt.Errorf("--set %q: key=value, with key one of %s", kv, strings.Join(f.names(), ", "))
		}
		val, err := nrValue(f[k], v)
		if err != nil {
			return nil, fmt.Errorf("--set %s: %w", k, err)
		}
		out[k] = val
	}
	return out, nil
}

func nrValue(kind, v string) (interface{}, error) {
	switch kind {
	case "number":
		if v == "" {
			return nil, nil
		}
		return strconv.ParseFloat(v, 64)
	case "bool":
		switch strings.ToLower(v) {
		case "yes", "true", "1":
			return true, nil
		case "no", "false", "0":
			return false, nil
		}
		return nil, fmt.Errorf("yes or no")
	case "list":
		out := []string{}
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return out, nil
	case "numbers":
		out := []int{}
		for _, x := range strings.Split(v, ",") {
			if x = strings.TrimSpace(x); x == "" {
				continue
			}
			n, err := strconv.Atoi(x)
			if err != nil {
				return nil, fmt.Errorf("whole numbers separated by commas")
			}
			out = append(out, n)
		}
		return out, nil
	case "object":
		var o map[string]interface{}
		if err := json.Unmarshal([]byte(v), &o); err != nil {
			return nil, fmt.Errorf("a JSON object: %w", err)
		}
		return o, nil
	}
	return v, nil
}

// nrUpload posts one file.
func nrUpload(path, file string) ([]byte, error) {
	data, err := os.ReadFile(file) //nolint:gosec // the file the user named
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", filepath.Base(file))
	if err != nil {
		return nil, err
	}
	_, _ = fw.Write(data)
	_ = mw.Close()
	return GetClient().Do("POST", path, buf.Bytes(), mw.FormDataContentType())
}

func nrPut(path string, body interface{}) error {
	raw, err := rawPut(path, body)
	if err != nil {
		return err
	}
	fmt.Println(prettyJSON(raw))
	return nil
}

// nrSaveCmd creates a record, or changes the one whose id is given: only the
// fields named change.
func nrSaveCmd(use, short, path string, f nrFields) *cobra.Command {
	c := &cobra.Command{Use: use + " [id]", Short: short + " (--set key=value, repeat; with an id: change it)", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := f.body(nrSet)
			if err != nil {
				return err
			}
			if len(body) == 0 {
				return fmt.Errorf("nothing to save: --set key=value, with key one of %s", strings.Join(f.names(), ", "))
			}
			if len(args) == 1 {
				return nrPut(path+"/"+args[0], body)
			}
			return postPrint(path, body)
		}}
	nrSetFlag(c, f)
	return c
}

func nrSetFlag(c *cobra.Command, f nrFields) {
	c.Flags().StringArrayVar(&nrSet, "set", nil, "key=value (repeat): "+strings.Join(f.names(), ", "))
}

// nrText is a title in both languages, or a plain one.
func nrText(v interface{}) string {
	if m, ok := v.(map[string]interface{}); ok {
		for _, l := range []string{"it", "en"} {
			if s, _ := m[l].(string); s != "" {
				return s
			}
		}
		return ""
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func nrDash(v interface{}) string {
	if s := nrText(v); s != "" {
		return s
	}
	return "—"
}

// nrTable prints a list as columns; --json prints it as it is.
func nrTable(path string, format string, head []interface{}, row func(x map[string]interface{}) []interface{}) error {
	raw, err := GetClient().RawGet(path)
	if err != nil {
		return err
	}
	printJSONOr(raw, func() {
		var list []map[string]interface{}
		_ = json.Unmarshal(raw, &list)
		fmt.Printf(format, head...)
		for _, x := range list {
			fmt.Printf(format, row(x)...)
		}
	})
	return nil
}

// nrTrainingQuery keeps valid=false, which qlQuery leaves out.
func nrTrainingQuery(group, valid string) string {
	q := url.Values{}
	if group != "" {
		q.Set("group", group)
	}
	if valid != "" {
		q.Set("valid", valid)
	}
	return "?" + q.Encode()
}

func nrDownload(path, def string) error {
	raw, err := GetClient().RawGet(path)
	if err != nil {
		return err
	}
	return writeOutput(raw, def)
}

var (
	nrSummaryCmd = &cobra.Command{Use: "summary", Short: "What is in the registers, what is due and what is missing", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/nis2-registers/summary") }}

	nrDeadlinesCmd = &cobra.Command{Use: "deadlines", Short: "What falls due in the coming days, overdue first (--days, default 90)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return nrTable("/api/nis2-registers/deadlines"+qlQuery("days", strconv.Itoa(nrDays)), "%-10v %-12v %6v  %-20v %v\n",
				[]interface{}{"KIND", "DUE", "DAYS", "OWNER", "WHAT"}, func(x map[string]interface{}) []interface{} {
					what := nrText(x["title"])
					if d := nrText(x["detail"]); d != "" {
						what += " · " + d
					}
					return []interface{}{x["kind"], x["due"], x["days_left"], nrDash(x["owner_name"]), what}
				})
		}}

	nrEvidenceCmd = &cobra.Command{Use: "evidence", Short: "What the registers hold for each ACN measure code", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/nis2-registers/evidence") }}

	nrSettingsCmd = &cobra.Command{Use: "settings", Short: "Date of listing by ACN, categorisation model, reminders (change: --set)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := nrSettingFields.body(nrSet)
			if err != nil {
				return err
			}
			if len(body) == 0 {
				return getPrint("/api/nis2-registers/settings")
			}
			return nrPut("/api/nis2-registers/settings", body)
		}}

	nrDutiesCmd = &cobra.Command{Use: "duties", Short: "The duties towards the authority and the organization's own (--state, --year)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			year := ""
			if nrYear > 0 {
				year = strconv.Itoa(nrYear)
			}
			return nrTable("/api/nis2-registers/duties"+qlQuery("state", nrState, "year", year), "%-22v %-12v %-14v %-12v %-20v %v\n",
				[]interface{}{"KEY", "OCCURRENCE", "STATE", "DUE", "OWNER", "TITLE"}, func(x map[string]interface{}) []interface{} {
					return []interface{}{x["key"], x["occurrence"], x["state"], nrDash(x["due"]), nrDash(x["owner_name"]), nrText(x["title"])}
				})
		}}

	nrDutySetCmd = &cobra.Command{Use: "duty-set <key> <occurrence>",
		Short: "Record what was done for a duty (--set status=done --set done_on=2027-02-10; status: todo, done, not_applicable with reason)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := nrDutyFields.body(nrSet)
			if err != nil {
				return err
			}
			if len(body) == 0 {
				return fmt.Errorf("nothing to change: --set key=value")
			}
			return nrPut(fmt.Sprintf("/api/nis2-registers/duties/%s/%s", args[0], args[1]), body)
		}}

	nrReceiptCmd = &cobra.Command{Use: "receipt <key> <occurrence> <file>", Short: "Attach the receipt of a duty", Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := nrUpload(fmt.Sprintf("/api/nis2-registers/duties/%s/%s/receipts", args[0], args[1]), args[2])
			if err != nil {
				return err
			}
			fmt.Println(prettyJSON(raw))
			return nil
		}}

	nrChangeCmd = &cobra.Command{Use: "change-add", Short: "A change to communicate within 14 days (--set happened_on=2027-03-01 --set note=…)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := nrChangeFields.body(nrSet)
			if err != nil {
				return err
			}
			body["duty"] = "change_14d"
			return postPrint("/api/nis2-registers/changes", body)
		}}

	nrDocumentsCmd = &cobra.Command{Use: "documents [id]", Short: "The documents the management approves; with an id: one with its versions", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return getPrint("/api/nis2-registers/documents/" + args[0])
			}
			return nrTable("/api/nis2-registers/documents", "%-6v %-12v %-12v %-24v %v\n",
				[]interface{}{"ID", "STATE", "REVIEW", "TYPE", "TITLE"}, func(x map[string]interface{}) []interface{} {
					return []interface{}{x["id"], nrDash(x["state"]), nrDash(x["next_review_on"]), x["doc_type"], x["title"]}
				})
		}}

	nrVersionCmd = &cobra.Command{Use: "version-add <document id>", Args: cobra.ExactArgs(1),
		Short: "A new draft version of a document (--set version=2.0, --file); its approval is recorded on the web page, by the person who approves",
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := nrVersionFields.body(nrSet)
			if err != nil {
				return err
			}
			raw, err := GetClient().RawPost(fmt.Sprintf("/api/nis2-registers/documents/%s/versions", args[0]), body)
			if err != nil {
				return err
			}
			if nrFile != "" {
				var v struct {
					ID int64 `json:"id"`
				}
				if err = json.Unmarshal(raw, &v); err != nil {
					return err
				}
				if raw, err = nrUpload(fmt.Sprintf("/api/nis2-registers/documents/%s/versions/%d/file", args[0], v.ID), nrFile); err != nil {
					return fmt.Errorf("version %d is saved, its file is not: %w", v.ID, err)
				}
			}
			fmt.Println(prettyJSON(raw))
			return nil
		}}

	nrSuppliersCmd = &cobra.Command{Use: "suppliers [id]", Short: "The suppliers (--relevance relevant|ict|non_fungible|none|unset, --q); with an id: one with its reviews",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return getPrint("/api/nis2-registers/suppliers/" + args[0])
			}
			return nrTable("/api/nis2-registers/suppliers"+qlQuery("relevance", nrRelevance, "q", nrQ), "%-6v %-13v %-8v %-12v %-12v %v\n",
				[]interface{}{"ID", "RELEVANCE", "REMOTE", "CONTRACT", "REVIEW", "NAME"}, func(x map[string]interface{}) []interface{} {
					remote := "no"
					if b, _ := x["remote_access"].(bool); b {
						remote = "yes"
					}
					return []interface{}{x["id"], nrDash(x["relevance"]), remote, nrDash(x["contract_end"]), nrDash(x["next_review_on"]), x["name"]}
				})
		}}

	nrReviewCmd = &cobra.Command{Use: "supplier-review <id>", Args: cobra.ExactArgs(1),
		Short: "Record a risk review of a supplier (--set outcome=acceptable|actions|not_acceptable --set reviewed_on=…)",
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := nrReviewFields.body(nrSet)
			if err != nil {
				return err
			}
			return postPrint(fmt.Sprintf("/api/nis2-registers/suppliers/%s/reviews", args[0]), body)
		}}

	nrSuppliersExportCmd = &cobra.Command{Use: "suppliers-export", Args: cobra.NoArgs,
		Short: "Suppliers as CSV: --columns acn (the relevant ones, the fields of the annual update) or full; -o",
		RunE: func(cmd *cobra.Command, args []string) error {
			return nrDownload("/api/nis2-registers/suppliers/export"+qlQuery("columns", nrColumns, "lang", nrLang), "nis2-suppliers.csv")
		}}

	nrSuppliersImportCmd = &cobra.Command{Use: "suppliers-import <file>", Args: cobra.ExactArgs(1),
		Short: "Read suppliers from CSV or XLSX: says what it would do; --apply writes them (all of them, or none if a row is wrong)",
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := nrUpload("/api/nis2-registers/suppliers/import"+qlQuery("dry_run", strconv.FormatBool(!nrApply)), args[0])
			if err != nil {
				return err
			}
			fmt.Println(prettyJSON(raw))
			return nil
		}}

	nrTrainingCmd = &cobra.Command{Use: "training", Short: "The training log (--group management|staff|specialist, --valid true|false)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return nrTable("/api/nis2-registers/training"+nrTrainingQuery(nrGroup, nrValid), "%-6v %-12v %-12v %-12v %-24v %v\n",
				[]interface{}{"ID", "GROUP", "HELD", "EXPIRES", "PERSON", "COURSE"}, func(x map[string]interface{}) []interface{} {
					return []interface{}{x["id"], x["role_group"], nrDash(x["held_on"]), nrDash(x["expires_on"]), x["person_name"], x["course"]}
				})
		}}

	nrCoverageCmd = &cobra.Command{Use: "training-coverage", Short: "Who has valid training, whose has expired, who has none", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return getPrint("/api/nis2-registers/training/coverage")
		}}

	nrTrainingFileCmd = &cobra.Command{Use: "training-file <id> <file>", Short: "Attach the evidence of a training record", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := nrUpload(fmt.Sprintf("/api/nis2-registers/training/%s/files", args[0]), args[1])
			if err != nil {
				return err
			}
			fmt.Println(prettyJSON(raw))
			return nil
		}}

	nrServicesCmd = &cobra.Command{Use: "services", Short: "Activities and services with macro-area, relevance category, RTO/RPO", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return nrTable("/api/nis2-registers/services", "%-6v %-10v %-8v %-8v %-26v %v\n",
				[]interface{}{"ID", "CATEGORY", "RTO h", "RPO h", "MACRO-AREA", "NAME"}, func(x map[string]interface{}) []interface{} {
					return []interface{}{x["id"], nrDash(x["category"]), nrDash(x["rto_hours"]), nrDash(x["rpo_hours"]), nrDash(x["macro_area"]), x["name"]}
				})
		}}

	nrServicesExportCmd = &cobra.Command{Use: "services-export", Short: "Activities and services as CSV (--columns acn|full, -o)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return nrDownload("/api/nis2-registers/services/export"+qlQuery("columns", nrColumns, "lang", nrLang), "nis2-services.csv")
		}}

	nrReportCmd = &cobra.Command{Use: "report", Short: "The registers as one report (--format pdf|xlsx, --lang it|en, -o)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if nrFormat != "pdf" && nrFormat != "xlsx" {
				return fmt.Errorf("--format: pdf or xlsx")
			}
			return nrDownload("/api/nis2-registers/report.pdf"+qlQuery("lang", nrLang, "format", nrFormat), "nis2-registers."+nrFormat)
		}}
)

func init() {
	nrDeadlinesCmd.Flags().IntVar(&nrDays, "days", 90, "how many days ahead")
	nrDutiesCmd.Flags().StringVar(&nrState, "state", "", "upcoming, open, overdue, done, not_applicable, no_date")
	nrDutiesCmd.Flags().IntVar(&nrYear, "year", 0, "only the duties due in this year")
	nrSuppliersCmd.Flags().StringVar(&nrRelevance, "relevance", "", "relevant (ict and non_fungible), ict, non_fungible, none, unset")
	nrSuppliersCmd.Flags().StringVar(&nrQ, "q", "", "text in name, codes or services")
	nrTrainingCmd.Flags().StringVar(&nrGroup, "group", "", "management, staff, specialist")
	nrTrainingCmd.Flags().StringVar(&nrValid, "valid", "", "true or false")
	nrVersionCmd.Flags().StringVar(&nrFile, "file", "", "the document itself")
	nrSuppliersImportCmd.Flags().BoolVar(&nrApply, "apply", false, "write the rows (without it: only a check)")
	nrReportCmd.Flags().StringVar(&nrFormat, "format", "pdf", "pdf or xlsx")
	for _, c := range []*cobra.Command{nrSuppliersExportCmd, nrServicesExportCmd} {
		c.Flags().StringVar(&nrColumns, "columns", "", "acn or full (default)")
	}
	for _, c := range []*cobra.Command{nrSuppliersExportCmd, nrServicesExportCmd, nrReportCmd} {
		c.Flags().StringVar(&nrLang, "lang", "", "it or en (default: the organization's)")
		c.Flags().StringVarP(&qlOutput, "output", "o", "", "file (- for stdout)")
	}
	for c, f := range map[*cobra.Command]nrFields{nrSettingsCmd: nrSettingFields, nrDutySetCmd: nrDutyFields, nrChangeCmd: nrChangeFields,
		nrVersionCmd: nrVersionFields, nrReviewCmd: nrReviewFields} {
		nrSetFlag(c, f)
	}
	nis2Cmd.AddCommand(nrSummaryCmd, nrDeadlinesCmd, nrEvidenceCmd, nrSettingsCmd, nrDutiesCmd, nrDutySetCmd, nrReceiptCmd, nrChangeCmd,
		nrSaveCmd("duty-save", "A duty of the organization's own, one-off or yearly", "/api/nis2-registers/custom-duties", nrOwnDuty),
		nrDocumentsCmd, nrSaveCmd("document-save", "A document of the register", "/api/nis2-registers/documents", nrDocFields), nrVersionCmd,
		nrSuppliersCmd, nrSaveCmd("supplier-save", "A supplier", "/api/nis2-registers/suppliers", nrSupplierFields), nrReviewCmd, nrSuppliersExportCmd, nrSuppliersImportCmd,
		nrTrainingCmd, nrCoverageCmd, nrSaveCmd("training-save", "A training record", "/api/nis2-registers/training", nrTrainingFields), nrTrainingFileCmd,
		nrServicesCmd, nrSaveCmd("service-save", "An activity or service", "/api/nis2-registers/services", nrServiceFields), nrServicesExportCmd, nrReportCmd)
	nis2Cmd.SilenceUsage, nis2Cmd.SilenceErrors = true, true
	for _, c := range nis2Cmd.Commands() {
		c.SilenceUsage, c.SilenceErrors = true, true
	}
	rootCmd.AddCommand(nis2Cmd)
}

// ---- MCP ----------------------------------------------------------------------

// nrAgentDuty is what an agent may write about a duty: preparing it. That it
// was done, or does not apply, is a person's statement.
var nrAgentDuty = []string{"owner_id", "note", "reference"}

func nis2RegisterTools() []mcpTool {
	return []mcpTool{
		{Name: "get_nis2_registers", Description: "The NIS2 registers of the organization (module nis2_registers: what the Italian authority ACN asks an " +
			"entity to show) at a glance: counts, documents missing or never approved, suppliers to assess, people without training, and what " +
			"falls due in the coming days (duties, document and supplier reviews, contracts, training), overdue first. With evidence: per " +
			"ACN measure code (GV.SC-04, PR.AT-01…), what the registers hold, the oldest review and the overdue items.",
			InputSchema: jsonSchema(map[string]interface{}{"days": propInt("How many days ahead (default 90)"), "evidence": propBool("Also the facts per ACN measure code")})},
		{Name: "list_nis2_duties", Description: "The duties towards ACN with their window, legal source and state (upcoming, open, overdue, done, " +
			"not_applicable, no_date = the date of listing is missing): registration, annual update, categorisation of activities and services, " +
			"changes within 14 days, CSIRT referent, start of the incident notification, baseline measures; and the organization's own duties. " +
			"uncertain marks what was not checked on an official text.",
			InputSchema: jsonSchema(map[string]interface{}{"state": propStr("Only this state"), "year": propInt("Only those due in this year")})},
		{Name: "update_nis2_duty", Description: "Prepare a duty: owner_id, note, reference (e.g. a protocol number). It cannot mark a duty done or not " +
			"applicable nor attach a receipt: a person does that in OpenEdge.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"key": propStr("Key of the duty, from list_nis2_duties"), "occurrence": propStr("Its occurrence (the year, once, …)"),
				"owner_id": propInt("Owner (user id; 0 removes)"), "note": propStr("Note"), "reference": propStr("Reference")}, []string{"key", "occurrence"})},
		{Name: "save_nis2_duty", Description: "Add something to do. With happened_on: a change of the data given to ACN, to communicate within 14 days " +
			"(note says what changed). Otherwise a duty of the organization's own: title, description, reference, recurrence (once, yearly), " +
			"start_on, due_on, owner_id; with duty_id: change it.",
			InputSchema: jsonSchema(map[string]interface{}{"happened_on": propStr("YYYY-MM-DD: when the data changed"), "note": propStr("What changed"),
				"duty_id": propInt("An own duty to change (custom_id of list_nis2_duties)"), "title": propStr("Title"), "description": propStr("Description"),
				"reference": propStr("Source or reference"), "recurrence": propStr("once or yearly"), "start_on": propStr("YYYY-MM-DD"), "due_on": propStr("YYYY-MM-DD"),
				"owner_id": propInt("Owner (user id)"), "ended": propBool("No longer due")})},
		{Name: "list_nis2_documents", Description: "The register of the documents the management bodies approve: type, title, state (draft, approved, " +
			"superseded), next review, ACN measure codes, versions with file hash and who approved them. With document_id: one document.",
			InputSchema: jsonSchema(map[string]interface{}{"document_id": propInt("One document")})},
		{Name: "save_nis2_document", Description: "Add or change a document of the register: doc_type (a key of the catalog, or other with type_label), " +
			"title, owner_id, measure_codes, next_review_on, note; new_version adds a draft version {version, location, change_note}. It never " +
			"approves: the approval is recorded in OpenEdge by the person who approves.",
			InputSchema: jsonSchema(map[string]interface{}{"document_id": propInt("A document to change"), "doc_type": propStr("Type"), "type_label": propStr("Own type, with doc_type other"),
				"title": propStr("Title"), "owner_id": propInt("Owner (user id)"), "measure_codes": propAny("[\"GV.PO-01\", …]"), "next_review_on": propStr("YYYY-MM-DD"),
				"note": propStr("Note"), "new_version": propAny("{version, location, change_note}")})},
		{Name: "list_nis2_suppliers", Description: "The supplier register: tax codes, country, CPV codes, relevance (ict, non_fungible, none, empty = to " +
			"assess) with the reason, services, remote access, linked OT assets, security contact, contract clauses, contract end, last and next " +
			"review. With supplier_id: one supplier with all its reviews.",
			InputSchema: jsonSchema(map[string]interface{}{"supplier_id": propInt("One supplier"), "relevance": propStr("relevant (ict and non_fungible), ict, non_fungible, none, unset"),
				"q": propStr("Text to look for")})},
		{Name: "save_nis2_supplier", Description: "Add or change a supplier: name, tax_code, vat_number, country, cpv_codes, relevance with " +
			"relevance_reason, services, remote_access with remote_note, contact_name/email/phone, contract_ref, contract_end, clauses, owner_id, " +
			"next_review_on, note, asset_ids (OT assets; replaces the list). The outcome of a risk review is recorded by a person.",
			InputSchema: jsonSchema(map[string]interface{}{"supplier_id": propInt("A supplier to change"), "fields": propAny("The fields to set; clauses: {incident_notice, " +
				"vulnerability_handling, audit_right, subcontractors, end_of_support, access_revocation: yes|no|na}")})},
		{Name: "list_nis2_training", Description: "The training log (person, group management|staff|specialist, course, date, expiry, valid) and the coverage: per " +
			"group how many people and how many with valid training, whose has expired, which users have none.",
			InputSchema: jsonSchema(map[string]interface{}{"group": propStr("management, staff, specialist"), "valid": propBool("Only valid (true) or expired (false) records")})},
		{Name: "save_nis2_training", Description: "Add or change a training record: user_id or person_name, role_group (management, staff, specialist), course, " +
			"provider, held_on, expires_on, hours, verified (how the learning was checked), note, left (no longer with the organization).",
			InputSchema: jsonSchema(map[string]interface{}{"training_id": propInt("A record to change"), "user_id": propInt("The user"), "person_name": propStr("Or a name"),
				"role_group": propStr("management, staff, specialist"), "course": propStr("Course"), "provider": propStr("Provider"), "held_on": propStr("YYYY-MM-DD"),
				"expires_on": propStr("YYYY-MM-DD"), "hours": propAny("Hours"), "verified": propStr("How it was checked, with what result"), "note": propStr("Note"),
				"left": propBool("No longer with the organization")})},
		{Name: "list_nis2_services", Description: "Activities and services with macro-area, relevance category (high, medium, low, minimal) and its reason, " +
			"the category ACN's model assigns beforehand (preassigned), linked sites, RTO/RPO, expected service level.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "save_nis2_service", Description: "Add or change an activity or service: name, description, macro_area (key of the catalog), category with " +
			"category_reason (required when it differs from the preassigned one), rto_hours, rpo_hours, level_name (a service level of the NIS2 " +
			"settings), site_ids, note.",
			InputSchema: jsonSchema(map[string]interface{}{"service_id": propInt("A service to change"), "fields": propAny("The fields to set")})},
		{Name: "get_nis2_registers_report", Description: "The report of the registers (duties, documents with approval and review, relevant suppliers, " +
			"training coverage, services) as PDF and/or XLSX, kept in the report archive and answered with a signed link.",
			InputSchema: jsonSchema(map[string]interface{}{"lang": propStr("it or en"), "formats": propAny("[\"pdf\", \"xlsx\"] (default pdf)")})},
	}
}

// nrSave posts a record, or puts it when its id is given.
func (s *mcpServer) nrSave(path string, id int, body map[string]interface{}) (string, error) {
	if len(body) == 0 {
		return "", fmt.Errorf("nothing to save: give the fields to set")
	}
	if id > 0 {
		return s.toolPut(fmt.Sprintf("%s/%d", path, id), body)
	}
	return s.toolPost(path, body)
}

//nolint:gocyclo // one case per tool
func (s *mcpServer) nis2RegisterTool(name string, args map[string]interface{}) (string, bool, error) {
	var out string
	var err error
	switch name {
	case "get_nis2_registers":
		out, err = s.nrOverview(args)
	case "list_nis2_duties":
		year := ""
		if y := intArg(args, "year"); y > 0 {
			year = strconv.Itoa(y)
		}
		out, err = s.toolGet("/api/nis2-registers/duties" + qlQuery("state", strArg(args, "state"), "year", year))
	case "update_nis2_duty":
		key, occ := strArg(args, "key"), strArg(args, "occurrence")
		body := pick(args, nrAgentDuty...)
		if !nrPathWord(key) || !nrPathWord(occ) || len(body) == 0 {
			return "", true, fmt.Errorf("key and occurrence from list_nis2_duties, and one of %s", strings.Join(nrAgentDuty, ", "))
		}
		out, err = s.toolPut(fmt.Sprintf("/api/nis2-registers/duties/%s/%s", key, occ), body)
	case "save_nis2_duty":
		if strArg(args, "happened_on") != "" {
			body := pick(args, nrChangeFields.names()...)
			body["duty"] = "change_14d"
			out, err = s.toolPost("/api/nis2-registers/changes", body)
			break
		}
		out, err = s.nrSave("/api/nis2-registers/custom-duties", intArg(args, "duty_id"), pick(args, nrOwnDuty.names()...))
	case "list_nis2_documents":
		path := "/api/nis2-registers/documents"
		if id := intArg(args, "document_id"); id > 0 {
			path = fmt.Sprintf("/api/nis2-registers/documents/%d", id)
		}
		out, err = s.toolGet(path)
	case "save_nis2_document":
		out, err = s.nrDocument(args)
	case "list_nis2_suppliers":
		path := "/api/nis2-registers/suppliers" + qlQuery("relevance", strArg(args, "relevance"), "q", strArg(args, "q"))
		if id := intArg(args, "supplier_id"); id > 0 {
			path = fmt.Sprintf("/api/nis2-registers/suppliers/%d", id)
		}
		out, err = s.toolGet(path)
	case "save_nis2_supplier":
		f, _ := args["fields"].(map[string]interface{})
		out, err = s.nrSave("/api/nis2-registers/suppliers", intArg(args, "supplier_id"), pick(f, nrSupplierFields.names()...))
	case "list_nis2_training":
		valid := ""
		if b, ok := args["valid"].(bool); ok {
			valid = strconv.FormatBool(b)
		}
		if out, err = s.toolGet("/api/nis2-registers/training" + nrTrainingQuery(strArg(args, "group"), valid)); err != nil {
			break
		}
		if cov, cerr := s.toolGet("/api/nis2-registers/training/coverage"); cerr == nil {
			out += "\n\nCoverage:\n" + cov
		}
	case "save_nis2_training":
		out, err = s.nrSave("/api/nis2-registers/training", intArg(args, "training_id"), pick(args, nrTrainingFields.names()...))
	case "list_nis2_services":
		out, err = s.toolGet("/api/nis2-registers/services")
	case "save_nis2_service":
		f, _ := args["fields"].(map[string]interface{})
		out, err = s.nrSave("/api/nis2-registers/services", intArg(args, "service_id"), pick(f, nrServiceFields.names()...))
	case "get_nis2_registers_report":
		out, err = s.toolPost("/api/nis2-registers/report", pick(args, "lang", "formats"))
	default:
		return "", false, nil
	}
	return out, true, err
}

// nrPathWord accepts what may stand in a path: a duty's key or occurrence.
func nrPathWord(v string) bool {
	return v != "" && v != "." && v != ".." && strings.Trim(v, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-:.") == ""
}

func (s *mcpServer) nrOverview(args map[string]interface{}) (string, error) {
	days := intArg(args, "days")
	if days <= 0 {
		days = 90
	}
	out, err := s.toolGet("/api/nis2-registers/summary")
	if err != nil {
		return "", err
	}
	due, err := s.toolGet("/api/nis2-registers/deadlines" + qlQuery("days", strconv.Itoa(days)))
	if err != nil {
		return "", err
	}
	out += fmt.Sprintf("\n\nDue within %d days:\n%s", days, due)
	if boolArg(args, "evidence") {
		ev, err := s.toolGet("/api/nis2-registers/evidence")
		if err != nil {
			return "", err
		}
		out += "\n\nEvidence per ACN measure code:\n" + ev
	}
	return out, nil
}

// nrDocument saves a document and, when asked, a new draft version of it.
func (s *mcpServer) nrDocument(args map[string]interface{}) (string, error) {
	id := intArg(args, "document_id")
	body := pick(args, nrDocFields.names()...)
	version, _ := args["new_version"].(map[string]interface{})
	var out string
	var err error
	if len(body) > 0 || version == nil {
		if out, err = s.nrSave("/api/nis2-registers/documents", id, body); err != nil {
			return "", err
		}
	}
	if version == nil {
		return out, nil
	}
	if id == 0 {
		var d struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal([]byte(out), &d); err != nil || d.ID == 0 {
			return out, fmt.Errorf("the document is saved, its version is not: no id in the answer")
		}
		id = d.ID
	}
	return s.toolPost(fmt.Sprintf("/api/nis2-registers/documents/%d/versions", id), pick(version, nrVersionFields.names()...))
}
