// Package validation generates the IQ/OQ documentation pack of the
// Compliance pack (docs/modules/COMPLIANCE.md): a TEMPLATE the customer's
// validation team completes, reviews and approves. It is not a
// certification and does not make a system validated.
package validation

// Requirement is one row of the traceability matrix: a regulatory clause,
// how the product meets it, and the automated tests that show it.
type Requirement struct {
	ID       string   `json:"id"`
	Clause   string   `json:"clause"`
	Text     string   `json:"text"`
	Feature  string   `json:"feature"`
	Tests    []string `json:"tests"`
	Customer string   `json:"customer,omitempty"` // what remains the customer's to do
}

// Test is an automated test the OQ scripts reference.
type Test struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Where  string `json:"where"`
	Expect string `json:"expected"`
}

// Tests are the automated acceptance and unit tests of the Compliance
// pack, as test/acceptance/compliance.sh and the Go tests name them.
var Tests = []Test{
	{"OQ-01", "A recipe load that requires a signature is refused without one", "test/acceptance/compliance.sh", "HTTP 428, code signature_required; nothing written to the PLC"},
	{"OQ-02", "The same load signed with password and TOTP is executed, audited and the signature is listed", "test/acceptance/compliance.sh", "HTTP 200; esign.sign in the audit trail; signature with printed name, UTC and local time, meaning"},
	{"OQ-03", "A wrong password or MFA code does not sign and counts towards the lockout", "test/acceptance/compliance.sh; internal/compliance/esign (TestEvaluateFlow)", "HTTP 403, code signature_reauth_failed / signature_mfa_required"},
	{"OQ-04", "Two-person rule: the author cannot approve their own record", "test/acceptance/compliance.sh; internal/compliance/esign (TestEvaluateFlow)", "HTTP 403, code signature_two_person; another user's approval accepted"},
	{"OQ-05", "The MCP server cannot sign", "test/acceptance/compliance.sh; services/cli (TestMCPNeverSigns)", "no signing tool; a signature sent with X-OpenEdge-Client: mcp refused with signature_not_interactive"},
	{"OQ-06", "UPDATE and DELETE on the audit trail are rejected by the database", "internal/compliance/chain (TestAuditTableIsAppendOnly)", "SQL error 42501"},
	{"OQ-07", "A record altered directly in the database is found by the verification, at its sequence number", "test/acceptance/compliance.sh; internal/compliance/chain (TestTamperIsDetected)", "verify ok=false, broken.seq = the altered record, kind hash_mismatch"},
	{"OQ-08", "Canonical form and hash chain", "internal/compliance/chain (TestCanonical*, TestWalker*)", "the Go canonical form equals the database's; a changed field, a removed or reordered record break the chain"},
	{"OQ-09", "A HACCP cold room above its limit raises an alarm and requires a corrective action, listed in the log", "test/acceptance/compliance.sh", "alarm_events row; deviation open; corrective action signed; HACCP log PDF lists it"},
	{"OQ-10", "HACCP limits and monitoring frequency", "internal/compliance/haccp (TestEvaluate, TestGaps)", "values on a limit are within; gaps longer than the frequency are reported"},
	{"OQ-11", "Retention archives, then deletes, outside the legal holds", "test/acceptance/compliance.sh; internal/compliance/retention (TestPurgeIntervals*)", "signed archive whose checksums verify; held rows kept"},
	{"OQ-12", "History integrity proof detects a changed value", "internal/compliance/retention (TestProofDetectsChange)", "verification lists the changed tag"},
	{"OQ-13", "Modules switched off answer 403; another organization sees nothing", "test/acceptance/compliance.sh", "403 module_disabled; 404 for the other organization's records"},
	{"OQ-14", "Signed anchor of the chain head verifies; a changed anchor does not", "internal/compliance/chain (TestAnchor)", "signature_valid true / false"},
}

// Matrix is the traceability matrix: 21 CFR Part 11 and EU GMP Annex 11.
var Matrix = []Requirement{
	{"R-01", "21 CFR 11.10(a); Annex 11 §4", "Validation of systems to ensure accuracy, reliability, consistent intended performance",
		"Automated acceptance and unit tests; this IQ/OQ template", []string{"OQ-01", "OQ-02", "OQ-07", "OQ-09", "OQ-11"},
		"Perform and document the validation (URS, risk assessment, IQ/OQ/PQ) for the intended use."},
	{"R-02", "21 CFR 11.10(b); Annex 11 §8", "Accurate and complete copies of records in human-readable and electronic form",
		"Audit trail viewer and CSV/JSON export; reports in PDF and Excel; signed archives with manifest", []string{"OQ-07", "OQ-11"}, ""},
	{"R-03", "21 CFR 11.10(c); Annex 11 §17", "Protection of records to enable their accurate and ready retrieval throughout the retention period",
		"Retention policies per data class, legal holds, signed archives before deletion, history integrity proofs", []string{"OQ-11", "OQ-12"},
		"Define retention periods; keep archives and anchors on storage outside the database; back up and test restores."},
	{"R-04", "21 CFR 11.10(d); Annex 11 §12.1", "Limiting system access to authorized individuals",
		"Users, roles and granular permissions per organization; MFA; account lockout; session timeout and re-authentication interval", []string{"OQ-03", "OQ-13"},
		"Grant access on need; enforce MFA where required; run the periodic access review."},
	{"R-05", "21 CFR 11.10(e); Annex 11 §9", "Secure, computer-generated, time-stamped audit trails of operator entries and actions that create, modify or delete records; changes do not obscure previous entries",
		"audit_logs hash-chained per organization by the database; UPDATE/DELETE/TRUNCATE rejected; every change through the API and every export recorded; signed daily anchors of the head kept outside the database", []string{"OQ-06", "OQ-07", "OQ-08", "OQ-14"},
		"Review the audit trail as part of record review; keep the external anchors."},
	{"R-06", "21 CFR 11.10(f)", "Operational system checks to enforce permitted sequencing of steps",
		"Signature-required actions; recipe load only when released (require_release); HACCP deviation requires a corrective action", []string{"OQ-01", "OQ-09"}, ""},
	{"R-07", "21 CFR 11.10(g)", "Authority checks", "Role and permission checks on every route; module gating", []string{"OQ-13"}, ""},
	{"R-08", "21 CFR 11.10(h)", "Device checks to determine the validity of the source of data input",
		"Per-organization MQTT logins and ACLs; edge API keys; tag/org ownership checks on writes", []string{"OQ-13"}, ""},
	{"R-09", "21 CFR 11.10(i); Annex 11 §2", "Persons who develop, maintain or use the system have education, training and experience",
		"—", []string{}, "Train users and keep training records."},
	{"R-10", "21 CFR 11.10(j)", "Written policies holding individuals accountable for actions initiated under their electronic signatures",
		"—", []string{}, "Adopt the policy; have each signer acknowledge it."},
	{"R-11", "21 CFR 11.10(k); Annex 11 §10", "Controls over systems documentation; change control",
		"Configuration snapshot in this pack; configuration changes recorded in the audit trail", []string{"OQ-07"},
		"Operate change control on the deployment (versions, configuration, updates)."},
	{"R-12", "21 CFR 11.50; Annex 11 §14", "Signed records show printed name, date and time, and meaning of the signature",
		"Signature record: printed name, UTC and local time, meaning, reason; shown in the UI and in exports", []string{"OQ-02"}, ""},
	{"R-13", "21 CFR 11.70; Annex 11 §14", "Signatures linked to their records so they cannot be excised, copied or transferred",
		"Signature stores the SHA-256 of the signed record's content; append-only table; signature event in the hash chain", []string{"OQ-02", "OQ-07"}, ""},
	{"R-14", "21 CFR 11.100(a)", "Each electronic signature unique to one individual, not reused or reassigned",
		"Unique usernames; shared accounts flagged and refused for signing", []string{"OQ-04"},
		"Do not share or reassign accounts; deactivate, never rename, leavers' accounts."},
	{"R-15", "21 CFR 11.100(b)-(c)", "Identity verified before assigning a signature; certification to the agency",
		"—", []string{}, "Verify identities; send the certification letter to FDA where applicable."},
	{"R-16", "21 CFR 11.200(a)", "Non-biometric signatures use at least two distinct components (ID and password); all components at each signing",
		"Every signature re-enters the password (and TOTP when MFA is on), within the action", []string{"OQ-02", "OQ-03"}, ""},
	{"R-17", "21 CFR 11.200(a)(2); 11.300", "Used only by their genuine owners; attempted use by others requires collaboration of two or more",
		"Re-authentication per signature; lockout; MCP/API keys/delegated tokens cannot sign", []string{"OQ-03", "OQ-05"}, ""},
	{"R-18", "21 CFR 11.300(a)-(e)", "Controls for identification codes and passwords: uniqueness, periodic revision, loss management, safeguards against unauthorized use",
		"Password policy (length, classes, maximum age), lockout with security events, MFA with recovery codes, periodic access review", []string{"OQ-03"},
		"Set the policy; manage lost tokens and recovery codes; review the security events."},
	{"R-19", "Annex 11 §7.1", "Data secured by physical and electronic means against damage; accessibility, readability and accuracy checked",
		"History integrity proofs; chain verification job; archives with checksums", []string{"OQ-07", "OQ-12"}, "Physical security of servers and backups."},
	{"R-20", "Annex 11 §7.2", "Regular back-ups; integrity and accuracy of backup data and the ability to restore checked",
		"scripts/backup.sh; chain verification after restore", []string{}, "Schedule backups, test restores, verify the chain after a restore."},
	{"R-21", "Annex 11 §11", "Periodic evaluation", "Access review workflow; verification history", []string{}, "Periodically evaluate the system and its validated state."},
	{"R-22", "Annex 11 §12.4", "Management systems for data and documents record the identity of operators entering, changing, confirming or deleting data with date and time",
		"Audit trail with user, organization, time and route of every change", []string{"OQ-07"}, ""},
	{"R-23", "Annex 11 §16", "Business continuity", "Active/standby (docs/deploy/HIGH_AVAILABILITY.md)", []string{}, "Define and test the continuity arrangements."},
	{"R-24", "Reg. (EC) 852/2004 art. 5 (HACCP)", "Critical control points with critical limits, monitoring, corrective actions, verification, records",
		"HACCP module: CCPs on tags or manual, deviations as alarms, corrective actions (signed), verifications, HACCP log report", []string{"OQ-09", "OQ-10"},
		"Carry out the hazard analysis and set the limits; train the operators."},
}
