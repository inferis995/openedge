package cmd

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// The client certificate an OPC UA gateway presents to its server, for the
// server's trust list. See internal/opcua.

var opcuaCertOut string

var gatewaysOpcuaCertCmd = &cobra.Command{
	Use:   "opcua-cert <gateway-id>",
	Short: "Show or save the OPC UA client certificate the server must trust",
	Long: "Shows the thumbprint and application URI of the certificate the gateway presents to its OPC UA server\n" +
		"with security Sign/SignAndEncrypt or certificate login. --out saves it as a .der file to import\n" +
		"into the server's trusted certificates.",
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		path := "/api/gateways/" + args[0] + "/opcua-certificate"
		if opcuaCertOut != "" {
			der, err := client.RawGet(path + "?format=der")
			if err != nil {
				PrintError("%v", err)
			}
			if err := os.WriteFile(opcuaCertOut, der, 0o644); err != nil { //nolint:gosec // a public certificate
				PrintError("%v", err)
			}
			PrintSuccess("Certificate saved to %s: import it into the OPC UA server's trusted certificates", opcuaCertOut)
			return
		}
		raw, err := client.RawGet(path)
		if err != nil {
			PrintError("%v", err)
		}
		if flagJSON {
			fmt.Println(prettyJSON(raw))
			return
		}
		var c struct {
			Thumbprint       string `json:"thumbprint"`
			ApplicationURI   string `json:"application_uri"`
			ServerThumbprint string `json:"server_thumbprint"`
			ServerPinned     bool   `json:"server_pinned"`
		}
		_ = json.Unmarshal(raw, &c)
		fmt.Printf("Thumbprint (SHA-1): %s\nApplication URI:    %s\n", c.Thumbprint, c.ApplicationURI)
		switch {
		case c.ServerPinned:
			fmt.Printf("Server certificate: %s (pinned in the gateway settings)\n", c.ServerThumbprint)
		case c.ServerThumbprint != "":
			fmt.Printf("Server certificate: %s (trusted on first use)\n", c.ServerThumbprint)
		default:
			fmt.Println("Server certificate: none trusted yet (the first secured connection decides)")
		}
		fmt.Println("Save it with --out gateway.der and import it into the server's trust list.")
	},
}

var gatewaysOpcuaTrustResetCmd = &cobra.Command{
	Use:   "opcua-trust-reset <gateway-id>",
	Short: "Forget the OPC UA server certificate the gateway trusted (after the server's was renewed)",
	Long: "A gateway trusts the first server certificate it sees on a secured connection and refuses a\n" +
		"different one later. After the server's certificate was renewed on purpose, reset the trust:\n" +
		"the next connection trusts the new one.",
	Args: cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		client := GetClient()
		if _, err := client.RawDelete("/api/gateways/" + args[0] + "/opcua-server-trust"); err != nil {
			PrintError("%v", err)
		}
		PrintSuccess("Gateway %s will trust the certificate its server presents at the next connection", args[0])
	},
}

func init() {
	gatewaysOpcuaCertCmd.Flags().StringVar(&opcuaCertOut, "out", "", "Save the certificate as a .der file")
	gatewaysCmd.AddCommand(gatewaysOpcuaCertCmd)
	gatewaysCmd.AddCommand(gatewaysOpcuaTrustResetCmd)
}
