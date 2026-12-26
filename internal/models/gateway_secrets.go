package models

import "strings"

// SecretMask is what the API answers in place of a password, a passphrase or
// an SNMP community of a connection_config. Sent back unchanged in an update,
// it means "keep the stored value" (ConnectionConfig.Unmask).
const SecretMask = "********"

// secretMarkers name the fields of a connection_config that hold a secret,
// by a part of their name: the drivers' settings are flat, and a new driver's
// "…_password" is covered without touching this list.
var secretMarkers = []string{"password", "passphrase", "secret", "token", "community", "api_key", "private_key"}

func isSecretField(name string, value interface{}) bool {
	s, ok := value.(string)
	if !ok || s == "" {
		return false
	}
	name = strings.ToLower(name)
	// SNMP's default read community is in every manual: hiding it would only
	// hide that nobody has changed it.
	if strings.Contains(name, "community") && s == "public" {
		return false
	}
	for _, m := range secretMarkers {
		if strings.Contains(name, m) {
			return true
		}
	}
	return false
}

// Masked is the configuration as the API shows it: the secrets are replaced
// by SecretMask. The original is not changed.
func (c ConnectionConfig) Masked() ConnectionConfig {
	if c == nil {
		return nil
	}
	out := make(ConnectionConfig, len(c))
	for k, v := range c {
		if isSecretField(k, v) {
			v = SecretMask
		}
		out[k] = v
	}
	return out
}

// Unmask is the configuration to store when a client sends back what Masked
// gave it: a masked field takes the value in stored. The names of the fields
// that have no stored value to take are returned too: nothing can be stored
// for them.
func (c ConnectionConfig) Unmask(stored ConnectionConfig) (ConnectionConfig, []string) {
	out := make(ConnectionConfig, len(c))
	var missing []string
	for k, v := range c {
		if s, ok := v.(string); ok && s == SecretMask {
			old, found := stored[k]
			if !found {
				missing = append(missing, k)
				continue
			}
			v = old
		}
		out[k] = v
	}
	return out, missing
}
