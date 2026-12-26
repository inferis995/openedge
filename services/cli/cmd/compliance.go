package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// The Compliance pack (docs/modules/COMPLIANCE.md): the audit trail and its hash
// chain, signed anchors, retention and archives, integrity proofs, the
// validation pack, the signatures and their settings, access reviews and
// HACCP. Nothing here signs: an electronic signature is made by a person
// in the web interface, re-entering their password.

var (
	cmpOut, cmpFormat, cmpExportFormat, cmpPackFormat, cmpAction, cmpUser, cmpFrom, cmpTo, cmpFile, cmpRecordType, cmpRecordID, cmpMeanings, cmpTags, cmpStatus, cmpNote, cmpKind, cmpResult string
	cmpLimit, cmpCCP                                                                                                                                                                         int
	cmpRequired, cmpTwoPerson, cmpRelease                                                                                                                                                    bool
)

var complianceCmd = &cobra.Command{
	Use:   "compliance",
	Short: "Compliance pack: audit trail and chain verification, anchors, retention, signatures, access reviews, HACCP, validation pack",
}

func writeOrPrint(raw []byte, out string) {
	if out == "" || out == "-" {
		_, _ = os.Stdout.Write(raw)
		return
	}
	if err := os.WriteFile(out, raw, 0o600); err != nil {
		PrintError("%v", err)
	}
	fmt.Printf("saved %s (%d bytes)\n", out, len(raw))
}

func rawGet(path string) []byte {
	raw, err := GetClient().RawGet(path)
	if err != nil {
		PrintError("%v", err)
	}
	return raw
}

func cmpReadJSON(path string) interface{} {
	raw, err := os.ReadFile(path) // #nosec G304 -- a file the user names
	if err != nil {
		PrintError("%v", err)
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		PrintError("%s: %v", path, err)
	}
	return v
}

var complianceStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "The audit chain's head, its last verification and anchor, the signing key",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/audit/status") },
}

var complianceVerifyCmd = &cobra.Command{
	Use:   "verify",
	Short: "Verify the organization's audit chain now (and an anchor kept outside: --anchor file.json); exit 3 when broken",
	Run: func(cmd *cobra.Command, args []string) {
		body := map[string]interface{}{}
		if cmpFile != "" {
			body["anchor"] = cmpReadJSON(cmpFile)
		}
		raw, err := GetClient().RawPost("/api/compliance/audit/verify", body)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
		var res struct {
			Result struct {
				OK bool `json:"ok"`
			} `json:"result"`
		}
		if json.Unmarshal(raw, &res) == nil && !res.Result.OK {
			os.Exit(3)
		}
	},
}

func auditQuery() string {
	q := url.Values{}
	for k, v := range map[string]string{"action": cmpAction, "username": cmpUser, "from": cmpFrom, "to": cmpTo} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if cmpLimit > 0 {
		q.Set("limit", strconv.Itoa(cmpLimit))
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

var complianceAuditCmd = &cobra.Command{
	Use:   "audit",
	Short: "The audit trail, newest first, with each record's sequence number and hashes (--action tag. --user --from --to --limit)",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/audit/records" + auditQuery()) },
}

var complianceExportCmd = &cobra.Command{
	Use:   "export",
	Short: "Export the audit trail with its hashes: --format csv|jsonl -o file",
	Run: func(cmd *cobra.Command, args []string) {
		q := auditQuery()
		sep := "?"
		if q != "" {
			sep = "&"
		}
		writeOrPrint(rawGet("/api/compliance/audit/export"+q+sep+"format="+url.QueryEscape(cmpExportFormat)), cmpOut)
	},
}

var complianceAnchorsCmd = &cobra.Command{
	Use:   "anchors",
	Short: "The signed anchors of the chain's head",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/audit/anchors") },
}

var complianceAnchorCmd = &cobra.Command{
	Use:   "anchor",
	Short: "Sign the chain's head now and save the anchor outside the database (-o anchor.json)",
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawPost("/api/compliance/audit/anchors", map[string]interface{}{})
		if err != nil {
			PrintError("%v", err)
		}
		writeOrPrint([]byte(prettyJSON(raw)+"\n"), cmpOut)
	},
}

var complianceKeyCmd = &cobra.Command{
	Use:   "signing-key",
	Short: "The Ed25519 public key that checks anchors, archives and proofs, and its fingerprint",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/audit/signing-key") },
}

var complianceSignaturesCmd = &cobra.Command{
	Use:   "signatures",
	Short: "Electronic signatures: printed name, meaning, UTC and local time, record and its hash (--record-type --record-id; --format csv -o file)",
	Run: func(cmd *cobra.Command, args []string) {
		q := url.Values{}
		if cmpRecordType != "" {
			q.Set("record_type", cmpRecordType)
		}
		if cmpRecordID != "" {
			q.Set("record_id", cmpRecordID)
		}
		if cmpFormat == "csv" {
			writeOrPrint(rawGet("/api/compliance/signatures/export.csv?"+q.Encode()), cmpOut)
			return
		}
		getJSON("/api/compliance/signatures?" + q.Encode())
	},
}

var complianceSigActionsCmd = &cobra.Command{
	Use:   "signature-actions",
	Short: "Which actions require an electronic signature in this organization",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/signature-actions") },
}

var complianceSigActionSetCmd = &cobra.Command{
	Use:   "signature-action-set <action>",
	Short: "Require (or not) a signature for an action: --required --two-person --meanings approved,reviewed --tags 12,13 --require-release",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body := map[string]interface{}{"required": cmpRequired, "two_person": cmpTwoPerson, "require_release": cmpRelease}
		if cmpMeanings != "" {
			body["meanings"] = strings.Split(cmpMeanings, ",")
		}
		if cmpTags != "" {
			var ids []int
			for _, s := range strings.Split(cmpTags, ",") {
				n, err := strconv.Atoi(strings.TrimSpace(s))
				if err != nil {
					PrintError("--tags: %v", err)
				}
				ids = append(ids, n)
			}
			body["tag_ids"] = ids
		}
		var out interface{}
		if err := GetClient().Put("/api/compliance/signature-actions/"+url.PathEscape(args[0]), body, &out); err != nil {
			PrintError("%v", err)
		}
		raw, _ := json.Marshal(out)
		fmt.Println(prettyJSON(raw))
	},
}

var complianceReviewsCmd = &cobra.Command{
	Use:   "access-reviews",
	Short: "Periodic access reviews (signed off in the web interface)",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/access-reviews") },
}

var complianceRetentionCmd = &cobra.Command{Use: "retention", Short: "Retention policies, legal holds, archives"}

var complianceRetPoliciesCmd = &cobra.Command{
	Use:   "policies",
	Short: "Retention policies",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/retention/policies") },
}

var complianceRetPolicySaveCmd = &cobra.Command{
	Use:   "policy-save",
	Short: `Create a policy from a file: {"name":"Storico 5 anni","data_class":"history","retain_days":1825,"enabled":true}`,
	Run: func(cmd *cobra.Command, args []string) {
		postJSON("/api/compliance/retention/policies", cmpReadJSON(cmpFile))
	},
}

var complianceRetRunCmd = &cobra.Command{
	Use:   "run <policy-id>",
	Short: "Apply a policy now: archive (signed) then delete what it allows, outside the legal holds",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		postJSON(fmt.Sprintf("/api/compliance/retention/policies/%s/run", url.PathEscape(args[0])), map[string]interface{}{})
	},
}

var complianceHoldsCmd = &cobra.Command{
	Use:   "holds",
	Short: "Legal holds (active)",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/retention/holds") },
}

var complianceHoldCreateCmd = &cobra.Command{
	Use:   "hold-create",
	Short: `Place a legal hold from a file: {"name":"Ispezione 2026","data_class":"history","tag_ids":[12],"from":"2026-01-01T00:00:00Z"}`,
	Run: func(cmd *cobra.Command, args []string) {
		postJSON("/api/compliance/retention/holds", cmpReadJSON(cmpFile))
	},
}

var complianceHoldReleaseCmd = &cobra.Command{
	Use:   "hold-release <id>",
	Short: "Release a legal hold",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		postJSON(fmt.Sprintf("/api/compliance/retention/holds/%s/release", url.PathEscape(args[0])), map[string]interface{}{})
	},
}

var complianceArchivesCmd = &cobra.Command{
	Use:   "archives",
	Short: "Archives made before deleting",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/retention/archives") },
}

var complianceArchiveDownloadCmd = &cobra.Command{
	Use:   "archive-download <id>",
	Short: "Download an archive (zip with manifest.json, manifest.sig and the data): -o file.zip",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		writeOrPrint(rawGet(fmt.Sprintf("/api/compliance/retention/archives/%s/download", url.PathEscape(args[0]))), cmpOut)
	},
}

var complianceArchiveVerifyCmd = &cobra.Command{
	Use:   "archive-verify <id>",
	Short: "Check a stored archive: the manifest's signature and every file's checksum",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		getJSON(fmt.Sprintf("/api/compliance/retention/archives/%s/verify", url.PathEscape(args[0])))
	},
}

var complianceProofsCmd = &cobra.Command{
	Use:   "proofs",
	Short: "History integrity proofs (one per tag group and day)",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/compliance/integrity/proofs") },
}

var complianceProofVerifyCmd = &cobra.Command{
	Use:   "proof-verify <id>",
	Short: "Recompute a proof's day and say which tags changed",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		postJSON(fmt.Sprintf("/api/compliance/integrity/proofs/%s/verify", url.PathEscape(args[0])), map[string]interface{}{})
	},
}

var complianceValidationPackCmd = &cobra.Command{
	Use:   "validation-pack",
	Short: "The IQ/OQ documentation pack TEMPLATE (not a certification): --format md|pdf -o file",
	Run: func(cmd *cobra.Command, args []string) {
		f := cmpPackFormat
		if f == "" || f == "csv" || f == "jsonl" {
			f = "md"
		}
		writeOrPrint(rawGet("/api/compliance/validation-pack?format="+url.QueryEscape(f)), cmpOut)
	},
}

var complianceHACCPCmd = &cobra.Command{Use: "haccp", Short: "HACCP: control points, records, deviations, corrective actions"}

var complianceHACCPStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Every control point now and the deviations waiting for a corrective action",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/haccp/status") },
}

var complianceHACCPCCPsCmd = &cobra.Command{
	Use:   "ccps",
	Short: "Critical control points",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/haccp/ccps") },
}

var complianceHACCPSaveCmd = &cobra.Command{
	Use:   "ccp-save",
	Short: `Create a control point from a file: {"name":"Cella 1","kind":"cold_room","tag_id":12,"limit_max":4,"interval_minutes":15,"deviation_delay_s":300}`,
	Run: func(cmd *cobra.Command, args []string) {
		postJSON("/api/haccp/ccps", cmpReadJSON(cmpFile))
	},
}

var complianceHACCPDevCmd = &cobra.Command{
	Use:   "deviations",
	Short: "Deviations (--status open|action_recorded|closed) with their corrective actions",
	Run: func(cmd *cobra.Command, args []string) {
		getJSON("/api/haccp/deviations?status=" + url.QueryEscape(cmpStatus))
	},
}

var complianceHACCPRecordsCmd = &cobra.Command{
	Use:   "records",
	Short: "Monitoring records (--ccp N --from --to)",
	Run: func(cmd *cobra.Command, args []string) {
		q := url.Values{}
		if cmpCCP > 0 {
			q.Set("ccp_id", strconv.Itoa(cmpCCP))
		}
		if cmpFrom != "" {
			q.Set("from", cmpFrom)
		}
		if cmpTo != "" {
			q.Set("to", cmpTo)
		}
		getJSON("/api/haccp/records?" + q.Encode())
	},
}

var complianceHACCPReadingCmd = &cobra.Command{
	Use:   "reading <ccp-id> <value>",
	Short: "Record a reading taken by hand (--note)",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		v, err := strconv.ParseFloat(strings.Replace(args[1], ",", ".", 1), 64)
		if err != nil {
			PrintError("value: %v", err)
		}
		postJSON(fmt.Sprintf("/api/haccp/ccps/%s/readings", url.PathEscape(args[0])), map[string]interface{}{"value": v, "note": cmpNote})
	},
}

var complianceHACCPChecksCmd = &cobra.Command{
	Use:   "checks",
	Short: "Checks made on the control points: calibrations, record reviews, observations",
	Run:   func(cmd *cobra.Command, args []string) { getJSON("/api/haccp/verifications") },
}

var complianceHACCPCheckCmd = &cobra.Command{
	Use:   "check <ccp-id>",
	Short: "Record a check on a control point (--kind record_review|calibration|observation|other --result ok|not_ok --note)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		id, err := strconv.Atoi(args[0])
		if err != nil {
			PrintError("ccp-id: %v", err)
		}
		postJSON("/api/haccp/verifications", map[string]interface{}{"ccp_id": id, "kind": cmpKind, "result": cmpResult, "note": cmpNote})
	},
}

func init() {
	complianceVerifyCmd.Flags().StringVar(&cmpFile, "anchor", "", "An anchor JSON kept outside the system, checked against the chain")
	for _, c := range []*cobra.Command{complianceAuditCmd, complianceExportCmd} {
		c.Flags().StringVar(&cmpAction, "action", "", "Actions starting with this (tag., esign.sign)")
		c.Flags().StringVar(&cmpUser, "user", "", "Username")
		c.Flags().StringVar(&cmpFrom, "from", "", "From (RFC 3339 or YYYY-MM-DD)")
		c.Flags().StringVar(&cmpTo, "to", "", "To (RFC 3339 or YYYY-MM-DD)")
		c.Flags().IntVar(&cmpLimit, "limit", 0, "At most this many records")
	}
	for _, c := range []*cobra.Command{complianceExportCmd, complianceAnchorCmd, complianceSignaturesCmd, complianceArchiveDownloadCmd, complianceValidationPackCmd} {
		c.Flags().StringVarP(&cmpOut, "output", "o", "", "Write to this file")
	}
	complianceExportCmd.Flags().StringVar(&cmpExportFormat, "format", "csv", "csv or jsonl")
	complianceSignaturesCmd.Flags().StringVar(&cmpFormat, "format", "", "csv: export")
	complianceValidationPackCmd.Flags().StringVar(&cmpPackFormat, "format", "md", "md or pdf")
	complianceSignaturesCmd.Flags().StringVar(&cmpRecordType, "record-type", "", "recipe, tag_write, alarm, production_order, haccp_deviation, report, access_review…")
	complianceSignaturesCmd.Flags().StringVar(&cmpRecordID, "record-id", "", "The record's id")
	complianceSigActionSetCmd.Flags().BoolVar(&cmpRequired, "required", false, "The action requires a signature")
	complianceSigActionSetCmd.Flags().BoolVar(&cmpTwoPerson, "two-person", false, "The record's author cannot sign it")
	complianceSigActionSetCmd.Flags().BoolVar(&cmpRelease, "require-release", false, "recipe.load: only recipes released (signed) as they are")
	complianceSigActionSetCmd.Flags().StringVar(&cmpMeanings, "meanings", "", "Allowed meanings, comma-separated")
	complianceSigActionSetCmd.Flags().StringVar(&cmpTags, "tags", "", "tag.write: the GxP tags (ids, comma-separated); none: every tag")
	for _, c := range []*cobra.Command{complianceRetPolicySaveCmd, complianceHoldCreateCmd, complianceHACCPSaveCmd} {
		c.Flags().StringVarP(&cmpFile, "file", "f", "", "JSON file")
		_ = c.MarkFlagRequired("file")
	}
	complianceHACCPDevCmd.Flags().StringVar(&cmpStatus, "status", "", "open, action_recorded, closed")
	complianceHACCPRecordsCmd.Flags().IntVar(&cmpCCP, "ccp", 0, "Control point id")
	complianceHACCPRecordsCmd.Flags().StringVar(&cmpFrom, "from", "", "From")
	complianceHACCPRecordsCmd.Flags().StringVar(&cmpTo, "to", "", "To")
	complianceHACCPReadingCmd.Flags().StringVar(&cmpNote, "note", "", "A note")
	complianceHACCPCheckCmd.Flags().StringVar(&cmpKind, "kind", "record_review", "record_review, calibration, observation, other")
	complianceHACCPCheckCmd.Flags().StringVar(&cmpResult, "result", "ok", "ok or not_ok")
	complianceHACCPCheckCmd.Flags().StringVar(&cmpNote, "note", "", "What was found")

	complianceRetentionCmd.AddCommand(complianceRetPoliciesCmd, complianceRetPolicySaveCmd, complianceRetRunCmd, complianceHoldsCmd,
		complianceHoldCreateCmd, complianceHoldReleaseCmd, complianceArchivesCmd, complianceArchiveDownloadCmd, complianceArchiveVerifyCmd)
	complianceHACCPCmd.AddCommand(complianceHACCPStatusCmd, complianceHACCPCCPsCmd, complianceHACCPSaveCmd, complianceHACCPDevCmd,
		complianceHACCPRecordsCmd, complianceHACCPReadingCmd, complianceHACCPChecksCmd, complianceHACCPCheckCmd)
	complianceCmd.AddCommand(complianceStatusCmd, complianceVerifyCmd, complianceAuditCmd, complianceExportCmd, complianceAnchorsCmd,
		complianceAnchorCmd, complianceKeyCmd, complianceSignaturesCmd, complianceSigActionsCmd, complianceSigActionSetCmd,
		complianceReviewsCmd, complianceRetentionCmd, complianceProofsCmd, complianceProofVerifyCmd, complianceValidationPackCmd,
		complianceHACCPCmd)
	rootCmd.AddCommand(complianceCmd)
}

// ---- MCP ---------------------------------------------------------------------

// complianceTools are the Compliance pack's MCP tools. None signs, and none
// can: a signature needs a person re-entering their password in the web
// interface, and the core API refuses any signature from the MCP server.
func complianceTools() []mcpTool {
	return []mcpTool{
		{
			Name: "verify_audit_chain",
			Description: "Verify the organization's tamper-evident audit trail now (data_integrity module): walks the hash chain " +
				"from its first record to its head and checks the signed anchors. ok=false names the first broken link " +
				"(sequence number, record id, kind: hash_mismatch = a record changed, link_mismatch or sequence_gap = " +
				"records removed or replaced, head_mismatch = records removed at the end).",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "list_audit_trail",
			Description: "The organization's audit trail, newest first: who did what and when (logins, changes, writes, acks, " +
				"signatures, exports), each record's sequence number and hashes.",
			InputSchema: jsonSchema(map[string]interface{}{
				"action":   propStr("Only actions starting with this (tag., esign.sign, alarm.)"),
				"username": propStr("Only this user"),
				"from":     propStr("From (RFC 3339 or YYYY-MM-DD)"),
				"to":       propStr("To (RFC 3339 or YYYY-MM-DD)"),
				"limit":    propInt("At most this many (default 50)"),
			}),
		},
		{
			Name: "list_signatures",
			Description: "Electronic signatures (esignature module): printed name, meaning, UTC and local time, action, record " +
				"and the hash of the content signed. Read-only: this server never signs.",
			InputSchema: jsonSchema(map[string]interface{}{
				"record_type": propStr("recipe, tag_write, alarm, production_order, haccp_deviation, report, access_review, haccp_log, validation_pack"),
				"record_id":   propStr("The record's id"),
				"action":      propStr("recipe.load, recipe.release, tag.write, alarm.close, order.complete, haccp.corrective_action, record.approve, access_review.sign"),
			}),
		},
		{
			Name:        "list_signature_actions",
			Description: "Which actions require an electronic signature in this organization, with the two-person rule, the allowed meanings and the GxP tags.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "get_haccp_status",
			Description: "HACCP (haccp module): every critical control point now (last record, within limits, due), and the " +
				"deviations waiting for a corrective action.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name:        "list_haccp_deviations",
			Description: "HACCP deviations with their corrective actions (what was done, by whom, product disposition, signature).",
			InputSchema: jsonSchema(map[string]interface{}{"status": propStr("open (action required), action_recorded, closed")}),
		},
		{
			Name:        "list_retention_policies",
			Description: "Retention policies (data_integrity module) with their last run, and the active legal holds.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
		{
			Name: "verify_history_integrity",
			Description: "History integrity proofs: without proof_id the latest proofs (one per tag group and day); with proof_id " +
				"the day recomputed and the tags whose stored history changed since.",
			InputSchema: jsonSchema(map[string]interface{}{"proof_id": propInt("A proof to verify (optional)")}),
		},
		{
			Name:        "list_access_reviews",
			Description: "Periodic access reviews (esignature module): open and completed, who signed them off. Signing off is done by an administrator in the web interface.",
			InputSchema: jsonSchema(map[string]interface{}{}),
		},
	}
}

func (s *mcpServer) complianceTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "verify_audit_chain":
		out, err := s.toolPost("/api/compliance/audit/verify", map[string]interface{}{})
		return out, true, err
	case "list_audit_trail":
		q := url.Values{}
		for _, k := range []string{"action", "username", "from", "to"} {
			if v := strArg(args, k); v != "" {
				q.Set(k, v)
			}
		}
		limit := intArg(args, "limit")
		if limit <= 0 {
			limit = 50
		}
		q.Set("limit", strconv.Itoa(limit))
		out, err := s.toolGet("/api/compliance/audit/records?" + q.Encode())
		return out, true, err
	case "list_signatures":
		q := url.Values{}
		for _, k := range []string{"record_type", "record_id", "action"} {
			if v := strArg(args, k); v != "" {
				q.Set(k, v)
			}
		}
		out, err := s.toolGet("/api/compliance/signatures?" + q.Encode())
		return out, true, err
	case "list_signature_actions":
		out, err := s.toolGet("/api/compliance/signature-actions")
		return out, true, err
	case "get_haccp_status":
		out, err := s.toolGet("/api/haccp/status")
		return out, true, err
	case "list_haccp_deviations":
		out, err := s.toolGet("/api/haccp/deviations?status=" + url.QueryEscape(strArg(args, "status")))
		return out, true, err
	case "list_retention_policies":
		pol, err := s.toolGet("/api/compliance/retention/policies")
		if err != nil {
			return "", true, err
		}
		holds, err := s.toolGet("/api/compliance/retention/holds")
		if err != nil {
			return "", true, err
		}
		return "Policies:\n" + pol + "\nActive legal holds:\n" + holds, true, nil
	case "verify_history_integrity":
		if id := intArg(args, "proof_id"); id > 0 {
			out, err := s.toolPost(fmt.Sprintf("/api/compliance/integrity/proofs/%d/verify", id), map[string]interface{}{})
			return out, true, err
		}
		out, err := s.toolGet("/api/compliance/integrity/proofs")
		return out, true, err
	case "list_access_reviews":
		out, err := s.toolGet("/api/compliance/access-reviews")
		return out, true, err
	}
	return "", false, nil
}
