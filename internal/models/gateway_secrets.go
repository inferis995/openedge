package models

import (
	"slices"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/crypto"
)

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
// by SecretMask, those of the second device ("backup") too. The original is
// not changed.
func (c ConnectionConfig) Masked() ConnectionConfig {
	if c == nil {
		return nil
	}
	out := make(ConnectionConfig, len(c))
	for k, v := range c {
		switch inner, nested := v.(map[string]interface{}); {
		case nested:
			v = map[string]interface{}(ConnectionConfig(inner).Masked())
		case isSecretField(k, v):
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
		if inner, ok := v.(map[string]interface{}); ok {
			old, _ := stored[k].(map[string]interface{})
			plain, without := ConnectionConfig(inner).Unmask(old)
			for _, name := range without {
				missing = append(missing, k+"."+name)
			}
			v = map[string]interface{}(plain)
		}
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

// Seal is the configuration as it is stored: its secrets encrypted with the
// gateway's key (crypto.DriverKey). A secret that has not changed since stored,
// the configuration as it was read, keeps its encrypted text: another one, as
// every encryption gives, would look like a change to who watches the
// configuration, and have the driver connect again. One Open could not read
// stays as it is.
func (c ConnectionConfig) Seal(key string, stored ConnectionConfig) (ConnectionConfig, error) {
	if c == nil {
		return nil, nil
	}
	out := make(ConnectionConfig, len(c))
	for k, v := range c {
		switch inner, nested := v.(map[string]interface{}); {
		case nested:
			old, _ := stored[k].(map[string]interface{})
			sealed, err := ConnectionConfig(inner).Seal(key, old)
			if err != nil {
				return nil, err
			}
			v = map[string]interface{}(sealed)
		case isSecretField(k, v) && !crypto.Sealed(v.(string)):
			old, _ := stored[k].(string)
			if plain, err := crypto.OpenWith(key, old); err == nil && crypto.Sealed(old) && plain == v {
				v = old
				break
			}
			sealed, err := crypto.SealWith(key, v.(string))
			if err != nil {
				return nil, err
			}
			v = sealed
		}
		out[k] = v
	}
	return out, nil
}

// Open is the opposite of Seal. The secrets that cannot be read, stored with
// another key, are named, and stay as they are stored.
func (c ConnectionConfig) Open(key string) (ConnectionConfig, []string) {
	if c == nil {
		return nil, nil
	}
	out := make(ConnectionConfig, len(c))
	var lost []string
	for k, v := range c {
		if inner, nested := v.(map[string]interface{}); nested {
			plain, without := ConnectionConfig(inner).Open(key)
			for _, name := range without {
				lost = append(lost, k+"."+name)
			}
			v = map[string]interface{}(plain)
		} else if s, ok := v.(string); ok && crypto.Sealed(s) && isSecretField(k, v) {
			if plain, err := crypto.OpenWith(key, s); err == nil {
				v = plain
			} else {
				lost = append(lost, k)
			}
		}
		out[k] = v
	}
	slices.Sort(lost)
	return out, lost
}

// HasPlainSecrets tells whether a secret of the configuration, as it is
// stored, is not encrypted.
func (c ConnectionConfig) HasPlainSecrets() bool {
	for k, v := range c {
		if inner, nested := v.(map[string]interface{}); nested {
			if ConnectionConfig(inner).HasPlainSecrets() {
				return true
			}
		} else if s, ok := v.(string); ok && isSecretField(k, v) && !crypto.Sealed(s) {
			return true
		}
	}
	return false
}
