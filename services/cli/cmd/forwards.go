package cmd

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// An organization's forwards: its tag values published to a broker of
// somebody else's (a MES, an energy platform). Outbound only.

var forwardsCmd = &cobra.Command{
	Use:   "forwards",
	Short: "Forward an organization's values to external MQTT brokers (MES, energy platforms)",
}

var (
	fwdHost, fwdUser, fwdPass, fwdPrefix string
	fwdPort                              int
	fwdNoTLS                             bool
	fwdSites                             []int
)

var forwardsListCmd = &cobra.Command{
	Use:   "list <org-id>",
	Short: "The organization's forwards and their state (connected, values sent, last error)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawGet("/api/organizations/" + args[0] + "/mqtt-forwards")
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var forwardsCreateCmd = &cobra.Command{
	Use:   "create <org-id> <name>",
	Short: "Send the organization's values (or only --site ones) to a broker: --host, --port, --user, --password, --prefix",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		body := forwardBody(args[1])
		raw, err := GetClient().RawPost("/api/organizations/"+args[0]+"/mqtt-forwards", body)
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var forwardsTestCmd = &cobra.Command{
	Use:   "test <org-id>",
	Short: "Try a broker before creating the forward (same flags as create)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		raw, err := GetClient().RawPost("/api/organizations/"+args[0]+"/mqtt-forwards/test", forwardBody("test"))
		if err != nil {
			PrintError("%v", err)
		}
		fmt.Println(prettyJSON(raw))
	},
}

var forwardsDeleteCmd = &cobra.Command{
	Use:   "delete <org-id> <forward-id>",
	Short: "Stop and remove a forward",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		if _, err := strconv.Atoi(args[1]); err != nil {
			PrintError("forward id: a number")
		}
		if _, err := GetClient().RawDelete("/api/organizations/" + args[0] + "/mqtt-forwards/" + args[1]); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("Forward %s removed", args[1])
	},
}

func forwardBody(name string) map[string]interface{} {
	body := map[string]interface{}{"name": name, "host": strings.TrimSpace(fwdHost), "port": fwdPort, "tls": !fwdNoTLS,
		"username": fwdUser, "password": fwdPass, "topic_prefix": fwdPrefix}
	if len(fwdSites) > 0 {
		body["site_ids"] = fwdSites
	}
	return body
}

func init() {
	for _, c := range []*cobra.Command{forwardsCreateCmd, forwardsTestCmd} {
		c.Flags().StringVar(&fwdHost, "host", "", "The destination broker (required)")
		c.Flags().IntVar(&fwdPort, "port", 8883, "Its port")
		c.Flags().BoolVar(&fwdNoTLS, "no-tls", false, "Plain MQTT (only inside a private network)")
		c.Flags().StringVar(&fwdUser, "user", "", "Login on that broker")
		c.Flags().StringVar(&fwdPass, "password", "", "Its password")
		c.Flags().StringVar(&fwdPrefix, "prefix", "", "Topic prefix, e.g. aeroporto/bms")
		c.Flags().IntSliceVar(&fwdSites, "site", nil, "Only this site (repeatable); none = every site")
	}
	forwardsCmd.AddCommand(forwardsListCmd, forwardsCreateCmd, forwardsTestCmd, forwardsDeleteCmd)
	rootCmd.AddCommand(forwardsCmd)
}
