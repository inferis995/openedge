package cmd

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"
)

// Tenant billing (module tenant_billing, docs/modules/TENANT_BILLING.md),
// occupancy (module occupancy, docs/modules/OCCUPANCY.md) and the special
// systems (module special_systems, docs/modules/SPECIAL_SYSTEMS.md).
// Reading and previewing are every member's; generating and issuing
// statements are the administrators'. Over MCP the tools only read and
// preview: an agent never issues a statement nor sends a command to a
// panel.

var (
	tbSite, tbTenant                      int
	tbFrom, tbTo, tbStatus, tbOut, tbLang string
	occSite, occSpace, occLimit           int
	occFrom, occTo                        string
	ssSite, ssSystem, ssLimit             int
	ssState                               string
)

var tenantsCmd = &cobra.Command{
	Use:     "tenants",
	Aliases: []string{"tenant-billing"},
	Short:   "Tenant energy billing: tenants, statements, preview, generate, issue, PDF and CSV",
}

var tenantsListCmd = &cobra.Command{
	Use: "list", Short: "The tenants (with the area of their units)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/tenant-billing/tenants" + qlQuery("site_id", strconv.Itoa(tbSite)))
	},
}

func tbPeriod() (map[string]interface{}, error) {
	if tbSite <= 0 || tbFrom == "" || tbTo == "" {
		return nil, fmt.Errorf("--site, --from and --to (YYYY-MM-DD, both included) are required")
	}
	body := map[string]interface{}{"site_id": tbSite, "from": tbFrom, "to": tbTo, "lang": tbLang}
	if tbTenant > 0 {
		body["tenant_ids"] = []int{tbTenant}
	}
	return body, nil
}

var tenantsPreviewCmd = &cobra.Command{
	Use: "preview", Short: "The statements of a period, computed and not stored",
	Example: `  openedge tenants preview --site 1 --from 2026-11-01 --to 2026-11-30`,
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := tbPeriod()
		if err != nil {
			return err
		}
		return postPrint("/api/tenant-billing/preview", body)
	},
}

var tenantsGenerateCmd = &cobra.Command{
	Use: "generate", Short: "Store the period's drafts (administrators; issued statements are left alone)",
	RunE: func(cmd *cobra.Command, args []string) error {
		body, err := tbPeriod()
		if err != nil {
			return err
		}
		return postPrint("/api/tenant-billing/statements/generate", body)
	},
}

var tenantsStatementsCmd = &cobra.Command{
	Use: "statements [statement-id]", Short: "Statements and notes (one with its notes)", Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			return getPrint("/api/tenant-billing/statements/" + args[0])
		}
		return getPrint("/api/tenant-billing/statements" + qlQuery("site_id", strconv.Itoa(tbSite), "tenant_id", strconv.Itoa(tbTenant),
			"status", tbStatus, "from", tbFrom, "to", tbTo))
	},
}

var tenantsIssueCmd = &cobra.Command{
	Use: "issue <statement-id>", Short: "Issue a draft: numbered and frozen (administrators)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/tenant-billing/statements/"+args[0]+"/issue", map[string]interface{}{})
	},
}

var tenantsCorrectCmd = &cobra.Command{
	Use: "correct <statement-id>", Short: "A draft credit or debit note: the difference with the period computed now (administrators)",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return postPrint("/api/tenant-billing/statements/"+args[0]+"/correct", map[string]interface{}{"lang": tbLang})
	},
}

var tenantsPDFCmd = &cobra.Command{
	Use: "pdf <statement-id>", Short: "The statement as a PDF (-o file, --lang it|en)", Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		writeOrPrint(rawGet("/api/tenant-billing/statements/"+args[0]+"/pdf"+qlQuery("lang", tbLang)), tbOut)
		return nil
	},
}

var tenantsExportCmd = &cobra.Command{
	Use: "export", Short: "The issued statements as CSV for accounting, one row per VAT rate (-o file)",
	RunE: func(cmd *cobra.Command, args []string) error {
		writeOrPrint(rawGet("/api/tenant-billing/statements/export.csv"+qlQuery("site_id", strconv.Itoa(tbSite), "from", tbFrom, "to", tbTo)), tbOut)
		return nil
	},
}

var occupancyCmd = &cobra.Command{
	Use:   "occupancy",
	Short: "Space occupancy: live state, changes, bookings, utilization",
}

var occSpacesCmd = &cobra.Command{
	Use: "spaces", Short: "The spaces with their state (occupied, count, booked)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/occupancy/spaces" + qlQuery("site_id", strconv.Itoa(occSite)))
	},
}

var occEventsCmd = &cobra.Command{
	Use: "events", Short: "The changes of state and what the automation did",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/occupancy/events" + qlQuery("space_id", strconv.Itoa(occSpace), "limit", strconv.Itoa(occLimit)))
	},
}

var occBookingsCmd = &cobra.Command{
	Use: "bookings", Short: "Bookings (default: the next 7 days)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/occupancy/bookings" + qlQuery("space_id", strconv.Itoa(occSpace), "from", occFrom, "to", occTo))
	},
}

var occAnalyticsCmd = &cobra.Command{
	Use: "analytics", Short: "Utilization per space (default: the last 28 days), under-used first, heatmap, kWh per occupant",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/occupancy/analytics" + qlQuery("site_id", strconv.Itoa(occSite), "space_id", strconv.Itoa(occSpace),
			"from", occFrom, "to", occTo))
	},
}

var specialCmd = &cobra.Command{
	Use:     "special-systems",
	Aliases: []string{"special"},
	Short:   "Special systems (fire, intrusion, access, CCTV, elevators, emergency lighting, others): dashboard, systems, events",
}

var ssDashboardCmd = &cobra.Command{
	Use: "dashboard", Short: "Active alarms and faults, excluded points, systems by worst state",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/special-systems/dashboard" + qlQuery("site_id", strconv.Itoa(ssSite)))
	},
}

var ssSystemsCmd = &cobra.Command{
	Use: "systems [system-id]", Short: "The systems with counts by state (one with its points)", Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) == 1 {
			return getPrint("/api/special-systems/systems/" + args[0])
		}
		return getPrint("/api/special-systems/systems" + qlQuery("site_id", strconv.Itoa(ssSite)))
	},
}

var ssEventsCmd = &cobra.Command{
	Use: "events", Short: "State changes, newest first (--state alarm|fault|…)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return getPrint("/api/special-systems/events" + qlQuery("site_id", strconv.Itoa(ssSite), "system_id", strconv.Itoa(ssSystem),
			"state", ssState, "limit", strconv.Itoa(ssLimit)))
	},
}

func init() {
	for _, c := range []*cobra.Command{tenantsListCmd, tenantsPreviewCmd, tenantsGenerateCmd, tenantsStatementsCmd, tenantsExportCmd} {
		c.Flags().IntVar(&tbSite, "site", 0, "the site")
	}
	for _, c := range []*cobra.Command{tenantsPreviewCmd, tenantsGenerateCmd, tenantsStatementsCmd, tenantsExportCmd} {
		c.Flags().StringVar(&tbFrom, "from", "", "first day YYYY-MM-DD")
		c.Flags().StringVar(&tbTo, "to", "", "last day YYYY-MM-DD (included)")
	}
	for _, c := range []*cobra.Command{tenantsPreviewCmd, tenantsGenerateCmd, tenantsStatementsCmd} {
		c.Flags().IntVar(&tbTenant, "tenant", 0, "only this tenant")
	}
	for _, c := range []*cobra.Command{tenantsPreviewCmd, tenantsGenerateCmd, tenantsCorrectCmd, tenantsPDFCmd} {
		c.Flags().StringVar(&tbLang, "lang", "it", "it or en")
	}
	tenantsStatementsCmd.Flags().StringVar(&tbStatus, "status", "", "draft or issued")
	tenantsPDFCmd.Flags().StringVarP(&tbOut, "output", "o", "", "file to write")
	tenantsExportCmd.Flags().StringVarP(&tbOut, "output", "o", "", "file to write")
	tenantsCmd.AddCommand(tenantsListCmd, tenantsPreviewCmd, tenantsGenerateCmd, tenantsStatementsCmd, tenantsIssueCmd, tenantsCorrectCmd,
		tenantsPDFCmd, tenantsExportCmd)

	for _, c := range []*cobra.Command{occSpacesCmd, occAnalyticsCmd} {
		c.Flags().IntVar(&occSite, "site", 0, "the site")
	}
	for _, c := range []*cobra.Command{occEventsCmd, occBookingsCmd, occAnalyticsCmd} {
		c.Flags().IntVar(&occSpace, "space", 0, "only this space")
	}
	for _, c := range []*cobra.Command{occBookingsCmd, occAnalyticsCmd} {
		c.Flags().StringVar(&occFrom, "from", "", "from (RFC 3339 or YYYY-MM-DD)")
		c.Flags().StringVar(&occTo, "to", "", "to (RFC 3339 or YYYY-MM-DD)")
	}
	occEventsCmd.Flags().IntVar(&occLimit, "limit", 0, "how many (default 200)")
	occupancyCmd.AddCommand(occSpacesCmd, occEventsCmd, occBookingsCmd, occAnalyticsCmd)

	for _, c := range []*cobra.Command{ssDashboardCmd, ssSystemsCmd, ssEventsCmd} {
		c.Flags().IntVar(&ssSite, "site", 0, "the site")
	}
	ssEventsCmd.Flags().IntVar(&ssSystem, "system", 0, "only this system")
	ssEventsCmd.Flags().StringVar(&ssState, "state", "", "normal, alarm, fault, disabled, test or isolated")
	ssEventsCmd.Flags().IntVar(&ssLimit, "limit", 0, "how many (default 200)")
	specialCmd.AddCommand(ssDashboardCmd, ssSystemsCmd, ssEventsCmd)

	var quiet func(c *cobra.Command)
	quiet = func(c *cobra.Command) {
		c.SilenceUsage, c.SilenceErrors = true, true
		for _, s := range c.Commands() {
			quiet(s)
		}
	}
	for _, c := range []*cobra.Command{tenantsCmd, occupancyCmd, specialCmd} {
		quiet(c)
		rootCmd.AddCommand(c)
	}
}

// ---- MCP ---------------------------------------------------------------------

// tenantsOccupancySpecialTools are read-only, and a preview: issuing a
// statement and sending a command to a panel are not offered to an agent.
func tenantsOccupancySpecialTools() []mcpTool {
	return []mcpTool{
		{Name: "list_tenants", Description: "Tenant billing (module tenant_billing): the tenants of a site with VAT number, fiscal code, " +
			"contract period, billing cycle and the area (m²) of their units.",
			InputSchema: jsonSchema(map[string]interface{}{"site_id": propInt("Only this site")})},
		{Name: "list_tenant_statements", Description: "Tenant statements and their credit/debit notes: number (R-, NC-, ND-), status " +
			"(draft or issued: issued ones are frozen), period, net, VAT, total, estimated readings flagged. With statement_id: one " +
			"statement with its meter readings (start, end, method), lines by rule and band, and its notes. Read-only.",
			InputSchema: jsonSchema(map[string]interface{}{"statement_id": propInt("One statement"), "site_id": propInt("Site"),
				"tenant_id": propInt("Tenant"), "status": propStr("draft or issued"), "from": propStr("Period start from, YYYY-MM-DD"),
				"to": propStr("Period start until, YYYY-MM-DD")})},
		{Name: "preview_tenant_statements", Description: "Compute (and NOT store or issue) the statements of a site's tenants for a period: " +
			"each meter's readings and consumption (replacements, rollovers, estimates when data is missing), the allocation (shares, " +
			"area, consumption ratio, virtual meters main minus sub-meters), F1/F2/F3 or flat prices, fixed fees, VAT and totals, with " +
			"warnings. Issuing is done by a person in OpenEdge.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"site_id": propInt("The site"), "from": propStr("First day YYYY-MM-DD"),
				"to": propStr("Last day YYYY-MM-DD (included)"), "tenant_id": propInt("Only this tenant")}, []string{"site_id", "from", "to"})},
		{Name: "get_occupancy", Description: "Space occupancy (module occupancy): each space with its live state (occupied or vacant, " +
			"people count, booked, since when), capacity, sources and automation hooks. With events true: the latest changes of state " +
			"and the scenes/overrides they ran.",
			InputSchema: jsonSchema(map[string]interface{}{"site_id": propInt("Only this site"), "space_id": propInt("Only this space (events)"),
				"events": propBool("The changes of state instead")})},
		{Name: "get_occupancy_analytics", Description: "Utilization per space over a period (default the last 28 days): occupancy %, " +
			"working-hours occupancy, average and peak count against capacity, person-hours, booked hours and no-shows, under-used " +
			"flag, weekday × hour heatmap, kWh per occupant when the space has an energy meter.",
			InputSchema: jsonSchema(map[string]interface{}{"site_id": propInt("Site"), "space_id": propInt("One space"),
				"from": propStr("From, RFC 3339 or YYYY-MM-DD"), "to": propStr("To, RFC 3339 or YYYY-MM-DD")})},
		{Name: "get_special_systems_dashboard", Description: "Special systems (module special_systems: fire detection, intrusion, access " +
			"control, CCTV, elevators, emergency lighting, others) of a site: points in alarm or fault (most urgent first, fire before intrusion " +
			"before faults) with their camera, points disabled, isolated or in test, each system's worst state and counts, recent " +
			"events. Read-only supervision: the certified panel stays in charge.",
			InputSchema: jsonSchema(map[string]interface{}{"site_id": propInt("Only this site")})},
		{Name: "list_special_system_events", Description: "State changes of the special systems' points, newest first: system, point, " +
			"previous and new normalized state (normal, alarm, fault, disabled, test, isolated), text, source (tag, webhook), severity " +
			"of the alarm raised and the related camera.",
			InputSchema: jsonSchema(map[string]interface{}{"site_id": propInt("Site"), "system_id": propInt("System"), "point_id": propInt("Point"),
				"state": propStr("Only this state"), "limit": propInt("How many (default 200)")})},
	}
}

func (s *mcpServer) tenantsOccupancySpecialTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_tenants":
		out, err := s.toolGet("/api/tenant-billing/tenants" + bldQuery(args, "site_id"))
		return out, true, err
	case "list_tenant_statements":
		if id := intArg(args, "statement_id"); id > 0 {
			out, err := s.toolGet(fmt.Sprintf("/api/tenant-billing/statements/%d", id))
			return out, true, err
		}
		out, err := s.toolGet("/api/tenant-billing/statements" + bldQuery(args, "site_id", "tenant_id", "status", "from", "to"))
		return out, true, err
	case "preview_tenant_statements":
		site, from, to := intArg(args, "site_id"), strArg(args, "from"), strArg(args, "to")
		if site <= 0 || from == "" || to == "" {
			return "", true, fmt.Errorf("site_id, from and to are required")
		}
		body := map[string]interface{}{"site_id": site, "from": from, "to": to}
		if t := intArg(args, "tenant_id"); t > 0 {
			body["tenant_ids"] = []int{t}
		}
		out, err := s.toolPost("/api/tenant-billing/preview", body)
		return out, true, err
	case "get_occupancy":
		if boolArg(args, "events") {
			out, err := s.toolGet("/api/occupancy/events" + bldQuery(args, "space_id"))
			return out, true, err
		}
		out, err := s.toolGet("/api/occupancy/spaces" + bldQuery(args, "site_id"))
		return out, true, err
	case "get_occupancy_analytics":
		out, err := s.toolGet("/api/occupancy/analytics" + bldQuery(args, "site_id", "space_id", "from", "to"))
		return out, true, err
	case "get_special_systems_dashboard":
		out, err := s.toolGet("/api/special-systems/dashboard" + bldQuery(args, "site_id"))
		return out, true, err
	case "list_special_system_events":
		out, err := s.toolGet("/api/special-systems/events" + bldQuery(args, "site_id", "system_id", "point_id", "state", "limit"))
		return out, true, err
	}
	return "", false, nil
}
