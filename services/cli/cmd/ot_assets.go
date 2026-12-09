package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// The OT asset inventory, its vulnerabilities and the IEC 62443 zones and
// conduits (openedge ot; modules ot_assets and ot_zones of the Sicurezza
// OT pack, docs/modules/OT_ASSETS.md).

var (
	otQ, otRole, otStatus, otMap, otLang, otFormat, otName, otDesc, otDirection, otNote string
	otZone, otAsset, otOwner, otSL, otA, otB, otMinConf                                 int
	otRules                                                                             []string
	otVulnerable, otKEV, otOverwrite, otPublic, otDryRun, otOn, otOff, otRun            bool
)

var otCmd = &cobra.Command{Use: "ot", Aliases: []string{"ot-assets"},
	Short: "OT asset inventory, vulnerabilities (CSAF), zones and conduits (IEC 62443-3-2)"}

// uploadFiles posts files as multipart (field "files", plus form values).
func uploadFiles(path string, files []string, form map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range form {
		_ = mw.WriteField(k, v)
	}
	for _, f := range files {
		data, err := os.ReadFile(f) //nolint:gosec // a file the user names
		if err != nil {
			return nil, err
		}
		fw, err := mw.CreateFormFile("files", filepath.Base(f))
		if err != nil {
			return nil, err
		}
		_, _ = fw.Write(data)
	}
	_ = mw.Close()
	return GetClient().Do("POST", path, buf.Bytes(), mw.FormDataContentType())
}

var otAssetsCmd = &cobra.Command{
	Use: "assets", Short: "The inventory (--q, --role, --zone, --vulnerable)",
	RunE: func(cmd *cobra.Command, args []string) error {
		zone := ""
		if otZone > 0 {
			zone = strconv.Itoa(otZone)
		}
		return getPrint("/api/ot-assets" + qlQuery("q", otQ, "role", otRole, "zone_id", zone, "vulnerable", strconv.FormatBool(otVulnerable)))
	},
}

var otAssetCmd = &cobra.Command{
	Use: "asset <id>", Short: "One asset: fields with their sources, values waiting, flows, vulnerabilities", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/ot-assets/" + args[0]) },
}

var otSyncCmd = &cobra.Command{
	Use: "sync", Short: "Merge what OpenEdge knows (gateways, BACnet devices, identities read) into the inventory",
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/ot-assets/sync", map[string]interface{}{})
	},
}

// parseMapping reads "0=name,1=ip" or "Nome=name,IP=ip" against the headers.
func parseMapping(s string, headers []string, suggested map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range suggested {
		out[k] = v
	}
	if strings.TrimSpace(s) == "" {
		return out, nil
	}
	for _, part := range strings.Split(s, ",") {
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			return nil, fmt.Errorf("--map: column=field, comma-separated")
		}
		col := strings.TrimSpace(kv[0])
		if _, err := strconv.Atoi(col); err != nil {
			found := false
			for i, h := range headers {
				if strings.EqualFold(strings.TrimSpace(h), col) {
					col, found = strconv.Itoa(i), true
				}
			}
			if !found {
				return nil, fmt.Errorf("--map: no column %q", kv[0])
			}
		}
		out[col] = strings.TrimSpace(kv[1])
	}
	return out, nil
}

var otImportCmd = &cobra.Command{
	Use:   "import <file.csv|file.xlsx>",
	Short: "Import assets from a CSV/XLSX file: the columns mapped by their header (--map \"Col=field,…\" to correct), --dry-run shows the preview",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := uploadFiles("/api/ot-assets/import/preview", args, nil)
		if err != nil {
			return err
		}
		var p struct {
			ImportID int64             `json:"import_id"`
			Headers  []string          `json:"headers"`
			Mapping  map[string]string `json:"mapping"`
			Total    int               `json:"total"`
		}
		if err = json.Unmarshal(raw, &p); err != nil {
			return err
		}
		m, err := parseMapping(otMap, p.Headers, p.Mapping)
		if err != nil {
			return err
		}
		if otDryRun {
			fmt.Println(prettyJSON(raw))
			return nil
		}
		return postPrint(fmt.Sprintf("/api/ot-assets/import/%d/commit", p.ImportID), map[string]interface{}{"mapping": m, "overwrite_locked": otOverwrite})
	},
}

var otZeekCmd = &cobra.Command{
	Use: "zeek <log>…", Short: "Import Zeek/Malcolm/ICSNPP logs (conn, known_*, dhcp, software, modbus, s7comm, enip, cip_identity, bacnet, dnp3…; TSV or JSON, .gz too)",
	Args: cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := uploadFiles("/api/ot-assets/import/zeek", args, map[string]string{"include_public": strconv.FormatBool(otPublic)})
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var otAdvisoriesCmd = &cobra.Command{
	Use: "advisories [file.json…]", Short: "The CSAF advisories; with files, imports them (CSAF 2.0, or CISA's KEV catalog) and matches the inventory",
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return getPrint("/api/ot-assets/advisories")
		}
		raw, err := uploadFiles("/api/ot-assets/advisories", args, nil)
		if err != nil {
			return err
		}
		fmt.Println(prettyJSON(raw))
		return nil
	},
}

var otVulnsCmd = &cobra.Command{
	Use: "vulns", Short: "Vulnerabilities matched to the assets (--status suggested,confirmed,dismissed, --kev, --asset, --zone, --min-confidence)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/ot-assets/vulnerabilities" + qlQuery("status", otStatus, "kev", strconv.FormatBool(otKEV),
			"asset_id", strconv.Itoa(otAsset), "zone_id", strconv.Itoa(otZone), "min_confidence", strconv.Itoa(otMinConf)))
	},
}

func decideCmd(use, status string) *cobra.Command {
	return &cobra.Command{Use: use + " <match id>", Short: "Mark a matched vulnerability " + status + " (--note)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var out map[string]interface{}
			if err := GetClient().Put("/api/ot-assets/vulnerabilities/"+args[0], map[string]interface{}{"status": status, "note": otNote}, &out); err != nil {
				return err
			}
			b, _ := json.MarshalIndent(out, "", "  ")
			fmt.Println(string(b))
			return nil
		}}
}

var otActionCmd = &cobra.Command{
	Use: "action <match id>", Short: "Make a remediation action of a confirmed vulnerability (--owner user id)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		body := map[string]interface{}{}
		if otOwner > 0 {
			body["owner_id"] = otOwner
		}
		return postPrint("/api/ot-assets/vulnerabilities/"+args[0]+"/action", body)
	},
}

var otIdentifyCmd = &cobra.Command{
	Use: "identify [gateway id]", Short: "The drivers' identify step: list; --on/--off switches it for a gateway, --run asks for it now",
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return getPrint("/api/ot-assets/identify")
		}
		if otOn || otOff {
			var out map[string]interface{}
			if err := GetClient().Put("/api/ot-assets/identify/"+args[0], map[string]interface{}{"enabled": otOn}, &out); err != nil {
				return err
			}
			fmt.Printf("identify %s for gateway %s\n", map[bool]string{true: "on", false: "off"}[otOn], args[0])
		}
		if otRun {
			return postPrint("/api/ot-assets/identify/"+args[0]+"/run", map[string]interface{}{})
		}
		return nil
	},
}

var otZonesCmd = &cobra.Command{
	Use: "zones", Short: "The zones (SL-T, assets, vulnerabilities, findings, assessments that refer to them)",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/ot-zones") },
}

var otZoneCmd = &cobra.Command{
	Use: "zone-create", Short: "Create a zone (--name, --sl 1-4, --description)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/ot-zones", map[string]interface{}{"name": otName, "sl_target": otSL, "description": otDesc})
	},
}

var otMoveCmd = &cobra.Command{
	Use: "zone-assets <zone id> <asset id>…", Short: "Put assets in a zone (zone 0: out of any zone)", Args: cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		zone, err := strconv.Atoi(args[0])
		if err != nil {
			return err
		}
		ids := []int{}
		for _, a := range args[1:] {
			n, err := strconv.Atoi(a)
			if err != nil {
				return err
			}
			ids = append(ids, n)
		}
		return postPrint("/api/ot-zones/assets", map[string]interface{}{"zone_id": zone, "asset_ids": ids})
	},
}

// parseRules reads "s7comm:102/tcp", "https", "502", ":161/udp".
func parseRules(in []string) ([]map[string]interface{}, error) {
	var out []map[string]interface{}
	for _, r := range in {
		svc, rest := r, ""
		if i := strings.IndexByte(r, ':'); i >= 0 {
			svc, rest = r[:i], r[i+1:]
		} else if _, err := strconv.Atoi(strings.SplitN(r, "/", 2)[0]); err == nil {
			svc, rest = "", r
		}
		rule := map[string]interface{}{"service": strings.TrimSpace(svc)}
		if rest != "" {
			pt := strings.SplitN(rest, "/", 2)
			if pt[0] != "" {
				n, err := strconv.Atoi(pt[0])
				if err != nil {
					return nil, fmt.Errorf("rule %q: service:port/transport", r)
				}
				rule["port"] = n
			}
			if len(pt) == 2 {
				rule["transport"] = pt[1]
			}
		}
		out = append(out, rule)
	}
	return out, nil
}

var otConduitsCmd = &cobra.Command{
	Use: "conduits", Short: "The conduits between zones",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/ot-zones/conduits") },
}

var otConduitCmd = &cobra.Command{
	Use: "conduit-create", Short: "Create a conduit (--a zone, --b zone, --direction a_to_b|b_to_a|both, --rule s7comm:102/tcp repeated, --name)",
	RunE: func(cmd *cobra.Command, args []string) error {
		rules, err := parseRules(otRules)
		if err != nil {
			return err
		}
		return postPrint("/api/ot-zones/conduits", map[string]interface{}{"name": otName, "zone_a": otA, "zone_b": otB, "direction": otDirection,
			"rules": rules})
	},
}

var otFindingsCmd = &cobra.Command{
	Use: "findings", Short: "Flows of the imported Zeek logs that cross zones outside the conduits",
	RunE: func(cmd *cobra.Command, args []string) error { return getPrint("/api/ot-zones/findings") },
}

var otReportCmd = &cobra.Command{
	Use: "report", Short: "The inventory, vulnerabilities by zone, zones and conduits (--lang it|en, --format pdf|xlsx, -o file)",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/ot-assets/report.pdf" + qlQuery("lang", otLang, "format", otFormat))
		if err != nil {
			return err
		}
		f := otFormat
		if f == "" {
			f = "pdf"
		}
		return writeOutput(raw, "ot-assets."+f)
	},
}

var otExportCmd = &cobra.Command{
	Use: "export", Short: "The inventory as CSV (-o file)",
	RunE: func(cmd *cobra.Command, args []string) error {
		raw, err := GetClient().RawGet("/api/ot-assets/export.csv" + qlQuery("lang", otLang))
		if err != nil {
			return err
		}
		return writeOutput(raw, "ot-assets.csv")
	},
}

func init() {
	otAssetsCmd.Flags().StringVar(&otQ, "q", "", "name, address, vendor, model, serial")
	otAssetsCmd.Flags().StringVar(&otRole, "role", "", "plc, hmi, rtu, switch, firewall…")
	otAssetsCmd.Flags().IntVar(&otZone, "zone", 0, "zone id")
	otAssetsCmd.Flags().BoolVar(&otVulnerable, "vulnerable", false, "only assets with vulnerabilities")
	otImportCmd.Flags().StringVar(&otMap, "map", "", "column=field,… (by header or index) over the suggested mapping")
	otImportCmd.Flags().BoolVar(&otOverwrite, "overwrite", false, "replace the values set by hand (otherwise they wait to be accepted)")
	otImportCmd.Flags().BoolVar(&otDryRun, "dry-run", false, "show the preview and the mapping, import nothing")
	otZeekCmd.Flags().BoolVar(&otPublic, "include-public", false, "keep hosts outside the private ranges")
	otVulnsCmd.Flags().StringVar(&otStatus, "status", "", "suggested, confirmed, dismissed (comma-separated)")
	otVulnsCmd.Flags().BoolVar(&otKEV, "kev", false, "only known exploited")
	otVulnsCmd.Flags().IntVar(&otAsset, "asset", 0, "asset id")
	otVulnsCmd.Flags().IntVar(&otZone, "zone", 0, "zone id")
	otVulnsCmd.Flags().IntVar(&otMinConf, "min-confidence", 0, "0-100")
	otActionCmd.Flags().IntVar(&otOwner, "owner", 0, "owner (user id)")
	otIdentifyCmd.Flags().BoolVar(&otOn, "on", false, "switch the identify step on for the gateway")
	otIdentifyCmd.Flags().BoolVar(&otOff, "off", false, "switch it off")
	otIdentifyCmd.Flags().BoolVar(&otRun, "run", false, "ask the driver now")
	otZoneCmd.Flags().StringVar(&otName, "name", "", "zone name")
	otZoneCmd.Flags().IntVar(&otSL, "sl", 2, "target security level 1-4")
	otZoneCmd.Flags().StringVar(&otDesc, "description", "", "description")
	otConduitCmd.Flags().StringVar(&otName, "name", "", "conduit name")
	otConduitCmd.Flags().IntVar(&otA, "a", 0, "first zone id")
	otConduitCmd.Flags().IntVar(&otB, "b", 0, "second zone id")
	otConduitCmd.Flags().StringVar(&otDirection, "direction", "both", "a_to_b, b_to_a or both")
	otConduitCmd.Flags().StringArrayVar(&otRules, "rule", nil, "service:port/transport (repeat; parts may be empty)")
	otReportCmd.Flags().StringVar(&otLang, "lang", "it", "it or en")
	otReportCmd.Flags().StringVar(&otFormat, "format", "pdf", "pdf or xlsx")
	otExportCmd.Flags().StringVar(&otLang, "lang", "it", "it (;) or en (,)")
	for _, c := range []*cobra.Command{otReportCmd, otExportCmd} {
		c.Flags().StringVarP(&qlOutput, "output", "o", "", "file (- for stdout)")
	}
	confirm, dismiss := decideCmd("confirm", "confirmed"), decideCmd("dismiss", "dismissed")
	for _, c := range []*cobra.Command{confirm, dismiss} {
		c.Flags().StringVar(&otNote, "note", "", "why")
	}
	otCmd.AddCommand(otAssetsCmd, otAssetCmd, otSyncCmd, otImportCmd, otZeekCmd, otAdvisoriesCmd, otVulnsCmd, confirm, dismiss, otActionCmd,
		otIdentifyCmd, otZonesCmd, otZoneCmd, otMoveCmd, otConduitsCmd, otConduitCmd, otFindingsCmd, otReportCmd, otExportCmd)
	var quiet func(c *cobra.Command)
	quiet = func(c *cobra.Command) {
		c.SilenceUsage, c.SilenceErrors = true, true
		for _, s := range c.Commands() {
			quiet(s)
		}
	}
	quiet(otCmd)
	rootCmd.AddCommand(otCmd)
}

// ---- MCP --------------------------------------------------------------------

func otAssetTools() []mcpTool {
	return []mcpTool{
		{Name: "list_ot_assets", Description: "The OT asset inventory (module ot_assets): name, role (plc, hmi, rtu, switch, firewall…), vendor, model, " +
			"firmware, IP/MAC, protocols and ports, zone, criticality 1-5, lifecycle, sources (openedge, identify, csv, zeek), last seen, " +
			"vulnerabilities, KEV, exposure 0-100. With asset_id: one asset with each field's source, the values waiting for a person " +
			"(a field set by hand is never overwritten), flows and vulnerabilities.",
			InputSchema: jsonSchema(map[string]interface{}{"asset_id": propInt("One asset"), "q": propStr("Name, address, vendor, model, serial"),
				"role": propStr("Role"), "zone_id": propInt("Zone"), "vulnerable": propBool("Only those with vulnerabilities"), "limit": propInt("At most")})},
		{Name: "sync_ot_assets", Description: "Merge what OpenEdge knows into the inventory: each gateway's device (address, protocol, port), the " +
			"BACnet devices found, the identities the drivers read (the identify step), then match the advisories again.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "import_ot_assets", Description: "Import assets from a CSV (or the text of one): the columns are mapped by their header in Italian or " +
			"English (name, vendor, model, firmware, IP, MAC, role, criticality, zone, site, area, line, protocols, ports, serial, notes…); " +
			"mapping {column index: field} corrects it; preview_only answers the preview. Merged by serial, MAC, IP; values set by hand wait " +
			"as pending unless overwrite_locked.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"content": propStr("The CSV text"), "filename": propStr("Name (assets.csv)"),
				"mapping": propAny("{\"0\": \"name\", \"3\": \"ip\"}"), "overwrite_locked": propBool("Replace values set by hand"),
				"preview_only": propBool("Only the preview")}, []string{"content"})},
		{Name: "import_zeek_logs", Description: "Import Zeek/Malcolm/ICSNPP logs (TSV or JSON lines): conn.log gives hosts and flows, known_* and " +
			"dhcp names and services, cip_identity / bacnet_discovery / Modbus device identification the identity a device gave on the wire, " +
			"protocol logs (modbus, s7comm, enip, bacnet, dnp3…) the protocols. Hosts merged by MAC then IP; private ranges only unless " +
			"include_public. Nothing is captured: logs only.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"files": propAny("[{filename, content}]"), "include_public": propBool("Keep public addresses")},
				[]string{"files"})},
		{Name: "import_csaf_advisories", Description: "Import CSAF 2.0 security advisories (Siemens ProductCERT, Schneider, Rockwell, CISA ICS…) or " +
			"CISA's KEV catalog, and match them to the inventory: vendor, product (order number, CPE, model, family) and firmware in the " +
			"affected range; each match is suggested with its confidence and reasons for a person to confirm or dismiss.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"content": propStr("The JSON document"), "filename": propStr("Name")}, []string{"content"})},
		{Name: "list_ot_vulnerabilities", Description: "Vulnerabilities matched to the assets: asset, zone, CVE, CVSS v3/v4, severity, KEV, the " +
			"advisory and product, match confidence and reasons, status (suggested, confirmed, dismissed), remediation, the action made of it, " +
			"exposure 0-100 (CVSS × criticality × KEV × zone SL-T × reachability), highest first.",
			InputSchema: jsonSchema(map[string]interface{}{"status": propStr("suggested, confirmed, dismissed (comma-separated)"), "asset_id": propInt("Asset"),
				"zone_id": propInt("Zone"), "kev": propBool("Only known exploited"), "min_confidence": propInt("0-100")})},
		{Name: "decide_ot_vulnerability", Description: "Confirm, dismiss or reopen a matched vulnerability (status confirmed, dismissed, suggested) " +
			"with a note.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"match_id": propInt("The match"), "status": propStr("confirmed, dismissed or suggested"),
				"note": propStr("Why")}, []string{"match_id", "status"})},
		{Name: "create_vulnerability_action", Description: "Make a remediation action (source vulnerability) of a confirmed vulnerability: one per " +
			"match, due in 30 days for a known exploited or critical one, 90 for high, 365 otherwise; owner_id a user of the organization.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"match_id": propInt("The match"), "owner_id": propInt("Owner"),
				"due_at": propStr("YYYY-MM-DD")}, []string{"match_id"})},
		{Name: "list_ot_zones", Description: "IEC 62443-3-2 zones (module ot_zones): SL-T, scope, assets, vulnerabilities, KEV, highest exposure, " +
			"findings, the assessments' zones that refer to them; and the conduits (zones, direction, allowed service/port/transport rules, " +
			"enforcing asset).",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "save_ot_zone", Description: "Create a zone (no zone_id) or change one: name, sl_target 1-4, description, site_id, area_id. " +
			"asset_ids puts those assets in it.",
			InputSchema: jsonSchema(map[string]interface{}{"zone_id": propInt("The zone to change"), "name": propStr("Name"), "sl_target": propInt("1-4"),
				"description": propStr("Description"), "site_id": propInt("Site"), "area_id": propInt("Area"), "asset_ids": propAny("Assets to put in it")})},
		{Name: "save_ot_conduit", Description: "Create a conduit (no conduit_id) or change one between zone_a and zone_b: direction a_to_b, b_to_a or " +
			"both; rules [{service, port, transport}] (an empty part is any; no rule: anything); enforced_by_asset_id (a firewall asset); sl_target.",
			InputSchema: jsonSchema(map[string]interface{}{"conduit_id": propInt("The conduit to change"), "name": propStr("Name"), "zone_a": propInt("Zone"),
				"zone_b": propInt("Zone"), "direction": propStr("a_to_b, b_to_a, both"), "rules": propAny("[{service, port, transport}]"),
				"enforced_by_asset_id": propInt("Firewall asset"), "sl_target": propInt("1-4"), "description": propStr("Description")})},
		{Name: "check_ot_conformance", Description: "Flows of the imported Zeek logs that cross two zones with no conduit, against the conduit's " +
			"direction, or with a service/port the conduit does not allow: from, to, zones, service, port, connections, last seen.",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "identify_ot_gateway", Description: "The drivers' identify step (read-only: S7 SZL, EtherNet/IP identity, BACnet device object, " +
			"SNMP system/ENTITY-MIB, OPC UA BuildInfo, Modbus device identification): without gateway_id the gateways and their settings; " +
			"enabled switches it for a gateway (off by default); run asks the driver now (at most once a minute).",
			InputSchema: jsonSchema(map[string]interface{}{"gateway_id": propInt("Gateway"), "enabled": propBool("Switch on or off"), "run": propBool("Ask now")})},
		{Name: "export_ot_inventory_report", Description: "The report of the inventory, the vulnerabilities by zone and the zones and conduits with " +
			"their diagram and conformance (lang it or en, format pdf or xlsx), kept in the report archive and answered with a signed link.",
			InputSchema: jsonSchema(map[string]interface{}{"lang": propStr("it or en"), "format": propStr("pdf or xlsx")})},
	}
}

//nolint:gocyclo // one case per tool
func (s *mcpServer) otAssetTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_ot_assets":
		if id := intArg(args, "asset_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/ot-assets/%d", id))
			return out, true, err
		}
		out, err := s.toolGet("/api/ot-assets" + qlQuery("q", strArg(args, "q"), "role", strArg(args, "role"),
			"zone_id", strconv.Itoa(intArg(args, "zone_id")), "vulnerable", boolQ(args, "vulnerable"), "limit", strconv.Itoa(intArg(args, "limit"))))
		return out, true, err
	case "sync_ot_assets":
		out, err := s.toolPost("/api/ot-assets/sync", map[string]interface{}{})
		return out, true, err
	case "import_ot_assets":
		content := strArg(args, "content")
		if content == "" {
			return "", true, fmt.Errorf("content: the CSV text")
		}
		fn := strArg(args, "filename")
		if fn == "" {
			fn = "assets.csv"
		}
		raw, err := s.client.RawPost("/api/ot-assets/import/preview", map[string]interface{}{"filename": fn, "content": content})
		if err != nil {
			return "", true, err
		}
		if boolArg(args, "preview_only") {
			return prettyJSON(raw), true, nil
		}
		var p struct {
			ImportID int64             `json:"import_id"`
			Mapping  map[string]string `json:"mapping"`
		}
		if err = json.Unmarshal(raw, &p); err != nil {
			return "", true, err
		}
		if m, ok := args["mapping"].(map[string]interface{}); ok {
			for k, v := range m {
				p.Mapping[k] = fmt.Sprint(v)
			}
		}
		out, err := s.toolPost(fmt.Sprintf("/api/ot-assets/import/%d/commit", p.ImportID), map[string]interface{}{"mapping": p.Mapping,
			"overwrite_locked": boolArg(args, "overwrite_locked")})
		return out, true, err
	case "import_zeek_logs":
		list, ok := args["files"].([]interface{})
		if !ok || len(list) == 0 {
			return "", true, fmt.Errorf("files: [{filename, content}]")
		}
		files := make([]map[string]interface{}, 0, len(list))
		for _, x := range list {
			m, ok := x.(map[string]interface{})
			if !ok {
				return "", true, fmt.Errorf("files: each one {filename, content}")
			}
			files = append(files, pick(m, "filename", "content"))
		}
		out, err := s.toolPost("/api/ot-assets/import/zeek"+qlQuery("include_public", boolQ(args, "include_public")), map[string]interface{}{"files": files})
		return out, true, err
	case "import_csaf_advisories":
		out, err := s.toolPost("/api/ot-assets/advisories", map[string]interface{}{"filename": strArg(args, "filename"), "content": strArg(args, "content")})
		return out, true, err
	case "list_ot_vulnerabilities":
		out, err := s.toolGet("/api/ot-assets/vulnerabilities" + qlQuery("status", strArg(args, "status"), "asset_id", strconv.Itoa(intArg(args, "asset_id")),
			"zone_id", strconv.Itoa(intArg(args, "zone_id")), "kev", boolQ(args, "kev"), "min_confidence", strconv.Itoa(intArg(args, "min_confidence"))))
		return out, true, err
	case "decide_ot_vulnerability":
		id, err := needID(args, "match_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPut(fmt.Sprintf("/api/ot-assets/vulnerabilities/%d", id), pick(args, "status", "note"))
		return out, true, err
	case "create_vulnerability_action":
		id, err := needID(args, "match_id")
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPost(fmt.Sprintf("/api/ot-assets/vulnerabilities/%d/action", id), pick(args, "owner_id", "due_at"))
		return out, true, err
	case "list_ot_zones":
		z, err := s.toolGet("/api/ot-zones")
		if err != nil {
			return "", true, err
		}
		c, err := s.toolGet("/api/ot-zones/conduits")
		if err != nil {
			return "", true, err
		}
		return "Zones:\n" + z + "\n\nConduits:\n" + c, true, nil
	case "save_ot_zone":
		body := pick(args, "name", "sl_target", "description", "site_id", "area_id")
		var raw []byte
		var err error
		id := intArg(args, "zone_id")
		if id > 0 {
			var out map[string]interface{}
			if err = s.client.Put(fmt.Sprintf("/api/ot-zones/%d", id), body, &out); err != nil {
				return "", true, err
			}
			raw, _ = json.Marshal(out)
		} else {
			if raw, err = s.client.RawPost("/api/ot-zones", body); err != nil {
				return "", true, err
			}
			var z struct {
				ID int `json:"id"`
			}
			_ = json.Unmarshal(raw, &z)
			id = z.ID
		}
		if ids, ok := args["asset_ids"].([]interface{}); ok && len(ids) > 0 {
			if _, err := s.client.RawPost("/api/ot-zones/assets", map[string]interface{}{"zone_id": id, "asset_ids": ids}); err != nil {
				return "", true, err
			}
		}
		return prettyJSON(raw), true, nil
	case "save_ot_conduit":
		body := pick(args, "name", "zone_a", "zone_b", "direction", "rules", "enforced_by_asset_id", "sl_target", "description")
		if id := intArg(args, "conduit_id"); id > 0 {
			out, err := s.toolPut(fmt.Sprintf("/api/ot-zones/conduits/%d", id), body)
			return out, true, err
		}
		out, err := s.toolPost("/api/ot-zones/conduits", body)
		return out, true, err
	case "check_ot_conformance":
		out, err := s.toolGet("/api/ot-zones/findings")
		return out, true, err
	case "identify_ot_gateway":
		gw := intArg(args, "gateway_id")
		if gw <= 0 {
			out, err := s.toolGet("/api/ot-assets/identify")
			return out, true, err
		}
		msg := ""
		if _, ok := args["enabled"]; ok {
			if _, err := s.toolPut(fmt.Sprintf("/api/ot-assets/identify/%d", gw), map[string]interface{}{"enabled": boolArg(args, "enabled")}); err != nil {
				return "", true, err
			}
			msg = fmt.Sprintf("identify step %s for gateway %d\n", map[bool]string{true: "on", false: "off"}[boolArg(args, "enabled")], gw)
		}
		if boolArg(args, "run") {
			out, err := s.toolPost(fmt.Sprintf("/api/ot-assets/identify/%d/run", gw), map[string]interface{}{})
			return msg + out, true, err
		}
		return msg, true, nil
	case "export_ot_inventory_report":
		f := strArg(args, "format")
		if f == "" {
			f = "pdf"
		}
		out, err := s.toolPost("/api/ot-assets/report", map[string]interface{}{"lang": strArg(args, "lang"), "formats": []string{f}})
		return out, true, err
	}
	return "", false, nil
}
