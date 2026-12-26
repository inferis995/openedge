package cmd

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ralph/industrial-edge-middleware/services/cli/internal/api"
)

// Commands that create, change and delete gateways, one at a time
// (gateways_configure.go changes the connection of many).

var (
	gwCreateSet    map[string]interface{}
	gwCreateConn   map[string]interface{}
	gwCreateConfig map[string]interface{}
	gwSet          map[string]interface{}
	gwSetConn      map[string]interface{}
	gwSetConfig    map[string]interface{}
	gwCopyName     string
	gwCopyArea     int
	gwCopySet      []string
	gwCopyDisabled bool
	gwCopyNames    string
	gwCopyCodes    string
	gwDeleteForce  bool
	lorawanDevices []string
	lorawanFields  []string
	lorawanNoHist  bool
	downlinkPort   int
	downlinkEUI    string
	downlinkConf   bool
)

// configField is --config, the connection as the driver reads it.
var configField = []field{{name: "config", kind: "object",
	help: "The connection as a JSON object, for the settings that have no flag"}}

// connectionOf is the connection given with --config and with its own flags.
func connectionOf(config, flags map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	if c, ok := config["config"].(map[string]interface{}); ok {
		maps.Copy(out, c)
	}
	maps.Copy(out, flags)
	return out
}

var gatewaysCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a gateway in an area",
	Long: `Creates a gateway. --area, --name and --driver are required.

  openedge gateways create --area 3 --name PLC1 --driver S7 --host 192.168.1.20 --config '{"rack":0,"slot":1}'
  openedge gateways create --area 3 --name Line2 --driver MODBUS_TCP --host 10.0.0.1 --backup '{"host":"10.0.0.2"}'
  openedge gateways create --area 3 --name Trial --driver MODBUS_TCP --simulation
  openedge gateways create --area 3 --name Loggers --driver MQTT --host broker.example.com --stale-after-s 86400 \
    --config '{"username":"u","password":"p","decoder_preset":"mido","alarms_on_history":true}'

The connection of each driver, as --config takes it:
` + driverTable(connectionExamples),
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		gwCreateSet["connection_config"] = connectionOf(gwCreateConfig, gwCreateConn)
		var gw map[string]interface{}
		if err := GetClient().Post("/api/gateways", gwCreateSet, &gw); err != nil {
			PrintError("%v", err)
		}
		printCreated("Gateway", gw)
	},
}

var gatewaysSetCmd = &cobra.Command{
	Use:   "set <id>",
	Short: "Change a gateway; what is not given stays as it is",
	Long: `Changes the settings given and leaves the others, also inside the connection.
"none", or null inside --config, takes a setting away.

  openedge gateways set 3 --scan-rate-ms 500
  openedge gateways set 3 --host 192.168.1.21 --backup '{"host":"192.168.1.22"}'
  openedge gateways set 3 --config '{"slot":2,"timeout_ms":null}'
  openedge gateways set 3 --simulation
  openedge gateways set 3 --area 5

Another area must be of the same organization: tags, history and alarms stay with
the gateway, the topics of its values change.

For many gateways at once: openedge gateways configure.`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		conn := connectionOf(gwSetConfig, gwSetConn)
		if len(gwSet) == 0 && len(conn) == 0 {
			PrintError("nothing to change: give at least one setting (openedge gateways set --help)")
		}
		changeGateway(gatewayID(args[0]), gwSet, conn)
	},
}

func switchGateway(use, short string, on bool) *cobra.Command {
	return &cobra.Command{Use: use + " <id>", Short: short, Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			changeGateway(gatewayID(args[0]), map[string]interface{}{"enabled": on}, nil)
		}}
}

// updateGateway changes the settings of a gateway given in set and those of its
// connection given in conn, where null takes one away. The API replaces the
// connection whole: the rest of it is sent back as it was read, its secrets
// masked, and keeps its value.
func updateGateway(c *api.Client, id int, set, conn map[string]interface{}) ([]byte, error) {
	body := maps.Clone(set)
	if body == nil {
		body = map[string]interface{}{}
	}
	if len(conn) > 0 {
		g, err := getGateway(c, id)
		if err != nil {
			return nil, err
		}
		body["connection_config"], _ = mergeGatewayConfig(g.ConnectionConfig, conn, nil)
	}
	return c.RawPut(fmt.Sprintf("/api/gateways/%d", id), body)
}

func changeGateway(id int, set, conn map[string]interface{}) {
	raw, err := updateGateway(GetClient(), id, set, conn)
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		printIndented(raw)
		return
	}
	var g gatewayInfo
	_ = json.Unmarshal(raw, &g)
	PrintSuccess("Gateway %q (id %d) changed: its driver reads the new settings", g.Name, g.ID)
}

var gatewaysCopyCmd = &cobra.Command{
	Use:   "copy <id>",
	Short: "Make a second gateway like one that exists, with its tags and alarms",
	Long: `Makes a gateway like another, for a machine like the first: its connection with
the passwords, its tags with all their settings, and their alarms. Everything is
copied or nothing is. Say only what differs.

  openedge gateways copy 3 --name "Pump 2" --set host=192.168.1.12 --names P01=P02
  openedge gateways copy 3 --name "Pump 2" --area 5 --set host=192.168.1.12 --set slot=2 --addresses DB10.=DB11.

--set changes a setting of the connection and null takes it away; a text that
reads as a number goes in quotes: --set 'password="1234"'. --names changes a part
of the tags' names and descriptions, --addresses a part of their addresses. With
--disabled the copy is not read until "gateways enable".`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, err := gatewayCopy()
		if err != nil {
			PrintError("%v", err)
		}
		raw, err := GetClient().RawPost(fmt.Sprintf("/api/gateways/%d/copy", gatewayID(args[0])), body)
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			printIndented(raw)
			return
		}
		var g struct {
			ID, Tags, Alarms int
			Name             string
		}
		_ = json.Unmarshal(raw, &g)
		PrintSuccess("Gateway %q (id %d) created with %d tags and %d alarms", g.Name, g.ID, g.Tags, g.Alarms)
	},
}

// gatewayCopy is what the flags of the copy say differs, as the API reads it.
func gatewayCopy() (map[string]interface{}, error) {
	body := map[string]interface{}{"name": gwCopyName, "enabled": !gwCopyDisabled}
	if gwCopyArea != 0 {
		body["area_id"] = gwCopyArea
	}
	if len(gwCopySet) > 0 {
		conn := map[string]interface{}{}
		for _, s := range gwCopySet {
			key, value, ok := strings.Cut(s, "=")
			if !ok || key == "" {
				return nil, fmt.Errorf("--set %s: write key=value", s)
			}
			var v interface{} = value
			if json.Unmarshal([]byte(value), &v) != nil {
				v = value
			}
			conn[key] = v
		}
		body["connection_config"] = conn
	}
	for name, s := range map[string]string{"names": gwCopyNames, "addresses": gwCopyCodes} {
		if s == "" {
			continue
		}
		from, to, ok := strings.Cut(s, "=")
		if !ok || from == "" {
			return nil, fmt.Errorf("--%s %s: write the part to change and what it becomes, as P01=P02", name, s)
		}
		body["replace_in_"+name] = map[string]string{"from": from, "to": to}
	}
	return body, nil
}

// deleteGateway deletes a gateway. Its tags go with it, and their history: with
// any it takes force.
func deleteGateway(c *api.Client, id int, force bool) error {
	if !force {
		_, tags, err := listTags(c, &tagFilter{gateway: id, limit: 1})
		if err != nil {
			return err
		}
		if tags > 0 {
			return fmt.Errorf("gateway %d has %d tags, which would be deleted with their history: use force to go ahead", id, tags)
		}
	}
	_, err := c.RawDelete(fmt.Sprintf("/api/gateways/%d", id))
	return err
}

var gatewaysDeleteCmd = &cobra.Command{
	Use:   "delete <id>",
	Short: "Delete a gateway, with its tags and their history",
	Long: `Deletes a gateway. Its tags and everything in their history go with it, so with
any tag it takes --force. To stop reading it and keep everything use "gateways
disable".`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		id := gatewayID(args[0])
		if err := deleteGateway(GetClient(), id, gwDeleteForce); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("Gateway %d deleted", id)
	},
}

var gatewaysLoRaWANImportCmd = &cobra.Command{
	Use:   "import <gateway-id>",
	Short: "Make tags of the fields the LoRaWAN devices send",
	Long: `Makes a tag of every field heard that has none yet, of all the devices or of
those named with --device, all the fields or those named with --field.

  openedge gateways lorawan import 5 --device sensor-01 --field temperature --field battery`,
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		client, path := GetClient(), fmt.Sprintf("/api/gateways/%d/lorawan/devices", gatewayID(args[0]))
		var devices []lorawanDevice
		if err := client.Get(path, &devices); err != nil {
			PrintError("%v", err)
		}
		list := lorawanImport(devices, lorawanDevices, lorawanFields, !lorawanNoHist)
		if len(list) == 0 {
			PrintSuccess("Nothing to import: every field asked for has a tag, or was never heard")
			return
		}
		raw, err := client.RawPost(path+"/import", map[string]interface{}{"devices": list})
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			printIndented(raw)
			return
		}
		var r struct{ Message string }
		_ = json.Unmarshal(raw, &r)
		PrintSuccess("%s", r.Message)
	},
}

// lorawanImport is the fields without a tag, as the import takes them: those of
// the devices and with the names given, or all.
func lorawanImport(devices []lorawanDevice, only, fields []string, historize bool) []map[string]interface{} {
	var out []map[string]interface{}
	for i := range devices {
		d := &devices[i]
		if len(only) > 0 && !slices.Contains(only, d.DeviceID) {
			continue
		}
		var list []map[string]interface{}
		for _, name := range slices.Sorted(maps.Keys(d.AvailableFields)) {
			if (len(fields) == 0 || slices.Contains(fields, name)) && !slices.Contains(d.ExistingTags, d.DeviceID+"/"+name) {
				list = append(list, map[string]interface{}{"name": name, "data_type": d.FieldTypes[name], "historize": historize})
			}
		}
		if len(list) > 0 {
			out = append(out, map[string]interface{}{"device_id": d.DeviceID, "fields": list})
		}
	}
	return out
}

var gatewaysLoRaWANDownlinkCmd = &cobra.Command{
	Use:   "downlink <gateway-id> <device-id> <hex-payload>",
	Short: "Send a command to a LoRaWAN device",
	Long: `Queues a payload for a device, which takes it the next time it listens.

  openedge gateways lorawan downlink 5 valve-02 0100 --port 10`,
	Args: cobra.ExactArgs(3),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawPost(fmt.Sprintf("/api/gateways/%d/lorawan/downlink", gatewayID(args[0])),
			map[string]interface{}{"device_id": args[1], "dev_eui": downlinkEUI, "payload_hex": args[2], "f_port": downlinkPort, "confirmed": downlinkConf})
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			printIndented(raw)
			return
		}
		PrintSuccess("Handed to the driver: %s takes it the next time it listens", args[1])
	},
}

func init() {
	f := gatewaysCreateCmd.Flags()
	f.SortFlags = false
	gwCreateSet = fieldFlags(f, gatewayFields)
	gwCreateConn, gwCreateConfig = fieldFlags(f, connectionFields), fieldFlags(f, configField)
	for _, name := range []string{"area", "name", "driver"} {
		_ = gatewaysCreateCmd.MarkFlagRequired(name)
	}

	f = gatewaysSetCmd.Flags()
	f.SortFlags = false
	gwSet = fieldFlags(f, gatewayFields)
	gwSetConn, gwSetConfig = fieldFlags(f, connectionFields), fieldFlags(f, configField)

	f = gatewaysCopyCmd.Flags()
	f.SortFlags = false
	f.StringVar(&gwCopyName, "name", "", "Name of the copy")
	f.IntVar(&gwCopyArea, "area", 0, "The area of the copy (default: the same)")
	f.StringArrayVar(&gwCopySet, "set", nil, "A setting of the connection that differs, as host=192.168.1.12 (repeatable)")
	f.BoolVar(&gwCopyDisabled, "disabled", false, "Do not read the copy yet")
	f.StringVar(&gwCopyNames, "names", "", "Part of the tags' names and descriptions to change, as P01=P02")
	f.StringVar(&gwCopyCodes, "addresses", "", "Part of the tags' addresses to change, as DB10.=DB11.")
	_ = gatewaysCopyCmd.MarkFlagRequired("name")

	gatewaysDeleteCmd.Flags().BoolVar(&gwDeleteForce, "force", false, "Delete it with its tags and their history")

	gatewaysLoRaWANImportCmd.Flags().StringSliceVar(&lorawanDevices, "device", nil, "Only this device (repeatable)")
	gatewaysLoRaWANImportCmd.Flags().StringSliceVar(&lorawanFields, "field", nil, "Only this field (repeatable)")
	gatewaysLoRaWANImportCmd.Flags().BoolVar(&lorawanNoHist, "no-historize", false, "Do not store the values")
	gatewaysLoRaWANDownlinkCmd.Flags().IntVar(&downlinkPort, "port", 1, "LoRaWAN port of the device, 1 to 223")
	gatewaysLoRaWANDownlinkCmd.Flags().StringVar(&downlinkEUI, "dev-eui", "", "DevEUI, only for a device the gateway has not heard yet")
	gatewaysLoRaWANDownlinkCmd.Flags().BoolVar(&downlinkConf, "confirmed", false, "Ask the device to confirm")
	gatewaysLoRaWANCmd.AddCommand(gatewaysLoRaWANImportCmd, gatewaysLoRaWANDownlinkCmd)

	gatewaysCmd.AddCommand(gatewaysCreateCmd, gatewaysSetCmd, gatewaysCopyCmd,
		switchGateway("enable", "Read a gateway again", true),
		switchGateway("disable", "Stop reading a gateway and keep it with its tags", false),
		gatewaysDeleteCmd)
}
