package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/internal/models"
	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

var gatewaysCmd = &cobra.Command{
	Use:   "gateways",
	Short: "Manage gateways",
}

var (
	gatewayListArea   int
	gatewayListDriver string
)

var gatewaysListCmd = &cobra.Command{
	Use:   "list",
	Short: "List gateways with their state and how many tags are good",
	Args:  cobra.NoArgs,
	Run:   runGatewaysList,
}

var gatewaysGetCmd = &cobra.Command{
	Use:   "get <id>",
	Short: "Show a gateway: its state, its settings, its connection",
	Args:  cobra.ExactArgs(1),
	Run:   runGatewaysGet,
}

var gatewaysDiagnosticsCmd = &cobra.Command{
	Use:   "diagnostics <id>",
	Short: "Show what the driver reports: the device, the reading times, the tags not good and why",
	Args:  cobra.ExactArgs(1),
	Run:   runGatewaysDiagnostics,
}

var gatewaysTestCmd = &cobra.Command{
	Use:   "test <id>",
	Short: "Try to reach a gateway's device from the server",
	Long: `Opens a session with an OPC UA server, or a TCP connection to a device that takes
one. Whether the driver can read it is in "gateways diagnostics". The exit code
is 1 when the device does not answer.`,
	Args: cobra.ExactArgs(1),
	Run:  runGatewaysTest,
}

var gatewaysBrowseCmd = &cobra.Command{
	Use:   "browse <id> [node-id]",
	Short: "List what is under a node of an OPC UA gateway's server",
	Args:  cobra.RangeArgs(1, 2),
	Run:   runGatewaysBrowse,
}

var gatewaysLoRaWANCmd = &cobra.Command{
	Use:   "lorawan <gateway-id>",
	Short: "List the LoRaWAN devices a gateway has heard, with their fields",
	Args:  cobra.ExactArgs(1),
	Run:   runGatewaysLoRaWAN,
}

func init() {
	gatewaysListCmd.Flags().IntVar(&gatewayListArea, "area", 0, "Only the gateways of this area")
	gatewaysListCmd.Flags().StringVar(&gatewayListDriver, "driver", "", "Only this driver: "+strings.Join(models.DriverTypes(), ", "))
	gatewaysCmd.AddCommand(gatewaysListCmd, gatewaysGetCmd, gatewaysDiagnosticsCmd, gatewaysTestCmd, gatewaysBrowseCmd, gatewaysLoRaWANCmd)
}

// gatewayInfo is a gateway as the API lists it.
type gatewayInfo struct {
	ID               int                    `json:"id"`
	AreaID           int                    `json:"area_id"`
	Name             string                 `json:"name"`
	DriverType       string                 `json:"driver_type"`
	ConnectionConfig map[string]interface{} `json:"connection_config,omitempty"`
	ScanRateMs       int                    `json:"scan_rate_ms"`
	Enabled          bool                   `json:"enabled"`
	ZeroBased        bool                   `json:"zero_based"`
	ConnectionStatus string                 `json:"connection_status"`
	LastSeen         int64                  `json:"last_seen,omitempty"`
	State            string                 `json:"state,omitempty"`
	StateError       string                 `json:"state_error,omitempty"`
	TagCounts        *gatewayTags           `json:"tag_counts,omitempty"`
	EdgeAgentID      *int                   `json:"edge_agent_id,omitempty"`
	Latitude         *float64               `json:"latitude,omitempty"`
	Longitude        *float64               `json:"longitude,omitempty"`
}

// gatewayTags are a gateway's tags by quality.
type gatewayTags struct {
	Total     int `json:"total"`
	Good      int `json:"good"`
	Uncertain int `json:"uncertain"`
	Bad       int `json:"bad"`
	Waiting   int `json:"waiting"`
	Disabled  int `json:"disabled"`
	Forced    int `json:"forced"`
}

func (t *gatewayTags) text() string {
	if t == nil {
		return "-"
	}
	s := fmt.Sprintf("%d of %d good", t.Good, t.Total)
	for _, c := range []struct {
		n    int
		what string
	}{{t.Uncertain, "uncertain"}, {t.Bad, "bad"}, {t.Waiting, "waiting"}, {t.Disabled, "off"}, {t.Forced, "forced"}} {
		if c.n > 0 {
			s += fmt.Sprintf(", %d %s", c.n, c.what)
		}
	}
	return s
}

// gatewayState is how a gateway is doing, in a few words.
func gatewayState(enabled bool, status, state, problem string) string {
	s := status
	switch {
	case !enabled:
		return "off"
	case status == "online" && state != "":
		s = state
	case s == "":
		s = "unknown"
	}
	if problem != "" && status != "offline" {
		s += ": " + problem
	}
	return s
}

func stateColor(state string) string {
	switch {
	case strings.HasPrefix(state, "online"), state == "simulated":
		return ColorGreen
	case strings.HasPrefix(state, "error"), strings.HasPrefix(state, "offline"):
		return ColorRed
	}
	return ColorYellow
}

func gatewayID(arg string) int {
	id, err := strconv.Atoi(arg)
	if err != nil || id <= 0 {
		PrintError("%q is not a gateway id", arg)
	}
	return id
}

// listGateways lists the organization's gateways, or those of an area (0: all)
// and of a driver ("": all).
func listGateways(c *api.Client, area int, driver string) ([]gatewayInfo, error) {
	path := "/api/gateways"
	if area > 0 {
		path += "?area_id=" + strconv.Itoa(area)
	}
	all, out := []gatewayInfo{}, []gatewayInfo{}
	if err := c.Get(path, &all); err != nil {
		return nil, err
	}
	for i := range all {
		if driver == "" || strings.EqualFold(all[i].DriverType, driver) {
			out = append(out, all[i])
		}
	}
	return out, nil
}

func getGateway(c *api.Client, id int) (gatewayInfo, error) {
	var g gatewayInfo
	err := c.Get(fmt.Sprintf("/api/gateways/%d", id), &g)
	return g, err
}

func runGatewaysList(cmd *cobra.Command, args []string) {
	list, err := listGateways(GetClient(), gatewayListArea, gatewayListDriver)
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		_ = printJSON(list)
		return
	}
	rows := make([]string, len(list))
	for i := range list {
		g := &list[i]
		state := gatewayState(g.Enabled, g.ConnectionStatus, g.State, g.StateError)
		rows[i] = fmt.Sprintf("%d\t%s\t%s\t%d\t%s\t%s%s%s", g.ID, g.Name, g.DriverType, g.AreaID, g.TagCounts.text(),
			stateColor(state), state, ColorReset)
	}
	printTable("ID\tNAME\tDRIVER\tAREA\tTAGS\tSTATE", rows)
}

func runGatewaysGet(cmd *cobra.Command, args []string) {
	g, err := getGateway(GetClient(), gatewayID(args[0]))
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		_ = printJSON(g)
		return
	}
	readBy := "the server"
	if g.EdgeAgentID != nil {
		readBy = fmt.Sprintf("edge box %d", *g.EdgeAgentID)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	line := func(name string, v interface{}) { _, _ = fmt.Fprintf(w, "%s\t%v\n", name, v) }
	line("Gateway", fmt.Sprintf("%s (id %d, area %d)", g.Name, g.ID, g.AreaID))
	line("Driver", g.DriverType)
	line("State", gatewayState(g.Enabled, g.ConnectionStatus, g.State, g.StateError))
	if g.LastSeen > 0 {
		line("Last seen", time.UnixMilli(g.LastSeen).Format("2006-01-02 15:04:05"))
	}
	line("Tags", g.TagCounts.text())
	line("Read every", fmt.Sprintf("%d ms by %s", g.ScanRateMs, readBy))
	if g.DriverType == "MODBUS_TCP" {
		line("Zero-based addresses", g.ZeroBased)
	}
	if g.Latitude != nil && g.Longitude != nil {
		line("Position", fmt.Sprintf("%g, %g", *g.Latitude, *g.Longitude))
	}
	_ = w.Flush()
	fmt.Println("Connection")
	_ = printJSON(g.ConnectionConfig)
}

// gatewayDiagnostics is what the driver of a gateway reports.
type gatewayDiagnostics struct {
	Name             string `json:"name"`
	DriverType       string `json:"driver_type"`
	Enabled          bool   `json:"enabled"`
	ConnectionStatus string `json:"connection_status"`
	Current          bool   `json:"current"`
	Silent           bool   `json:"silent"`
	// ReceivedAt is when the server got the report; its own times are of the
	// driver's clock.
	ReceivedAt time.Time `json:"received_at"`
	Driver     *struct {
		Version        string      `json:"version"`
		At             time.Time   `json:"at"`
		Started        time.Time   `json:"started_at"`
		State          string      `json:"state"`
		Error          string      `json:"error"`
		Since          time.Time   `json:"since"`
		Device         string      `json:"device"`
		Drops          int64       `json:"drops"`
		Tags           gatewayTags `json:"tags"`
		Backlog        int64       `json:"backlog_bytes"`
		WritesOK       int64       `json:"writes_ok"`
		WritesFailed   int64       `json:"writes_failed"`
		LastWriteError string      `json:"last_write_error"`
		Scans          []struct {
			EveryMs   int64   `json:"every_ms"`
			Tags      int     `json:"tags"`
			LastMs    float64 `json:"last_ms"`
			AverageMs float64 `json:"average_ms"`
			LongestMs float64 `json:"longest_ms"`
			Overruns  int64   `json:"overruns"`
		} `json:"scans"`
		Problems []struct {
			Tag     int       `json:"tag_id"`
			Alias   string    `json:"alias"`
			Address string    `json:"address"`
			Quality int       `json:"quality"`
			Reason  string    `json:"reason"`
			Message string    `json:"message"`
			Since   time.Time `json:"since"`
		} `json:"problems"`
	} `json:"driver"`
}

func runGatewaysDiagnostics(cmd *cobra.Command, args []string) {
	raw, err := GetClient().RawGet(fmt.Sprintf("/api/gateways/%d/diagnostics", gatewayID(args[0])))
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		printIndented(raw)
		return
	}
	var d gatewayDiagnostics
	if err := json.Unmarshal(raw, &d); err != nil {
		PrintError("unexpected answer: %v", err)
	}
	printDiagnostics(&d)
}

func printDiagnostics(d *gatewayDiagnostics) {
	const at = "2006-01-02 15:04:05"
	r := d.Driver
	if r == nil {
		fmt.Printf("%s (%s): %s. Its driver has not reported yet.\n", d.Name, d.DriverType,
			gatewayState(d.Enabled, d.ConnectionStatus, "", ""))
		return
	}
	fmt.Printf("%s (%s): %s\n", d.Name, d.DriverType, gatewayState(d.Enabled, d.ConnectionStatus, r.State, r.Error))
	switch {
	case !d.Current:
		fmt.Printf("The driver is not running: what follows is its last report, of %s.\n", d.ReceivedAt.Local().Format(at))
	case d.Silent:
		fmt.Printf("The driver runs but has said nothing since %s: what follows is its last report.\n", d.ReceivedAt.Local().Format(at))
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	line := func(name string, v interface{}) { _, _ = fmt.Fprintf(w, "  %s\t%v\n", name, v) }
	if !r.Since.IsZero() {
		line("In this state since", r.Since.Local().Format(at))
	}
	if r.Device != "" {
		line("Reading from", "the "+r.Device+" device")
	}
	line("Tags", r.Tags.text())
	line("Times the device stopped answering", r.Drops)
	line("Writes", fmt.Sprintf("%d made, %d failed", r.WritesOK, r.WritesFailed))
	if r.LastWriteError != "" {
		line("Last write that failed", r.LastWriteError)
	}
	if r.Backlog > 0 {
		line("Waiting for the broker", fmt.Sprintf("%d bytes", r.Backlog))
	}
	line("Driver", fmt.Sprintf("%s, started %s", r.Version, r.Started.Local().Format(at)))
	_ = w.Flush()

	if len(r.Scans) > 0 {
		rows := make([]string, len(r.Scans))
		for i, s := range r.Scans {
			rows[i] = fmt.Sprintf("%d ms\t%d\t%.0f ms\t%.0f ms\t%.0f ms\t%d", s.EveryMs, s.Tags, s.LastMs, s.AverageMs, s.LongestMs, s.Overruns)
		}
		fmt.Println()
		printTable("READ EVERY\tTAGS\tLAST\tAVERAGE\tLONGEST\tSKIPPED", rows)
	}
	if len(r.Problems) > 0 {
		rows := make([]string, len(r.Problems))
		for i := range r.Problems {
			p := &r.Problems[i]
			why := whyText(qualityWord(p.Quality), p.Reason)
			if p.Message != "" {
				why += " (" + p.Message + ")"
			}
			rows[i] = fmt.Sprintf("%d\t%s\t%s\t%s\t%s", p.Tag, p.Alias, p.Address, p.Since.Local().Format(at), why)
		}
		fmt.Println()
		printTable("TAG\tALIAS\tADDRESS\tSINCE\tNOT GOOD BECAUSE", rows)
	}
}

func runGatewaysTest(cmd *cobra.Command, args []string) {
	raw, err := GetClient().RawPost(fmt.Sprintf("/api/gateways/%d/test", gatewayID(args[0])), nil)
	if err != nil {
		PrintError("%v", err)
	}
	var r struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &r)
	switch {
	case flagJSON:
		printIndented(raw)
	case r.Success:
		PrintSuccess("%s", r.Message)
	}
	if !r.Success {
		PrintError("%s", r.Message)
	}
}

func runGatewaysBrowse(cmd *cobra.Command, args []string) {
	body := map[string]interface{}{}
	if len(args) == 2 {
		body["node_id"] = args[1]
	}
	raw, err := GetClient().RawPost(fmt.Sprintf("/api/gateways/%d/browse", gatewayID(args[0])), body)
	if err != nil {
		PrintError("%v", err)
	}
	var r struct {
		Error string `json:"error"`
		Nodes []struct {
			NodeID      string `json:"node_id"`
			DisplayName string `json:"display_name"`
			NodeClass   string `json:"node_class"`
			DataType    string `json:"data_type"`
			Children    int    `json:"children_count"`
		} `json:"nodes"`
	}
	_ = json.Unmarshal(raw, &r)
	if r.Error != "" {
		PrintError("%s", r.Error)
	}
	if flagJSON {
		printIndented(raw)
		return
	}
	rows := make([]string, len(r.Nodes))
	for i, n := range r.Nodes {
		rows[i] = fmt.Sprintf("%s\t%s\t%s\t%s\t%d", n.NodeID, n.DisplayName, n.NodeClass, n.DataType, n.Children)
	}
	printTable("NODE\tNAME\tCLASS\tTYPE\tINSIDE", rows)
}

// lorawanDevice is a device a LoRaWAN gateway has heard. AvailableFields are
// the fields a tag can read, with their last value; FieldTypes the data type
// that suits each; ExistingTags the ones that have a tag, as device_id/field.
type lorawanDevice struct {
	DeviceID        string            `json:"device_id"`
	DevEUI          string            `json:"dev_eui"`
	LastSeen        time.Time         `json:"last_seen"`
	LastRSSI        *float64          `json:"last_rssi"`
	LastSNR         *float64          `json:"last_snr"`
	UplinkCount     int64             `json:"uplink_count"`
	AvailableFields map[string]string `json:"available_fields"`
	FieldTypes      map[string]string `json:"field_types"`
	ExistingTags    []string          `json:"existing_tags"`
}

func runGatewaysLoRaWAN(cmd *cobra.Command, args []string) {
	raw, err := GetClient().RawGet(fmt.Sprintf("/api/gateways/%d/lorawan/devices", gatewayID(args[0])))
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		printIndented(raw)
		return
	}
	var devices []lorawanDevice
	if err := json.Unmarshal(raw, &devices); err != nil {
		PrintError("unexpected answer: %v", err)
	}
	rows := make([]string, len(devices))
	for i := range devices {
		d := &devices[i]
		rssi := "-"
		if d.LastRSSI != nil {
			rssi = fmt.Sprintf("%g dBm", *d.LastRSSI)
		}
		rows[i] = fmt.Sprintf("%s\t%s\t%s\t%s\t%d\t%d\t%d", d.DeviceID, d.DevEUI, d.LastSeen.Local().Format("2006-01-02 15:04:05"),
			rssi, d.UplinkCount, len(d.AvailableFields), len(d.ExistingTags))
	}
	printTable("DEVICE\tDEV EUI\tLAST SEEN\tSIGNAL\tUPLINKS\tFIELDS\tTAGS", rows)
}
