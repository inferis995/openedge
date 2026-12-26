package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// The module resources (docs/modules/RESOURCES.md): what a site books (rooms,
// loading bays, labs, berths…), made ready before each booking and shut down
// after it, the services used charged to the booking's customer. Here are
// openedge resources … and the MCP tools.

const resourceIDHelp = "the resource is named by its id, not by its code"

// resourceByCode is the id of the resource with a code.
func resourceByCode(c *api.Client, code string) (string, error) {
	var list []struct {
		ID   int    `json:"id"`
		Code string `json:"code"`
	}
	if err := c.Get("/api/resources", &list); err != nil {
		return "", err
	}
	for _, r := range list {
		if strings.EqualFold(r.Code, strings.TrimSpace(code)) {
			return strconv.Itoa(r.ID), nil
		}
	}
	return "", fmt.Errorf("no resource with code %q", code)
}

// bookedResourcesCommand is openedge resources, with everything under it.
func bookedResourcesCommand() *cobra.Command {
	c := &cobra.Command{Use: "resources", Short: "Booked resources (rooms, loading bays, labs, berths…): state, bookings, services charged, figures"}
	c.AddCommand(resourcesListCommand(), resourcePlanCommand(), resourceModeCommand(), resourceSaveCommand(), resourceActionsCommand(),
		bookingsCommand(), bookedServicesCommand(), bookingConnectorsCommand())
	for _, f := range []struct{ name, short string }{
		{"charges", "What each customer owes for the services used (default the last 30 days)"},
		{"savings", "Running by the bookings against each resource's fixed hours (default the last 30 days)"},
		{"kpis", "Bookings, people, utilization, availability, kWh per person (default the last 30 days)"},
	} {
		figure := &cobra.Command{Use: f.name, Short: f.short, Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return getPrint("/api/resources/" + f.name + bldPeriod())
			}}
		bldPeriodFlags(figure)
		c.AddCommand(figure)
	}
	return c
}

// resourceStatus is a resource as the list tells it.
type resourceStatus struct {
	ID           int     `json:"id"`
	Code         string  `json:"code"`
	Name         string  `json:"name"`
	State        string  `json:"state"`
	Desired      string  `json:"desired"`
	Mode         string  `json:"mode"`
	ModeUntil    string  `json:"mode_until"`
	ModeBy       string  `json:"mode_by"`
	CommandTagID *int    `json:"command_tag_id"`
	Enabled      bool    `json:"enabled"`
	Window       *window `json:"window"`
	Next         *window `json:"next"`
}

type window struct {
	Start    string  `json:"start"`
	End      string  `json:"end"`
	Bookings []int64 `json:"bookings"`
}

// why says what calls for the state a resource should be in.
func (r *resourceStatus) why() string {
	why := "no booking"
	switch {
	case r.Mode != "auto":
		why = "by hand (" + r.ModeBy + ")"
		if r.ModeUntil != "" {
			why += " until " + r.ModeUntil
		}
	case r.Window != nil:
		ids := make([]string, len(r.Window.Bookings))
		for i, id := range r.Window.Bookings {
			ids[i] = itoa64(id)
		}
		why = "booking " + strings.Join(ids, ", ") + " until " + r.Window.End
	}
	if !r.Enabled || r.CommandTagID == nil {
		why += ", not commanded"
	}
	return why
}

func resourcesListCommand() *cobra.Command {
	return &cobra.Command{
		Use: "list", Short: "The resources: the state each is in, the one it should be in and why, its next window", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := GetClient().RawGet("/api/resources")
			if err != nil {
				return err
			}
			if flagJSON {
				fmt.Println(prettyJSON(raw))
				return nil
			}
			var list []resourceStatus
			if err := json.Unmarshal(raw, &list); err != nil {
				return err
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, ColorBold+"ID\tCODE\tNAME\tSTATE\tSHOULD BE\tWHY\tNEXT"+ColorReset)
			for i := range list {
				r := &list[i]
				state, next := "-", "-" // never commanded, nothing within a day
				if r.State != "" {
					state = r.State
				}
				if r.Next != nil {
					next = r.Next.Start + " → " + r.Next.End
				}
				_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Code, r.Name, state, r.Desired, r.why(), next)
			}
			return w.Flush()
		},
	}
}

func resourcePlanCommand() *cobra.Command {
	var byID bool
	c := &cobra.Command{
		Use: "plan <resource-code>", Args: cobra.ExactArgs(1),
		Short: "A resource's bookings, windows and commands (default from 6 hours ago to 24 hours ahead)",
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := idNamed(args[0], byID, "resource", resourceByCode)
			if err != nil {
				return err
			}
			return getPrint("/api/resources/" + id + "/plan" + bldPeriod())
		},
	}
	bldPeriodFlags(c)
	c.Flags().BoolVar(&byID, "id", false, resourceIDHelp)
	return c
}

func resourceModeCommand() *cobra.Command {
	var byID bool
	var until string
	c := &cobra.Command{
		Use: "mode <resource-code> <auto|on|off>", Args: cobra.ExactArgs(2),
		Short: "Switch a resource by hand (--until), or give it back to its bookings (auto): the command goes at once",
		Long: "Switch a resource by hand, until --until or until put back, or give it back to its bookings (auto). The command goes at\n" +
			"once. Off by hand holds the resource's off value, also where the end of a booking releases the point. It takes the\n" +
			"permission to write tags.",
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := idNamed(args[0], byID, "resource", resourceByCode)
			if err != nil {
				return err
			}
			body := map[string]interface{}{"mode": args[1]}
			if until != "" {
				body["until"] = untilArg(until)
			}
			return putPrint("/api/resources/"+id+"/mode", body)
		},
	}
	c.Flags().StringVar(&until, "until", "", "until when (RFC 3339 or a duration such as 2h)")
	c.Flags().BoolVar(&byID, "id", false, resourceIDHelp)
	return c
}

func resourceSaveCommand() *cobra.Command {
	var path string
	var id int
	c := &cobra.Command{
		Use: "save -f resource.json [--id N]", Args: cobra.NoArgs,
		Short: "Create a resource from JSON ({code, name, kind, command_tag_id, on_value, off_value, services, …}), or replace --id",
		Long: "Create a resource from JSON, or replace the one with --id. A replaced resource is the one given, whole: start from what\n" +
			"openedge resources list --json says of it.\n\n" +
			"One point is switched by one resource. off_mode release is for BACnet points: at the end of a booking the command is\n" +
			"released, and off by hand still writes off_value. fixed_start, fixed_end and fixed_days (0 Sunday … 6 Saturday, none:\n" +
			"every day) are the hours it would keep without bookings. While a resource is on, its command tag stays: put it off by\n" +
			"hand first, or save it with enabled false to leave the plant as it is.",
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := readJSONFile(path)
			if err != nil {
				return err
			}
			if id > 0 {
				return putPrint("/api/resources/"+strconv.Itoa(id), body)
			}
			return postPrint("/api/resources", body)
		},
	}
	c.Flags().StringVarP(&path, "file", "f", "", "JSON file (- for standard input)")
	_ = c.MarkFlagRequired("file")
	c.Flags().IntVar(&id, "id", 0, "replace this one instead of creating")
	return c
}

func resourceActionsCommand() *cobra.Command {
	var byID bool
	c := &cobra.Command{
		Use: "actions [resource-code]", Short: "The commands sent to the resources, or to one, with why and how they went (default the last 24 hours)",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := ""
			if len(args) == 1 {
				var err error
				if id, err = idNamed(args[0], byID, "resource", resourceByCode); err != nil {
					return err
				}
			}
			return listPrint("/api/resources/actions"+bldPeriod("resource_id", id), "at", "resource", "action", "reason", "ok", "attempts", "detail")
		},
	}
	bldPeriodFlags(c)
	c.Flags().BoolVar(&byID, "id", false, resourceIDHelp)
	return c
}

// listPrint GETs a list and prints it, as a table of the columns or as JSON.
func listPrint(path string, columns ...string) error {
	raw, err := GetClient().RawGet(path)
	if err != nil {
		return err
	}
	printResourceList(&resource{columns: columns}, raw)
	return nil
}

// ---- bookings ----------------------------------------------------------------

// bookingFields are the fields of a booking that a command or a tool sets:
// their name in the API and their JSON type.
var bookingFields = []struct{ key, kind, help string }{
	{"title", "string", "What it is for"},
	{"resource", "string", "Code of the resource booked"},
	{"customer", "string", "Who pays for the services used"},
	{"people", "integer", "How many people"},
	{"status", "string", "A free word; one that means cancelled cancels the booking, another takes the cancellation back"},
	{"cancelled", "boolean", "true cancels it, false takes the cancellation back"},
	{"start", "string", "Planned start"},
	{"end", "string", "Planned end"},
	{"estimated_start", "string", "Start expected now, when it is no longer the planned one"},
	{"estimated_end", "string", "End expected now"},
	{"actual_start", "string", "When it started"},
	{"actual_end", "string", "When it ended"},
}

func bookingsCommand() *cobra.Command {
	c := &cobra.Command{Use: "bookings", Short: "The bookings: list, save, cancel, delete"}
	var resource, customer string
	list := &cobra.Command{
		Use: "list", Short: "The bookings by time (default from 3 hours ago to 24 hours ahead)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return listPrint("/api/resources/bookings"+bldPeriod("resource", resource, "customer", customer),
				"id", "external_id", "title", "resource", "customer", "people", "from", "to", "status", "cancelled")
		},
	}
	bldPeriodFlags(list)
	list.Flags().StringVar(&resource, "resource", "", "only this resource (its code)")
	list.Flags().StringVar(&customer, "customer", "", "only this customer")
	c.AddCommand(list, bookingSaveCommand(),
		&cobra.Command{Use: "cancel <booking-id>", Short: "Cancel a booking (it stays in the list)", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return putPrint("/api/resources/bookings/"+args[0], map[string]interface{}{"cancelled": true})
			}},
		deleteCommand("delete <booking-id>", "Booking", "/api/resources/bookings/"))
	return c
}

// deleteCommand deletes the row whose id it is given.
func deleteCommand(use, what, path string) *cobra.Command {
	return &cobra.Command{Use: use, Short: "Delete a " + strings.ToLower(what) + " (administrators)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := GetClient().RawDelete(path + args[0]); err != nil {
				return err
			}
			PrintSuccess("%s %s deleted", what, args[0])
			return nil
		}}
}

func bookingSaveCommand() *cobra.Command {
	var id int
	var externalID string
	var clear []string
	c := &cobra.Command{
		Use: "save", Args: cobra.NoArgs,
		Short: "Enter a booking, or change the fields given of one (--id, or an --external-id already there)",
		Long: "Enter a booking, or change one: with --id, or with an --external-id already there, only the fields given change and\n" +
			"--clear empties one. Times are RFC 3339, or \"2026-12-07 09:00\" in the organization's time zone. The other bookings of\n" +
			"the resource in the same time are told as overlaps, not refused.",
		Example: `  openedge resources bookings save --resource SALA-1 --title "Riunione" --customer Rossi --start "2026-12-07 09:00" --end "2026-12-07 11:00"
  openedge resources bookings save --id 12 --estimated-end 2026-12-07T12:00:00+01:00 --clear customer`,
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := bookingBody(cmd, clear)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("id") {
				return putPrint("/api/resources/bookings/"+strconv.Itoa(id), body)
			}
			if externalID != "" {
				body["external_id"] = externalID
			}
			return postPrint("/api/resources/bookings", body)
		},
	}
	f := c.Flags()
	f.IntVar(&id, "id", 0, "change this booking")
	f.StringVar(&externalID, "external-id", "", "its name in the system it comes from (one there already: change it; none: made up)")
	c.MarkFlagsMutuallyExclusive("id", "external-id")
	f.StringArrayVar(&clear, "clear", nil, "empty this field (customer, estimated_end, …), repeatable")
	for _, b := range bookingFields {
		switch b.kind {
		case "integer":
			f.Int(bookingFlag(b.key), 0, b.help)
		case "boolean":
			f.Bool(bookingFlag(b.key), false, b.help)
		default:
			f.String(bookingFlag(b.key), "", b.help)
		}
	}
	return c
}

// bookingFlag is the flag of a booking's field.
func bookingFlag(key string) string { return strings.ReplaceAll(key, "_", "-") }

// bookingBody is what the flags say of a booking: the fields given, and null
// for the ones to empty.
func bookingBody(cmd *cobra.Command, clear []string) (map[string]interface{}, error) {
	body := map[string]interface{}{}
	f := cmd.Flags()
	for _, b := range bookingFields {
		flag := bookingFlag(b.key)
		if !f.Changed(flag) {
			continue
		}
		var err error
		switch b.kind {
		case "integer":
			body[b.key], err = f.GetInt(flag)
		case "boolean":
			body[b.key], err = f.GetBool(flag)
		default:
			body[b.key], err = f.GetString(flag)
		}
		if err != nil {
			return nil, err
		}
	}
	for _, k := range clear {
		k = strings.ReplaceAll(k, "-", "_")
		if _, given := body[k]; given {
			return nil, fmt.Errorf("%s is both given and cleared", k)
		}
		body[k] = nil
	}
	if len(body) == 0 {
		return nil, errNoBookingField
	}
	return body, nil
}

var errNoBookingField = fmt.Errorf("nothing to save: give at least one field")

// ---- services and connectors -------------------------------------------------

var bookedServiceRes = resource{
	singular: "service", path: "/api/resources/services",
	fields: []resField{
		{"code", "code", "str", "Code (e.g. POWER)"},
		{"name", "name", "str", "Name"},
		{"rate_per_hour", "rate", "float", "Charged for each hour it runs"},
		{"price_kwh", "price", "float", `Charged for each kWh ("" the organization's price)`},
		{"run_threshold_kw", "run-threshold", "float", "Power, in kW, over which it counts as running where only its power is metered (default 0.5)"},
	},
	required: []string{"code"},
}

func bookedServicesCommand() *cobra.Command {
	c := &cobra.Command{Use: "services", Short: "What the resources offer and the platform meters and charges (power, air, …)"}
	list := &cobra.Command{Use: "list", Short: "The services and their prices", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return listPrint(bookedServiceRes.path, "id", "code", "name", "rate_per_hour", "price_kwh", "run_threshold_kw")
		}}
	var id int
	save := &cobra.Command{
		Use: "save", Short: "Create a service, or change the fields given of one (--id)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			changes := map[string]interface{}{}
			for i := range bookedServiceRes.fields {
				f := &bookedServiceRes.fields[i]
				if !cmd.Flags().Changed(f.flag) {
					continue
				}
				s, err := cmd.Flags().GetString(f.flag)
				if err != nil {
					return err
				}
				if s == "" && f.key == "price_kwh" {
					changes[f.key] = nil
					continue
				}
				if changes[f.key], err = parseResValue(f, s); err != nil {
					return err
				}
			}
			client := GetClient()
			raw, err := saveResource(&bookedServiceRes, client.RawGet, client.RawPost, rawPut, id, changes)
			if err != nil {
				return err
			}
			fmt.Println(prettyJSON(raw))
			return nil
		},
	}
	save.Flags().IntVar(&id, "id", 0, "change this service instead of creating one")
	for i := range bookedServiceRes.fields {
		f := &bookedServiceRes.fields[i]
		save.Flags().String(f.flag, "", f.help)
	}
	c.AddCommand(list, save, deleteCommand("delete <service-id>", "Service", "/api/resources/services/"))
	return c
}

func bookingConnectorsCommand() *cobra.Command {
	c := &cobra.Command{Use: "connectors", Short: "The systems the bookings are read from"}
	c.AddCommand(
		&cobra.Command{Use: "list", Short: "The connectors and how their last run went", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, args []string) error {
				return listPrint("/api/resources/connectors", "id", "name", "kind", "enabled", "last_run_at", "last_status")
			}},
		&cobra.Command{Use: "run <connector-id>", Short: "Read the bookings from the connector's URL now", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return postPrint("/api/resources/connectors/"+args[0]+"/run", map[string]interface{}{})
			}},
		&cobra.Command{Use: "import <connector-id> <file>", Args: cobra.ExactArgs(2),
			Short: "Import the bookings of a file, CSV or JSON as the connector's kind says, with its mapping (the same file again changes nothing)",
			Long: "Import the bookings of a file, CSV or JSON as the connector's kind says, with its mapping. The same file again changes\n" +
				"nothing. The answer counts the records read, new, changed and refused, says why in notes, and lists in\n" +
				"unknown_resources the codes no resource has: those bookings are kept, and wait for a resource with that code.",
			RunE: func(cmd *cobra.Command, args []string) error {
				b, err := os.ReadFile(args[1])
				if err != nil {
					return err
				}
				raw, err := GetClient().Do("POST", "/api/resources/connectors/"+args[0]+"/import", b, "application/octet-stream")
				if err != nil {
					return err
				}
				fmt.Println(prettyJSON(raw))
				return nil
			}})
	return c
}

// ---- MCP ---------------------------------------------------------------------

func bookedResourceTools() []mcpTool {
	booking := map[string]interface{}{
		"booking_id":  propInt("Change this booking (list_bookings)"),
		"external_id": propStr("Its name in the system it comes from: one there already is changed, a new one is created"),
	}
	for _, f := range bookingFields {
		booking[f.key] = map[string]interface{}{"type": []string{f.kind, "null"}, "description": f.help}
	}
	return []mcpTool{
		{Name: "list_bookings", Description: "The bookings of the organization's resources (module resources: anything that is booked, such as " +
			"rooms, loading bays, labs or berths), by time: id, external_id, title, resource (its code), customer (who pays for the services " +
			"used), people, status, cancelled, the planned, estimated and actual start and end, from and to (when it takes the resource, " +
			"worked out from those), source. Default from 3 hours ago to 24 hours ahead. Times are RFC3339.",
			InputSchema: jsonSchema(bldPeriodProps(map[string]interface{}{"resource": propStr("Only this resource (its code)"),
				"customer": propStr("Only this customer")}))},
		{Name: "save_booking", Description: "Create a booking, or change one. With booking_id, or an external_id already there, only the fields " +
			"given change and null empties a field; otherwise it is a new one, which needs a start or an end. cancelled true cancels it. " +
			"Times are RFC3339 with their offset. A resource with a command tag is made ready before the booking and shut down after it, so a " +
			"booking for now switches it on. The answer has overlaps, the other bookings of the resource in the same time: they are told, " +
			"not refused, so tell the person; unknown_resource is true when no resource has that code, so nothing will be switched or charged.",
			InputSchema: jsonSchema(booking)},
		{Name: "list_resources", Description: "The booked resources (module resources): code, name, kind, state (the last command sent: on, off, " +
			"empty for none), desired (the state its bookings, or the override by hand, call for now), mode (auto, on or off, with mode_until " +
			"and mode_by), window (the one it is in, with the ids of its bookings) and next one within a day, command tag, minutes of lead " +
			"and lag, the hours and days it would keep without bookings (fixed_start, fixed_end, fixed_days: 0 Sunday, none every day), " +
			"services offered. With resource or resource_id: that resource's plan over from and to (default from 6 hours ago to 24 " +
			"hours ahead), that is its bookings, its windows and the commands sent, with why and how they went.",
			InputSchema: jsonSchema(bldPeriodProps(map[string]interface{}{"resource": propStr("One resource's plan: its code"),
				"resource_id": propInt("Or its id")}))},
		{Name: "set_resource_mode", Description: "Switch a booked resource by hand, on or off, until a time or until put back, or give it back to " +
			"its bookings (auto). This writes to the plant: the command goes at once to the resource's command tag, through the platform's " +
			"write path, audited. Off holds the resource's off value. It takes the permission to write tags.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"resource": propStr("The resource's code"), "resource_id": propInt("Or its id"),
				"mode": propStr("auto, on or off"), "until": propStr("When the override ends, RFC3339 (default: when put back to auto)")},
				[]string{"mode"})},
		{Name: "get_resource_charges", Description: "What the customers owe for the services used at the booked resources (power, air, anything " +
			"with a running tag or a power tag) over a period, default the last 30 days: by customer and by booking, with each service's " +
			"sessions, hours, kWh, energy cost (kWh × price) and time cost (hours × rate); the single sessions; the total. A use that spans " +
			"several bookings is split at their edges, so each customer pays for its own part. An empty customer is a booking without one, or " +
			"use nobody had booked: in by_booking that is one row per resource, without a booking_id.",
			InputSchema: jsonSchema(bldPeriodProps(map[string]interface{}{}))},
		{Name: "get_resource_savings", Description: "What running the resources by their bookings saved against the fixed hours each would keep " +
			"without them, over a period (default the last 30 days): hours run, fixed and saved, kWh, cost and % per resource and in all. " +
			"basis says whether the hours run come from the commands sent or, before any, from the plan.",
			InputSchema: jsonSchema(bldPeriodProps(map[string]interface{}{}))},
		{Name: "get_resource_kpis", Description: "Figures of the booked resources over a period (default the last 30 days): bookings, cancelled " +
			"ones, people, energy and kWh per person, utilization (how much of its fixed hours each resource was booked, %) and availability " +
			"(how long its availability tag was on, %), per resource and on average. energy_coverage and availability_coverage (0 to 1) say over how " +
			"much of the period that is known: below 1, say so with the figure.",
			InputSchema: jsonSchema(bldPeriodProps(map[string]interface{}{}))},
	}
}

func (s *mcpServer) bookedResourceTool(name string, args map[string]interface{}) (string, bool, error) {
	switch name {
	case "list_bookings":
		if code := codeArg(args, "resource"); code != "" {
			args["resource"] = code
		}
		out, err := s.toolGet("/api/resources/bookings" + bldQuery(args, "from", "to", "resource", "customer"))
		return out, true, err
	case "save_booking":
		out, err := s.saveBooking(args)
		return out, true, err
	case "list_resources":
		if codeArg(args, "resource") == "" && intArg(args, "resource_id") <= 0 {
			out, err := s.toolGet("/api/resources")
			return out, true, err
		}
		id, err := s.namedArg(args, "resource", resourceByCode)
		if err != nil {
			return "", true, err
		}
		out, err := s.toolGet("/api/resources/" + id + "/plan" + bldQuery(args, "from", "to"))
		return out, true, err
	case "set_resource_mode":
		id, err := s.namedArg(args, "resource", resourceByCode)
		if err != nil {
			return "", true, err
		}
		out, err := s.toolPut("/api/resources/"+id+"/mode", pick(args, "mode", "until"))
		return out, true, err
	case "get_resource_charges", "get_resource_savings", "get_resource_kpis":
		out, err := s.toolGet("/api/resources/" + strings.TrimPrefix(name, "get_resource_") + bldQuery(args, "from", "to"))
		return out, true, err
	}
	return "", false, nil
}

// saveBooking creates or changes a booking: null, unlike a field left out,
// empties one.
func (s *mcpServer) saveBooking(args map[string]interface{}) (string, error) {
	body := map[string]interface{}{}
	for _, f := range bookingFields {
		if v, given := args[f.key]; given {
			body[f.key] = v
		}
	}
	if len(body) == 0 {
		return "", errNoBookingField
	}
	if v := args["booking_id"]; v != nil {
		id := intArg(args, "booking_id")
		if id <= 0 {
			return "", fmt.Errorf("booking_id %v is not a booking's id (list_bookings); a name from another system is an external_id", v)
		}
		return s.toolPut(fmt.Sprintf("/api/resources/bookings/%d", id), body)
	}
	if ext := codeArg(args, "external_id"); ext != "" {
		body["external_id"] = ext
	}
	return s.toolPost("/api/resources/bookings", body)
}
