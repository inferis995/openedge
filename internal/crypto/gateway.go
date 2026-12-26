package crypto

import "os"

// DriverKey is the key of a gateway's secrets in the process that asks: a
// driver was given it by who started it, as GATEWAY_KEY, and the others make it
// from ENCRYPTION_KEY. Empty where there is neither: the secrets are then
// stored as they are.
func DriverKey(gatewayID int) string {
	if k := os.Getenv("GATEWAY_KEY"); k != "" {
		return k
	}
	return GatewayKey(gatewayID)
}
