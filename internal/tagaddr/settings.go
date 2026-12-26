package tagaddr

import (
	"fmt"
	"slices"
	"strings"
)

// The settings of a gateway's connection_config, in the order a person gives
// them. Every driver also has those of commonSettings.
var connectionSettings = map[string]string{
	"S7": "host port rack slot timeout_ms connection_type local_tsap remote_tsap",
	"MODBUS_TCP": "transport host port slave_id device baud_rate data_bits parity stop_bits timeout_ms " +
		"byte_order write_function max_registers max_gap",
	"OPC_UA": "endpoint security_mode security_policy auth_mode username password tls_cert tls_private_key " +
		"server_thumbprint mode timeout_ms",
	"MQTT": "host port username password client_id " + tlsSettings + " decoder_preset decoder_script " +
		"time_path quality_path quality_good alarms_on_history write_topic_suffix write_retained",
	"REDIS":   "host port username password db " + tlsSettings,
	"LORAWAN": "server_type host port application_id username password " + tlsSettings,
	"BACNET_IP": "network_mode local_ip local_port broadcast_address bbmd_address bbmd_ttl_s discovery_targets " +
		"discovery_wait_s device_addresses device_instance host timeout_ms retries cov_enabled cov_lifetime_s " +
		"writes_enabled write_priority alarms_enabled alarm_poll_s alarm_auto_tags trend_recovery trend_recovery_h",
	"KNX_IP": "mode host port individual_address multicast_group local_ip route_back network_mode writes_enabled " +
		"telegrams_per_s read_on_start monitor",
	"MBUS":  "transport host port device baud timeout_ms time_zone",
	"WMBUS": "transport device baud stick host port mode max_meters time_zone",
	"SNMP": "host port version community username security_level auth_protocol auth_passphrase priv_protocol " +
		"priv_passphrase context_name writes_enabled write_community timeout_ms retries max_oids max_repetitions " +
		"network_mode trap_port trap_community trap_sources trap_alarms standard_traps",
	"ETHERNET_IP": "host port path slot timeout_ms writes_enabled",
	"IEC_104": "host port backup_host backup_port common_address originator time_zone k w t0_s t1_s t2_s t3_s " +
		"gi_interval_s ci_interval_s clock_sync writes_enabled select_before_operate command_timeout_s",
	"DNP3": "host port master_address outstation_address integrity_interval_s event_poll_s unsolicited time_sync " +
		"response_timeout_s writes_enabled select_before_operate pulse_ms",
}

const (
	tlsSettings    = "tls tls_ca tls_cert tls_private_key tls_insecure"
	commonSettings = " stale_after_s simulation backup"
)

// checkNames refuses a setting the driver does not have: read by nobody, it
// would leave the gateway with the default its author thought to have changed.
func checkNames(driver string, connection map[string]interface{}) error {
	known, ok := connectionSettings[strings.ToUpper(driver)]
	if !ok {
		return nil
	}
	names := strings.Fields(known + commonSettings)
	var unknown []string
	for name := range connection {
		if !slices.Contains(names, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	return fmt.Errorf("%s has no setting %s; it has %s", driver, strings.Join(unknown, ", "), strings.Join(names, ", "))
}
